#!/bin/sh
# Builds the Configurator (docs/configurator.md) into dist/configurator/: this
# page, the dashboard's app.css and settings.js, and DropTrace built for
# WebAssembly. Serve the folder over HTTP to try it, e.g.:
#   python3 -m http.server -d dist/configurator 8000
set -eu
cd "$(dirname "$0")/.."
out=dist/configurator
version=${VERSION:-$(git describe --tags --always 2>/dev/null || echo dev)}
rm -rf "$out"
mkdir -p "$out"
GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out/droptrace.wasm" ./cmd/droptrace
goroot=$(go env GOROOT)
if [ -f "$goroot/lib/wasm/wasm_exec.js" ]; then
  cp "$goroot/lib/wasm/wasm_exec.js" "$out/"
else
  cp "$goroot/misc/wasm/wasm_exec.js" "$out/" # Go before 1.24
fi
cp configurator/index.html configurator/configurator.js configurator/configurator.css "$out/"
cp cmd/droptrace/web/app.css cmd/droptrace/web/settings.js "$out/"
echo "$out"
