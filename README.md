# TailSplit for Gizlet OS

[TailSplit](https://github.com/idy/tailsplit) packaged as a Gizlet service for Gizlet OS handhelds such as the R36S. It routes the handheld's traffic through an exit node of your own Tailscale network, your tailnet, and decides site by site what goes through it: in Split mode, sites on the built-in GFWList, Gizlet's own sites and your own proxy rules use the exit node and the rest stays direct; in Global mode all Internet traffic uses it, with the local network kept direct. Everything on the handheld follows it, the browser, the Store, apps' AI and games alike.

Store page: [gizlet.io/github.com/idy/tailsplit-gizlet](https://gizlet.io/github.com/idy/tailsplit-gizlet). It is not made or supported by Tailscale Inc.

| | |
| --- | --- |
| Gizlet ID | `io.github.idy.tailsplit`, kind `service` (manifest schema 2) |
| Package | `io.github.idy.tailsplit-<version>-aarch64-unknown-linux-gnu-lite.gzl` |
| Contains | TailSplit 0.9.13 (sing-box 1.14 with an embedded Tailscale device), static ARM64, and the GFWList snapshot of 2026-12-04 |
| Needs | Gizlet OS 0.4.30 or newer, whose kernel has TUN devices and policy routing to connect (older kernels can sign in and choose an exit node), and an exit node in your tailnet |
| Runs as | Its own user with only `CAP_NET_ADMIN` on a Gizlet OS that runs services as their own users; root on earlier Gizlet OS |

## Installing

On the handheld, connect to Wi-Fi, open the Store, switch to **Services** and install TailSplit. Over SSH instead:

```sh
ssh root@gizlet-a1b2.local
curl -fLo /tmp/tailsplit.gzl 'https://gizlet.io/assets/github.com/idy/tailsplit-gizlet?target=aarch64-unknown-linux-gnu&tier=lite'
gizlet install /tmp/tailsplit.gzl
```

`gizlet install` starts the service and sets it to start at boot. The package is also attached to each [GitHub release](https://github.com/idy/tailsplit-gizlet/releases).

Your tailnet needs an exit node: a device running `tailscale up --advertise-exit-node`, approved as an exit node in the admin console, which your ACL lets this handheld use.

## The settings page

Open **Services → TailSplit → Open settings**. Use the D-pad and A to navigate, B to go back, and Fn to leave.

1. **Sign in.** Press **Sign in** and scan the code with your phone; sign in to your Tailscale account in its browser. The handheld joins your tailnet as a device of its own, `tailsplit-` and the handheld's name, separate from the Tailscale service's device. If your tailnet approves new devices, the page waits for an admin and shows a code that opens the device in the admin console.
2. **Turn off sign-in expiry.** Tailscale signs devices out after 180 days unless an admin turns that off, which only the admin console can do. The page shows when the sign-in expires and a second code that opens the console filtered to this handheld: choose **Disable Key Expiry** in its row's menu. The page then says **Never**, and the handheld stays signed in until you sign out.
3. **Choose an exit node.** The list shows your tailnet's exit nodes, offline ones greyed out. Choosing one turns the proxy on.

Then the page shows:

| Row | Does |
| --- | --- |
| **Proxy** | Connects or disconnects; it stays as you leave it across restarts and sleep |
| State, Traffic | Whether it is connected, the last latency, and the traffic through the engine |
| **Routing** | Split or Global |
| **Exit node** | Another exit node of the tailnet |
| **Test the exit node's latency** | A Tailscale ping to the exit node, direct or relayed |
| GFWList | The rule list's size and date: the built-in snapshot until you update it |
| Gizlet sites | Split mode: `gizlet.io`, `pocketlibrary.cc` and `idy.dev`, with their subdomains, which GFWList does not list, always use the exit node unless your direct rules say otherwise |
| **Update built-in rules** | Downloads GFWList again (from GitHub, or its jsDelivr mirror) and reconnects with it |
| **Other traffic** | Split mode: whether sites outside the rules go direct or through the exit node |
| **Keep the local network direct** | Global mode: private addresses and local names such as `.local` and `.lan` bypass the exit node, so SSH, printers and mDNS keep working (on by default) |
| **Direct IPv6** | Whether direct traffic may use IPv6 |
| **+ Add a proxied domain or IP**, **+ Add a direct domain or IP** | Your own rules: a domain, which covers its subdomains, or an IP address or CIDR range; A on a rule removes it after asking |
| **Rule list** | `builtin` for GFWList, or the `https://` address of another GFWList-format list |
| **Device name** | The handheld's name in the tailnet; empty follows the system's name |
| **Sign out** | Asks first, then disconnects and removes the handheld from your tailnet |

Your direct rules take precedence over proxy rules, Gizlet's sites and GFWList. Changing a setting while connected reconnects within a few seconds.

While the switch is on, the service connects at boot, tries again every 30 seconds while the exit node or the network is unavailable, and reconnects when the Wi-Fi comes back after sleep.

## Command line

`/opt/gizlet/services/io.github.idy.tailsplit/bin/tailsplit` talks to the service over SSH:

| Command | Does |
| --- | --- |
| `tailsplit status` | The sign-in, connection, exit node and routing |
| `tailsplit connect`, `tailsplit disconnect` | Turns the proxy on or off |
| `tailsplit login` | Prints a sign-in link to open on another device |
| `tailsplit logout` | Signs the handheld out |
| `tailsplit reload` | Reads `config.yaml` again, reconnecting if connected |
| `tailsplit rules refresh` | Downloads the rule list again |
| `tailsplit config` | Prints `config.yaml`'s path |

`config.yaml` is TailSplit's own configuration ([reference](https://github.com/idy/tailsplit/blob/main/config.example.yaml)); edit it over SSH for anything the page does not show, then run `tailsplit reload`. The page changes single values in place and keeps your comments. Programs that prefer an explicit proxy can use the HTTP and SOCKS5 proxy on `127.0.0.1:17890`.

## How it runs

| Path | Holds |
| --- | --- |
| `/data/device/packages/services/io.github.idy.tailsplit/` | `bin/tailsplit-service` (the service, settings helper and CLI), `bin/tailsplit` (CLI wrapper), `bin/tailsplit-settings`, `share/gfwlist.txt` (the snapshot), `licenses/` |
| `<profile>/services/io.github.idy.tailsplit/` | Its state (`GIZLET_STATE_DIR`), owned by the service's user: `config.yaml`, the device's keys under `tailscale/`, the rule-list cache and received Taildrop files; each profile signs in on its own |
| `/run/gizlet-services/io.github.idy.tailsplit/tailsplit.sock` | The control socket (`GIZLET_RUNTIME_DIR`), readable only by the service's user (and root), gone when the service stops |

`bin/tailsplit-service` is one static Go program built on the `github.com/idy/tailsplit` library. It keeps `config.yaml` and runs one device operation at a time: signing in, listing exit nodes, connecting, pinging, signing out. Connecting runs TailSplit's engine (sing-box with an embedded Tailscale device, `with_gvisor`), which creates a TUN interface, steers traffic to it with policy routing in table 2022, answers DNS with fake IPs and routes each connection directly or through the exit node; disconnecting removes all of it. The Go runtime is held near 48 MiB (`GOMEMLIMIT`, `GOGC=25`) beside games on a 1 GB handheld. [Service](cmd/tailsplit-service/daemon.go)

The settings program (Rust and rayui 0.5.0, linked to Runtime 1's `libraylib.so.600`) shows the page `tailsplit-service settings show` prints, in the [service-settings protocol](https://github.com/gizlet/os/blob/main/launcher/README.md#service-settings) plus a `select` row whose choices open in a dialog, and sends changes with `settings set ID VALUE` and `settings press ID`. Each helper command finishes within 16 seconds; longer actions continue in the service and the page shows them as busy. [Program](settings/src/app.rs) · [Page](cmd/tailsplit-service/page.go)

### Without root

On a Gizlet OS that runs every Store service as its own user, TailSplit runs as its own user and group with one kernel capability, `CAP_NET_ADMIN`, which `gizlet.toml` declares (`capabilities` in `[[packages]]`, copied to `manifest.json`). Gizlet OS grants it as an ambient capability and nothing else, and earlier Gizlet OS ignores the field and runs the service as root as before. What needs it, all while connected:

- creating the TUN interface through `/dev/net/tun`;
- adding its routes and policy rules in table 2022, and removing them, over netlink (the service never runs `ip`);
- setting loose reverse-path filtering on its own TUN interface (`net.ipv4.conf.<tun>.rp_filter`, a network sysctl that `CAP_NET_ADMIN` may write; the engine goes on without it).

Its own connections stay out of the TUN by binding to the Wi-Fi interface, which needs no capability on Gizlet OS's Linux 7 kernel. The service writes only to its state and runtime folders, and leaves `/etc` and DNS settings alone: DNS is answered inside the TUN. Pings through the TUN to addresses that go direct use a raw ICMP socket when root and the kernel's unprivileged ICMP sockets otherwise. Those work when `net.ipv4.ping_group_range` includes the service's group, as systemd's default does; if it does not, only such pings fail, not TCP or UDP. The latency test to the exit node is a Tailscale ping and needs no privilege. The settings program runs as the same user: it reaches the control socket, and starting the service from the page runs `gizlet service start io.github.idy.tailsplit`, which the system allows a service's own settings program. Over SSH as root, `bin/tailsplit` works as before.

## Building

Building on Linux or macOS requires `sh`, `curl`, `tar` with xz, `unsquashfs`, a C compiler, CMake and libclang. The package build extracts its link library from the Runtime image pinned in `upstream.env`.

```sh
./scripts/dev.sh package           # dist/io.github.idy.tailsplit-<version>-aarch64-unknown-linux-gnu-lite.gzl
./scripts/dev.sh test              # gofmt, go vet, Go and Rust unit tests, verification of dist/*.gzl
sudo env SMOKE_RAYLIB_LIB=/path/to/raylib/lib ./scripts/smoke-test.sh dist/*.gzl   # ARM64 Linux, systemd, Xvfb and desktop raylib 6
sudo env SMOKE_UID=20000 SMOKE_RAYLIB_LIB=/path/to/raylib/lib ./scripts/smoke-test.sh dist/*.gzl   # the same as user 20000 with CAP_NET_ADMIN
```

The smoke test runs the service as root, as earlier Gizlet OS does, and with `SMOKE_UID` as that user and group with only the capabilities the manifest declares. systemd needs the UID to resolve, so the test adds a temporary `gizlet-smoke` user and group when it has none. It then checks the process's user and capabilities and the owner of its files, and runs the settings helper as that user. `gzl verify` checks that the package's `manifest.json` declares `CAP_NET_ADMIN`.

`build.sh` downloads Go 1.27.4, Rust 1.100.0 and zig 0.17.1, the GFWList snapshot and its license, and checks each against [upstream.env](upstream.env); checks that `go.mod` links the pinned TailSplit; builds the service static (`CGO_ENABLED=0`, `-trimpath`) and the settings program for `aarch64-unknown-linux-gnu`, linked by zig against glibc 2.36; collects the license files of every Go module, crate, toolchain part and font; and packs everything in byte order with fixed timestamps. The same commit builds the same package byte for byte; CI builds it twice, once with empty caches, and compares.

To preview the settings page on a computer, write sample pages with `TAILSPLIT_PAGE_FIXTURES=DIR go test -tags with_gvisor -run Fixtures ./cmd/tailsplit-service`, point `GIZLET_SERVICE_DIR` at a folder whose `bin/tailsplit-service` prints one of them for `settings show`, and run `cd settings && GIZLET_LANG=zh-CN RAYUI_SCRIPT=wait:40,shot:/tmp/settings.png,quit cargo run --locked`.

To update TailSplit, change `TAILSPLIT_VERSION` in `upstream.env`, run `go get github.com/idy/tailsplit@vX.Y.Z && go mod tidy`, update `NOTICE.md` and bump `version` in `gizlet.toml`. To update the GFWList snapshot, change its URL, checksum and date.

## Releasing

Pull requests and pushes run `CI` on GitHub's ARM64 runner: build, rebuild and compare, tests, and the systemd smoke test, as root and as its own user with `CAP_NET_ADMIN`. Every push to `main` publishes a GitHub pre-release tagged `v<version>-dev.<run number>` and the matching package on the Store's dev channel. To publish stable, push the tag `v<version>` on a commit in `main` whose `gizlet.toml` declares that version, then raise `version` for the next cycle.

## License

This repository is under the [GNU General Public License v3.0 or later](LICENSE). The package also contains TailSplit, sing-box and their Go modules, Rust crates and GFWList, each under its own license; see [NOTICE.md](NOTICE.md) and the package's `licenses/` folder.
