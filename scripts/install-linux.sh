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
#   (this fetches the engine from release v0.2.0-alpha, the last with the scripts in
#   it while they're on hold for a rewrite, and checks it against its
#   SHA256SUMS; --no-verify skips the check, not recommended)
#
# Every other option is passed to "droptrace install". Run "droptrace help" to see them all.

REPO="PaulTizzone/droptrace"
# The scripts are on hold for a complete rewrite and aren't in newer releases,
# so the engine comes from the last release that has it.
SCRIPTS_RELEASE="v0.2.0-alpha"

[ "$(uname -s)" = Linux ] || { echo "This installer is for Linux. On a Mac use install-macos.sh; on Windows, install-windows.ps1." >&2; exit 1; }

# --no-verify (ours, not the engine's): install even if the download can't be
# checked against the release's SHA256SUMS. Not recommended.
verify=1
n=$#
while [ "$n" -gt 0 ]; do
  a=$1; shift; n=$((n - 1))
  if [ "$a" = --no-verify ]; then verify=0; else set -- "$@" "$a"; fi
done

here=$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd)
engine="$here/engine/droptrace.sh"

if [ ! -f "$engine" ]; then
  # Running on its own (e.g. piped from curl): fetch the engine from
  # $SCRIPTS_RELEASE, and check it against the release's checksums.
  tmp=$(mktemp -d) || exit 1
  trap 'rm -rf "$tmp"' EXIT   # so no exec below: the folder goes when this ends
  base="https://github.com/$REPO/releases/download/$SCRIPTS_RELEASE"
  get() {
    if command -v curl >/dev/null 2>&1; then curl -fsSL --proto '=https' --tlsv1.2 "$1" -o "$2"
    elif command -v wget >/dev/null 2>&1; then wget -q "$1" -O "$2"
    else echo "Neither curl nor wget is installed, so the download isn't possible. Install one, or download the scripts ZIP instead." >&2; exit 1
    fi
  }
  echo "==> Downloading droptrace from release $SCRIPTS_RELEASE on github.com/$REPO"
  get "$base/droptrace.sh" "$tmp/droptrace.sh" \
    || { echo "The download failed. If no release has been published yet, clone the repo and run scripts/install-linux.sh from it." >&2; exit 1; }
  if [ $verify -eq 1 ]; then
    get "$base/SHA256SUMS" "$tmp/SHA256SUMS" \
      || { echo "The checksums (SHA256SUMS) couldn't be downloaded, so the download can't be checked. --no-verify installs anyway (not recommended)." >&2; exit 1; }
    want=$(grep ' \*\{0,1\}droptrace\.sh$' "$tmp/SHA256SUMS" | head -n 1 | cut -d' ' -f1)
    if command -v sha256sum >/dev/null 2>&1; then got=$(sha256sum "$tmp/droptrace.sh" | cut -d' ' -f1)
    else got=$(openssl dgst -sha256 -r "$tmp/droptrace.sh" 2>/dev/null | cut -d' ' -f1)
    fi
    if [ -z "$want" ] || [ "$got" != "$want" ]; then
      echo "droptrace.sh doesn't match the release's SHA256SUMS, so it wasn't run. Try again; --no-verify installs anyway (not recommended)." >&2
      exit 1
    fi
    echo "==> Checksum OK"
  fi
  engine="$tmp/droptrace.sh"
fi

if [ "${1:-}" = --uninstall ]; then
  shift
  bash "$engine" uninstall "$@"; exit $?
fi
bash "$engine" install "$@"; exit $?
