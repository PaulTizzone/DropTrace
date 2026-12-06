#!/usr/bin/env bash
# build-appimage.sh - the DropTrace Viewer as a portable AppImage (docs/viewer.md).
#
#   packaging/linux/build-appimage.sh VERSION amd64|arm64   -> dist/DropTrace-Viewer-VERSION-<arch>.AppImage
#
# Inside is one static program (the CLI built to open the Viewer by default),
# so it needs nothing from the system but a browser. appimagetool and the
# AppImage runtime are downloaded from their tagged releases and used only if
# their SHA-256 matches the one pinned here. To update them, change the
# versions and digests (GitHub shows each release file's sha256).

set -euo pipefail
cd "$(dirname "$0")/../.."

VERSION=${1:?usage: build-appimage.sh VERSION amd64|arm64}
ARCH=${2:?usage: build-appimage.sh VERSION amd64|arm64}

TOOL_VERSION=1.9.1
TOOL_SHA256=ed4ce84f0d9caff66f50bcca6ff6f35aae54ce8135408b3fa33abfc3cb384eb0   # appimagetool-x86_64.AppImage
RUNTIME_VERSION=20251108
case $ARCH in
  amd64) appimage_arch=x86_64;  runtime_sha256=2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d ;;
  arm64) appimage_arch=aarch64; runtime_sha256=00cbdfcf917cc6c0ff6d3347d59e0ca1f7f45a6df1a428a0d6d8a78664d87444 ;;
  *) echo "build-appimage: ARCH is amd64 or arm64" >&2; exit 1 ;;
esac
[ "$(uname -m)" = x86_64 ] || { echo "build-appimage: run it on x86_64 (appimagetool is the x86_64 build)" >&2; exit 1; }

work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
fetch() {   # fetch URL FILE SHA256
  curl -fsSL --retry 3 -o "$2" "$1"
  echo "$3  $2" | sha256sum -c --quiet - || { echo "build-appimage: $1 doesn't match its pinned SHA-256; not using it" >&2; exit 1; }
}
fetch "https://github.com/AppImage/appimagetool/releases/download/$TOOL_VERSION/appimagetool-x86_64.AppImage" "$work/appimagetool" "$TOOL_SHA256"
fetch "https://github.com/AppImage/type2-runtime/releases/download/$RUNTIME_VERSION/runtime-$appimage_arch" "$work/runtime" "$runtime_sha256"
chmod +x "$work/appimagetool"

app="$work/DropTrace-Viewer.AppDir"
mkdir -p "$app/usr/bin"
CGO_ENABLED=0 GOOS=linux GOARCH=$ARCH go build -trimpath \
  -ldflags "-s -w -X main.version=$VERSION -X main.defaultCommand=viewer" \
  -o "$app/usr/bin/droptrace-viewer" ./cmd/droptrace
go run ./cmd/droptrace icon --svg app > "$app/droptrace-viewer.svg"
cat > "$app/droptrace-viewer.desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=DropTrace Viewer
Comment=View DropTrace logs from another computer, read-only
Exec=droptrace-viewer %f
Icon=droptrace-viewer
Terminal=false
Categories=Network;Utility;
MimeType=application/zip;application/gzip;application/x-compressed-tar;
EOF
cat > "$app/AppRun" <<'EOF'
#!/bin/sh
# The Viewer is one program; everything else here is the AppImage's own files.
exec "$(dirname "$(readlink -f "$0")")/usr/bin/droptrace-viewer" "$@"
EOF
chmod +x "$app/AppRun"

mkdir -p dist
out="dist/DropTrace-Viewer-$VERSION-$ARCH.AppImage"
ARCH=$appimage_arch APPIMAGE_EXTRACT_AND_RUN=1 "$work/appimagetool" --no-appstream --runtime-file "$work/runtime" "$app" "$out"
echo "Built $out"
