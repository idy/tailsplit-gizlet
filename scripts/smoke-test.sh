#!/bin/sh
# scripts/smoke-test.sh FILE.gzl
#
# Runs the packaged service on this ARM64 Linux machine as Gizlet OS runs it:
# unpacked under services/<id>, started by a systemd unit like the one
# `gizlet install` writes, with GIZLET_STATE_DIR and a RuntimeDirectory under
# /run/gizlet-services. Checks that it starts and writes its configuration and
# the GFWList snapshot, that bin/tailsplit and the settings helper reach it and
# change config.yaml, that the settings program opens through the manifest
# entry against desktop raylib 6, that the Tailscale control server issues a
# sign-in link (which is never opened, so nothing joins a tailnet), that a stop
# is clean and fast, that its state survives a restart, and that it leaves no
# network configuration, process or file behind. It never connects, so no TUN
# interface is made. Needs root, systemd and jq.
set -eu

[ $# -eq 1 ] || { echo "usage: $0 FILE.gzl" >&2; exit 2; }
[ "$(id -u)" = 0 ] || { echo "smoke-test.sh needs root" >&2; exit 2; }
[ "$(uname -s)/$(uname -m)" = Linux/aarch64 ] || { echo "smoke-test.sh needs ARM64 Linux" >&2; exit 2; }
package=$(readlink -f "$1")

id=io.github.idy.tailsplit
unit=gizlet-service-$id.service
[ ! -e "/run/systemd/system/$unit" ] || { echo "$unit already exists; is TailSplit installed here?" >&2; exit 2; }
# Not under /tmp, which PrivateTmp= hides from the unit, nor /opt/gizlet, which a real device uses.
mkdir -p /opt
work=$(mktemp -d /opt/gizlet-smoke.XXXXXX)
install=$work/services/$id
state=$work/service-data/$id
runtime=/run/gizlet-services/$id
socket=$runtime/tailsplit.sock

fail() {
	echo "FAIL: $*" >&2
	# Sign-in links are left out: anyone who opened one could add this machine to their tailnet.
	journalctl --no-pager -u "$unit" -n 80 | sed 's|https://login\.tailscale\.com/[^ ]*|<sign-in link>|g' >&2 || true
	exit 1
}
step() { echo "== $*"; }

cleanup() {
	systemctl stop "$unit" 2>/dev/null || true
	rm -f "/run/systemd/system/$unit"
	systemctl daemon-reload
	rm -rf "$work"
}
trap cleanup EXIT

network_snapshot() {
	ip -o link | sed 's/^[0-9]*: //; s/ state .*//' | sort
	ip rule
	ip -6 rule
	ip route show table all | grep -v '^\(local\|broadcast\|multicast\) ' | grep -v ' proto kernel ' || true
	if command -v iptables-save >/dev/null; then iptables-save | grep -v '^#' | sed 's/\[[0-9:]*\]//'; fi
	# Stateless: counters change with unrelated traffic.
	if command -v nft >/dev/null; then nft --stateless list ruleset 2>/dev/null | grep -v '^#' || true; fi
	sha256sum /etc/resolv.conf
	readlink -f /etc/resolv.conf
}

leftover_processes() {
	for exe in /proc/[0-9]*/exe; do
		target=$(readlink "$exe" 2>/dev/null) || continue
		case $target in "$install"/*) echo "${exe%/exe}: $target" ;; esac
	done
}

step "install $package"
mkdir -p "$install" "$(dirname "$state")"
unzip -q "$package" -d "$install"
(cd "$install" && sha256sum --quiet -c CHECKSUMS)
[ "$(jq -r '.schema, .kind, .entry, .settings' "$install/manifest.json" | tr '\n' ' ')" = "2 service bin/tailsplit-service bin/tailsplit-settings " ] || fail "manifest.json"
"$install/bin/tailsplit-service" --version

before=$work/network-before
network_snapshot >"$before"

step "start"
cat >"/run/systemd/system/$unit" <<UNIT
[Unit]
Description=Gizlet service $id (smoke test)
After=network.target

[Service]
Type=exec
ExecStart=$install/bin/tailsplit-service
WorkingDirectory=$install
Environment=GIZLET_SERVICE_ID=$id GIZLET_SERVICE_DIR=$install GIZLET_STATE_DIR=$state GIZLET_RUNTIME_DIR=$runtime HOME=$state
Restart=on-failure
RestartSec=2
TimeoutStopSec=15
KillMode=control-group
RuntimeDirectory=gizlet-services/$id
RuntimeDirectoryMode=0700
PrivateTmp=yes
StandardInput=null
UNIT
systemctl daemon-reload
systemctl start "$unit"

wait_for_socket() {
	i=0
	until [ -S "$socket" ]; do
		i=$((i + 1))
		[ $i -le 60 ] || fail "no socket at $socket"
		sleep 0.5
	done
}
wait_for_socket
pid=$(systemctl show -p MainPID --value "$unit")
[ "$(readlink "/proc/$pid/exe")" = "$install/bin/tailsplit-service" ] || fail "the unit's main process is not tailsplit-service"
[ "$(stat -c %a "$socket")" = 600 ] || fail "the socket is not private"

step "configuration and rule list"
config=$state/config.yaml
[ "$(stat -c %a "$config")" = 600 ] || fail "config.yaml is not private"
grep -q "state_dir: \"$state\"" "$config" || fail "config.yaml does not name the state folder"
seed=$(find "$state" -maxdepth 1 -name 'gfwlist-*.txt' | head -n 1)
[ -n "$seed" ] && cmp -s "$seed" "$install/share/gfwlist.txt" || fail "the GFWList snapshot is not the rule-list cache"
echo "config.yaml and $(basename "$seed") written"

step "the device reports it is signed out"
settings() {
	(cd "$install" && env GIZLET_SERVICE_ID=$id GIZLET_SERVICE_DIR="$install" GIZLET_STATE_DIR="$state" GIZLET_RUNTIME_DIR="$runtime" GIZLET_LANG=en "$install/bin/tailsplit-service" settings "$@")
}
i=0
until settings show | jq -e '.rows | any(.id == "login")' >/dev/null; do
	i=$((i + 1))
	[ $i -le 120 ] || { settings show >&2; fail "the page never offered Sign in"; }
	sleep 0.5
done
"$install/bin/tailsplit" status | grep -q 'NeedsLogin' || fail "tailsplit status does not report NeedsLogin"
GIZLET_RUNTIME_DIR=$runtime "$install/bin/tailsplit" config | grep -qx "$config" || fail "tailsplit config"
echo "signed out; Sign in offered"

step "settings helper changes config.yaml"
settings set add_proxy_rule 'https://Example.com/path'
settings set add_direct_rule 192.168.50.0/24
settings set add_proxy_rule example.com 2>/dev/null && fail "a duplicate rule was accepted"
settings set add_proxy_rule 'not a domain' 2>/dev/null && fail "an invalid rule was accepted"
settings set mode global
settings set hostname smoke-test
settings set hostname 'not a name' 2>/dev/null && fail "an invalid device name was accepted"
grep -q -- '- example.com' "$config" && grep -q -- '- 192.168.50.0/24' "$config" && grep -q 'mode: global' "$config" && grep -q 'hostname: smoke-test' "$config" ||
	fail "config.yaml did not take the changes"
grep -q '# Unmatched traffic in split mode' "$config" || fail "an edit dropped config.yaml's comments"
settings press del_proxy:example.com
grep -q -- '- example.com' "$config" && fail "the rule was not removed"
settings set mode split
settings set hostname ''
echo "rules, mode and device name changed and restored"

step "settings program"
entry=$(jq -r .settings "$install/manifest.json")
if [ -n "${SMOKE_RAYLIB_LIB:-}" ]; then
	timeout 40 xvfb-run -a -s '-screen 0 640x480x24' env LD_LIBRARY_PATH="$SMOKE_RAYLIB_LIB" \
		LD_BIND_NOW=1 GIZLET_SERVICE_DIR="$install" GIZLET_RUNTIME_DIR="$runtime" GIZLET_LANG=zh-CN \
		RAYUI_SCRIPT="wait:30,shot:$work/settings.png,quit" "$install/$entry"
	[ -s "$work/settings.png" ] || fail "the packaged settings entry did not draw a frame"
	echo "settings program drew a frame"
else
	readelf -d "$install/$entry" | grep -Fq 'Shared library: [libraylib.so.600]' || fail "settings Runtime raylib ABI"
	echo "settings ELF checked; set SMOKE_RAYLIB_LIB to exercise its display"
fi

step "sign-in code from the control server"
settings press login
# The control server may answer after the helper's wait; the page then shows the code on a later read.
i=0
until settings show | jq -e '.rows | any(.type == "link" and (.url | startswith("https://login.tailscale.com/a/")))' >/dev/null; do
	i=$((i + 1))
	[ $i -le 120 ] || fail "no sign-in code after Sign in"
	sleep 0.5
done
echo "sign-in code: https://login.tailscale.com/a/… (not opened)"

step "stop"
start=$(date +%s)
systemctl stop "$unit"
elapsed=$(($(date +%s) - start))
echo "stopped in ${elapsed}s"
[ "$elapsed" -lt 12 ] || fail "stopping took ${elapsed}s"
[ "$(systemctl show -p Result --value "$unit")" = success ] || fail "the unit's result is $(systemctl show -p Result --value "$unit")"
if journalctl --no-pager -u "$unit" | grep -E "stop-sigterm' timed out|with signal SIGKILL|panic:"; then fail "unclean stop"; fi
[ ! -e "$runtime" ] || fail "$runtime is left behind"
[ -z "$(leftover_processes)" ] || fail "processes left: $(leftover_processes)"
network_snapshot >"$work/network-after"
diff -u "$before" "$work/network-after" || fail "the network configuration changed"
[ -d "$state/tailscale" ] || fail "no device state in $state/tailscale"
echo "state: $(cd "$state" && find . -mindepth 1 -maxdepth 1 | sort | tr '\n' ' ')"

step "restart keeps the state"
sum=$(sha256sum "$config" | cut -d' ' -f1)
devices=$(cd "$state/tailscale" && find . -type f | sort | xargs sha256sum)
systemctl start "$unit"
wait_for_socket
[ "$(sha256sum "$config" | cut -d' ' -f1)" = "$sum" ] || fail "config.yaml changed on restart"
grep -q -- '- 192.168.50.0/24' "$config" || fail "the direct rule was lost"
i=0
until settings show | jq -e '.rows | any(.id == "login")' >/dev/null; do
	i=$((i + 1))
	[ $i -le 120 ] || fail "the restarted service never reported its sign-in"
	sleep 0.5
done
[ -n "$devices" ] && [ -n "$(cd "$state/tailscale" && find . -type f)" ] || fail "the device state was lost"

step "uninstall"
systemctl stop "$unit"
rm -f "/run/systemd/system/$unit"
systemctl daemon-reload
rm -rf "$install" "$state"
[ ! -e "$runtime" ] || fail "$runtime is left behind"
[ -z "$(leftover_processes)" ] || fail "processes left after uninstall"
network_snapshot >"$work/network-after"
diff -u "$before" "$work/network-after" || fail "the network configuration changed"
echo "smoke test passed"
