#!/usr/bin/env bash
# build-scripts.sh - keep the scripts in step with the rest of DropTrace:
#   engine/droptrace.sh, engine/DropTrace.ps1   get ../droptrace.conf as their
#                                               default config, word for word
#   rmm/windows/Install-DropTrace.ps1           embeds engine/DropTrace.ps1
#   rmm/linux-macos/install.sh                  embeds engine/droptrace.sh
#
# ../droptrace.conf is written by the program (go run ./cmd/droptrace
# default-config --out droptrace.conf), so every edition writes the same file.
#
# Run it after changing droptrace.conf, anything in engine/ or tools/templates/.
#   tools/build-scripts.sh           update the files
#   tools/build-scripts.sh --check   only report whether anything is out of date (CI)

set -euo pipefail
cd "$(dirname "$0")/.."

check=0
[ "${1:-}" = --check ] && check=1
out_dir=$(mktemp -d); trap 'rm -rf "$out_dir"' EXIT
fail() { echo "build-scripts: $*" >&2; exit 1; }

# Line endings are normalised to LF here; .gitattributes decides what's checked out
lf() { tr -d '\r' < "$1"; }

conf=../droptrace.conf
[ -f "$conf" ] || fail "$conf is missing"
lf "$conf" | grep -qx 'EOF' && fail "$conf has a line that's just EOF, which would end the bash heredoc"
LC_ALL=C grep -q '[^[:print:][:space:]]' "$conf" && fail "$conf has non-ASCII characters (Windows PowerShell 5.1 misreads them)"

# Put the config into each engine's default-config block.
#   bash:        the heredoc after "default_config() {" ... cat <<'EOF' ... EOF
#   PowerShell:  the here-string after "function Get-DefaultConfig {" ... (@' ... '@)
# For PowerShell (quote=1) each line becomes '...' with ' doubled, in an @( ) list.
sync_conf() {   # sync_conf <engine> <start line> <open line> <close line prefix> <output> [quote]
  awk -v conf="$conf" -v start="$2" -v open="$3" -v closer="$4" -v quote="${6:-0}" '
    { sub(/\r$/, "") }
    state == 0 && $0 == start { state = 1 }
    state == 1 && $0 == open { print; while ((getline line < conf) > 0) { sub(/\r$/, "", line); if (quote) { gsub(/\047/, "\047\047", line); line = "        \047" line "\047" } print line } state = 2; next }
    state == 2 { if (index($0, closer) == 1) { state = 3; print } next }
    { print }
    END { if (state != 3) { print "build-scripts: no default-config block found" > "/dev/stderr"; exit 1 } }
  ' "$1" > "$5"
}
sync_conf engine/droptrace.sh "default_config() {" "  cat <<'EOF'" "EOF" "$out_dir/droptrace.sh"
sync_conf engine/DropTrace.ps1 "function Get-DefaultConfig {" "    @(" "    ) -join" "$out_dir/DropTrace.ps1" 1

# Things that would break the embedding, or Windows PowerShell 5.1
grep -q "^'@" "$out_dir/DropTrace.ps1" && fail "engine/DropTrace.ps1 has a line starting with '@, which ends the embedded here-string"
grep -qx 'DROPTRACE_ENGINE_END' "$out_dir/droptrace.sh" && fail "engine/droptrace.sh contains the embedding delimiter line"
for f in "$out_dir/DropTrace.ps1" install-windows.ps1 rmm/windows/*.ps1 tools/templates/*.in; do
  LC_ALL=C grep -q '[^[:print:][:space:]]' "$f" && fail "$f has non-ASCII characters (Windows PowerShell 5.1 misreads them)"
done

embed() {   # embed <template> <engine> <output>
  awk -v engine_file="$2" '
    { sub(/\r$/, "") }
    $0 == "__ENGINE__" { while ((getline line < engine_file) > 0) { sub(/\r$/, "", line); print line } next }
    { print }
  ' "$1" > "$3"
}
embed tools/templates/Install-DropTrace.ps1.in "$out_dir/DropTrace.ps1" "$out_dir/Install-DropTrace.ps1"
embed tools/templates/install.sh.in "$out_dir/droptrace.sh" "$out_dir/install.sh"

stale=0
for pair in "droptrace.sh:engine/droptrace.sh" \
            "DropTrace.ps1:engine/DropTrace.ps1" \
            "Install-DropTrace.ps1:rmm/windows/Install-DropTrace.ps1" \
            "install.sh:rmm/linux-macos/install.sh"; do
  built=$out_dir/${pair%%:*} dest=${pair#*:}
  if [ -f "$dest" ] && cmp -s "$built" <(lf "$dest"); then continue; fi
  if [ $check -eq 1 ]; then
    echo "out of date: scripts/$dest"; stale=1
  else
    cp "$built" "$dest"; echo "built: scripts/$dest"
  fi
done
chmod +x engine/droptrace.sh rmm/linux-macos/*.sh install-*.sh 2>/dev/null || true

if [ $check -eq 1 ]; then
  [ $stale -eq 0 ] && echo "All scripts are up to date." || { echo "Run scripts/tools/build-scripts.sh to update them."; exit 1; }
fi
