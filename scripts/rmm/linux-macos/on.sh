#!/bin/bash
# !!! SUSPENDED: DON'T USE THIS SCRIPT UNTIL FURTHER NOTICE !!!
# The RMM scripts are being reviewed, and reviews found problems that aren't
# fixed yet. Install with the MSI (Windows) or install.sh (Linux) instead.
# See docs/known-limitations.md ("The RMM scripts are suspended").
# droptrace RMM script (Linux and macOS): turn on.
# Starts the droptrace service and sets it to start on boot again. Run as root. No settings.
# Exit code: 0 = running, 1 = failed, 2 = not installed (run install.sh).
# https://github.com/PaulTizzone/droptrace

NT=/usr/local/bin/droptrace
if [ ! -x "$NT" ]; then
  echo "droptrace is not installed on this device. Run install.sh first."
  exit 2
fi
[ "$(id -u)" -eq 0 ] || { echo "This needs to run as root."; exit 1; }

"$NT" on
