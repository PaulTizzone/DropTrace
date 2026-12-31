#!/bin/sh
# Builds the website (https://paultizzone.github.io/DropTrace/) into
# dist/site/: its front page, the Configurator (configurator/build.sh) and the
# Viewer in the browser (docs/viewer.md), which is the dashboard's own page
# and DropTrace built for WebAssembly. Serve the folder over HTTP to try it:
#   python3 -m http.server -d dist/site 8000
set -eu
cd "$(dirname "$0")/.."
site=dist/site
version=${VERSION:-$(git describe --tags --always 2>/dev/null || echo dev)}
rm -rf "$site"
mkdir -p "$site/viewer/static"
configurator/build.sh
cp -r dist/configurator "$site/configurator"
cp website/index.html "$site/"

out=$site/viewer
GOOS=js GOARCH=wasm GOARM='' CGO_ENABLED=0 go build -tags webviewer -trimpath -ldflags "-s -w -X main.version=$version" -o "$out/droptrace.wasm" ./cmd/droptrace
cp "$site/configurator/wasm_exec.js" "$out/"
web=cmd/droptrace/web
cp "$web"/viewer/* "$out/"
cp "$web/index.html" "$out/dashboard.html"
cp "$web"/*.js "$web/app.css" "$out/static/"
echo "$site"
