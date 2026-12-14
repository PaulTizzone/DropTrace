#!/bin/sh
# pin-rmm.sh SCRIPT TAG MSI...: writes the release tag and the SHA-256 of each
# MSI into DropTrace-RMM.ps1's "Pinned release" block, so that copy of the
# script installs exactly those files. Run by the release workflow after the
# MSIs are final (signed, once signing is set up).
set -eu
script=$1 tag=$2
shift 2
[ $# -gt 0 ] || { echo "pin-rmm: no MSIs given" >&2; exit 1; }
hashes=$(mktemp)
trap 'rm -f "$hashes"' EXIT
for msi in "$@"; do
  printf "    '%s' = '%s'\n" "$(basename "$msi")" "$(sha256sum "$msi" | cut -d' ' -f1 | tr a-f A-F)" >>"$hashes"
done
tmp=$(mktemp)
awk -v tag="$tag" -v hashes="$hashes" '
  { cr = sub(/\r$/, ""); eol = cr ? "\r" : "" }
  /^\$PinnedTag = '\'''\''$/ { print "$PinnedTag = '\''" tag "'\''" eol; done1 = 1; next }
  /^\$PinnedMsi = @\{$/ {
    print $0 eol
    while ((getline line < hashes) > 0) print line eol
    done2 = 1; next
  }
  { print $0 eol }
  END { if (!done1 || !done2) { print "pin-rmm: no empty Pinned release block found" > "/dev/stderr"; exit 1 } }
' "$script" >"$tmp"
cat "$tmp" >"$script"
rm -f "$tmp"
echo "pinned $script to $tag ($# MSIs)"
