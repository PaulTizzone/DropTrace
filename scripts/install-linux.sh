#!/usr/bin/env bash
# droptrace 1-click installer for Linux
# (Debian, Ubuntu, Mint, Pop!_OS, Raspberry Pi OS, Fedora, RHEL, Rocky, AlmaLinux,
#  CentOS Stream, Arch, Manjaro, EndeavourOS, CachyOS, openSUSE and SLES)
#
# From the downloaded repo:
#   ./install-linux.sh                       asks a few questions
#   sudo ./install-linux.sh --mode service --target 1.1.1.1 --keep-days 30
#   sudo ./install-linux.sh --uninstall [--purge]
#
# Without downloading the repo:
#   curl -fsSL https://raw.githubusercontent.com/PaulTizzone/droptrace/main/scripts/install-linux.sh | sudo bash -s -- --mode service
#
# Every option is passed to "droptrace install". Run "droptrace help" to see them all.

REPO="PaulTizzone/droptrace"
BRANCH="main"

[ "$(uname -s)" = Linux ] || { echo "This installer is for Linux. On a Mac use install-macos.sh; on Windows, install-windows.ps1." >&2; exit 1; }

here=$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd)
engine="$here/engine/droptrace.sh"

if [ ! -f "$engine" ]; then
  # Running on its own (e.g. piped from curl): fetch the engine
  tmp=$(mktemp -d) || exit 1
  trap 'rm -rf "$tmp"' EXIT   # so no exec below: the folder goes when this ends
  url="https://raw.githubusercontent.com/$REPO/$BRANCH/scripts/engine/droptrace.sh"
  echo "==> Downloading droptrace from github.com/$REPO"
  if command -v curl >/dev/null 2>&1; then curl -fsSL "$url" -o "$tmp/droptrace.sh"
  elif command -v wget >/dev/null 2>&1; then wget -q "$url" -O "$tmp/droptrace.sh"
  else echo "Neither curl nor wget is installed, so the download isn't possible. Install one, or download the repo instead." >&2; exit 1
  fi || { echo "The download failed." >&2; exit 1; }
  engine="$tmp/droptrace.sh"
fi

if [ "${1:-}" = --uninstall ]; then
  shift
  bash "$engine" uninstall "$@"; exit $?
fi
bash "$engine" install "$@"; exit $?
