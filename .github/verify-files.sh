#!/usr/bin/env bash
# Checks a release's files before they're published (release.yml, #163): that
# they're the ones the build workflow collected, and that each one's signed
# provenance says this repository's build workflow made it, on GitHub's own
# runners, from this commit. Run in the folder with the files; SUMS is the
# build workflow's list of them, SHA the commit, BUNDLE the provenance.
set -euo pipefail
: "${SUMS:?}" "${SHA:?}" "${BUNDLE:?}" "${GITHUB_REPOSITORY:?}"

printf '%s\n' "$SUMS" | cmp - SHA256SUMS
sha256sum --strict --quiet -c SHA256SUMS
# Nothing beside them, either.
diff <(awk '{print $2}' SHA256SUMS | sort) <(printf '%s\n' * | sed '/^SHA256SUMS$/d' | sort)
for f in *; do
  gh attestation verify "$f" --repo "$GITHUB_REPOSITORY" --bundle "$BUNDLE" \
    --signer-workflow "$GITHUB_REPOSITORY/.github/workflows/build-release.yml" \
    --source-digest "$SHA" --deny-self-hosted-runners >/dev/null
  echo "$f: built by build-release.yml from $SHA"
done
