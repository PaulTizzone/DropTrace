#!/usr/bin/env bash
# Makes a stand-in for GitHub's releases, so update checks and whole updates
# can be tested without publishing anything (#147, #148):
#
#   packaging/testrelease/make.sh DIR HOST:PORT OLD NEW ["yes: What was wrong."]
#   packaging/testrelease/serve.py DIR HOST:PORT
#
# DIR/old gets this machine's programs as version OLD, to install on the test
# machine; DIR/release gets version NEW as a release: the programs,
# release.json, SHA256SUMS and its signature. Both are built with the
# testrelease tag, which makes them trust a release key and a certificate made
# here and ask HOST:PORT instead of GitHub. No release is ever built with it.
# GUI=1 builds the Linux desktop app too. For Windows, put the MSIs built with
# build.ps1 -TestRelease in DIR/release, then run `make.sh --sign DIR`.
#
# The fifth argument is the release's **Security update:** line; "no" when
# left out. To test a broken release, change the files in DIR/release.
set -euo pipefail
cd "$(dirname "$0")/../.."

sign() { # the checksums and their signature, as release.yml makes them
	(cd "$1/release" && rm -f SHA256SUMS SHA256SUMS.sig && sha256sum -- * > "$1/sums" && mv "$1/sums" SHA256SUMS
		openssl dgst -sha256 -sign "$1/release.key" -out SHA256SUMS.sig SHA256SUMS)
}

if [ "${1:-}" = --sign ]; then
	sign "$(realpath "$2")"
	exit
fi
mkdir -p "$1/old" "$1/release"
dir=$(realpath "$1") at=$2 old=$3 new=$4 security=${5:-no}
embed=cmd/droptrace/testrelease

if [ ! -f "$dir/release.key" ]; then
	openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$dir/release.key" 2> /dev/null
	openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 7 -subj "/CN=DropTrace test releases" \
		-addext "subjectAltName=IP:${at%:*}" -keyout "$dir/tls.key" -out "$dir/tls.pem" 2> /dev/null
fi
mkdir -p "$embed"
openssl pkey -in "$dir/release.key" -pubout -out "$embed/key.pem"
cp "$dir/tls.pem" "$embed/ca.pem"
printf 'https://%s/releases' "$at" > "$embed/api.txt"

build() { # build VERSION DIR
	local flags="-s -w -X main.version=$1"
	CGO_ENABLED=0 go build -trimpath -tags testrelease -ldflags "$flags" -o "$2/droptrace-linux-amd64" ./cmd/droptrace
	GOOS=windows CGO_ENABLED=0 go build -trimpath -tags testrelease -ldflags "$flags" -o "$2/droptrace-windows-amd64.exe" ./cmd/droptrace
	if [ "${GUI:-}" = 1 ]; then
		CGO_ENABLED=1 go build -trimpath -tags gui,testrelease -ldflags "$flags -X main.defaultCommand=tray" -o "$2/droptrace-gui-linux-amd64" ./cmd/droptrace
	fi
}
build "$old" "$dir/old"
build "$new" "$dir/release"

printf '# Changelog\n\n## %s - %s\n\n**Security update:** %s\n\n### Fixed\n\n- A test.\n' "$new" "$(date +%F)" "$security" > "$dir/CHANGELOG.md"
go run ./cmd/droptrace/releasetool "$new" "$dir/CHANGELOG.md" > "$dir/release/release.json"
printf '%s' "$new" > "$dir/version"
sign "$dir"
ls -l "$dir/old" "$dir/release"
