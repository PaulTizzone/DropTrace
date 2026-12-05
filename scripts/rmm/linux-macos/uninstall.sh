#!/bin/bash
# !!! SUSPENDED: DON'T USE THIS SCRIPT UNTIL FURTHER NOTICE !!!
# The RMM scripts are being reviewed, and reviews found problems that aren't
# fixed yet. Install with the MSI (Windows) or install.sh (Linux) instead.
# See docs/known-limitations.md ("The RMM scripts are suspended").
# droptrace RMM script (Linux and macOS): uninstall.
# Removes the droptrace service and program. Logs and settings are kept unless
# PURGE is yes.
# Settings: --purge, an environment / RMM script variable PURGE (yes/no), or the value below.
# Exit code: 0 = removed, 1 = failed, 2 = not installed.
# https://github.com/PaulTizzone/droptrace

# ===== Settings ==========================================================================
PURGE="${PURGE:-${purge:-no}}"    # yes also deletes the logs and settings
# =========================================================================================
[ "${1:-}" = --purge ] && PURGE=yes

NT=/usr/local/bin/droptrace
if [ ! -x "$NT" ]; then
  echo "droptrace is not installed on this device. Run install.sh first."
  exit 2
fi
[ "$(id -u)" -eq 0 ] || { echo "This needs to run as root."; exit 1; }

case $PURGE in
  y|Y|yes|YES|Yes|true|1) "$NT" uninstall --purge ;;
  *) "$NT" uninstall ;;
esac
