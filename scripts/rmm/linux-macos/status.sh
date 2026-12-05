#!/bin/bash
# !!! SUSPENDED: DON'T USE THIS SCRIPT UNTIL FURTHER NOTICE !!!
# The RMM scripts are being reviewed, and reviews found problems that aren't
# fixed yet. Install with the MSI (Windows) or install.sh (Linux) instead.
# See docs/known-limitations.md ("The RMM scripts are suspended").
# droptrace RMM script (Linux and macOS): status, with an optional NinjaOne custom field.
# Shows whether droptrace is running, today's dropouts and the last minute's summary.
# Exit code: 0 = running, 1 = not running (useful as an alert condition), 2 = not installed.
# https://github.com/PaulTizzone/droptrace

# ===== Settings ==========================================================================
# NinjaOne only: the name of a text custom field to write the status to,
# e.g. dropTraceStatus. Leave empty to skip. (Can also be set as a script variable
# or environment variable named NINJA_CUSTOM_FIELD or ninjaCustomField.)
NINJA_CUSTOM_FIELD="${NINJA_CUSTOM_FIELD:-${ninjaCustomField:-}}"
# =========================================================================================

NT=/usr/local/bin/droptrace
if [ ! -x "$NT" ]; then
  echo "droptrace is not installed on this device. Run install.sh first."
  exit 2
fi

"$NT" status
code=$?

if [ -n "$NINJA_CUSTOM_FIELD" ]; then
  line=$("$NT" status --short)
  cli=""
  for c in /opt/NinjaRMMAgent/programdata/ninjarmm-cli /Applications/NinjaRMMAgent/programdata/ninjarmm-cli "$(command -v ninjarmm-cli 2>/dev/null)"; do
    [ -n "$c" ] && [ -x "$c" ] && { cli=$c; break; }
  done
  if [ -n "$cli" ]; then
    "$cli" set "$NINJA_CUSTOM_FIELD" "$line" >/dev/null && echo "NinjaOne field '$NINJA_CUSTOM_FIELD' set to: $line"
  else
    echo "NinjaOne field skipped: this isn't running under the NinjaOne agent."
  fi
fi
exit $code
