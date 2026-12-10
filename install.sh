#!/bin/sh
# DropTrace installer for Linux: any distro, any edition.
#
#   curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh
#   curl -fsSL .../install.sh | sudo sh -s -- --server WEB_PORT=8443 "TARGETS=1.1.1.1 Cloudflare"
#   curl -fsSL .../install.sh | sudo sh -s -- --gui
#
#   --cli      the server: the droptrace command installed as a service (the default)
#   --server   the server with its read-only web page turned on (HTTPS on 443 with a
#              self-signed certificate, unless WEB_PORT is given)
#   --http     the same, but plain HTTP on port 80 (no certificate)
#   --gui      the server plus the desktop app (tray icon, dashboard, settings)
#   --no-dynamic-setup  don't measure the connection on first start
#   --firewall          open the web page's ports in firewalld or ufw (off unless given)
#   --from-source       build the chosen edition with Go instead of downloading it
#                       (run from a cloned repo: sudo ./install.sh --from-source --server)
#   --no-verify         install even if the download can't be checked against the
#                       release's signed SHA256SUMS (not recommended)
#   --uninstall [--purge]   remove DropTrace (--purge also deletes the config and logs)
#
# Run it again at any time to update: it fetches the latest release and keeps
# your config. Settings given as KEY=value are saved into /etc/droptrace/.
#
# It downloads the right program for this machine from the latest GitHub
# release, checks the release's checksums (SHA256SUMS) are signed with
# DropTrace's release key (with openssl) and the download matches them, and runs
# "droptrace install". Written for plain POSIX sh, so it works on Alpine
# (busybox), Debian, Ubuntu, Fedora, Arch and the rest.

set -eu

REPO="PaulTizzone/droptrace"
BIN=/usr/local/bin

# The public key that signs each release's SHA256SUMS (as SHA256SUMS.sig).
# The same as cmd/droptrace/release-key.pem: a test checks.
RELEASE_KEY='-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAErk0mPGJsq5mCwI0CsnMszp/UDq5a
7ukdWQZvDuDdCKTPWp0vVqOP4XVRayvM2Yygsg9ewwQ0Z3eeOrU+rGH7iA==
-----END PUBLIC KEY-----'
# Released before checksums were signed (#18): checked against SHA256SUMS only.
UNSIGNED_RELEASES="v0.2.0-alpha"

say() { printf '==> %s\n' "$*"; }
die() { printf 'droptrace: %s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = Linux ] || die "this installer is for Linux. Windows: use the MSI or install.ps1 (see the README)."

if [ "$(id -u)" -ne 0 ]; then
	if command -v sudo >/dev/null 2>&1 && [ -f "$0" ]; then
		exec sudo sh "$0" "$@"
	fi
	die "please run this as root (for example with sudo)."
fi

edition=cli
source=0
uninstall=0
verify=1
for a in "$@"; do
	case $a in
		--cli) edition=cli ;;
		--server | --http) ;; # passed on: "droptrace install --server" turns the web page on
		--gui) edition=gui ;;
		--from-source) source=1 ;;
		--uninstall) uninstall=1 ;;
		--no-verify) verify=0 ;;
	esac
done
# What's left (KEY=value settings, --server, --http, --no-dynamic-setup, --firewall, --no-start,
# --purge) goes to droptrace.
n=$#
while [ "$n" -gt 0 ]; do
	a=$1; shift; n=$((n - 1))
	case $a in --cli | --gui | --from-source | --uninstall | --no-verify) ;; *) set -- "$@" "$a" ;; esac
done

if [ $uninstall -eq 1 ]; then
	[ -x "$BIN/droptrace" ] || die "it isn't installed."
	exec "$BIN/droptrace" uninstall "$@"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# The service always runs the CLI as $BIN/droptrace; the desktop app is
# droptrace-gui next to it.

if [ $source -eq 1 ]; then
	here=$(cd "$(dirname "$0")" && pwd)
	[ -f "$here/go.mod" ] || die "--from-source needs to be run from inside the cloned repo."
	command -v go >/dev/null 2>&1 || die "--from-source needs Go 1.22 or newer (https://go.dev/dl/)."
	# Releases are built with the Go below; an older one still builds, but
	# without the security fixes in Go's own libraries (TLS, HTTP) since.
	release_go=1.27.4
	have_go=$(go env GOVERSION 2>/dev/null | sed 's/^go//')
	oldest=$(printf '%s\n%s\n' "$have_go" "$release_go" | sort -V 2>/dev/null | head -n 1)
	if [ -n "$have_go" ] && [ -n "$oldest" ] && [ "$oldest" != "$release_go" ]; then
		echo "warning: this is Go $have_go; releases are built with Go $release_go, which has security fixes this one lacks. Updating Go (https://go.dev/dl/) is recommended." >&2
	fi
	say "Building from source"
	(cd "$here" && sh ./build.sh cli && cp dist/droptrace "$tmp/droptrace")
	if [ "$edition" = gui ]; then
		(cd "$here" && sh ./build.sh gui && cp dist/droptrace-gui "$tmp/droptrace-gui")
	fi
else
	case "$(uname -m)" in
		x86_64 | amd64) arch=amd64 ;;
		aarch64 | arm64) arch=arm64 ;;
		armv7* | armv8l) arch=armv7 ;;
		armv6*) arch=armv6 ;;
		i386 | i486 | i586 | i686) arch=386 ;;
		riscv64) arch=riscv64 ;;
		*) die "there's no ready-made build for $(uname -m). Clone the repo and run: sudo ./install.sh --from-source" ;;
	esac
	if [ "$edition" = gui ] && [ "$arch" != amd64 ] && [ "$arch" != arm64 ]; then
		die "the desktop app is built for x86-64 and ARM64 only. Build it from source on this machine (see docs/building.md)."
	fi
	fetch() {
		if command -v curl >/dev/null 2>&1; then curl -fsSL --proto '=https' --tlsv1.2 "$1" -o "$2"
		elif command -v wget >/dev/null 2>&1; then wget -q "$1" -O "$2"
		else die "neither curl nor wget is installed, so nothing can be downloaded."
		fi
	}
	# The latest release's tag, from where GitHub's "latest" link points, so
	# every file comes from the same release.
	latest="https://github.com/$REPO/releases/latest"
	if command -v curl >/dev/null 2>&1; then
		tag=$(curl -fsSI --proto '=https' --tlsv1.2 -o /dev/null -w '%{redirect_url}' "$latest" 2>/dev/null || true)
	else
		tag=$(wget -S --spider "$latest" 2>&1 | sed -n 's/^ *[Ll]ocation: *//p' | head -n 1 || true)
	fi
	tag=$(printf '%s' "${tag##*/tag/}" | tr -d '\r\n')
	printf '%s\n' "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' ||
		die "the latest release couldn't be found on GitHub. If no release has been published yet, clone the repo and run: sudo ./install.sh --from-source"
	base="https://github.com/$REPO/releases/download/$tag"
	# sha256 <file>: its SHA-256, from whichever tool this system has.
	sha256() {
		if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1
		elif command -v busybox >/dev/null 2>&1; then busybox sha256sum "$1" | cut -d' ' -f1
		elif command -v openssl >/dev/null 2>&1; then openssl dgst -sha256 -r "$1" | cut -d' ' -f1
		elif command -v shasum >/dev/null 2>&1; then shasum -a 256 "$1" | cut -d' ' -f1
		fi
	}
	nocheck="Use --no-verify to install without checking (not recommended)."
	if [ $verify -eq 1 ]; then
		fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" 2>/dev/null ||
			die "the checksums (SHA256SUMS) couldn't be downloaded, so the download can't be checked. $nocheck"
		[ -n "$(sha256 "$tmp/SHA256SUMS")" ] ||
			die "no SHA-256 tool was found (sha256sum, busybox, openssl or shasum), so the download can't be checked. $nocheck"
		case " $UNSIGNED_RELEASES " in
		*" $tag "*) say "$tag was released before checksums were signed: checking against SHA256SUMS only" ;;
		*)
			command -v openssl >/dev/null 2>&1 ||
				die "openssl isn't installed, so the release's signature can't be checked. Install it (Debian/Ubuntu: apt install openssl; Fedora: dnf install openssl; Alpine: apk add openssl), then run this again. $nocheck"
			fetch "$base/SHA256SUMS.sig" "$tmp/SHA256SUMS.sig" 2>/dev/null ||
				die "the checksums' signature (SHA256SUMS.sig) couldn't be downloaded, so the download can't be checked. $nocheck"
			printf '%s\n' "$RELEASE_KEY" > "$tmp/release-key.pem"
			openssl dgst -sha256 -verify "$tmp/release-key.pem" -signature "$tmp/SHA256SUMS.sig" "$tmp/SHA256SUMS" >/dev/null 2>&1 ||
				die "$tag's checksums (SHA256SUMS) aren't signed with DropTrace's release key, so nothing was installed. Please report this: https://github.com/$REPO/security"
			say "Release signature OK ($tag)"
			;;
		esac
	fi
	get() {   # get <asset> <file>
		say "Downloading $1 ($tag)"
		fetch "$base/$1" "$tmp/$2" ||
			die "the download failed. If no release has been published yet, clone the repo and run: sudo ./install.sh --from-source"
		[ $verify -eq 1 ] || return 0
		want=$(grep " \*\{0,1\}$1\$" "$tmp/SHA256SUMS" | head -n 1 | cut -d' ' -f1)
		[ -n "$want" ] || die "$1 isn't listed in the release's SHA256SUMS, so it can't be checked. $nocheck"
		[ "$(sha256 "$tmp/$2")" = "$want" ] || die "$1 is corrupted or has been changed (checksum mismatch). Try again."
	}
	get "droptrace-linux-$arch" droptrace
	if [ "$edition" = gui ]; then get "droptrace-gui-linux-$arch" droptrace-gui; fi
	if [ $verify -eq 1 ]; then
		say "Checksums OK"
	else
		say "Not checked against the release's signed SHA256SUMS (--no-verify)"
	fi
fi

chmod 755 "$tmp/droptrace"
"$tmp/droptrace" version >/dev/null 2>&1 || die "the downloaded program won't run on this machine."

if [ "$edition" = gui ]; then
	chmod 755 "$tmp/droptrace-gui"
	# The desktop app needs GTK 3, WebKitGTK 4.1 and Ayatana AppIndicator.
	if command -v ldd >/dev/null 2>&1 && missing=$(ldd "$tmp/droptrace-gui" 2>/dev/null | grep 'not found'); then
		echo "$missing" | sed 's/^/    /'
		die "the desktop app needs some libraries first. Install them, then run this again:
    Debian/Ubuntu:  sudo apt install libgtk-3-0 libwebkit2gtk-4.1-0 libayatana-appindicator3-1
    Fedora:         sudo dnf install gtk3 webkit2gtk4.1 libayatana-appindicator-gtk3
    Arch:           sudo pacman -S gtk3 webkit2gtk-4.1 libayatana-appindicator
    openSUSE:       sudo zypper install libgtk-3-0 libwebkit2gtk-4_1-0 libayatana-appindicator3-1"
	fi
fi

"$tmp/droptrace" install "$@"

if [ "$edition" = gui ]; then
	say "Installing the desktop app"
	cp "$tmp/droptrace-gui" "$BIN/droptrace-gui.new" && mv "$BIN/droptrace-gui.new" "$BIN/droptrace-gui"
	"$BIN/droptrace" desktop-install
	echo "Open DropTrace from your applications menu. (GNOME: the tray icon needs the AppIndicator extension; see docs/gui-linux.md.)"
fi
