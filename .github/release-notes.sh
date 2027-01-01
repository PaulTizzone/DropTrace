#!/bin/sh
# Prints CHANGELOG.md's section for one release, without its heading: the
# release's notes. release.yml runs it twice: when it checks the tag, so a
# release without notes stops before anything is built, and when it publishes.
#   .github/release-notes.sh v0.5.1-beta [CHANGELOG.md]
# A release's section starts at its heading, "## v0.5.1-beta - 2026-12-13".
set -eu
tag=${1:?usage: release-notes.sh TAG [CHANGELOG.md]}
file=${2:-$(dirname "$0")/../CHANGELOG.md}
[ -f "$file" ] || { echo "release-notes: $file isn't there." >&2; exit 1; }
# The lines from the tag's heading to the next "## " heading, with the blank
# lines at either end left off.
notes=$(awk -v tag="$tag" '
	/^## / { if (found) exit; if ($2 == tag && $3 == "-") { found = 1; next } }
	found { print }
' "$file" | sed '/./,$!d')
if [ -z "$notes" ]; then
	echo "release-notes: CHANGELOG.md has no section for $tag. Before releasing, rename its '## Unreleased' heading to '## $tag - $(date -u +%Y-%m-%d)' (docs/building.md, Releasing)." >&2
	exit 1
fi
# A section with security changes says whether they fix a security issue: that
# goes into release.json, which installed versions read to warn people (#147).
# The line's form is checked by cmd/droptrace/releasetool's tests.
if printf '%s\n' "$notes" | grep -q '^### Security' && ! printf '%s\n' "$notes" | grep -Eq '^\*\*Security update:\*\* (no$|yes)'; then
	echo "release-notes: $tag has a '### Security' heading, so its section needs a line saying '**Security update:** yes: one sentence' or '**Security update:** no' (docs/building.md, Releasing)." >&2
	exit 1
fi
printf '%s\n' "$notes"
