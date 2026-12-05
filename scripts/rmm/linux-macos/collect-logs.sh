#!/bin/bash
# !!! SUSPENDED: DON'T USE THIS SCRIPT UNTIL FURTHER NOTICE !!!
# The RMM scripts are being reviewed, and reviews found problems that aren't
# fixed yet. Install with the MSI (Windows) or install.sh (Linux) instead.
# See docs/known-limitations.md ("The RMM scripts are suspended").
# droptrace RMM script (Linux and macOS): collect logs.
# Prints recent dropouts and minutes with packet loss into the script output, and saves
# the logs for those days to an archive on the device, ready to send to an ISP.
# Settings: options (--days 14), environment / RMM script variables, or the values below.
# Exit code: 0 = collected, 1 = failed (e.g. no logs yet), 2 = not installed.
# https://github.com/PaulTizzone/droptrace

# ===== Settings ==========================================================================
DAYS="${DAYS:-${days:-7}}"                                  # days of logs to collect
OUT_DIR="${OUT_DIR:-${out_dir:-/var/tmp/droptrace}}"     # where the archive goes
# =========================================================================================
while [ $# -gt 0 ]; do
  case $1 in
    --days) DAYS=$2; shift ;;
    --out-dir) OUT_DIR=$2; shift ;;
  esac
  shift
done

NT=/usr/local/bin/droptrace
if [ ! -x "$NT" ]; then
  echo "droptrace is not installed on this device. Run install.sh first."
  exit 2
fi
[ "$(id -u)" -eq 0 ] || { echo "This needs to run as root."; exit 1; }

mkdir -p "$OUT_DIR" || exit 1
"$NT" collect --days "$DAYS" --out "$OUT_DIR/droptrace-logs-$(hostname)-$(date +%Y%m%d-%H%M%S).tar.gz"
