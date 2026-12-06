#!/bin/sh
# scripts/dev.sh {run|build|test|package} [ARGS...]
#
# The Gizlet commands, over this repository's own scripts:
#
#   build [--clean-cache] [OUT]  scripts/build.sh: the package into OUT (dist by default)
#   package [TARGET...]          the same into dist; aarch64-unknown-linux-gnu is the only target
#   test [FILE.gzl...]           scripts/test.sh: gofmt, vet, unit tests, then verifies the
#                                given packages, or dist/*.gzl when none are given
#   run                          fails: a service has no screen and runs only under systemd
set -eu
cd "$(dirname "$0")/.."
mode=${1:-}
[ $# -eq 0 ] || shift

case $mode in
run)
	echo "dev.sh: TailSplit is a background service with no screen of its own. Install dist/*.gzl on a handheld with gizlet install and open Services -> TailSplit, or run sudo ./scripts/smoke-test.sh dist/*.gzl on ARM64 Linux with systemd." >&2
	exit 1
	;;
build)
	exec ./scripts/build.sh "$@"
	;;
package)
	for target in "$@"; do
		if [ "$target" != aarch64-unknown-linux-gnu ]; then
			echo "dev.sh: no $target package: this service routes a Gizlet OS handheld's traffic (aarch64-unknown-linux-gnu) only; on computers and phones use TailSplit's own apps" >&2
			exit 1
		fi
	done
	exec ./scripts/build.sh dist
	;;
test)
	if [ $# -eq 0 ]; then
		for file in dist/*.gzl; do
			[ -f "$file" ] && set -- "$@" "$file"
		done
	fi
	exec ./scripts/test.sh "$@"
	;;
*)
	echo "usage: scripts/dev.sh {run|build|test|package} [ARGS...]" >&2
	exit 2
	;;
esac
