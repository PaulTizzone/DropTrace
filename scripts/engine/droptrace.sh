#!/usr/bin/env bash
# droptrace - log internet dropouts, with traceroutes captured as they happen.
# Engine for Linux and macOS. Works with bash 3.2 and newer.
#
# Pings one target every PING_EVERY seconds and writes two logs a day, in the
# same format as the DropTrace programs (docs/log-format.md):
#   droptrace-YYYY-MM-DD.log       everything: a SUMMARY line each minute (sent,
#                                  replies, lost, loss %, min/avg/max latency, jitter),
#                                  every missed ping, DROPOUT / RESTORED markers, and a
#                                  traceroute every TRACE_EVERY seconds plus one at
#                                  each dropout and recovery
#   droptrace-YYYY-MM-DD.hits.log  just the failures: each missed ping, and the
#                                  traceroutes taken at dropouts and recoveries
# Old logs are compressed, and deleted by age, size and free disk space.
#
# Run "droptrace help" for the commands.
# Project page: https://github.com/PaulTizzone/droptrace

DT_VERSION="dev"     # set by the release build
DT_REPO="https://github.com/PaulTizzone/droptrace"
DT_LABEL="io.github.paultizzone.droptrace"     # macOS launchd label

# --- Platform and paths -------------------------------------------------------------
case $(uname -s) in
  Darwin) OS=macos ;;
  Linux)  OS=linux ;;
  *)      OS=other ;;
esac
IS_ROOT=0; [ "$(id -u)" -eq 0 ] && IS_ROOT=1
HOME_DIR=${HOME:-/}

SYS_BIN=/usr/local/bin/droptrace
USR_BIN=$HOME_DIR/.local/bin/droptrace
if [ "$OS" = macos ]; then
  SYS_CONF="/Library/Application Support/DropTrace/droptrace-scripts.conf"
  USR_CONF="$HOME_DIR/Library/Application Support/DropTrace/droptrace-scripts.conf"
  SYS_LOGS=/Library/Logs/DropTrace/default      # the programs' default profile's folder
  USR_LOGS=$HOME_DIR/Library/Logs/DropTrace/default
  SERVICE_FILE=/Library/LaunchDaemons/$DT_LABEL.plist
else
  SYS_CONF=/etc/droptrace/droptrace-scripts.conf
  USR_CONF=${XDG_CONFIG_HOME:-$HOME_DIR/.config}/droptrace/droptrace-scripts.conf
  SYS_LOGS=/var/log/droptrace/default           # the programs' default profile's folder
  USR_LOGS=${XDG_STATE_HOME:-$HOME_DIR/.local/state}/droptrace/default
  SERVICE_FILE=/etc/systemd/system/droptrace.service
fi

# Full path to this script, so it can copy itself or re-run itself with sudo
case $0 in
  /*) SELF=$0 ;;
  *)  SELF=$(cd "$(dirname "$0")" 2>/dev/null && pwd)/$(basename "$0") ;;
esac

# --- Settings (defaults, then the config file, then command-line options) ---------------
TARGETS="8.8.8.8 Google"
PING_EVERY=1
PING_TIMEOUT=1
INTERFACE=""
TRACE_EVERY=300
TRACE_MAX_HOPS=20
TRACE_PROTOCOL="icmp"
LOG_DIR=""
KEEP_DAYS=90
MAX_LOG_SIZE=0
DISK_MIN_FREE="10%"
LOGS_READABLE_BY="users"
SETTING_KEYS="TARGETS PING_EVERY PING_TIMEOUT INTERFACE TRACE_EVERY TRACE_MAX_HOPS TRACE_PROTOCOL LOG_DIR KEEP_DAYS MAX_LOG_SIZE DISK_MIN_FREE LOGS_READABLE_BY"
DROP_AFTER=3   # missed pings in a row before a dropout (fixed: the scripts watch one target)

die()  { echo "droptrace: $*" >&2; exit 1; }
say()  { echo "==> $*"; }

# Which config file applies: an explicit one, root's system config, or the user's own
select_config() {
  if [ -n "$DT_CONFIG" ]; then CONFIG=$DT_CONFIG
  elif [ $IS_ROOT -eq 1 ]; then CONFIG=$SYS_CONF
  elif [ -f "$USR_CONF" ]; then CONFIG=$USR_CONF
  else CONFIG=$SYS_CONF
  fi
}

# Read KEY=value lines. The file is parsed, never executed.
read_config() {
  local line key val re='^[[:space:]]*([A-Z_]+)[[:space:]]*=[[:space:]]*(.*)$'
  [ -r "$1" ] || return 0
  while IFS= read -r line || [ -n "$line" ]; do
    line=${line%$'\r'}
    [[ $line =~ $re ]] || continue
    key=${BASH_REMATCH[1]} val=${BASH_REMATCH[2]}
    val=${val%"${val##*[![:space:]]}"}                       # trim trailing space
    if [[ ${#val} -ge 2 && ( ( $val == \"*\" ) || ( $val == \'*\' ) ) ]]; then
      val=${val:1:${#val}-2}                                 # strip quotes
    fi
    case " $SETTING_KEYS " in *" $key "*) printf -v "$key" '%s' "$val" ;; esac
  done < "$1"
}

# Settings given as options (--target "1.1.1.1 Cloudflare", --keep-days=30, ...).
# Fills SET_PAIRS ("KEY=value" entries) and REST (anything else).
parse_settings() {
  local opt val key
  SET_PAIRS=(); REST=()
  while [ $# -gt 0 ]; do
    opt=$1; val=""
    case $opt in
      --*=*) val=${opt#*=}; opt=${opt%%=*} ;;
    esac
    case $opt in
      --target|--targets) key=TARGETS ;;
      --ping-every)     key=PING_EVERY ;;
      --ping-timeout)   key=PING_TIMEOUT ;;
      --interface)      key=INTERFACE ;;
      --trace-every)    key=TRACE_EVERY ;;
      --trace-max-hops) key=TRACE_MAX_HOPS ;;
      --trace-protocol) key=TRACE_PROTOCOL ;;
      --log-dir)        key=LOG_DIR ;;
      --keep-days)      key=KEEP_DAYS ;;
      --max-log-size)   key=MAX_LOG_SIZE ;;
      --disk-min-free)  key=DISK_MIN_FREE ;;
      --logs-readable-by) key=LOGS_READABLE_BY ;;
      *) REST+=("$1"); shift; continue ;;
    esac
    if [ -z "$val" ] && [[ $1 != *=* ]]; then
      [ $# -ge 2 ] || die "$opt needs a value"
      val=$2; shift
    fi
    SET_PAIRS+=("$key=$val"); shift
  done
}

apply_pairs() {
  local pair
  for pair in ${SET_PAIRS[@]+"${SET_PAIRS[@]}"}; do printf -v "${pair%%=*}" '%s' "${pair#*=}"; done
}

default_log_dir() { if [ $IS_ROOT -eq 1 ]; then echo "$SYS_LOGS"; else echo "$USR_LOGS"; fi; }

# DT_<KEY> environment variables win over the config file, as in the programs.
read_env() {
  local key val
  for key in $SETTING_KEYS; do
    if val=$(printenv "DT_$key"); then printf -v "$key" '%s' "$val"; fi
  done
}

# TARGETS is written as in droptrace.conf ("8.8.8.8 Google, 1.1.1.1 Cloudflare").
# The scripts ping one target: the last one. Sets TARGET (the IP) and TARGET_NAME
# ("1.1.1.1 (Cloudflare)", as the logs write it) and TARGET_LABEL.
pick_target() {
  local last=${TARGETS##*,} label
  last=${last#"${last%%[![:space:]]*}"}; last=${last%"${last##*[![:space:]]}"}
  TARGET=${last%%[[:space:]]*}
  TARGET=${TARGET#\[}; TARGET=${TARGET%\]}
  label=${last#"${last%%[[:space:]]*}"}; label=${label#"${label%%[![:space:]]*}"}
  label=${label#\(}; label=${label%\)}   # "8.8.8.8 (Google)" is written like "8.8.8.8 Google"
  TARGET_LABEL=$label TARGET_NAME=$TARGET${label:+ ($label)}
}

load_settings() {
  select_config
  read_config "$CONFIG"
  read_env
  apply_pairs
  pick_target
  [ -n "$LOG_DIR" ] || LOG_DIR=$(default_log_dir)
}

# size_spec "10%" | "500M" | "2G" | "123456" | "0" -> prints "pct 10", "bytes 524288000" or "off"
size_spec() {
  printf '%s\n' "$1" | awk '
    { s = toupper($0); gsub(/[[:space:]]/, "", s); sub(/I?B$/, "", s) }
    s == "" || s == "0" || s == "OFF" { print "off"; ok = 1; exit }
    s ~ /^[0-9]+(\.[0-9]+)?%$/ { sub(/%$/, "", s); print "pct", s + 0; ok = 1; exit }
    s ~ /^[0-9]+(\.[0-9]+)?[KMGT]?$/ {
      m = 1; u = substr(s, length(s))
      if (u == "K") m = 1024; else if (u == "M") m = 1048576; else if (u == "G") m = 1073741824; else if (u == "T") m = 1099511627776
      if (m > 1) s = substr(s, 1, length(s) - 1)
      printf "bytes %.0f\n", s * m; ok = 1; exit
    }
    END { if (!ok) exit 1 }'
}

# is_number <value> <min> <max>: a number (decimals allowed) in the range
is_number() {
  [[ $1 =~ ^[0-9]+(\.[0-9]+)?$ ]] && awk -v v="$1" -v lo="$2" -v hi="$3" 'BEGIN { exit !(v + 0 >= lo && v + 0 <= hi) }'
}

check_settings() {
  local v spec
  pick_target
  for v in TRACE_EVERY TRACE_MAX_HOPS; do
    [[ ${!v} =~ ^[1-9][0-9]*$ ]] || die "$v must be a whole number above 0 (it's '${!v}')"
  done
  is_number "$PING_EVERY" 0.5 60 || die "PING_EVERY must be a number of seconds from 0.5 to 60 (it's '$PING_EVERY')"
  is_number "$PING_TIMEOUT" 0.1 60 || die "PING_TIMEOUT must be a number of seconds from 0.1 to 60 (it's '$PING_TIMEOUT')"
  awk -v t="$PING_TIMEOUT" -v e="$PING_EVERY" 'BEGIN { exit !(t + 0 <= e + 0) }' \
    || die "PING_TIMEOUT ($PING_TIMEOUT) can't be longer than PING_EVERY ($PING_EVERY)"
  [[ $KEEP_DAYS =~ ^(0|[1-9][0-9]*)$ ]] || die "KEEP_DAYS must be a whole number, or 0 to keep logs forever (it's '$KEEP_DAYS')"
  spec=$(size_spec "$MAX_LOG_SIZE") && [[ $spec != pct* ]] || die "MAX_LOG_SIZE must be a size like 500M or 2G, or 0 (it's '$MAX_LOG_SIZE')"
  spec=$(size_spec "$DISK_MIN_FREE") || die "DISK_MIN_FREE must be a % like 10%, a size like 500M or 2G, or 0 (it's '$DISK_MIN_FREE')"
  [[ $spec != pct* ]] || awk -v p="${spec#pct }" 'BEGIN { exit !(p < 100) }' || die "DISK_MIN_FREE must be below 100%"
  [[ $TARGET =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ || ( $TARGET == *:* && $TARGET =~ ^[0-9A-Fa-f:.]+$ ) ]] \
    || die "TARGETS must be an IPv4 or IPv6 address with an optional label (it's '$TARGETS')"
  [[ $INTERFACE =~ ^[A-Za-z0-9._:@-]*$ ]] || die "INTERFACE has characters an interface name can't have ('$INTERFACE')"
  [[ $LOG_DIR == /* ]] || die "LOG_DIR must be a full path (it's '$LOG_DIR')"
  case $TRACE_PROTOCOL in udp|icmp|tcp) ;; *) die "TRACE_PROTOCOL must be udp, icmp or tcp (it's '$TRACE_PROTOCOL')" ;; esac
  case $LOGS_READABLE_BY in users|admins) ;; *) die "LOGS_READABLE_BY must be users or admins (it's '$LOGS_READABLE_BY')" ;; esac
  if [ -n "$INTERFACE" ]; then
    if [ "$OS" = macos ]; then
      ifconfig "$INTERFACE" >/dev/null 2>&1 || die "INTERFACE '$INTERFACE' doesn't exist (see 'ifconfig -l')"
    else
      [ -e "/sys/class/net/$INTERFACE" ] || die "INTERFACE '$INTERFACE' doesn't exist (see 'ip link')"
    fi
  fi
}

check_tools() {
  local t missing=""
  for t in ping traceroute gzip awk find date grep sed df; do
    command -v "$t" >/dev/null 2>&1 || missing="$missing $t"
  done
  [ -z "$missing" ] || die "missing tools:$missing. Run the installer, or install them with your package manager."
}

# --- Time helpers (GNU date on Linux, BSD date on macOS) ----------------------------------
if date -d @0 +%s >/dev/null 2>&1; then
  fmt_epoch() { date -d "@$2" "+$1"; }
  days_ago()  { date -d "$1 days ago" +%F; }
else
  fmt_epoch() { date -r "$2" "+$1"; }
  days_ago()  { date -v-"$1"d +%F; }
fi
ts() { date '+%Y-%m-%d %H:%M:%S %z'; }

# Formats shared with the programs, so the logs match line for line (docs/log-format.md)
fmt_num() { awk -v v="$1" 'BEGIN { printf "%s", v + 0 }'; }   # 2, 0.5
fmt_dur() {   # seconds -> 42s, 3m 12s, 2h 5m, 1d 4h
  local s=$1
  if [ "$s" -lt 60 ]; then echo "${s}s"
  elif [ "$s" -lt 3600 ]; then echo "$(( s / 60 ))m $(( s % 60 ))s"
  elif [ "$s" -lt 86400 ]; then echo "$(( s / 3600 ))h $(( s % 3600 / 60 ))m"
  else echo "$(( s / 86400 ))d $(( s % 86400 / 3600 ))h"
  fi
}
human_bytes() {   # bytes -> 512 B, 1.2 MB
  awk -v b="$1" 'BEGIN {
    if (b < 1024) { printf "%d B", b; exit }
    d = 1024; e = 1; n = int(b / 1024)
    while (n >= 1024) { n = int(n / 1024); d *= 1024; e++ }
    printf "%.1f %sB", b / d, substr("KMGTPE", e, 1) }'
}
limit_text() {   # a size_spec result -> 10%, 2.0 GB
  case $1 in pct*) echo "$(fmt_num "${1#pct }")%" ;; bytes*) human_bytes "${1#bytes }" ;; *) echo off ;; esac
}

ECHO=0
log() {   # the verbose log
  printf '%s\n' "$1" >> "$LOG_DIR/droptrace-$(date +%F).log"
  [ $ECHO -eq 1 ] && printf '%s\n' "$1"
  return 0
}
hit() {   # the hits log: raw failures only
  printf '%s\n' "$1" >> "$LOG_DIR/droptrace-$(date +%F).hits.log"
  return 0
}

# Milliseconds since 1970: exact with bash 5's EPOCHREALTIME, whole seconds otherwise.
now_ms() {
  if [ -n "${EPOCHREALTIME:-}" ]; then local t=${EPOCHREALTIME//[.,]/}; echo $(( t / 1000 ))
  else echo $(( $(date +%s) * 1000 )); fi
}

# Is this process number a running droptrace? Works for processes owned by other
# users (kill -0 then says "not permitted"), and ignores a number reused by another program.
pid_running() {
  local err cmd
  [ -n "$1" ] || return 1
  if ! err=$(kill -0 "$1" 2>&1); then
    case $err in *ermitted*) ;; *) return 1 ;; esac
  fi
  if [ -r "/proc/$1/cmdline" ]; then
    cmd=$(tr '\0' ' ' < "/proc/$1/cmdline" 2>/dev/null)
  else
    cmd=$(ps -p "$1" -o command= 2>/dev/null)
  fi
  [ -z "$cmd" ] || [[ $cmd == *droptrace* ]]
}
read_pid() { [ -r "$1/.droptrace.pid" ] && cat "$1/.droptrace.pid" 2>/dev/null; }

# Log directory to read from (status, collect). A normal user with no logs of their
# own is shown the system logs, which the service writes.
read_log_dir() {
  if [ $IS_ROOT -eq 0 ] && [ ! -d "$LOG_DIR" ] && [ -d "$SYS_LOGS" ]; then echo "$SYS_LOGS"; else echo "$LOG_DIR"; fi
}

# --- Probes ---------------------------------------------------------------------------
# An IPv6 target (optional: the default is IPv4) uses ping6 / traceroute6, or
# ping -6 / traceroute -6 where those are one program.
build_commands() {
  local wait v6=0 ping=(ping) tr=(traceroute)
  [[ $TARGET == *:* ]] && v6=1
  if [ $v6 -eq 1 ]; then
    if command -v ping6 >/dev/null 2>&1; then ping=(ping6); else ping=(ping -6); fi
    if command -v traceroute6 >/dev/null 2>&1; then tr=(traceroute6); else tr=(traceroute -6); fi
  fi
  PING_TIMER=0
  if [ "$OS" = macos ]; then
    wait=$(awk -v t="$PING_TIMEOUT" 'BEGIN { w = int(t); if (w < t) w++; print w }')   # macOS: whole seconds
    if [ $v6 -eq 1 ]; then
      PING_CMD=("${ping[@]}" -n -c 1) PING_TIMER=1   # macOS ping6 has no timeout: ping_once adds one
      [ -n "$INTERFACE" ] && PING_CMD+=(-I "$INTERFACE")
    else
      PING_CMD=(ping -n -c 1 -t "$wait")
      [ -n "$INTERFACE" ] && PING_CMD+=(-b "$INTERFACE")
    fi
  else
    wait=$PING_TIMEOUT
    # Older iputils only take whole seconds
    if [[ $wait == *.* ]] && ! ping -n -c 1 -W "$wait" 127.0.0.1 >/dev/null 2>&1; then
      wait=$(awk -v t="$PING_TIMEOUT" 'BEGIN { w = int(t); if (w < t) w++; print w }')
    fi
    PING_CMD=("${ping[@]}" -n -c 1 -W "$wait")
    [ -n "$INTERFACE" ] && PING_CMD+=(-I "$INTERFACE")
  fi
  PING_WAIT=$wait
  TRACE_CMD=("${tr[@]}" -n -q 1 -w 1 -m "$TRACE_MAX_HOPS")
  TRACE_NOTE="" TRACE_USED=$TRACE_PROTOCOL
  case $TRACE_PROTOCOL in
    icmp|tcp)
      if [ "$OS" = linux ] && [ $IS_ROOT -eq 0 ]; then
        TRACE_NOTE=" ($TRACE_PROTOCOL traceroutes need root on Linux, so using udp)" TRACE_USED=udp
      elif [ "$TRACE_PROTOCOL" = icmp ]; then TRACE_CMD+=(-I)
      elif [ "$OS" = macos ] && [ $v6 -eq 1 ]; then TRACE_NOTE=" (macOS traceroute6 has no tcp, so using udp)" TRACE_USED=udp
      elif [ "$OS" = macos ]; then TRACE_CMD+=(-P tcp)
      else TRACE_CMD+=(-T)
      fi ;;
  esac
  [ -n "$INTERFACE" ] && TRACE_CMD+=(-i "$INTERFACE")
}

ERROR_PATTERN='unreachable|no route|sendmsg|sendto|unknown host|cannot resolve|not known|temporary failure|network is down|name or service|bad address'

# with_timeout <seconds> <command...>: runs it, ending it after that long.
with_timeout() {
  local secs=$1 p w rc
  shift
  "$@" & p=$!
  ( sleep "$secs"; kill "$p" 2>/dev/null ) >/dev/null 2>&1 & w=$!
  wait "$p"; rc=$?
  kill "$w" 2>/dev/null; wait "$w" 2>/dev/null
  return $rc
}

# One ping. Sets RESULT (reply/miss/error), RTT and MSG.
ping_once() {
  local out rc t
  if [ "$PING_TIMER" = 1 ]; then out=$(with_timeout "$PING_WAIT" "${PING_CMD[@]}" "$TARGET" 2>&1); rc=$?
  else out=$("${PING_CMD[@]}" "$TARGET" 2>&1); rc=$?
  fi
  RTT="" MSG=""
  if [ $rc -eq 0 ] && [[ $out == *"time="* ]]; then
    t=${out#*time=}; t=${t%% *}; t=${t%ms}
    RESULT=reply RTT=$t
  elif MSG=$(printf '%s\n' "$out" | grep -m1 -iE "$ERROR_PATTERN"); then
    RESULT=error
  else
    RESULT=miss
  fi
}

# trace <startup|scheduled|dropout|restored>: a traceroute into the log, written
# as the programs write theirs (one line per hop); dropout and restored ones go in
# the hits log too.
trace() {
  local start text
  start=$(ts)
  text=$("${TRACE_CMD[@]}" "$TARGET" 2>&1 | hop_table "$1")
  log "[$start] $text"
  case $1 in dropout|restored) hit "[$start] $text" ;; esac
  return 0
}

# hop_table <why>: traceroute's output (-n -q 1) as the TRACEROUTE entry
hop_table() {
  awk -v dst="$TARGET" -v max="$TRACE_MAX_HOPS" -v why="$1" '
    function fm(v) { v = int(v * 10 + 0.5) / 10; return v >= 100 ? sprintf("%.0f", v) : sprintf("%.1f", v) }
    $1 ~ /^[0-9]+$/ {
      ip = ""; ms = ""; un = ""
      for (i = 2; i <= NF; i++) {
        if ($(i + 1) == "ms" && $i ~ /^[0-9.]+$/) { if (ms == "") ms = $i; i++ }
        else if ($i ~ /^!/) un = "  !unreachable"
        else if (ip == "" && $i ~ /^[0-9A-Fa-f:.]+$/ && $i ~ /[.:]/) ip = $i
      }
      if (ip == "") body = body sprintf("\n    %2d  *", $1)
      else { body = body sprintf("\n    %2d  %-15s  %s ms%s", $1, ip, fm(ms + 0), un); last = "hop " ($1 + 0) " (" ip ")"; lastip = ip }
    }
    END {
      summary = lastip == dst ? "reached the target" : (last == "" ? "no hop answered" : "stopped after " last)
      printf "TRACEROUTE (%s) to %s, %d hops max: %s%s", why, dst, max, summary, body
    }'
}

# summary_line <HH:MM>: a minute's SUMMARY line from its pings on stdin, one per line
# in order: the reply time in ms, or x for a lost ping. Jitter is the average change
# between consecutive replies (a lost ping breaks the chain).
summary_line() {
  awk -v name="$TARGET_NAME" -v hhmm="$1" '
    function fm(v) { v = int(v * 10 + 0.5) / 10; return v >= 100 ? sprintf("%.0f", v) : sprintf("%.1f", v) }
    NF {
      sent++
      if ($1 == "x") { has = 0; next }
      r++; v = $1 + 0; s += v
      if (r == 1 || v < mn) mn = v
      if (v > mx) mx = v
      if (has) { d = v - last; js += d < 0 ? -d : d; jn++ }
      last = v; has = 1
    }
    END {
      printf "SUMMARY %s %s - sent %d, replies %d, lost %d (%.1f%%)", hhmm, name, sent, r, sent - r, sent ? (sent - r) * 100 / sent : 0
      if (r) printf ", rtt min/avg/max %s/%s/%s ms, jitter %s ms", fm(mn), fm(s / r), fm(mx), fm(jn ? js / jn : 0)
    }'
}

# --- Log cleanup ------------------------------------------------------------------------------
# Past days are compressed. Then, oldest days first and never today:
#   KEEP_DAYS      days older than this are deleted
#   MAX_LOG_SIZE   days are deleted while the logs use more than this
#   DISK_MIN_FREE  days are deleted while the disk has less free space than this
day_of() { local d=${1##*/droptrace-}; echo "${d:0:10}"; }

# Free and total bytes on the disk holding $1
disk_space() { df -Pk "$1" 2>/dev/null | awk 'NR == 2 { printf "%.0f %.0f\n", $4 * 1024, $2 * 1024 }'; }

low_on_space() {   # low_on_space <spec> <dir>
  local spec=$1 free total
  [ "$spec" = off ] && return 1
  read -r free total <<< "$(disk_space "$2")"
  [ -n "$total" ] && [ "$total" != 0 ] || return 1
  awk -v s="$spec" -v f="$free" -v t="$total" 'BEGIN { split(s, a, " "); if (a[1] == "pct") exit !(f * 100 / t < a[2]); exit !(f < a[2]) }'
}

do_cleanup() {
  local dir=${1:-$LOG_DIR} f d tmp today cutoff days=() total=0 size max free_spec
  [ -d "$dir" ] || return 0
  today=$(date +%F)
  for f in "$dir"/droptrace-*.log; do
    # Never follow a link (cleanup may run as root)
    [ -f "$f" ] && [ ! -L "$f" ] && [ ! -L "$f.gz" ] || continue
    [ "$(day_of "$f")" = "$today" ] && continue
    # Just written (yesterday's last summary, a late traceroute): next time
    [ -n "$(find "$f" -mmin -2 2>/dev/null)" ] && continue
    # Into a new file first, so a cut-off gzip can't damage the day's .gz
    tmp="$f.gz.tmp.$$"
    if { [ ! -f "$f.gz" ] || cat "$f.gz"; gzip -9c "$f"; } > "$tmp"; then
      mv -f "$tmp" "$f.gz" && rm -f "$f"
    else
      rm -f "$tmp"
    fi
  done
  # Each day's size, oldest first
  for d in $(for f in "$dir"/droptrace-*.log "$dir"/droptrace-*.log.gz; do [ -f "$f" ] && [ ! -L "$f" ] && day_of "$f"; done | sort -u); do
    size=$(cat "$dir"/droptrace-"$d".* 2>/dev/null | wc -c); size=${size//[[:space:]]/}
    days+=("$d:$size"); total=$(( total + size ))
  done
  remove_day() {   # remove_day <day:size> <why>
    rm -f "$dir"/droptrace-"${1%%:*}".*
    total=$(( total - ${1#*:} ))
    [ -n "$LOG_DIR" ] && [ "$dir" = "$LOG_DIR" ] && [ -w "$dir" ] && log "[$(ts)] CLEANUP deleted ${1%%:*} ($(human_bytes "${1#*:}")): $2"
    return 0
  }
  if [ "$KEEP_DAYS" -gt 0 ]; then
    cutoff=$(days_ago "$KEEP_DAYS")
    local kept=()
    for d in ${days[@]+"${days[@]}"}; do
      if [[ ${d%%:*} < $cutoff ]] && [[ ${d%%:*} < $today ]]; then remove_day "$d" "older than KEEP_DAYS ($KEEP_DAYS days)"
      else kept+=("$d"); fi
    done
    days=(${kept[@]+"${kept[@]}"})
  fi
  max=$(size_spec "$MAX_LOG_SIZE"); max=${max#bytes }
  if [ "$max" != off ]; then
    while [ ${#days[@]} -gt 0 ] && [ "$total" -gt "$max" ] && [[ ${days[0]%%:*} < $today ]]; do
      remove_day "${days[0]}" "logs over MAX_LOG_SIZE ($(human_bytes "$max"))"; days=("${days[@]:1}")
    done
  fi
  free_spec=$(size_spec "$DISK_MIN_FREE")
  while [ ${#days[@]} -gt 0 ] && [[ ${days[0]%%:*} < $today ]] && low_on_space "$free_spec" "$dir"; do
    remove_day "${days[0]}" "disk free space below DISK_MIN_FREE ($(limit_text "$free_spec"))"; days=("${days[@]:1}")
  done
  return 0
}

# LOGS_READABLE_BY for the service (root, the system config): admins keeps the
# logs and config to root (umask 077, folder 0700, files 0600); users puts back
# what a system normally makes (0755/0644) if admins had been set. Applied each
# time the service starts, so a change takes effect with 'droptrace off' and 'on'.
# Links are never followed. A per-user install's folders are its own.
apply_log_modes() {
  [ $IS_ROOT -eq 1 ] && [ "$CONFIG" = "$SYS_CONF" ] || return 0
  local d=700 f=600
  if [ "$LOGS_READABLE_BY" = admins ]; then
    umask 077
  else
    umask 022
    [ "$(mode_of "$LOG_DIR")" = 700 ] || return 0   # never made admins-only: leave it be
    d=755 f=644
  fi
  [ -d "$LOG_DIR" ] && [ ! -L "$LOG_DIR" ] && chmod "$d" "$LOG_DIR"
  find "$LOG_DIR" -maxdepth 1 -type f \( -name 'droptrace-*' -o -name '.droptrace.*' \) -exec chmod "$f" {} + 2>/dev/null
  [ -f "$SYS_CONF" ] && [ ! -L "$SYS_CONF" ] && chmod "$f" "$SYS_CONF"
  return 0
}
mode_of() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1" 2>/dev/null; }

# --- run --------------------------------------------------------------------------------
cmd_run() {
  parse_settings "$@"
  [ ${#REST[@]} -eq 0 ] || die "unknown option for run: ${REST[0]}"
  load_settings; check_settings; check_tools; build_commands
  mkdir -p "$LOG_DIR" 2>/dev/null || die "couldn't create $LOG_DIR"
  [ -w "$LOG_DIR" ] || die "can't write to $LOG_DIR (run as root, or set LOG_DIR in your own config)"

  PIDFILE=$LOG_DIR/.droptrace.pid
  local old; old=$(read_pid "$LOG_DIR")
  if pid_running "$old" && [ "$old" != $$ ]; then
    die "already running (process $old, logging to $LOG_DIR). Stop it first with 'droptrace off', or Ctrl+C in its window."
  fi
  apply_log_modes
  echo $$ > "$PIDFILE"
  [ -t 1 ] && ECHO=1

  local seq="" misses=0 first_miss=0 down=0 last_trace=0 last_cleanup began trace_pids=()
  # start_trace <why>: a traceroute in the background, at most 5 at once
  start_trace() {
    local p live=()
    for p in ${trace_pids[@]+"${trace_pids[@]}"}; do kill -0 "$p" 2>/dev/null && live+=("$p"); done
    trace_pids=(${live[@]+"${live[@]}"})
    [ ${#trace_pids[@]} -ge 5 ] && return 0
    trace "$1" </dev/null &
    trace_pids+=($!)
  }
  local now minute day d started took every_ms sent_at sent_ts timeout_txt
  # The SUMMARY line for the minute that's ending, into that minute's day file
  write_summary() {
    local start stats
    [ -n "$seq" ] || return 0
    start=$(( minute * 60 ))
    stats=$(printf '%s\n' $seq | summary_line "$(fmt_epoch %H:%M "$start")")
    printf '[%s] %s\n' "$(ts)" "$stats" >> "$LOG_DIR/droptrace-$(fmt_epoch %F "$start").log"
    [ $ECHO -eq 1 ] && printf '[%s] %s\n' "$(ts)" "$stats"
    seq=""
    return 0
  }
  stop_logging() {
    local t; t=$(date +%s)
    [ $down -eq 1 ] && log "[$(ts)] *** CONNECTION RESTORED *** (down for $(fmt_dur $(( t - first_miss )))) (the monitor stopped while it was down)"
    write_summary
    log "[$(ts)] MONITOR STOPPED (ran for $(fmt_dur $(( t - began ))))"
  }
  trap 'trap - INT TERM; stop_logging; rm -f "$PIDFILE"; kill 0 2>/dev/null; exit 0' INT TERM
  trap 'rm -f "$PIDFILE"' EXIT

  began=$(date +%s)
  timeout_txt=$(fmt_num "$PING_TIMEOUT")
  log "[$(ts)] MONITOR STARTED (DropTrace $DT_VERSION, scripts, log format 2; targets $TARGET_NAME; ping every $(fmt_num "$PING_EVERY")s, timeout ${timeout_txt}s; traceroute every $(fmt_num "$TRACE_EVERY")s, $TRACE_MAX_HOPS hops max; dropout after $DROP_AFTER missed in a row)"
  [ $ECHO -eq 1 ] && [ -n "$TRACE_NOTE" ] && echo "    Note: traceroutes use $TRACE_USED$TRACE_NOTE"
  [ $ECHO -eq 1 ] && echo "    Logging to $LOG_DIR - press Ctrl+C to stop"
  do_cleanup &

  every_ms=$(awk -v e="$PING_EVERY" 'BEGIN { printf "%d", e * 1000 }')
  now=$(date +%s); minute=$(( now / 60 )); day=$(date +%F); last_cleanup=$now

  while :; do
    now=$(date +%s)
    if [ $(( now - last_trace )) -ge "$TRACE_EVERY" ]; then
      if [ $last_trace -eq 0 ]; then start_trace startup
      elif [ $down -eq 0 ]; then start_trace scheduled
      fi
      last_trace=$now
    fi

    started=$(now_ms); sent_at=$(date +%s); sent_ts=$(ts)
    ping_once
    now=$(date +%s)
    case $RESULT in
      reply)
        seq="$seq$RTT "; misses=0
        if [ $down -eq 1 ]; then
          down=0
          log "[$sent_ts] *** CONNECTION RESTORED *** (down for $(fmt_dur $(( sent_at - first_miss ))))"
          start_trace restored
        fi ;;
      miss|error)
        if [ "$RESULT" = miss ]; then MSG="no reply within ${timeout_txt}s"; fi
        log "[$sent_ts] MISSED $TARGET_NAME: $MSG"
        hit "[$sent_ts] MISSED $TARGET_NAME: $MSG"
        misses=$(( misses + 1 )); seq="${seq}x "
        [ $misses -eq 1 ] && first_miss=$sent_at
        if [ $down -eq 0 ] && [ $misses -ge "$DROP_AFTER" ]; then
          down=1
          log "[$sent_ts] *** DROPOUT DETECTED *** (first missed ping at $(fmt_epoch %H:%M:%S "$first_miss"))"
          start_trace dropout
        fi ;;
    esac

    # A new minute: write the summary for the one that just ended, into that day's file
    if [ $(( now / 60 )) -ne $minute ]; then
      write_summary
      minute=$(( now / 60 ))
    fi

    # A new day, or an hour since the last: compress and prune old logs
    d=$(date +%F)
    if [ "$d" != "$day" ] || [ $(( now - last_cleanup )) -ge 3600 ]; then
      day=$d; last_cleanup=$now; do_cleanup &
    fi

    # Wait for the next ping. Without EPOCHREALTIME (bash 3.2, macOS), assume the ping
    # took its round trip, or the whole timeout when there was no reply.
    if [ -n "${EPOCHREALTIME:-}" ]; then took=$(( $(now_ms) - started ))
    elif [ "$RESULT" = reply ]; then took=${RTT%%.*}
    else took=$(awk -v t="$PING_WAIT" 'BEGIN { printf "%d", t * 1000 }')
    fi
    [ "$took" -lt "$every_ms" ] && sleep "$(awk -v ms=$(( every_ms - took )) 'BEGIN { printf "%.3f", ms / 1000 }')"
  done
}

# --- check --------------------------------------------------------------------------------
cmd_check() {
  parse_settings "$@"
  load_settings; check_settings; check_tools; build_commands
  echo "Config OK (${CONFIG}$( [ -f "$CONFIG" ] || echo ' - not found, using defaults'))"
  echo "  target:      $TARGET_NAME${INTERFACE:+ via $INTERFACE}, every ${PING_EVERY}s (timeout ${PING_TIMEOUT}s)"
  echo "  traceroute:  every ${TRACE_EVERY}s, $TRACE_USED, max $TRACE_MAX_HOPS hops${TRACE_NOTE}"
  echo "  dropout:     after $DROP_AFTER missed pings in a row"
  echo "  logs:        $LOG_DIR (readable by $( [ "$LOGS_READABLE_BY" = admins ] && echo 'root only' || echo 'every user'))"
  echo "  cleanup:     $( [ "$KEEP_DAYS" -eq 0 ] && echo 'no age limit' || echo "after $KEEP_DAYS days"), $( [ "$(size_spec "$MAX_LOG_SIZE")" = off ] && echo 'no size limit' || echo "at most $MAX_LOG_SIZE"), $( [ "$(size_spec "$DISK_MIN_FREE")" = off ] && echo 'no free space limit' || echo "keep $DISK_MIN_FREE of the disk free")"
}

# --- cleanup --------------------------------------------------------------------------------
cmd_cleanup() {
  parse_settings "$@"
  load_settings; check_settings
  do_cleanup "$(read_log_dir)"
}

# --- Service files ------------------------------------------------------------------------
have_systemd() { [ -d /run/systemd/system ]; }

write_service() {
  if [ "$OS" = macos ]; then
    mkdir -p /Library/LaunchDaemons "$SYS_LOGS"
    cat > "$SERVICE_FILE" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>$DT_LABEL</string>
  <key>ProgramArguments</key>
  <array>
    <string>/bin/bash</string>
    <string>$SYS_BIN</string>
    <string>run</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>StandardErrorPath</key>
  <string>$SYS_LOGS/launchd-errors.txt</string>
</dict>
</plist>
EOF
    chown root:wheel "$SERVICE_FILE"; chmod 644 "$SERVICE_FILE"
  else
    have_systemd || die "systemd isn't running on this machine, so the service can't be set up. Use on-demand mode ('droptrace run') instead."
    # The logger runs as root (it pings and traceroutes with the system's
    # tools, and sets its folders' owners), but fenced in: everything but its
    # log folder is read-only to it, and it can't gain more privileges. A new
    # LOG_DIR needs 'droptrace install' again, to update this.
    local logs
    read_config "$SYS_CONF"
    logs=${LOG_DIR:-$SYS_LOGS}
    mkdir -p "$logs"
    cat > "$SERVICE_FILE" <<EOF
[Unit]
Description=droptrace - internet dropout logger
Documentation=$DT_REPO
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
ExecStart=$SYS_BIN run
Restart=always
RestartSec=5
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths="$logs"
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectHostname=yes
RestrictSUIDSGID=yes
RestrictRealtime=yes
RestrictNamespaces=yes
LockPersonality=yes

[Install]
WantedBy=multi-user.target
EOF
    chmod 644 "$SERVICE_FILE"
    systemctl daemon-reload
  fi
}

remove_legacy_units() {
  # Version 1 used a separate cleanup timer; cleanup is now built in.
  [ "$OS" = linux ] && [ -f /etc/systemd/system/droptrace-cleanup.timer ] || return 0
  systemctl disable --now droptrace-cleanup.timer >/dev/null 2>&1
  rm -f /etc/systemd/system/droptrace-cleanup.timer /etc/systemd/system/droptrace-cleanup.service
  systemctl daemon-reload
}

service_installed() { [ -f "$SERVICE_FILE" ]; }

# The DropTrace program (the CLI, server or desktop app) is installed at the
# same path and runs the same service name, writing to the same log folder:
# only one should run, as the PowerShell scripts insist too. The program's
# file is compiled, not a script.
assert_no_program() {
  [ "$OS" = linux ] && [ -f "$SYS_BIN" ] || return 0
  [ "$(head -c 2 "$SYS_BIN" 2>/dev/null)" = '#!' ] && return 0
  die "the DropTrace program is installed on this machine ($SYS_BIN). It does the same job and more, using the same log folder. Use it, or uninstall it (sudo droptrace uninstall) before using the scripts."
}

# move_old_logs: the logs used to go straight into /var/log/droptrace (and the
# like); they're in its default/ folder now, where the programs read them.
move_old_logs() {
  local old f
  old=$(dirname "$1")
  [ -d "$old" ] && [ "$(basename "$1")" = default ] || return 0
  for f in "$old"/droptrace-*.log "$old"/droptrace-*.log.gz "$old"/.droptrace.pid; do
    [ -e "$f" ] || continue
    mkdir -p "$1" && mv -n "$f" "$1"/ 2>/dev/null
  done
  return 0
}

service_state() {   # prints: running / stopped / off / not installed
  service_installed || { echo "not installed"; return; }
  if [ "$OS" = macos ]; then
    if launchctl print "system/$DT_LABEL" 2>/dev/null | grep -q 'state = running'; then echo running
    elif launchctl print-disabled system 2>/dev/null | grep -qE "\"$DT_LABEL\" => (true|disabled)"; then echo off
    else echo stopped
    fi
  else
    if systemctl is-active --quiet droptrace 2>/dev/null; then echo running
    elif systemctl is-enabled --quiet droptrace 2>/dev/null; then echo stopped
    else echo off
    fi
  fi
}

need_root() {   # need_root <command> [args] - re-run with sudo, or stop
  [ $IS_ROOT -eq 1 ] && return 0
  if command -v sudo >/dev/null 2>&1; then
    echo "Root is needed for this - re-running with sudo"
    exec sudo bash "$SELF" "$@"
  fi
  die "this needs root. Run it again as root."
}

# --- on / off -------------------------------------------------------------------------------
cmd_on() {
  assert_no_program
  need_root on "$@"
  if ! service_installed || [ ! -f "$SYS_BIN" ]; then
    say "Not installed as a service yet - installing"
    cmd_install --mode service --yes
    return
  fi
  if [ "$OS" = macos ]; then
    launchctl enable "system/$DT_LABEL"
    launchctl bootstrap system "$SERVICE_FILE" 2>/dev/null   # fails harmlessly if already loaded
    launchctl kickstart -k "system/$DT_LABEL" 2>/dev/null    # -k restarts it if it's running
  else
    # restart, not just start: after an update, the new version must replace the running one
    systemctl enable --quiet droptrace && systemctl restart droptrace
  fi
  sleep 2
  if [ "$(service_state)" = running ]; then
    say "droptrace is on, and will start automatically on boot"
  else
    die "the service didn't start. Check: $( [ "$OS" = macos ] && echo "$SYS_LOGS/launchd-errors.txt" || echo 'journalctl -u droptrace -n 30')"
  fi
}

cmd_off() {
  need_root off "$@"
  service_installed || die "the service isn't installed, so there's nothing to turn off. (On-demand runs stop with Ctrl+C.)"
  if [ "$OS" = macos ]; then
    launchctl bootout "system/$DT_LABEL" 2>/dev/null
    launchctl disable "system/$DT_LABEL"
  else
    systemctl disable --now --quiet droptrace
  fi
  load_settings
  [ -d "$LOG_DIR" ] && rm -f "$LOG_DIR/.droptrace.pid"   # the service logged MONITOR STOPPED as it stopped
  say "droptrace is off, and won't start on boot until you turn it on again"
}

# --- status ---------------------------------------------------------------------------------
cmd_status() {
  local short=0 dir pid running=0 state today file drops last_drop last_sum
  [ "$1" = --short ] && short=1
  load_settings
  dir=$(read_log_dir)
  pid=$(read_pid "$dir"); pid_running "$pid" && running=1
  state=$(service_state)
  today=$(date +%F); file="$dir/droptrace-$today.log"
  drops=0 last_drop="" last_sum=""
  if [ -r "$file" ]; then
    drops=$(grep -c 'DROPOUT DETECTED' "$file")
    last_drop=$(grep -E 'DROPOUT DETECTED|CONNECTION RESTORED' "$file" | tail -n 1)
    last_sum=$(grep 'SUMMARY' "$file" | tail -n 1)
  fi

  if [ $short -eq 1 ]; then
    printf '%s | %s dropout(s) today%s\n' \
      "$( [ $running -eq 1 ] && echo Running || echo 'Not running')" "$drops" \
      "${last_sum:+ | last minute: ${last_sum#*SUMMARY }}"
  else
    echo "droptrace $DT_VERSION"
    echo "  logging:     $( [ $running -eq 1 ] && echo "running (process $pid)" || echo 'not running')"
    echo "  service:     $state"
    echo "  config:      $CONFIG$( [ -f "$CONFIG" ] || echo ' (not found, using defaults)')"
    echo "  logs:        $dir"
    echo "  today:       $drops dropout(s)"
    [ -n "$last_drop" ] && echo "  last event:  $last_drop"
    [ -n "$last_sum" ]  && echo "  last minute: $last_sum"
  fi
  [ $running -eq 1 ]
}

# --- collect --------------------------------------------------------------------------------
cmd_collect() {
  local days=7 out="" dir cutoff f d files=() name viewer=0
  while [ $# -gt 0 ]; do
    case $1 in
      --viewer) viewer=1 ;;
      --days)   days=$2; shift ;;
      --days=*) days=${1#*=} ;;
      --out)    out=$2; shift ;;
      --out=*)  out=${1#*=} ;;
      *) die "unknown option for collect: $1" ;;
    esac
    shift
  done
  [[ $days =~ ^[1-9][0-9]*$ ]] || die "--days must be a whole number above 0"
  load_settings
  dir=$(read_log_dir)
  [ -d "$dir" ] || die "no logs found in $dir"
  cutoff=$(days_ago $(( days - 1 )))
  for f in "$dir"/droptrace-*.log "$dir"/droptrace-*.log.gz; do
    [ -f "$f" ] || continue
    d=${f##*/droptrace-}; d=${d%%.*}
    [[ $d < $cutoff ]] || files+=("${f##*/}")
  done
  [ ${#files[@]} -gt 0 ] || die "no logs from the last $days day(s) in $dir"

  echo "droptrace: dropouts and minutes with packet loss, last $days day(s), $(hostname)"
  for name in $(printf '%s\n' "${files[@]}" | sort); do
    case $name in *.gz) gzip -dc "$dir/$name" ;; *) cat "$dir/$name" ;; esac
  done | grep -E 'DROPOUT|RESTORED|SUMMARY .*lost [1-9]' || echo "(none - no dropouts or packet loss logged)"

  if [ "$viewer" = 1 ]; then
    [ -n "$out" ] || out="${TMPDIR:-/tmp}/droptrace-viewer-$(hostname)-$(date +%Y%m%d-%H%M%S).tar.gz"
    out=${out%/}
    viewer_export "$dir" "$out" "${files[@]}" || die "couldn't create $out"
    echo
    echo "DropTrace Viewer export saved to: $out"
    return
  fi
  [ -n "$out" ] || out="${TMPDIR:-/tmp}/droptrace-logs-$(hostname)-$(date +%Y%m%d-%H%M%S).tar.gz"
  out=${out%/}
  tar -czf "$out" -C "$dir" "${files[@]}" || die "couldn't create $out"
  echo
  echo "Logs saved to: $out"
}

# json_str prints a JSON string (quotes, backslashes and control characters escaped).
json_str() {
  local s=${1//\\/\\\\}
  s=${s//\"/\\\"}
  s=$(printf '%s' "$s" | tr -d '\000-\037')
  printf '"%s"' "$s"
}

# viewer_export DIR OUT FILE...: a DropTrace Viewer export (docs/viewer.md): the
# logs under logs/, and manifest.json with each file's SHA-256, as a .tar.gz.
viewer_export() {
  local dir=$1 out=$2 stage f sum size sha tz off zone first=1
  shift 2
  if command -v sha256sum >/dev/null 2>&1; then sha="sha256sum"; else sha="shasum -a 256"; fi
  stage=$(mktemp -d "${TMPDIR:-/tmp}/droptrace-viewer-export.XXXXXX") || return 1
  mkdir "$stage/logs" || { rm -rf "$stage"; return 1; }
  for f in "$@"; do cp -p "$dir/$f" "$stage/logs/" || { rm -rf "$stage"; return 1; }; done
  tz=$(readlink /etc/localtime 2>/dev/null); case $tz in *zoneinfo/*) tz=${tz##*zoneinfo/} ;; *) tz="" ;; esac
  [ -n "${TZ:-}" ] && [ "${TZ#:}" = "$TZ" ] && tz=$TZ
  zone=$(date +%z)
  off=$(( (10#${zone:1:2} * 3600 + 10#${zone:3:2} * 60) ))
  [ "${zone:0:1}" = "-" ] && off=$(( -off ))
  {
    printf '{\n  "kind": "droptrace-viewer-export",\n  "format": 1,\n  "version": %s,\n  "edition": "scripts",\n' "$(json_str "$DT_VERSION")"
    printf '  "made": %s,\n  "from": 0,\n  "to": %s,\n  "host": %s,\n' "$(date +%s)" "$(date +%s)" "$(json_str "$(hostname)")"
    printf '  "time_zone": %s,\n  "zone_name": %s,\n  "utc_offset": %s,\n  "files": [' "$(json_str "$tz")" "$(json_str "$(date +%Z)")" "$off"
    for f in "$@"; do
      sum=$($sha "$stage/logs/$f" | cut -d' ' -f1)
      size=$(wc -c < "$stage/logs/$f" | tr -d ' ')
      [ $first = 1 ] || printf ','
      first=0
      printf '\n    {"name": %s, "size": %s, "sha256": "%s"}' "$(json_str "logs/$f")" "$size" "$sum"
    done
    printf '\n  ]\n}\n'
  } > "$stage/manifest.json"
  tar -czf "$out" -C "$stage" manifest.json logs
  local rc=$?
  rm -rf "$stage"
  return $rc
}

# --- Config file writing ----------------------------------------------------------------------
default_config() {
  # Kept identical to scripts/droptrace-scripts.conf by tools/build-scripts.sh.
  cat <<'EOF'
# DropTrace scripts configuration
#
# The scripts edition's settings. Each one means the same, with the same
# default and syntax, as the setting of the same name in the programs'
# droptrace.conf; the scripts just have fewer. One setting per line, as
# KEY="value". This file is read as data, never run.
#
# Every setting can also be set with an environment variable named DT_<KEY>,
# e.g. DT_TARGETS="1.1.1.1 Cloudflare". Environment variables win over this file.
#
# After editing by hand, check it and restart (as root/administrator):
#   droptrace check
#   droptrace restart

# The format of this file, so a newer DropTrace can upgrade it. DropTrace
# keeps it up to date: don't change it.
CONFIG_VERSION="1"

# ---- What to test ------------------------------------------------

# The internet target to ping: an IP with an optional label, written the same way
# as in droptrace.conf. The scripts ping one target: given a list, they use the
# last one. Use an IP, so a DNS fault can't look like a dropout. IPv4 by default;
# an IPv6 address works too (ping6 / traceroute6 on Linux and macOS).
TARGETS="8.8.8.8 Google"

# Network interface to test from: e.g. eth0 (Linux) or en0 (macOS). Empty uses the
# default route. Windows always uses the default route.
INTERFACE=""

# ---- Timing and thresholds ---------------------------------------

# Seconds between pings (0.5 to 60).
PING_EVERY="1"

# Seconds to wait for each reply before it counts as lost. No more than PING_EVERY
# (the scripts send one ping at a time).
PING_TIMEOUT="1"

# ---- Traceroute --------------------------------------------------

# Seconds between scheduled traceroutes. One also runs at the start and end of
# every dropout.
TRACE_EVERY="300"

# Maximum hops per traceroute.
TRACE_MAX_HOPS="20"

# Scripts only: traceroute probe type on Linux and macOS, icmp, udp or tcp. icmp
# matches the programs' traceroutes; where it isn't allowed (Linux without root)
# udp is used instead. Windows always uses icmp.
TRACE_PROTOCOL="icmp"

# ---- Logs and cleanup --------------------------------------------

# Where the logs go. Empty uses the standard place for this system, the same
# folder as the programs' default profile, so a program carries on the history:
#   Linux:   /var/log/droptrace/default           (run as a user: ~/.local/state/droptrace/default)
#   Windows: C:\ProgramData\DropTrace\logs\default   (run as a user: %LOCALAPPDATA%\DropTrace\logs\default)
#   macOS:   /Library/Logs/DropTrace/default       (run as a user: ~/Library/Logs/DropTrace/default)
LOG_DIR=""

# Delete days older than this. 0 keeps logs forever (disk space still applies).
KEEP_DAYS="90"

# Most space the logs may use, e.g. "1G". Oldest days go first. 0 means no limit.
MAX_LOG_SIZE="0"

# Delete the oldest days when the disk's free space drops below this. A % of the
# disk ("10%") or a size ("500M", "2G"). 0 turns this off. Today is never deleted.
DISK_MIN_FREE="10%"

# Who can read the logs and this config (they show your route to the internet
# and when you were offline). users: every local user. admins: only
# administrators (root) and the logger, for shared or managed machines. Applies
# to the service (system) install; a per-user install's folders are its own.
LOGS_READABLE_BY="users"
EOF
}

# upgrade_config brings an older config file to this format (CONFIG_VERSION,
# as the programs do; see docs/updating.md). Format 0 to 1 only adds the line.
upgrade_config() {   # upgrade_config <file>
  local v
  v=$(sed -n 's/^[[:space:]]*CONFIG_VERSION[[:space:]]*=[[:space:]]*"\{0,1\}\([0-9]*\).*/\1/p' "$1" | tail -n 1)
  if [ -z "$v" ]; then
    printf '\n# The format of this file, so a newer DropTrace can upgrade it. DropTrace\n# keeps it up to date: don'"'"'t change it.\nCONFIG_VERSION="1"\n' >> "$1"
    say "Upgraded $1 to config format 1"
  elif [ "$v" -gt 1 ]; then
    die "$1 was written by a newer DropTrace (config format $v; this version knows up to 1). Install that version again."
  fi
}

set_config_key() {   # set_config_key <file> <KEY> <value>
  local file=$1 key=$2 val=$3 line found=0 tmp="$1.tmp.$$"
  {
    while IFS= read -r line || [ -n "$line" ]; do
      if [[ $line =~ ^[[:space:]]*$key[[:space:]]*= ]]; then
        printf '%s="%s"\n' "$key" "$val"; found=1
      else
        printf '%s\n' "$line"
      fi
    done < "$file"
    [ $found -eq 1 ] || printf '%s="%s"\n' "$key" "$val"
  } > "$tmp" && mv "$tmp" "$file"
}

# --- Dependencies (Linux) ------------------------------------------------------------------
install_deps() {
  [ "$OS" = linux ] || return 0
  local missing=() t pm pkgs=() p
  for t in ping traceroute gzip awk; do command -v "$t" >/dev/null 2>&1 || missing+=("$t"); done
  [ ${#missing[@]} -eq 0 ] && return 0
  if   command -v apt-get >/dev/null 2>&1; then pm=apt
  elif command -v dnf     >/dev/null 2>&1; then pm=dnf
  elif command -v yum     >/dev/null 2>&1; then pm=yum
  elif command -v pacman  >/dev/null 2>&1; then pm=pacman
  elif command -v zypper  >/dev/null 2>&1; then pm=zypper
  else die "missing: ${missing[*]}, and no supported package manager (apt, dnf, yum, pacman, zypper) was found to install them"
  fi
  for t in "${missing[@]}"; do
    case $t in
      ping) [ $pm = apt ] && p=iputils-ping || p=iputils ;;
      awk)  p=gawk ;;
      *)    p=$t ;;
    esac
    pkgs+=("$p")
  done
  [ $IS_ROOT -eq 1 ] || die "missing: ${missing[*]}. Install them as root (packages: ${pkgs[*]}), then run this again."
  say "Installing ${pkgs[*]} (using $pm)"
  case $pm in
    apt)    { apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq "${pkgs[@]}"; } ;;
    dnf)    dnf install -y -q "${pkgs[@]}" ;;
    yum)    yum install -y -q "${pkgs[@]}" ;;
    pacman) pacman -S --needed --noconfirm "${pkgs[@]}" \
              || die "pacman couldn't install the packages. Your package database may be out of date: run 'pacman -Syu', then try again." ;;
    zypper) zypper --non-interactive --quiet install "${pkgs[@]}" ;;
  esac || die "the package install failed (see above)"
}

# --- install ---------------------------------------------------------------------------------
ask() {   # ask <prompt> <default> -> REPLY
  local a
  printf '%s [%s]: ' "$1" "$2"
  IFS= read -r a </dev/tty || a=""
  REPLY=${a:-$2}
}

cmd_install() {
  local mode="" yes=0 bin conf pair
  parse_settings "$@"
  set -- ${REST[@]+"${REST[@]}"}
  while [ $# -gt 0 ]; do
    case $1 in
      --mode)   mode=$2; shift ;;
      --mode=*) mode=${1#*=} ;;
      --yes|-y|--non-interactive) yes=1 ;;
      *) die "unknown option for install: $1 (see 'droptrace help')" ;;
    esac
    shift
  done

  assert_no_program

  # Interactive setup when run with no options from a terminal
  if [ -z "$mode" ] && [ ${#SET_PAIRS[@]} -eq 0 ] && [ $yes -eq 0 ] && [ -t 0 ] && [ -r /dev/tty ]; then
    echo
    echo "droptrace $DT_VERSION setup"
    echo
    echo "  1) Service   - runs in the background and starts on boot (needs root)"
    echo "  2) On-demand - you run 'droptrace run' when you want it"
    ask "Choose" 1
    case $REPLY in 2|o*|O*) mode=ondemand ;; *) mode=service ;; esac
    select_config; read_config "$CONFIG"
    pick_target
    ask "Address to ping (an IP, then a label if you like)" "$TARGET${TARGET_LABEL:+ $TARGET_LABEL}"; SET_PAIRS+=("TARGETS=$REPLY")
    ask "Days of logs to keep" "$KEEP_DAYS"; SET_PAIRS+=("KEEP_DAYS=$REPLY")
    echo
  fi

  case ${mode:-} in
    "") # Keep an existing background service when updating; otherwise pick by privilege
        if service_installed || [ $IS_ROOT -eq 1 ]; then mode=service; else mode=ondemand; fi ;;
    service|ondemand) ;;
    on-demand) mode=ondemand ;;
    *) die "--mode must be service or ondemand (it's '$mode')" ;;
  esac

  # Validate the given settings before touching anything
  apply_pairs
  [ -n "$LOG_DIR" ] || LOG_DIR=$(default_log_dir)
  check_settings

  if [ "$mode" = service ] && [ "$OS" = linux ] && ! have_systemd; then
    die "systemd isn't running on this machine, so the service can't be set up. Use --mode ondemand instead."
  fi
  if [ "$mode" = service ] && [ $IS_ROOT -eq 0 ]; then
    local args=(install --mode service --yes)
    for pair in ${SET_PAIRS[@]+"${SET_PAIRS[@]}"}; do args+=("--$(echo "${pair%%=*}" | tr 'A-Z_' 'a-z-')=${pair#*=}"); done
    need_root "${args[@]}"
  fi

  install_deps
  check_tools
  move_old_logs "$(default_log_dir)"

  if [ $IS_ROOT -eq 1 ]; then bin=$SYS_BIN conf=$SYS_CONF; else bin=$USR_BIN conf=$USR_CONF; fi

  say "Installing droptrace $DT_VERSION to $bin"
  mkdir -p "$(dirname "$bin")" || die "couldn't create $(dirname "$bin")"
  if [ "$SELF" != "$bin" ]; then
    cp "$SELF" "$bin.tmp.$$" && chmod 755 "$bin.tmp.$$" && mv "$bin.tmp.$$" "$bin" || die "couldn't install to $bin"
  fi

  mkdir -p "$(dirname "$conf")" || die "couldn't create $(dirname "$conf")"
  if [ -f "$conf" ]; then
    say "Keeping your existing config at $conf"
    upgrade_config "$conf"
  else
    say "Creating the config at $conf"
    default_config > "$conf" && chmod 644 "$conf" || die "couldn't write $conf"
  fi
  for pair in ${SET_PAIRS[@]+"${SET_PAIRS[@]}"}; do set_config_key "$conf" "${pair%%=*}" "${pair#*=}"; done

  DT_CONFIG=$conf "$bin" check >/dev/null || die "the config at $conf has a problem (see above)"

  if [ $IS_ROOT -eq 1 ]; then remove_legacy_units; fi

  if [ "$mode" = service ]; then
    say "Setting up the background service"
    write_service
    DT_CONFIG="" "$bin" on || exit 1
  elif [ $IS_ROOT -eq 1 ] && service_installed; then
    say "Switching to on-demand: removing the background service"
    "$bin" off >/dev/null 2>&1
    rm -f "$SERVICE_FILE"
    [ "$OS" = linux ] && systemctl daemon-reload
  fi

  echo
  DT_CONFIG=$conf "$bin" check | sed 's/^/    /'
  echo
  if [ "$mode" = service ]; then
    echo "    Status:        droptrace status"
    echo "    Turn off:      droptrace off"
    echo "    Turn on:       droptrace on"
  else
    echo "    Start logging: droptrace run   (Ctrl+C to stop)"
    echo "    Status:        droptrace status"
  fi
  echo "    Settings:      $conf"
  case ":$PATH:" in
    *":$(dirname "$bin"):"*) ;;
    *) echo; echo "    Note: $(dirname "$bin") isn't in your PATH yet. Open a new terminal, or run it as: $bin" ;;
  esac
}

# --- uninstall -------------------------------------------------------------------------------
cmd_uninstall() {
  local purge=0 bin conf logs
  [ "$1" = --purge ] && purge=1
  if [ $IS_ROOT -eq 1 ]; then bin=$SYS_BIN conf=$SYS_CONF logs=$SYS_LOGS; else bin=$USR_BIN conf=$USR_CONF logs=$USR_LOGS; fi
  if [ $IS_ROOT -eq 1 ]; then
    if service_installed; then
      say "Removing the background service"
      if [ "$OS" = macos ]; then
        launchctl bootout "system/$DT_LABEL" 2>/dev/null
        launchctl enable "system/$DT_LABEL" 2>/dev/null    # clear the disabled flag
      else
        systemctl disable --now --quiet droptrace 2>/dev/null
      fi
      rm -f "$SERVICE_FILE"
      [ "$OS" = linux ] && systemctl daemon-reload
    fi
    remove_legacy_units
  elif service_installed; then
    echo "Note: the background service is installed system-wide. Run 'sudo droptrace uninstall' to remove it."
  fi
  load_settings
  rm -f "$bin"
  if [ $purge -eq 1 ]; then
    rm -f "$conf"
    # The standard folder goes whole; a LOG_DIR of your own keeps everything
    # but DropTrace's files.
    if [ "$LOG_DIR" = "$logs" ]; then
      rm -rf "$LOG_DIR"
      rmdir "$(dirname "$LOG_DIR")" 2>/dev/null   # only if nothing else is in it
    else
      rm -f "$LOG_DIR"/droptrace-*.log "$LOG_DIR"/droptrace-*.log.gz "$LOG_DIR/.droptrace.pid" "$LOG_DIR/.droptrace.stop"
    fi
    rmdir "$(dirname "$conf")" 2>/dev/null   # only if nothing else is in it
    say "Uninstalled, and the config and logs were deleted"
  else
    say "Uninstalled. Your config and logs were kept:"
    echo "    $conf"
    echo "    $LOG_DIR"
    echo "    To delete them too, run the uninstall again with --purge, or remove them yourself."
  fi
}

# --- help --------------------------------------------------------------------------------------
usage() {
  cat <<EOF
droptrace $DT_VERSION - log internet dropouts, with traceroutes captured as they happen

Usage: droptrace <command> [options]

Commands:
  run         Log in this terminal until you press Ctrl+C (no root needed)
  on | start  Start the background service, and start it on boot (root)
  off | stop  Stop the background service, and don't start it on boot (root)
  restart     Stop and start it again, e.g. after editing the config
  status      Is it running, and today's dropouts. Add --short for one line
  check       Check the config and show the settings in use
  collect     Show recent dropouts and save the logs to an archive
                --days N (default 7)   --out FILE
                --viewer   save a DropTrace Viewer export instead (opens in the Viewer)
  install     Install or update. Asks questions when run with no options
                --mode service|ondemand   --yes (don't ask)   plus any setting below
  uninstall   Remove it (keeps your config and logs; add --purge to delete them)
  cleanup     Compress and prune old logs now (also happens automatically)

Settings (for run, check and install; install saves them to the config):
  --target "IP [LABEL]"  --ping-every SECONDS   --ping-timeout SECONDS
  --interface NAME       --trace-every SECONDS  --trace-max-hops N
  --trace-protocol icmp|udp|tcp                 --log-dir PATH
  --keep-days N          --max-log-size SIZE    --disk-min-free SIZE|PCT

$DT_REPO
EOF
}

# --- Main ----------------------------------------------------------------------------------------
[ "$OS" = other ] && die "this engine supports Linux and macOS only (Windows has its own PowerShell version)"
command=${1:-help}
[ $# -gt 0 ] && shift
case $command in
  run|on|off|status|check|cleanup|collect|install|uninstall) "cmd_$command" "$@" ;;
  start) cmd_on "$@" ;;                      # the programs' words for on and off
  stop) cmd_off "$@" ;;
  restart) cmd_off "$@"; cmd_on "$@" ;;
  default-config) default_config ;;
  version|--version|-V) echo "droptrace $DT_VERSION" ;;
  help|--help|-h) usage ;;
  *) usage >&2; exit 1 ;;
esac
