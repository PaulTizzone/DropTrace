#!/usr/bin/env bash
# build-packages.sh - the DropTrace Viewer as Linux packages (#112, docs/viewer.md).
#
#   packaging/linux/build-packages.sh VERSION amd64|arm64 [deb] [rpm] [arch]
#     -> dist/DropTrace-Viewer-VERSION-<arch>.deb, .rpm and .pkg.tar.zst
#        (all three when none is named)
#
# Inside each is the same static program as the AppImage (the CLI built to
# open the Viewer by default), with a menu entry, its icon and AppStream
# metadata (packaging/linux/viewer/). It needs nothing from the system but a
# browser, and kdialog or zenity for the Open box, so those are only
# recommended.
#
# Each is made with its own distribution's tool: dpkg-deb, rpmbuild (the rpm
# package on Debian and Ubuntu), and makepkg in Arch Linux's own container
# image (Docker; base-devel, which has fakeroot), used only at the digest
# pinned here, with no network. To update it: docker pull archlinux:base-devel,
# then put its digest (docker inspect --format '{{index .RepoDigests 0}}'
# archlinux:base-devel) in ARCH_IMAGE.
# The packages aren't signed: like every release file, they're checked
# through the signed SHA256SUMS and the build provenance (docs/SIGNING.md).

set -euo pipefail
cd "$(dirname "$0")/../.."

usage="usage: build-packages.sh VERSION amd64|arm64 [deb] [rpm] [arch]"
VERSION=${1:?$usage}
ARCH=${2:?$usage}
shift 2
kinds=("$@")
[ ${#kinds[@]} -gt 0 ] || kinds=(deb rpm arch)

ARCH_IMAGE=archlinux:base-devel@sha256:77c25013573c376b92eb96021aa0e2920d7430c0cb81c44dcfe98838d4b05b4a
ID=io.github.paultizzone.DropTrace.Viewer
NAME=droptrace-viewer
MAINTAINER='Paul Tizzone <43687952+PaulTizzone@users.noreply.github.com>'
SUMMARY='View DropTrace logs from another computer, read-only'

case $ARCH in
  amd64) rpm_arch=x86_64 pac_arch=x86_64 ;;
  arm64) rpm_arch=aarch64 pac_arch=aarch64 ;;
  *) echo "build-packages: ARCH is amd64 or arm64" >&2; exit 1 ;;
esac

# The version each package manager compares. A pre-release comes before its
# release: v0.8.0-beta.1 is 0.8.0~beta.1 for dpkg and rpm (a ~ sorts first)
# and 0.8.0beta.1 for pacman (letters straight after a number sort first).
ver=${VERSION#v}
case $ver in
  *-*) base=${ver%%-*} pre=${ver#*-}; pre=${pre//-/.}; pkg_ver="$base~$pre" pac_ver="$base$pre" ;;
  *) pkg_ver=$ver pac_ver=$ver ;;
esac
if ! [[ $pkg_ver =~ ^[0-9][0-9A-Za-z.~]*$ ]]; then
  echo "build-packages: $VERSION isn't a version like v1.0.0 or v0.8.0-beta.1" >&2
  exit 1
fi
# The release's date and the files' times: the commit's, so a build is the same each time.
SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || date +%s)}
export SOURCE_DATE_EPOCH
date=$(date -u -d "@$SOURCE_DATE_EPOCH" +%F)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p dist

# The files every package installs.
root=$work/root
mkdir -p "$root/usr/bin"
CGO_ENABLED=0 GOOS=linux GOARCH=$ARCH go build -trimpath \
  -ldflags "-s -w -X main.version=$VERSION -X main.defaultCommand=viewer" \
  -o "$root/usr/bin/$NAME" ./cmd/droptrace
install -Dm644 "packaging/linux/viewer/$ID.desktop" "$root/usr/share/applications/$ID.desktop"
install -d "$root/usr/share/icons/hicolor/scalable/apps" "$root/usr/share/metainfo"
go run ./cmd/droptrace icon --svg app > "$root/usr/share/icons/hicolor/scalable/apps/$ID.svg"
sed -e "s/@VERSION@/${VERSION#v}/" -e "s/@DATE@/$date/" "packaging/linux/viewer/$ID.metainfo.xml.in" \
  | grep -v '^<!--\|^     ' > "$root/usr/share/metainfo/$ID.metainfo.xml"
chmod -R u=rwX,go=rX "$root"

description="DropTrace logs internet dropouts as evidence for your ISP. The Viewer opens
DropTrace logs recorded on another computer in the same dashboard as the
desktop app (Overview, Details, Logs and Export), read-only, and makes every
export again from them. Nothing is sent anywhere, and the files it opens are
never changed."

build_deb() {
  local d=$work/deb
  cp -a "$root" "$d"
  install -Dm644 /dev/stdin "$d/usr/share/doc/$NAME/copyright" <<EOF
Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: DropTrace
Source: https://github.com/PaulTizzone/droptrace

Files: *
Copyright: 2026 Paul Tizzone
License: GPL-3.0-or-later
 On Debian systems, the complete text of the GNU General Public License
 version 3 is in /usr/share/common-licenses/GPL-3.
EOF
  mkdir -p "$d/DEBIAN"
  {
    echo "Package: $NAME"
    echo "Version: $pkg_ver-1"
    echo "Architecture: $ARCH"
    echo "Maintainer: $MAINTAINER"
    echo "Installed-Size: $(du -sk --apparent-size --exclude=DEBIAN "$d" | cut -f1)"
    echo "Recommends: xdg-utils, zenity | kdialog"
    echo "Section: net"
    echo "Priority: optional"
    echo "Homepage: https://github.com/PaulTizzone/droptrace"
    echo "Description: $SUMMARY"
    while IFS= read -r line; do echo " $line"; done <<<"$description"
  } > "$d/DEBIAN/control"
  dpkg-deb --root-owner-group -Zxz --build "$d" "dist/DropTrace-Viewer-$VERSION-$ARCH.deb"
}

build_rpm() {
  local d=$work/rpm
  mkdir -p "$d"
  install -Dm644 LICENSE "$root/usr/share/licenses/$NAME/LICENSE"
  install -Dm644 NOTICE "$root/usr/share/licenses/$NAME/NOTICE"
  cat > "$d/$NAME.spec" <<EOF
# The program is built already (static, stripped): nothing to compile or strip here.
%global debug_package %{nil}
%global __os_install_post %{nil}
%define _build_id_links none

Name: $NAME
Version: $pkg_ver
Release: 1
Summary: $SUMMARY
License: GPL-3.0-or-later
URL: https://github.com/PaulTizzone/droptrace
Packager: $MAINTAINER
Recommends: xdg-utils
Recommends: (zenity or kdialog)

%description
$description

%install
cp -a "$root/." "%{buildroot}/"

%files
%license /usr/share/licenses/$NAME/LICENSE
%license /usr/share/licenses/$NAME/NOTICE
%dir /usr/share/licenses/$NAME
/usr/bin/$NAME
/usr/share/applications/$ID.desktop
/usr/share/icons/hicolor/scalable/apps/$ID.svg
/usr/share/metainfo/$ID.metainfo.xml
EOF
  rpmbuild -bb --quiet --target "$rpm_arch" \
    --define "_topdir $d/top" --define "_rpmdir $d/out" --define "_dbpath $d/db" \
    --define "use_source_date_epoch_as_buildtime 1" --define "build_mtime_policy clamp_to_source_date_epoch" \
    "$d/$NAME.spec"
  rm -rf "${root:?}/usr/share/licenses"
  mv "$d/out/$rpm_arch/$NAME-$pkg_ver-1.$rpm_arch.rpm" "dist/DropTrace-Viewer-$VERSION-$ARCH.rpm"
}

build_arch() {
  local d=$work/arch
  mkdir -p "$d/pkg"
  install -Dm644 LICENSE "$d/files/usr/share/licenses/$NAME/LICENSE"
  install -Dm644 NOTICE "$d/files/usr/share/licenses/$NAME/NOTICE"
  cp -a "$root/." "$d/files/"
  cat > "$d/pkg/PKGBUILD" <<EOF
pkgname=$NAME
pkgver=$pac_ver
pkgrel=1
pkgdesc='$SUMMARY'
arch=($pac_arch)
url='https://github.com/PaulTizzone/droptrace'
license=('GPL-3.0-or-later')
optdepends=('xdg-utils: open the dashboard in your browser'
            'zenity: the Open box'
            'kdialog: the Open box (KDE)')
options=('!strip' '!debug')

package() {
  cp -a /build/files/. "\$pkgdir/"
}
EOF
  # makepkg won't run as root: as this user's own ID, so the files stay ours.
  # CARCH is the package's architecture (the container is x86_64 either way).
  docker run --rm --network none -v "$d:/build" -e SOURCE_DATE_EPOCH -e "HOST_UID=$(id -u)" \
    -e "PAC_ARCH=$pac_arch" -e "PACKAGER=$MAINTAINER" "$ARCH_IMAGE" bash -euc '
      useradd -o -u "$HOST_UID" -M -d /build builder
      sed "s/^CARCH=.*/CARCH=\"$PAC_ARCH\"/" /etc/makepkg.conf > /tmp/makepkg.conf
      cd /build/pkg
      su builder -s /bin/bash -c "PACKAGER=\"$PACKAGER\" SOURCE_DATE_EPOCH=$SOURCE_DATE_EPOCH makepkg --config /tmp/makepkg.conf --nodeps --noconfirm"'
  mv "$d/pkg/$NAME-$pac_ver-1-$pac_arch.pkg.tar.zst" "dist/DropTrace-Viewer-$VERSION-$ARCH.pkg.tar.zst"
}

for k in "${kinds[@]}"; do
  case $k in
    deb) build_deb; echo "Built dist/DropTrace-Viewer-$VERSION-$ARCH.deb ($NAME $pkg_ver-1)" ;;
    rpm) build_rpm; echo "Built dist/DropTrace-Viewer-$VERSION-$ARCH.rpm ($NAME $pkg_ver-1)" ;;
    arch) build_arch; echo "Built dist/DropTrace-Viewer-$VERSION-$ARCH.pkg.tar.zst ($NAME $pac_ver-1)" ;;
    *) echo "build-packages: unknown package $k (deb, rpm or arch)" >&2; exit 1 ;;
  esac
done
