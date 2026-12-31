#!/bin/sh
# Checks the built website (website/build.sh) in Node: the Configurator, and
# the Viewer with exports made here from made-up logs.
set -eu
cd "$(dirname "$0")/.."
site=dist/site
for f in index.html configurator/index.html viewer/index.html viewer/dashboard.html viewer/static/app.js viewer/static/app.css; do
  [ -s "$site/$f" ] || { echo "$site/$f is missing"; exit 1; }
done
node configurator/smoke-test.js "$site/configurator"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# A raw log of a day: DAY FILE. Pings every second for 10 minutes, with a dropout.
day() {
  awk -v day="$1" 'BEGIN {
    at = "[" day " %02d:%02d:%02d +1100] "
    printf at "DROPTRACE log format 3; DropTrace v0.0.0-ci (cli); host ci; time zone Australia/Sydney (AEDT)\n", 10, 0, 0
    printf at "START DropTrace v0.0.0-ci (cli), log format 3\n", 10, 0, 0
    printf at "SETTINGS targets 8.8.8.8 (Google); IPv6 off; ping every 1s, timeout 1s; router auto; hops auto; traceroute every 300s, 20 hops max; public IP every 300s; interface any; dropout after 2 rounds\n", 10, 0, 0
    for (s = 1; s < 600; s++) printf at "PING 8.8.8.8 %s\n", 10, int(s / 60), s % 60, (s > 300 && s < 330) ? "*" : "12.1"
  }' > "$2"
}
export_days() { # FOLDER FIRST LAST: those days in it, as a Viewer export beside it
  printf 'CONFIG_VERSION="1"\nLOG_DIR="%s"\nTIMEZONE="Australia/Sydney"\n' "$1" > "$1.conf"
  go run ./cmd/droptrace --config "$1.conf" export viewer --from "$2" --to "$3" --out "$1.zip"
}
mkdir "$tmp/two" "$tmp/many"
for d in 2026-12-03 2026-12-04; do day $d "$tmp/two/droptrace-$d.log"; done
for m in 10 11; do
  for d in 01 02 03 04 05 06 07 08 09 10 11 12 13 14 15 16 17 18 19 20; do day 2026-$m-$d "$tmp/many/droptrace-2026-$m-$d.log"; done
done
export_days "$tmp/two" 2026-12-03 2026-12-04
export_days "$tmp/many" 2026-10-01 2026-11-20
DROPOUTS=1 node website/viewer-test.js "$site/viewer" "$tmp/two.zip" "$tmp/many.zip"
