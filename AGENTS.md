# TailSplit for Gizlet OS

TailSplit packaged as a Gizlet service: a Go daemon on the `github.com/idy/tailsplit` library that routes the handheld's traffic through a Tailscale exit node by GFWList and the user's rules, with its own full-screen settings program, which the launcher opens. Setup, the settings page, paths and key files are in [README.md](README.md).

## Commands

Run these from the repository root on Linux or macOS. `./scripts/dev.sh test` must pass before each commit. Also run `./scripts/dev.sh package` after changing the build, packaging, `upstream.env`, `store/` or `gizlet.toml`, then `./scripts/dev.sh test` again to verify the package.

| Command | Does |
| --- | --- |
| `./scripts/dev.sh run` | Fails with what to do instead: a service has no screen and runs only under systemd |
| `./scripts/dev.sh build` | Builds the package with the pinned toolchains, like `package` |
| `./scripts/dev.sh test` | Checks formatting, vets and unit-tests the Go code, unit-tests the settings program, then verifies `dist/*.gzl` |
| `./scripts/dev.sh package` | Writes the `.gzl` package declared in `gizlet.toml` to `dist/` |
| `sudo ./scripts/smoke-test.sh dist/*.gzl` | Runs the package under systemd on ARM64 Linux as root, as CI does; with `SMOKE_UID=20000` as that user with only the manifest's capabilities, as CI also does |

## Gizlet rules

- `gizlet.toml` describes the service for the Store and devices, as the [format specification](https://github.com/gizlet/gizlet/blob/main/docs/gizlet-toml.md) defines. Keep `id`, the package target and tier, and the state layout compatible with released versions: an update must keep `config.yaml` and the device's sign-in in `GIZLET_STATE_DIR`.
- Keep `version` in `gizlet.toml` free of suffixes. Each push to `main` publishes `<version>-dev.<run number>` to the Store's dev channel. Tag `v<version>` on a commit in `main` for an agreed stable release, then raise `version` for the next development cycle.
- The package is reproducible: keep upstream inputs (TailSplit, GFWList, Go, Rust, zig, the Runtime) pinned in `upstream.env` and `go.mod`, Go builds static and `-trimpath` with the `with_gvisor` tag, crates locked in `settings/Cargo.lock`, and every linked module's, crate's, font's and the rule list's license collected. Update `NOTICE.md` when the package's files change.
- Every Gizlet service must provide a settings program ([service settings](https://github.com/gizlet/os/blob/main/launcher/README.md#settings)). Ours is `settings/` (Rust and released rayui, linked to Runtime 1 raylib) over `tailsplit-service settings` (`cmd/tailsplit-service/settings.go` and `page.go`). Design it for 640×480 with the D-pad, A and B, following `GIZLET_SWAP_AB`. Keep every label in English and Simplified Chinese, chosen from `GIZLET_LANG`; `SEED_ZH` in `settings/src/app.rs` must hold every Chinese character, which a Go test checks. Keep each helper command within its 16-second deadline; longer work continues in the daemon and shows as busy.
- Sign-in is by QR code only. Turning off key expiry happens in the Tailscale admin console, which the page opens with a second code; never add auth-key entry or ask for admin credentials.
- The service changes routes, DNS and the TUN interface only while connected, and leaves none of them behind when it disconnects or stops; it writes only to `GIZLET_STATE_DIR` and `GIZLET_RUNTIME_DIR`. Keep Global mode's local network direct by default so SSH stays reachable.
- The service needs no root: newer Gizlet OS runs it as its own user with only the capabilities in `gizlet.toml`'s `capabilities` (`CAP_NET_ADMIN`; the format allows only `CAP_NET_ADMIN`, `CAP_NET_BIND_SERVICE` and `CAP_NET_RAW`), and older Gizlet OS runs it as root, so both must work. Do not add writes outside the state and runtime folders, files in `/etc` or `/run`, other sysctls or `ip` commands; the "Without root" section of `README.md` lists what the capability covers.
- Ship only code the project may redistribute, keeping the license notices of TailSplit, sing-box, their modules and GFWList.
- Keep `README.md`, the about pages in `store/` and this file current when commands, settings, structure or rules change.

Based on [gizlet/tailscale](https://github.com/gizlet/tailscale)'s service layout and packaging tool.
