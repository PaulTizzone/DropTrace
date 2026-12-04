#!/bin/sh
# DropTrace installer for Linux: any distro, any edition.
#
#   curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/install.sh | sudo sh
#   curl -fsSL .../install.sh | sudo sh -s -- --server WEB_PORT=8080 "TARGETS=1.1.1.1 Cloudflare"
#   curl -fsSL .../install.sh | sudo sh -s -- --gui
#
#   --cli      the command-line program and service (the default)
#   --server   the CLI with its read-only web page turned on (port 80 unless WEB_PORT is given)
#   --gui      the CLI service plus the desktop app (tray icon, dashboard, settings)
#   --no-dynamic-setup  don't measure the connection on first start
#   --from-source       build the chosen edition with Go instead of downloading it
#                       (run from a cloned repo: sudo ./install.sh --from-source --server)
#   --uninstall [--purge]   remove DropTrace (--purge also deletes the config and logs)
#
# Run it again at any time to update: it fetches the latest release and keeps
# your config. Settings given as KEY=value are saved into /etc/droptrace/.
#
# It downloads the right program for this machine from the latest GitHub
# release, checks it against the published checksums, and runs
# "droptrace install". Written for plain POSIX sh, so it works on Alpine
# (busybox), Debian, Ubuntu, Fedora, Arch and the rest.

set -eu

REPO="PaulTizzone/droptrace"
BIN=/usr/local/bin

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
for a in "$@"; do
	case $a in
		--cli) edition=cli ;;
		--server) ;; # passed on: "droptrace install --server" turns the web page on
		--gui) edition=gui ;;
		--from-source) source=1 ;;
		--uninstall) uninstall=1 ;;
	esac
done
# What's left (KEY=value settings, --server, --no-dynamic-setup, --no-start,
# --purge) goes to droptrace.
n=$#
while [ "$n" -gt 0 ]; do
	a=$1; shift; n=$((n - 1))
	case $a in --cli | --gui | --from-source | --uninstall) ;; *) set -- "$@" "$a" ;; esac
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
	base="https://github.com/$REPO/releases/latest/download"
	fetch() {
		if command -v curl >/dev/null 2>&1; then curl -fsSL "$1" -o "$2"
		elif command -v wget >/dev/null 2>&1; then wget -q "$1" -O "$2"
		else die "neither curl nor wget is installed, so nothing can be downloaded."
		fi
	}
	fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" 2>/dev/null || true
	get() {   # get <asset> <file>
		say "Downloading $1"
		fetch "$base/$1" "$tmp/$2" ||
			die "the download failed. If no release has been published yet, clone the repo and run: sudo ./install.sh --from-source"
		if [ -s "$tmp/SHA256SUMS" ] && command -v sha256sum >/dev/null 2>&1; then
			want=$(grep " $1\$" "$tmp/SHA256SUMS" | cut -d' ' -f1)
			if [ -n "$want" ]; then
				got=$(sha256sum "$tmp/$2" | cut -d' ' -f1)
				[ "$got" = "$want" ] || die "$1 is corrupted (checksum mismatch). Try again."
			fi
		fi
	}
	get "droptrace-linux-$arch" droptrace
	if [ "$edition" = gui ]; then get "droptrace-gui-linux-$arch" droptrace-gui; fi
	if [ -s "$tmp/SHA256SUMS" ]; then say "Checksums OK"; fi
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
