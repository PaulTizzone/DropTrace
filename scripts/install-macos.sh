#!/bin/bash
# droptrace 1-click installer for macOS (12 Monterey and newer)
#
# From the downloaded repo:
#   ./install-macos.sh                       asks a few questions
#   sudo ./install-macos.sh --mode service --target 1.1.1.1 --keep-days 30
#   sudo ./install-macos.sh --uninstall [--purge]
#
# This installer needs the repo or the ZIP next to it: it runs scripts/engine/droptrace.sh,
# and no published release ships the scripts while they're on hold for a rewrite
# (#20). Running it on its own, without that folder, stops and says so.
#
# Every other option is passed to "droptrace install". Run "droptrace help" to see them all.
# Nothing extra is installed: ping, traceroute and gzip come with macOS.

[ "$(uname -s)" = Darwin ] || { echo "This installer is for macOS. On Linux use install-linux.sh; on Windows, install-windows.ps1." >&2; exit 1; }

# --no-verify is still accepted so older command lines keep working: there is no
# download left to check.
verify=1
n=$#
while [ "$n" -gt 0 ]; do
  a=$1; shift; n=$((n - 1))
  if [ "$a" = --no-verify ]; then verify=0; else set -- "$@" "$a"; fi
done

here=$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd)
engine="$here/engine/droptrace.sh"

if [ ! -f "$engine" ]; then
  # The engine ships with the scripts, not with a release (#69, #20), so there is
  # nothing to download here. Say how to get it instead of failing at a 404.
  echo "The installer needs the scripts folder: it runs engine/droptrace.sh from beside itself." >&2
  echo "Download the repo or the ZIP (GitHub: Code > Download ZIP) and run scripts/install-macos.sh from it." >&2
  exit 1
fi
# Files downloaded in a browser are quarantined by macOS; clear that so it can run
xattr -d com.apple.quarantine "$engine" 2>/dev/null

if [ "${1:-}" = --uninstall ]; then
  shift
  /bin/bash "$engine" uninstall "$@"; exit $?
fi
/bin/bash "$engine" install "$@"; exit $?
