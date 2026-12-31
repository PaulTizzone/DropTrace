#!/usr/bin/env bash
# build-flatpak.sh - the DropTrace Viewer as a Flatpak bundle (#112, docs/viewer.md).
#
#   packaging/linux/build-flatpak.sh VERSION amd64|arm64
#     -> dist/DropTrace-Viewer-VERSION-<arch>.flatpak
#
# Build it on a machine of that architecture (it isn't cross-built), with
# flatpak and flatpak-builder installed. The GNOME runtime and SDK come from
# Flathub (added for this user if it isn't there), and so does the runtime
# for whoever installs the bundle: flatpak install --user FILE.
#
# Inside is the Viewer in its own GTK window (built with -tags viewergui):
# the Open box and Save As go through the desktop's file chooser portal, and a
# file opened from the file manager through the document portal, so the
# sandbox gets no network and no access to the person's files.
#
# Go is Go's own release, used only if its SHA-256 matches the one pinned
# here, at the version build-release.yml builds with. To update it, change GO_VERSION
# and both digests (https://go.dev/dl/ lists them). RUNTIME is the GNOME
# runtime (GTK 3 and WebKitGTK 4.1); move it to a newer one before Flathub
# ends this one's support.

set -euo pipefail
cd "$(dirname "$0")/../.."
repo=$PWD

VERSION=${1:?usage: build-flatpak.sh VERSION amd64|arm64}
ARCH=${2:?usage: build-flatpak.sh VERSION amd64|arm64}

ID=io.github.paultizzone.DropTrace.Viewer
RUNTIME=51
GO_VERSION=1.27.5
case $ARCH in
  amd64) fp_arch=x86_64  go_sha256=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91 ;;
  arm64) fp_arch=aarch64 go_sha256=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb ;;
  *) echo "build-flatpak: ARCH is amd64 or arm64" >&2; exit 1 ;;
esac
[ "$(uname -m)" = "$fp_arch" ] || { echo "build-flatpak: build the $ARCH bundle on an $fp_arch machine" >&2; exit 1; }
if ! [[ $VERSION =~ ^v[0-9A-Za-z.+-]+$ ]]; then
  echo "build-flatpak: $VERSION isn't a version like v1.0.0 or v0.8.0-beta.1" >&2
  exit 1
fi
ver=${VERSION#v}
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || date +%s)}
date=$(date -u -d "@$SOURCE_DATE_EPOCH" +%F)

flatpak remote-add --user --if-not-exists flathub https://dl.flathub.org/repo/flathub.flatpakrepo

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p dist

# The manifest. finish-args: a window (Wayland, or X11 where there's no
# Wayland) and the GPU for WebKit; nothing else.
cat > "$work/$ID.json" <<EOF
{
  "id": "$ID",
  "runtime": "org.gnome.Platform",
  "runtime-version": "$RUNTIME",
  "sdk": "org.gnome.Sdk",
  "command": "droptrace-viewer",
  "finish-args": ["--socket=wayland", "--socket=fallback-x11", "--share=ipc", "--device=dri"],
  "modules": [{
    "name": "droptrace-viewer",
    "buildsystem": "simple",
    "build-options": {
      "env": {
        "GOTOOLCHAIN": "local",
        "GOFLAGS": "-trimpath -buildvcs=false",
        "GOCACHE": "/run/build/droptrace-viewer/.cache/go-build",
        "GOPATH": "/run/build/droptrace-viewer/.cache/go"
      }
    },
    "build-commands": [
      "CGO_ENABLED=1 ./goroot/bin/go build -tags viewergui -ldflags '-s -w -X main.version=$VERSION -X main.defaultCommand=viewer' -o droptrace-viewer ./cmd/droptrace",
      "CGO_ENABLED=0 ./goroot/bin/go run ./cmd/droptrace icon --svg app > $ID.svg",
      "install -Dm755 droptrace-viewer /app/bin/droptrace-viewer",
      "install -Dm644 packaging/linux/viewer/$ID.desktop /app/share/applications/$ID.desktop",
      "install -Dm644 $ID.svg /app/share/icons/hicolor/scalable/apps/$ID.svg",
      "sed -e 's/@VERSION@/$ver/' -e 's/@DATE@/$date/' packaging/linux/viewer/$ID.metainfo.xml.in > $ID.metainfo.xml",
      "install -Dm644 $ID.metainfo.xml /app/share/metainfo/$ID.metainfo.xml",
      "install -Dm644 LICENSE /app/share/licenses/$ID/LICENSE",
      "install -Dm644 NOTICE /app/share/licenses/$ID/NOTICE"
    ],
    "sources": [
      { "type": "dir", "path": "$repo", "skip": [".git", "dist"] },
      { "type": "archive", "url": "https://go.dev/dl/go$GO_VERSION.linux-$ARCH.tar.gz", "sha256": "$go_sha256", "dest": "goroot" }
    ]
  }]
}
EOF

flatpak-builder --user --install-deps-from=flathub --disable-rofiles-fuse --force-clean \
  --state-dir="$work/state" --repo="$work/repo" --default-branch=stable \
  "$work/build" "$work/$ID.json"
out="dist/DropTrace-Viewer-$VERSION-$ARCH.flatpak"
flatpak build-bundle --arch="$fp_arch" --runtime-repo=https://dl.flathub.org/repo/flathub.flatpakrepo \
  "$work/repo" "$out" "$ID" stable
echo "Built $out"
