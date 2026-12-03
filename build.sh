#!/bin/sh
# Build DropTrace from source. Needs Go 1.22 or newer.
#
#   ./build.sh [cli|server|gui]   build one edition for this machine -> dist/droptrace-<edition>
#   ./build.sh --all              every CLI and server build for Linux and Windows, every CPU
#                                 -> dist/droptrace-<edition>-<os>-<arch>[.exe] + SHA256SUMS
#
# cli and server are single static programs with no dependencies: copy them
# anywhere. gui (the Linux desktop app) is built with cgo against GTK 3,
# WebKitGTK 4.1 and Ayatana AppIndicator, so it needs their development
# packages (see docs/building.md), and is built for the machine it's built on.
# The Windows desktop app and MSI are built by packaging/windows/build.ps1.

set -eu
cd "$(dirname "$0")"
VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
FLAGS="-s -w -X main.version=$VERSION"
mkdir -p dist

build() {   # build <edition> <output> (GOOS/GOARCH/GOARM from the environment)
	case $1 in
		cli) CGO_ENABLED=0 go build -trimpath -ldflags "$FLAGS" -o "$2" ./cmd/droptrace ;;
		server) CGO_ENABLED=0 go build -trimpath -tags web -ldflags "$FLAGS" -o "$2" ./cmd/droptrace ;;
		gui) CGO_ENABLED=1 go build -trimpath -tags gui -ldflags "$FLAGS -X main.defaultCommand=tray" -o "$2" ./cmd/droptrace ;;
		*) echo "build.sh: unknown edition $1 (cli, server or gui)" >&2; exit 1 ;;
	esac
}

if [ "${1:-}" != "--all" ]; then
	edition=${1:-cli}
	build "$edition" "dist/droptrace-$edition"
	echo "Built dist/droptrace-$edition ($VERSION)"
	exit 0
fi

rm -f dist/droptrace-cli-* dist/droptrace-server-* dist/SHA256SUMS
for target in amd64 arm64 armv7 armv6 386 riscv64; do
	goarch=$target goarm=
	case $target in
		armv7) goarch=arm goarm=7 ;;
		armv6) goarch=arm goarm=6 ;;
	esac
	for edition in cli server; do
		echo "Building $edition for linux/$target"
		GOOS=linux GOARCH=$goarch GOARM=$goarm build $edition "dist/droptrace-$edition-linux-$target"
	done
done
for target in amd64 arm64; do
	echo "Building cli for windows/$target"
	GOOS=windows GOARCH=$target build cli "dist/droptrace-cli-windows-$target.exe"
done
(cd dist && sha256sum droptrace-cli-* droptrace-server-* > SHA256SUMS)
echo "Built $(ls dist/droptrace-cli-* dist/droptrace-server-* | wc -l) programs in dist/ ($VERSION)"
