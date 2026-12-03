#!/bin/bash
# droptrace 1-click installer for macOS (12 Monterey and newer)
#
# From the downloaded repo:
#   ./install-macos.sh                       asks a few questions
#   sudo ./install-macos.sh --mode service --targets "1.1.1.1 Cloudflare" --keep-days 30
#   sudo ./install-macos.sh --uninstall [--purge]
#
# Without downloading the repo:
#   curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/scripts/install-macos.sh | sudo bash -s -- --mode service
#
# Every option is passed to "droptrace install". Run "droptrace help" to see them all.
# Nothing extra is installed: ping, traceroute and gzip come with macOS.

REPO="PaulTizzone/droptrace"
BRANCH="main"

[ "$(uname -s)" = Darwin ] || { echo "This installer is for macOS. On Linux use install-linux.sh; on Windows, install-windows.ps1." >&2; exit 1; }

here=$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd)
engine="$here/engine/droptrace.sh"

if [ ! -f "$engine" ]; then
  # Running on its own (e.g. piped from curl): fetch the engine
  tmp=$(mktemp -d) || exit 1
  echo "==> Downloading droptrace from github.com/$REPO"
  curl -fsSL "https://raw.githubusercontent.com/$REPO/$BRANCH/scripts/engine/droptrace.sh" -o "$tmp/droptrace.sh" \
    || { echo "The download failed." >&2; exit 1; }
  engine="$tmp/droptrace.sh"
fi

# Files downloaded in a browser are quarantined by macOS; clear that so it can run
xattr -d com.apple.quarantine "$engine" 2>/dev/null

if [ "${1:-}" = --uninstall ]; then
  shift
  exec /bin/bash "$engine" uninstall "$@"
fi
exec /bin/bash "$engine" install "$@"
