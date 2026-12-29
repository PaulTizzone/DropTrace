#!/bin/sh
# Build DropTrace from source. Needs Go 1.22 or newer.
#
#   ./build.sh [cli|gui|viewer|viewer-gtk]   build one edition for this machine
#                          -> dist/droptrace, dist/droptrace-gui or dist/droptrace-viewer
#   ./build.sh --all       the CLI for Linux and Windows, every CPU
#                          -> dist/droptrace-<os>-<arch>[.exe] + SHA256SUMS
#
# The CLI is a single static program with no dependencies (copy it anywhere);
# installed as a service it's the server edition, and its web page is built in,
# off until WEB_PORT is set. gui (the Linux desktop app) is built with cgo
# against GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator, so it needs their development
# packages (see docs/building.md), and is built for the machine it's built on.
# viewer-gtk is the Viewer in its own GTK window (the Flatpak's), with cgo
# against GTK 3 and WebKitGTK 4.1 only.
# The Windows desktop app and MSI are built by packaging/windows/build.ps1.

set -eu
cd "$(dirname "$0")"
VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
FLAGS="-s -w -X main.version=$VERSION"
mkdir -p dist

# The Configurator's WebAssembly, which the CLI and desktop app carry for
# `droptrace configurator --out`.
case ${1:-cli} in cli | gui | --all) VERSION=$VERSION sh configurator/build.sh > /dev/null ;; esac

build() {   # build <edition> <output> (GOOS/GOARCH/GOARM from the environment)
	case $1 in
		cli) CGO_ENABLED=0 go build -trimpath -tags configurator -ldflags "$FLAGS" -o "$2" ./cmd/droptrace ;;
		viewer) CGO_ENABLED=0 go build -trimpath -ldflags "$FLAGS -X main.defaultCommand=viewer" -o "$2" ./cmd/droptrace ;;
		gui) CGO_ENABLED=1 go build -trimpath -tags gui,configurator -ldflags "$FLAGS -X main.defaultCommand=tray" -o "$2" ./cmd/droptrace ;;
		viewer-gtk) CGO_ENABLED=1 go build -trimpath -tags viewergui -ldflags "$FLAGS -X main.defaultCommand=viewer" -o "$2" ./cmd/droptrace ;;
		*) echo "build.sh: unknown edition $1 (cli, gui, viewer or viewer-gtk)" >&2; exit 1 ;;
	esac
}

if [ "${1:-}" != "--all" ]; then
	edition=${1:-cli}
	out=dist/droptrace
	[ "$edition" = gui ] && out=dist/droptrace-gui
	case $edition in viewer | viewer-gtk) out=dist/droptrace-viewer ;; esac
	build "$edition" "$out"
	echo "Built $out ($VERSION)"
	exit 0
fi

rm -f dist/droptrace-linux-* dist/droptrace-windows-* dist/SHA256SUMS
for target in amd64 arm64 armv7 armv6 386 riscv64; do
	goarch=$target goarm=
	case $target in
		armv7) goarch=arm goarm=7 ;;
		armv6) goarch=arm goarm=6 ;;
	esac
	echo "Building for linux/$target"
	GOOS=linux GOARCH=$goarch GOARM=$goarm build cli "dist/droptrace-linux-$target"
done
for target in amd64 arm64; do
	echo "Building for windows/$target"
	GOOS=windows GOARCH=$target build cli "dist/droptrace-windows-$target.exe"
done
(cd dist && sha256sum droptrace-linux-* droptrace-windows-* > SHA256SUMS)
echo "Built $(ls dist/droptrace-linux-* dist/droptrace-windows-* | wc -l) programs in dist/ ($VERSION)"
