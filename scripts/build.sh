#!/bin/sh
# scripts/build.sh [--clean-cache] [OUT]
#
# Builds the TailSplit service package for Gizlet OS (aarch64-unknown-linux-gnu,
# lite) into OUT (dist by default). Needs only sh, curl, tar with xz and
# unsquashfs: it fetches the Go, Rust and zig toolchains pinned in
# upstream.env, the GFWList snapshot and the Runtime's raylib, verifies them,
# and builds trimmed binaries with remapped paths, so every run produces the
# same .gzl byte for byte. --clean-cache builds with empty Go and Cargo build
# caches. GIZLET_CACHE chooses the download cache (.cache by default).
set -eu

clean_cache=false
if [ "${1:-}" = "--clean-cache" ]; then
	clean_cache=true
	shift
fi
out=${1:-dist}
case $out in /*) ;; *) out=$PWD/$out ;; esac
. "$(dirname "$0")/toolchain.sh"
mkdir -p "$out"

stage=$(mktemp -d)
work=$(mktemp -d)
cargo_target=$cache/cargo-target
if $clean_cache; then
	GOCACHE=$(mktemp -d)
	export GOCACHE
	cargo_target=$work/cargo-target
fi
trap 'rm -rf "$stage" "$work"; if $clean_cache; then chmod -R u+w "$GOCACHE"; rm -rf "$GOCACHE"; fi' EXIT

cd "$root"
mkdir -p "$stage/bin" "$stage/share"

# The service, its settings helper and command line in one static program:
# TailSplit's engine with its embedded Tailscale device (with_gvisor).
linked=$(go list -m -f '{{.Version}}' github.com/idy/tailsplit)
[ "$linked" = "v$TAILSPLIT_VERSION" ] || die "go.mod links TailSplit $linked, not v$TAILSPLIT_VERSION from upstream.env"
version=$("$gzl" field gizlet.toml version)
GOOS=linux GOARCH=arm64 go build -tags with_gvisor -trimpath -buildvcs=false \
	-ldflags "-s -w -X main.packageVersion=$version -X main.tailsplitVersion=$TAILSPLIT_VERSION -X main.gfwlistDate=$GFWLIST_DATE" \
	-o "$stage/bin/tailsplit-service" ./cmd/tailsplit-service
cp packaging/tailsplit "$stage/bin/tailsplit"

# fetch DEST URL SHA256: downloads the checked file at URL into DEST, once.
fetch() {
	if [ ! -f "$1" ]; then
		curl -fsSL --retry 3 -o "$1.part" "$2"
		[ "$(sha256 "$1.part")" = "$3" ] || die "$(basename "$2") checksum mismatch"
		mv "$1.part" "$1"
	fi
	[ "$(sha256 "$1")" = "$3" ] || die "cached $(basename "$1") checksum mismatch"
}

# The GFWList snapshot the service installs as its first rule-list cache, and its license.
fetch "$cache/gfwlist-$GFWLIST_SHA256.txt" "$GFWLIST_URL" "$GFWLIST_SHA256"
fetch "$cache/gfwlist-license-$GFWLIST_LICENSE_SHA256.txt" "$GFWLIST_LICENSE_URL" "$GFWLIST_LICENSE_SHA256"
cp "$cache/gfwlist-$GFWLIST_SHA256.txt" "$stage/share/gfwlist.txt"
cp "$cache/gfwlist-license-$GFWLIST_LICENSE_SHA256.txt" "$stage/share/gfwlist-LICENSE.txt"

# The settings program the launcher opens full screen: Rust, linked by zig
# against glibc and Gizlet runtime 1's raylib. Paths are remapped independently of
# where the repository or the cache is.
(
	cd settings
	export GIZLET_RAYLIB_LIB="$cache/raylib-$RAYLIB_SHA256"
	mkdir -p "$GIZLET_RAYLIB_LIB"
	if [ ! -f "$GIZLET_RAYLIB_LIB/libraylib.so" ]; then
		curl -fsSL --retry 3 -o "$work/runtime.sqfs" "$RUNTIME_URL"
		[ "$(sha256 "$work/runtime.sqfs")" = "$RUNTIME_SHA256" ] || die "Runtime checksum mismatch"
		unsquashfs -cat "$work/runtime.sqfs" lib/libraylib.so.600 >"$work/libraylib.so"
		[ "$(sha256 "$work/libraylib.so")" = "$RAYLIB_SHA256" ] || die "raylib checksum mismatch"
		cp "$work/libraylib.so" "$GIZLET_RAYLIB_LIB/libraylib.so"
	fi
	[ "$(sha256 "$GIZLET_RAYLIB_LIB/libraylib.so")" = "$RAYLIB_SHA256" ] || die "cached raylib checksum mismatch"
	inc=$zigroot/lib/libc/include
	export CC_aarch64_unknown_linux_gnu="$root/scripts/zig-cc"
	export BINDGEN_EXTRA_CLANG_ARGS_aarch64_unknown_linux_gnu="-isystem \"$inc/aarch64-linux-gnu\" -isystem \"$inc/generic-glibc\" -isystem \"$inc/any-linux-any\""
	# Separated by the unit separator, as CARGO_ENCODED_RUSTFLAGS reads them, so paths may hold spaces.
	CARGO_TARGET_AARCH64_UNKNOWN_LINUX_GNU_LINKER="$root/scripts/zig-cc" \
		CARGO_ENCODED_RUSTFLAGS=$(printf '%s\037%s\037%s' "--remap-path-prefix=$root=/src" "--remap-path-prefix=$CARGO_HOME=/cargo" "--remap-path-prefix=$rustroot=/rust") \
		cargo build --quiet --release --locked --features gizlet-os --target "$rust_target" --target-dir "$cargo_target"
	cargo metadata --quiet --locked --features gizlet-os --format-version 1 --filter-platform "$rust_target" >"$work/cargo-metadata.json"
)
cp "$cargo_target/$rust_target/release/tailsplit-settings" "$stage/bin/tailsplit-settings"

# License texts for this package, Go, TailSplit and every module linked into
# the service, read from its build information, and for the settings
# program's crates, toolchain parts and fonts.
"$gzl" licenses -out "$stage/licenses" -goroot "$goroot" -modcache "$GOMODCACHE" \
	-module "github.com/idy/tailsplit-gizlet=$root" \
	-native-program tailsplit-settings -cargo-metadata "$work/cargo-metadata.json" \
	-rust-version "$RUST_VERSION" -rust-docs "$rustroot/share/doc/rust" \
	-zig "$zigroot" -zig-version "$ZIG_VERSION" \
	"$stage/bin/tailsplit-service"

"$gzl" pack -toml gizlet.toml -stage "$stage" -out "$out"
