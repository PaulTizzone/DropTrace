#!/usr/bin/env bash
# Puts the development container's working tree on the Windows development VM
# (issue #57), pushed or not: C:\dev\droptrace is reset to origin/main, then
# gets the differences (commits not pushed, changes, new files). Nothing is
# pushed from the VM. Needs the `windev` host in ~/.ssh/config.
#   packaging/windows/devvm/sync.sh
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

git fetch -q origin main
base=$(git rev-parse origin/main)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

git diff --binary "$base" > "$tmp/changes.patch"
git ls-files --others --exclude-standard -z > "$tmp/new.list"
tar --null -T "$tmp/new.list" -cf "$tmp/new.tar"
scp -q "$tmp/changes.patch" "$tmp/new.tar" windev:C:/dev/

# shellcheck disable=SC2029 # $base expands here, on purpose
ssh windev "\$ErrorActionPreference = 'Stop'
Set-Location C:\\dev\\droptrace
git fetch -q origin
git reset -q --hard $base
git clean -fdq -e dist
if ((Get-Item C:\\dev\\changes.patch).Length) { git apply --whitespace=nowarn C:\\dev\\changes.patch; if (\$LASTEXITCODE) { throw 'git apply failed' } }
tar -xf C:\\dev\\new.tar
Remove-Item C:\\dev\\changes.patch, C:\\dev\\new.tar
\"windev: origin/main $(git rev-parse --short "$base") + \$(@(git status --short).Count) changed files\""
