# Notice

This package is TailSplit for Gizlet OS, made by idy from <https://github.com/idy/tailsplit-gizlet>. It embeds TailSplit (<https://github.com/idy/tailsplit>), which embeds sing-box and its fork of Tailscale. It is not made, endorsed or supported by Tailscale Inc.; "Tailscale" is a trademark of Tailscale Inc., used here only to name the network the software connects to.

| File | What it is | License |
| --- | --- | --- |
| `bin/tailsplit-service`, `bin/tailsplit` | The service, its settings helper and command line from idy/tailsplit-gizlet, built with Go 1.27.4, the build tag `with_gvisor` and debug symbols stripped, and the command-line wrapper | GPL-3.0-or-later, Copyright (c) 2026 idy: `github.com/idy/tailsplit-gizlet/LICENSE` |
| `bin/tailsplit-service` | TailSplit 0.9.13 (`github.com/idy/tailsplit`), its routing core, at the version in `go.sum` | GPL-3.0-or-later: `modules/github.com/idy/tailsplit/v0.9.13/` |
| `bin/tailsplit-service` | sing-box, sing, sing-tun and the other SagerNet modules, SagerNet's Tailscale and wireguard-go forks, gVisor, and every other Go module TailSplit depends on, at the versions in `go.sum` | Their own licenses, under `modules/<module>/<version>/` |
| `bin/tailsplit-service` | The Go standard library and runtime, Go 1.27.4 | BSD-3-Clause, with Google's patent grant: `go/` |
| `bin/tailsplit-settings` | The settings program, built with Rust 1.100.0 and linked by zig 0.17.1 against glibc 2.36 and Gizlet Runtime 1's raylib. The Runtime supplies those libraries and Gizlet Sans with their licenses. | GPL-3.0-or-later, Copyright (c) 2026 idy: `github.com/idy/tailsplit-gizlet/LICENSE` |
| `bin/tailsplit-settings` | The Rust standard library; the crates it links (`serde_json`, `qrcode`, `libc` and theirs), at the versions in `settings/Cargo.lock`; zig's compiler-rt and LLVM's libunwind, linked in by zig | MIT, Apache-2.0 and their own licenses, under `rust/`, `crates/<crate>/<version>/` and `zig/` |
| `bin/tailsplit-settings` | [rayui v0.4.1](https://github.com/gizlet/rayui/releases/tag/v0.4.1), including embedded Inter, Space Grotesk and Droid Sans Fallback fonts | MIT in `crates/rayui/`, OFL-1.1 and Apache-2.0 in `fonts/` |
| `bin/tailsplit-settings` | [gizlet-device-input v1.4.2](https://github.com/gizlet/device-input/releases/tag/v1.4.2) | MIT in `crates/gizlet-device-input/` |
| `bin/tailsplit-settings` | The raylib-sys bindings, with their [upstream license](https://github.com/raylib-rs/raylib-rs/blob/2b0b3e355a911325058544523d0b5845edbbbc55/LICENSE.md) and raylib headers | Zlib in `crates/raylib-sys/` |
| `share/gfwlist.txt` | The GFWList rule list at commit `ed9785b06db17e4d7b3c76224939361422227c1d` of <https://github.com/gfwlist/gfwlist>, unmodified; the service copies it as its first rule-list cache | LGPL-2.1: `share/gfwlist-LICENSE.txt` |

`licenses/README.md` lists every component recorded in the service's Go build information and the settings program's Cargo metadata and toolchain, and the fonts, with the license terms found in its files and which program uses it. Each component's complete license and notice files are in the folder it names; they, not the summary, are authoritative.

The sources are public: this repository at the package's release tag, TailSplit and each other Go module from <https://proxy.golang.org> at the listed version (verified against Go's checksum database), Go from <https://go.dev/dl/>, each crate from <https://crates.io> (verified against the checksums in `settings/Cargo.lock`), Rust from <https://static.rust-lang.org>, zig from <https://ziglang.org/download/> and GFWList at the commit above. Building idy/tailsplit-gizlet at this package's release tag with `scripts/build.sh` reproduces the package byte for byte.
