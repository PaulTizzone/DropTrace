#!/bin/sh
# Builds the Configurator (docs/configurator.md) into dist/configurator/: its
# page (cmd/droptrace/web/configurator/), the dashboard's app.css and
# settings.js, and DropTrace built for WebAssembly. Serve the folder over HTTP
# to try it, e.g.:
#   python3 -m http.server -d dist/configurator 8000
# It also leaves the WebAssembly, compressed, where a build with
# -tags configurator takes it in for `droptrace configurator --out`.
set -eu
cd "$(dirname "$0")/.."
out=dist/configurator
version=${VERSION:-$(git describe --tags --always 2>/dev/null || echo dev)}
rm -rf "$out"
mkdir -p "$out"
GOOS=js GOARCH=wasm GOARM='' CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out/droptrace.wasm" ./cmd/droptrace
goroot=$(go env GOROOT)
if [ -f "$goroot/lib/wasm/wasm_exec.js" ]; then
  cp "$goroot/lib/wasm/wasm_exec.js" "$out/"
else
  cp "$goroot/misc/wasm/wasm_exec.js" "$out/" # Go before 1.24
fi
page=cmd/droptrace/web/configurator
cp "$page/index.html" "$page/configurator.js" "$page/configurator.css" "$out/"
cp "$page/backend-wasm.js" "$out/backend.js"
cp cmd/droptrace/web/app.css cmd/droptrace/web/settings.js "$out/"
saved=cmd/droptrace/web/configurator-saved
rm -rf "$saved"
mkdir -p "$saved"
gzip -9 -n -c "$out/droptrace.wasm" > "$saved/droptrace.wasm.gz"
cp "$out/wasm_exec.js" "$saved/"
echo "$out"
