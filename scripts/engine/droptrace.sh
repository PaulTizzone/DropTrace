#!/usr/bin/env bash
# droptrace - log internet dropouts, with traceroutes captured as they happen.
# Engine for Linux and macOS. Works with bash 3.2 and newer.
#
# Pings a target once a second and writes, into one log file per day:
#   - a SUMMARY line each minute (sent, replies, lost, loss %, min/avg/max latency)
#   - every missed ping and ping error, on its own timestamped line
#   - DROPOUT / RESTORED markers, with how long each dropout lasted
#   - a traceroute every TRACE_EVERY seconds, plus one at each dropout and recovery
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
  SYS_CONF="/Library/Application Support/DropTrace/droptrace.conf"
  USR_CONF="$HOME_DIR/Library/Application Support/DropTrace/droptrace.conf"
  SYS_LOGS=/Library/Logs/DropTrace
  USR_LOGS=$HOME_DIR/Library/Logs/DropTrace
  SERVICE_FILE=/Library/LaunchDaemons/$DT_LABEL.plist
else
  SYS_CONF=/etc/droptrace.conf
  USR_CONF=${XDG_CONFIG_HOME:-$HOME_DIR/.config}/droptrace/droptrace.conf
  SYS_LOGS=/var/log/droptrace
  USR_LOGS=${XDG_STATE_HOME:-$HOME_DIR/.local/state}/droptrace
  SERVICE_FILE=/etc/systemd/system/droptrace.service
fi

# Full path to this script, so it can copy itself or re-run itself with sudo
case $0 in
  /*) SELF=$0 ;;
  *)  SELF=$(cd "$(dirname "$0")" 2>/dev/null && pwd)/$(basename "$0") ;;
esac

# --- Settings (defaults, then the config file, then command-line options) ---------------
TARGETS="8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9"
INTERFACE=""
TRACE_EVERY=300
TRACE_MAX_HOPS=20
TRACE_PROTOCOL="udp"
DROP_AFTER=2
LOG_DIR=""
KEEP_DAYS=90
# The settings the scripts use. droptrace.conf has more (shared with the
# programs, which do more); the scripts skip those, without complaint.
SETTING_KEYS="TARGETS INTERFACE TRACE_EVERY TRACE_MAX_HOPS TRACE_PROTOCOL DROP_AFTER LOG_DIR KEEP_DAYS"
TARGET=""   # the first address in TARGETS: the one the scripts ping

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

# Settings given as options (--target 1.1.1.1, --keep-days=30, ...).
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
      --targets|--target) key=TARGETS ;;
      --interface)      key=INTERFACE ;;
      --trace-every)    key=TRACE_EVERY ;;
      --trace-max-hops) key=TRACE_MAX_HOPS ;;
      --trace-protocol) key=TRACE_PROTOCOL ;;
      --drop-after)     key=DROP_AFTER ;;
      --log-dir)        key=LOG_DIR ;;
      --keep-days)      key=KEEP_DAYS ;;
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

# first_target picks the address to ping from TARGETS ("8.8.8.8 Google, 1.1.1.1 ...").
first_target() {
  local first=${TARGETS%%,*}
  first=${first#"${first%%[![:space:]]*}"}
  TARGET=${first%%[[:space:]]*}
  TARGET=${TARGET#\[}; TARGET=${TARGET%\]}
}

load_settings() {
  select_config
  read_config "$CONFIG"
  read_env
  apply_pairs
  first_target
  [ -n "$LOG_DIR" ] || LOG_DIR=$(default_log_dir)
}

check_settings() {
  local v
  first_target
  for v in TRACE_EVERY TRACE_MAX_HOPS DROP_AFTER; do
    [[ ${!v} =~ ^[1-9][0-9]*$ ]] || die "$v must be a whole number above 0 (it's '${!v}')"
  done
  [[ $KEEP_DAYS =~ ^(0|[1-9][0-9]*)$ ]] || die "KEEP_DAYS must be a whole number, or 0 to keep logs forever (it's '$KEEP_DAYS')"
  [[ $TARGET =~ ^[0-9A-Fa-f][0-9A-Fa-f.:]*$ ]] || die "TARGETS must start with an IP address (it's '$TARGETS')"
  [[ $INTERFACE =~ ^[A-Za-z0-9._:@-]*$ ]] || die "INTERFACE has characters an interface name can't have ('$INTERFACE')"
  [[ $LOG_DIR == /* ]] || die "LOG_DIR must be a full path (it's '$LOG_DIR')"
  case $TRACE_PROTOCOL in udp|icmp|tcp) ;; *) die "TRACE_PROTOCOL must be udp, icmp or tcp (it's '$TRACE_PROTOCOL')" ;; esac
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
  for t in ping traceroute gzip awk find date grep sed; do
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

ECHO=0
log() {
  printf '%s\n' "$1" >> "$LOG_DIR/droptrace-$(date +%F).log"
  [ $ECHO -eq 1 ] && printf '%s\n' "$1"
  return 0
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
build_commands() {
  if [ "$OS" = macos ]; then
    PING_CMD=(ping -n -c 1 -t 1)
    [ -n "$INTERFACE" ] && PING_CMD+=(-b "$INTERFACE")
  else
    PING_CMD=(ping -n -c 1 -W 1)
    [ -n "$INTERFACE" ] && PING_CMD+=(-I "$INTERFACE")
  fi
  TRACE_CMD=(traceroute -n -q 1 -w 1 -m "$TRACE_MAX_HOPS")
  TRACE_NOTE=""
  case $TRACE_PROTOCOL in
    icmp|tcp)
      if [ "$OS" = linux ] && [ $IS_ROOT -eq 0 ]; then
        TRACE_NOTE=" ($TRACE_PROTOCOL traceroutes need root on Linux, so using udp)"
      elif [ "$TRACE_PROTOCOL" = icmp ]; then TRACE_CMD+=(-I)
      elif [ "$OS" = macos ]; then TRACE_CMD+=(-P tcp)
      else TRACE_CMD+=(-T)
      fi ;;
  esac
  [ -n "$INTERFACE" ] && TRACE_CMD+=(-i "$INTERFACE")
}

ERROR_PATTERN='unreachable|no route|sendmsg|sendto|unknown host|cannot resolve|not known|temporary failure|network is down|name or service|bad address'

# One ping, waiting up to a second. Sets RESULT (reply/miss/error), RTT and MSG.
ping_once() {
  local out rc t
  out=$("${PING_CMD[@]}" "$TARGET" 2>&1); rc=$?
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

trace() {
  local start out
  start=$(ts)
  out=$("${TRACE_CMD[@]}" "$TARGET" 2>&1 | sed 's/^/    /')
  log "$(printf '[%s] TRACEROUTE (%s)\n%s\n[%s] TRACEROUTE end' "$start" "$1" "$out" "$(ts)")"
}

# --- Log cleanup: gzip previous days, delete days older than KEEP_DAYS -----------------------
do_cleanup() {
  local dir=${1:-$LOG_DIR} f d today cutoff
  [ -d "$dir" ] || return 0
  today=$(date +%F); cutoff=$(days_ago "$KEEP_DAYS")
  for f in "$dir"/droptrace-*.log; do
    [ -f "$f" ] || continue
    d=${f##*/droptrace-}; d=${d%.log}
    [ "$d" = "$today" ] && continue
    gzip -9c "$f" >> "$f.gz" && rm -f "$f"
  done
  for f in "$dir"/droptrace-*.log.gz; do
    [ -f "$f" ] || continue
    d=${f##*/droptrace-}; d=${d%%.*}
    [ "$KEEP_DAYS" -gt 0 ] && [[ $d < $cutoff ]] && rm -f "$f"
  done
  return 0
}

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
  echo $$ > "$PIDFILE"
  [ -t 1 ] && ECHO=1

  trap 'trap - INT TERM; log "[$(ts)] Logging stopped"; rm -f "$PIDFILE"; kill 0 2>/dev/null; exit 0' INT TERM
  trap 'rm -f "$PIDFILE"' EXIT

  log "[$(ts)] Logging started (droptrace $DT_VERSION) - target $TARGET${INTERFACE:+ via $INTERFACE}, summary every minute, traceroute every ${TRACE_EVERY}s${TRACE_NOTE}, dropout after $DROP_AFTER missed pings"
  [ $ECHO -eq 1 ] && echo "    Logging to $LOG_DIR - press Ctrl+C to stop"
  do_cleanup &

  local replies=0 lost=0 rtts="" misses=0 first_miss=0 down=0 last_trace=0
  local now minute day d start stats
  now=$(date +%s); minute=$(( now / 60 )); day=$(date +%F)

  while :; do
    now=$(date +%s)
    if [ $(( now - last_trace )) -ge "$TRACE_EVERY" ]; then
      trace scheduled </dev/null &
      last_trace=$now
    fi

    ping_once
    now=$(date +%s)
    case $RESULT in
      reply)
        replies=$(( replies + 1 )); rtts="$rtts$RTT "; misses=0
        if [ $down -eq 1 ]; then
          down=0
          log "[$(ts)] *** CONNECTION RESTORED *** (down for $(( now - first_miss ))s)"
          trace recovered </dev/null &
        fi ;;
      miss|error)
        if [ "$RESULT" = miss ]; then log "[$(ts)] MISSED (no reply within 1s)"; else log "[$(ts)] ERROR $MSG"; fi
        lost=$(( lost + 1 )); misses=$(( misses + 1 ))
        [ $misses -eq 1 ] && first_miss=$now
        if [ $down -eq 0 ] && [ $misses -ge "$DROP_AFTER" ]; then
          down=1
          log "[$(ts)] *** DROPOUT DETECTED *** (first missed ping at $(fmt_epoch %H:%M:%S "$first_miss"))"
          trace dropout </dev/null &
        fi ;;
    esac

    # A new minute: write the summary for the one that just ended, into that day's file
    if [ $(( now / 60 )) -ne $minute ]; then
      start=$(( minute * 60 ))
      stats=$(printf '%s\n' $rtts | awk -v r="$replies" -v l="$lost" '
        NF { n++; s += $1; if (n == 1 || $1 < mn) mn = $1; if ($1 > mx) mx = $1 }
        END {
          sent = r + l
          printf "sent %d, replies %d, lost %d (%.1f%%)", sent, r, l, sent ? l * 100 / sent : 0
          if (n) printf ", rtt min/avg/max %.1f/%.1f/%.1f ms", mn, s / n, mx
        }')
      printf '[%s] SUMMARY %s - %s\n' "$(ts)" "$(fmt_epoch %H:%M "$start")" "$stats" \
        >> "$LOG_DIR/droptrace-$(fmt_epoch %F "$start").log"
      [ $ECHO -eq 1 ] && printf '[%s] SUMMARY %s - %s\n' "$(ts)" "$(fmt_epoch %H:%M "$start")" "$stats"
      replies=0 lost=0 rtts=""
      minute=$(( now / 60 ))
    fi

    # A new day: compress yesterday and prune old logs
    d=$(date +%F)
    if [ "$d" != "$day" ]; then day=$d; do_cleanup & fi

    [ "$RESULT" = reply ] && sleep 1
  done
}

# --- check --------------------------------------------------------------------------------
cmd_check() {
  parse_settings "$@"
  load_settings; check_settings; check_tools; build_commands
  echo "Config OK (${CONFIG}$( [ -f "$CONFIG" ] || echo ' - not found, using defaults'))"
  echo "  target:      $TARGET${INTERFACE:+ via $INTERFACE}   (the scripts ping the first of TARGETS)"
  echo "  traceroute:  every ${TRACE_EVERY}s, $TRACE_PROTOCOL, max $TRACE_MAX_HOPS hops${TRACE_NOTE}"
  echo "  dropout:     after $DROP_AFTER missed pings in a row"
  if [ "$KEEP_DAYS" -eq 0 ]; then echo "  logs:        $LOG_DIR (kept forever)"; else echo "  logs:        $LOG_DIR (kept $KEEP_DAYS days)"; fi
}

# --- cleanup --------------------------------------------------------------------------------
cmd_cleanup() {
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
  if [ -d "$LOG_DIR" ]; then
    log "[$(ts)] Logging stopped (turned off)"
    rm -f "$LOG_DIR/.droptrace.pid"
  fi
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
  local days=7 out="" dir cutoff f d files=() name
  while [ $# -gt 0 ]; do
    case $1 in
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
  done | grep -E 'DROPOUT|RESTORED|SUMMARY .*lost [1-9]|ERROR' || echo "(none - no dropouts or packet loss logged)"

  [ -n "$out" ] || out="${TMPDIR:-/tmp}/droptrace-logs-$(hostname)-$(date +%Y%m%d-%H%M%S).tar.gz"
  out=${out%/}
  tar -czf "$out" -C "$dir" "${files[@]}" || die "couldn't create $out"
  echo
  echo "Logs saved to: $out"
}

# --- Config file writing ----------------------------------------------------------------------
default_config() {
  # Kept identical to droptrace.conf by tools/build-scripts.sh: every edition
  # writes the same file.
  cat <<'EOF'
# DropTrace configuration
#
# One setting per line, as KEY="value". This file is read as data, never run.
# Every edition of DropTrace reads this same file: the scripts, the CLI, the
# server (web page and Docker) and the desktop app, on Linux, Windows and macOS.
# Settings an edition has no use for are skipped there, never an error.
#
# Every setting can also be set with an environment variable named DT_<KEY>,
# e.g. DT_TARGETS="1.1.1.1 Cloudflare". Environment variables win over this file.
#
# After editing by hand, check it and restart the service (as root/administrator):
#   droptrace check
#   droptrace restart

# ---- What to test ------------------------------------------------

# Internet targets to ping, comma-separated, each an IP with an optional label.
# An internet dropout is only declared when ALL of them stop answering at once.
# Use IPs rather than hostnames, so a DNS fault can't look like a dropout.
TARGETS="8.8.8.8 Google, 1.1.1.1 Cloudflare, 9.9.9.9 Quad9"

# IPv6 testing: auto (test IPv6 if this machine has a public IPv6 address), on, or off.
IPV6="auto"

# IPv6 targets, used when IPv6 testing is on. An IPv6 dropout needs ALL of them to fail.
TARGETS6="2001:4860:4860::8888 Google, 2606:4700:4700::1111 Cloudflare"

# Your router: auto (detect the default gateway), an IP address, or off.
# Pinging it is how a LAN fault is told apart from an internet fault.
GATEWAY="auto"

# How many hops along the route to ping every second, found automatically by
# traceroute (hop 1 is usually your router). 0 turns hop monitoring off.
HOP_COUNT="3"

# Network interface to test from: e.g. eth0 (Linux), en0 (macOS), or the adapter's
# name in Network Connections, like Ethernet or Wi-Fi (Windows). Empty uses the
# default route.
INTERFACE=""

# Missed pings in a row before a dropout (or a single target) is declared down.
DROP_AFTER="2"

# ---- Traceroute --------------------------------------------------

# Seconds between scheduled traceroutes. One also runs at the start and end of
# every dropout. Scheduled ones also refresh the list of hops being pinged.
TRACE_EVERY="300"

# Maximum hops per traceroute.
TRACE_MAX_HOPS="20"

# Scripts only: traceroute probe type, udp, icmp or tcp. If most hops show "*"
# even when the connection is fine, try icmp. The programs always use icmp.
TRACE_PROTOCOL="udp"

# ---- DNS and TCP checks ------------------------------------------

# Names to look up. A DNS outage is only declared when ALL lookups fail.
DNS_CHECK_NAMES="google.com, cloudflare.com"

# DNS servers to ask. "system" means this machine's own DNS servers (on Windows,
# asked directly so the DNS cache can't hide an outage). Asking public servers
# too shows whether only your usual DNS is at fault.
DNS_SERVERS="system, 1.1.1.1, 8.8.8.8"

# Seconds between DNS checks. 0 turns them off.
DNS_EVERY="30"

# host:port pairs to open a TCP connection to. These show whether real traffic
# works when pings don't (some networks deprioritise pings).
TCP_CHECKS="1.1.1.1:443, 8.8.8.8:443"

# Seconds between TCP checks. 0 turns them off.
TCP_EVERY="30"

# ---- Public IP ---------------------------------------------------

# on or off. Asks an outside service for your public IP. A change usually means
# your connection re-authenticated, which is a line drop even if pings barely blipped.
PUBLIC_IP_CHECK="on"

# Services to ask, tried in order. Each must return just the IP as plain text.
PUBLIC_IP_URLS="https://api.ipify.org, https://icanhazip.com"

# Seconds between public IP checks.
PUBLIC_IP_EVERY="300"

# ---- Degraded connection -----------------------------------------

# Packet loss % in a minute that counts as degraded. 0 turns this check off.
DEGRADED_LOSS="2"

# Average latency (ms) in a minute that counts as degraded. 0 turns this check off.
DEGRADED_LATENCY="150"

# Jitter (ms) in a minute that counts as degraded. 0 turns this check off.
DEGRADED_JITTER="50"

# ---- Web page (server edition) -----------------------------------

# Port for the report page. 0 turns the web page off.
WEB_PORT="80"

# Address to listen on. 0.0.0.0 is every address; set one IP to limit it.
# There is no login: keep this on a trusted network, never expose it to the internet.
WEB_BIND="0.0.0.0"

# on or off. Serves Prometheus metrics at http://<server>:<WEB_PORT>/metrics.
METRICS="off"

# ---- Alerts ------------------------------------------------------

# Where to send alerts. Empty turns alerts off. Works with Discord, Slack, ntfy,
# Gotify, or any service that accepts a JSON POST.
WEBHOOK_URL=""

# auto (worked out from the URL), discord, slack, ntfy, gotify or json.
WEBHOOK_FORMAT="auto"

# Which events to alert on: dropout, degraded, target, ipv6, dns, tcp, public_ip,
# route, monitor, cleanup, adapter. "all" for everything.
WEBHOOK_EVENTS="dropout, ipv6, dns, public_ip"

# ---- Logs and cleanup --------------------------------------------

# Where logs and report data go. Empty uses the standard place for this system:
#   Linux:   /var/log/droptrace           (scripts run as a user: ~/.local/state/droptrace)
#   Windows: C:\ProgramData\DropTrace\logs   (scripts run as a user: %LOCALAPPDATA%\DropTrace\logs)
#   macOS:   /Library/Logs/DropTrace       (scripts run as a user: ~/Library/Logs/DropTrace)
#   Docker:  /data
# Leave it empty if this file is shared between systems. %VARIABLES% work on Windows.
LOG_DIR=""

# Delete days older than this. 0 keeps logs forever (disk space still applies).
KEEP_DAYS="90"

# Delete the oldest days when the disk's free space drops below this. A % of the
# disk ("10%") or a size ("500M", "2G"). 0 turns this off. Today is never deleted.
DISK_MIN_FREE="10%"

# Most space the logs may use, e.g. "1G". Oldest days go first. 0 means no limit.
MAX_LOG_SIZE="0"

# Time zone for timestamps, e.g. Australia/Sydney. Empty uses the system's.
TIMEZONE=""

# ---- Updates -----------------------------------------------------

# GUI edition only: on or off. When on, the desktop app checks GitHub once a day
# for a new release and offers to install it. The service never goes online for this.
UPDATE_CHECK="off"
EOF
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
    ask "Addresses to ping (IPs, comma-separated; the scripts use the first)" "$TARGETS"; SET_PAIRS+=("TARGETS=$REPLY")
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

  if [ $IS_ROOT -eq 1 ]; then bin=$SYS_BIN conf=$SYS_CONF; else bin=$USR_BIN conf=$USR_CONF; fi

  say "Installing droptrace $DT_VERSION to $bin"
  mkdir -p "$(dirname "$bin")" || die "couldn't create $(dirname "$bin")"
  if [ "$SELF" != "$bin" ]; then
    cp "$SELF" "$bin.tmp.$$" && chmod 755 "$bin.tmp.$$" && mv "$bin.tmp.$$" "$bin" || die "couldn't install to $bin"
  fi

  mkdir -p "$(dirname "$conf")" || die "couldn't create $(dirname "$conf")"
  if [ -f "$conf" ]; then
    say "Keeping your existing config at $conf"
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
    case ${LOG_DIR##*/} in
      *droptrace*) rm -rf "$LOG_DIR" ;;
      *) rm -f "$LOG_DIR"/droptrace-*.log "$LOG_DIR"/droptrace-*.log.gz "$LOG_DIR/.droptrace.pid" ;;
    esac
    [ "$OS" = macos ] && rmdir "$(dirname "$conf")" 2>/dev/null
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
  install     Install or update. Asks questions when run with no options
                --mode service|ondemand   --yes (don't ask)   plus any setting below
  uninstall   Remove it (keeps your config and logs; add --purge to delete them)
  cleanup     Compress and prune old logs now (also happens automatically)

Settings (for run, check and install; install saves them to the config):
  --targets "IP [label], ..."   --interface NAME   --trace-every SECONDS
  --trace-max-hops N     --trace-protocol udp|icmp|tcp
  --drop-after N         --keep-days N          --log-dir PATH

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
