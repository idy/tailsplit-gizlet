# Sourced by the other scripts: sets root, cache and the pinned Go, Rust and zig
# toolchains for this host (fetched into the cache and checked against
# upstream.env), and exports Go and Cargo environments that ignore the user's
# own settings.
# GIZLET_CACHE chooses the cache (.cache by default).

root=$(cd "$(dirname "$0")/.." && pwd)
. "$root/upstream.env"
cache=${GIZLET_CACHE:-$root/.cache}
mkdir -p "$cache"
cache=$(cd "$cache" && pwd)

die() {
	echo "$(basename "$0"): $*" >&2
	exit 1
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	else
		shasum -a 256 "$1" | cut -d' ' -f1
	fi
}

host_os=$(uname -s | tr '[:upper:]' '[:lower:]')
case $(uname -m) in
x86_64 | amd64) host_arch=amd64 ;;
arm64 | aarch64) host_arch=arm64 ;;
*) die "unsupported host architecture $(uname -m)" ;;
esac
eval "go_sha256=\${GO_SHA256_${host_os}_${host_arch}:-}"
[ -n "$go_sha256" ] || die "no pinned Go toolchain for $host_os/$host_arch"
goroot=$cache/go-$GO_VERSION-$host_os-$host_arch
if [ ! -x "$goroot/bin/go" ]; then
	archive=$cache/go$GO_VERSION.$host_os-$host_arch.tar.gz
	curl -fsSL --retry 3 -o "$archive.part" "https://go.dev/dl/go$GO_VERSION.$host_os-$host_arch.tar.gz"
	[ "$(sha256 "$archive.part")" = "$go_sha256" ] || die "Go archive checksum mismatch"
	rm -rf "$goroot.part"
	mkdir -p "$goroot.part"
	tar -xzf "$archive.part" -C "$goroot.part" --strip-components 1
	rm -f "$archive.part"
	mv "$goroot.part" "$goroot"
fi

export GOROOT="$goroot"
export PATH="$goroot/bin:$PATH"
export GOTOOLCHAIN=local
export GOFLAGS=-mod=readonly
export GOPATH="$cache/gopath"
export GOMODCACHE="$cache/gopath/pkg/mod"
export GOCACHE="$cache/gocache"
export GOENV=off
export GOWORK=off
export CGO_ENABLED=0
unset GOOS GOARCH GOARM64 GOAMD64 GOEXPERIMENT GOFIPS140 GODEBUG GOPROXY GOSUMDB GONOSUMDB GOPRIVATE GOINSECURE 2>/dev/null || true
[ "$(go env GOVERSION)" = "go$GO_VERSION" ] || die "expected go$GO_VERSION, found $(go env GOVERSION)"

# fetch_xz DEST URL SHA256: unpacks the checked .tar.xz at URL into DEST, once.
fetch_xz() {
	[ -d "$1" ] && return 0
	curl -fsSL --retry 3 -o "$1.tar.xz.part" "$2"
	[ "$(sha256 "$1.tar.xz.part")" = "$3" ] || die "$(basename "$2") checksum mismatch"
	rm -rf "$1.part"
	mkdir -p "$1.part"
	tar -xJf "$1.tar.xz.part" -C "$1.part" --strip-components 1
	rm -f "$1.tar.xz.part"
	mv "$1.part" "$1"
}

# Rust for this host and the device's standard library, from their component
# archives, and zig, which links the device program against glibc.
case $host_os/$host_arch in
darwin/arm64) rust_host=aarch64-apple-darwin zig_host=aarch64-macos ;;
darwin/amd64) rust_host=x86_64-apple-darwin zig_host=x86_64-macos ;;
linux/amd64) rust_host=x86_64-unknown-linux-gnu zig_host=x86_64-linux ;;
linux/arm64) rust_host=aarch64-unknown-linux-gnu zig_host=aarch64-linux ;;
*) die "no pinned Rust toolchain for $host_os/$host_arch" ;;
esac
rust_target=aarch64-unknown-linux-gnu
rustroot=$cache/rust-$RUST_VERSION-$host_os-$host_arch
if [ ! -x "$rustroot/bin/cargo" ]; then
	parts=$cache/rust-parts
	mkdir -p "$parts"
	for component in rustc cargo rust-std; do
		eval "sum=\${$(echo "$component" | tr '[:lower:]-' '[:upper:]_')_SHA256_${host_os}_${host_arch}}"
		fetch_xz "$parts/$component-$RUST_VERSION-$rust_host" "$RUST_DIST/$component-$RUST_VERSION-$rust_host.tar.xz" "$sum"
	done
	if [ "$rust_host" != "$rust_target" ]; then
		fetch_xz "$parts/rust-std-$RUST_VERSION-$rust_target" "$RUST_DIST/rust-std-$RUST_VERSION-$rust_target.tar.xz" "$RUST_STD_SHA256_linux_arm64"
	fi
	rm -rf "$rustroot.part"
	mkdir -p "$rustroot.part"
	for part in "$parts"/*-"$RUST_VERSION"-*; do
		for dir in "$part"/*/; do
			[ -f "$dir/manifest.in" ] && cp -R "$dir". "$rustroot.part/"
		done
	done
	rm -f "$rustroot.part/manifest-"*
	mv "$rustroot.part" "$rustroot"
	rm -rf "$parts"
fi
eval "zig_sha256=\${ZIG_SHA256_${host_os}_${host_arch}}"
zigroot=$cache/zig-$ZIG_VERSION-$host_os-$host_arch
fetch_xz "$zigroot" "https://ziglang.org/download/$ZIG_VERSION/zig-$zig_host-$ZIG_VERSION.tar.xz" "$zig_sha256"

export PATH="$rustroot/bin:$zigroot:$PATH"
export CARGO_HOME="$cache/cargo-home"
export ZIG_GLOBAL_CACHE_DIR="$cache/zig-cache"
export ZIG_LOCAL_CACHE_DIR="$cache/zig-cache"
unset RUSTFLAGS RUSTC RUSTC_WRAPPER RUSTDOCFLAGS RUSTUP_TOOLCHAIN CARGO_BUILD_TARGET CARGO_TARGET_DIR CARGO_ENCODED_RUSTFLAGS 2>/dev/null || true
[ "$(rustc --version | cut -d' ' -f2)" = "$RUST_VERSION" ] || die "expected Rust $RUST_VERSION, found $(rustc --version)"
[ "$(zig version)" = "$ZIG_VERSION" ] || die "expected zig $ZIG_VERSION, found $(zig version)"

# gzl, this repository's package tool, built for the host.
gzl=$cache/bin/gzl-$host_os-$host_arch
(cd "$root" && go build -trimpath -o "$gzl" ./tools/gzl)
