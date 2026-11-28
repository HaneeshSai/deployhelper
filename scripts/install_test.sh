#!/usr/bin/env bash
# Tests the installer's swap decision with stand-in commands, without root.
#   bash scripts/install_test.sh
set -uo pipefail
cd "$(dirname "$0")/.."
FAILS=0
ok()   { printf '  ok   %s\n' "$1"; }
fail() { printf '  FAIL %s\n' "$1"; FAILS=$((FAILS+1)); }

# Load only the function under test from the real installer.
source_fn() { sed -n '/^ensure_swap() {/,/^}/p' scripts/install.sh; }

run_case() { # name mem_kb swap_kb free_kb [swapfile_exists] -> prints calls
  local name="$1" mem="$2" swap="$3" freekb="$4" exists="${5:-}" d calls
  d="$(mktemp -d)"; calls="$d/calls"; : > "$calls"
  printf 'MemTotal: %s kB\nSwapTotal: %s kB\n' "$mem" "$swap" > "$d/meminfo"
  : > "$d/fstab"; [ -n "$exists" ] && : > "$d/swapfile"
  for c in fallocate mkswap swapon; do
    printf '#!/bin/sh\necho "%s $*" >> %s\n[ "%s" = fallocate ] && : > "$3" \n exit 0\n' "$c" "$calls" "$c" > "$d/$c"
  done
  printf '#!/bin/sh\nprintf "Avail\\n%s\\n"\n' "$freekb" > "$d/df"
  chmod +x "$d"/fallocate "$d"/mkswap "$d"/swapon "$d"/df
  (
    export PATH="$d:$PATH" DEPLOYHELPER_TEST=1 DEPLOYHELPER_TEST_SWAP=1 SWAP=1 TEST=1
    export DEPLOYHELPER_MEMINFO="$d/meminfo" DEPLOYHELPER_FSTAB="$d/fstab" DEPLOYHELPER_SWAPFILE="$d/swapfile"
    say() { :; }; warn() { echo "warn: $*" >> "$calls"; }
    [ -n "$exists" ] || rm -f "$d/swapfile"
    eval "$(source_fn)"; ensure_swap
  ) >/dev/null 2>&1
  CASE_DIR="$d"; CASE_CALLS="$(cat "$calls")"; CASE_FSTAB="$(cat "$d/fstab")"
}

run_case "small server, no swap" 936000 0 20000000
[[ "$CASE_CALLS" == *"fallocate -l 2G"* && "$CASE_CALLS" == *mkswap* && "$CASE_CALLS" == *swapon* ]] && ok "a 936 MB server with no swap gets a 2 GB swap file" || fail "small server: $CASE_CALLS"
[[ "$CASE_FSTAB" == *"swap sw 0 0"* ]] && ok "it is added to fstab so it survives a reboot" || fail "fstab: $CASE_FSTAB"
[[ "$(stat -c %a "$CASE_DIR/swapfile" 2>/dev/null)" == 600 ]] && ok "the swap file is private (0600)" || fail "swapfile mode"

run_case "already has swap" 936000 2097148 20000000
[ -z "$CASE_CALLS" ] && ok "a server that already has swap is left alone" || fail "existing swap: $CASE_CALLS"

run_case "plenty of RAM" 4000000 0 20000000
[ -z "$CASE_CALLS" ] && ok "a 4 GB server needs no swap" || fail "big server: $CASE_CALLS"

run_case "no disk space" 936000 0 3000000
[[ "$CASE_CALLS" == *"not enough free disk"* && "$CASE_CALLS" != *swapon* ]] && ok "it refuses to fill a nearly full disk" || fail "low disk: $CASE_CALLS"

run_case "leftover file" 936000 0 20000000 yes
[[ "$CASE_CALLS" == *"leaving it alone"* && "$CASE_CALLS" != *fallocate* ]] && ok "an existing unused /swapfile is not overwritten" || fail "leftover: $CASE_CALLS"

run_case "opt out" 936000 0 20000000
d="$(mktemp -d)"; printf 'MemTotal: 936000 kB\nSwapTotal: 0 kB\n' > "$d/m"; : > "$d/calls"
printf '#!/bin/sh\necho called >> %s\n' "$d/calls" > "$d/fallocate"; chmod +x "$d/fallocate"
( export PATH="$d:$PATH" SWAP=0 TEST=1 DEPLOYHELPER_TEST_SWAP=1 DEPLOYHELPER_MEMINFO="$d/m"; say() { :; }; warn() { :; }; eval "$(source_fn)"; ensure_swap ) >/dev/null 2>&1
[ ! -s "$d/calls" ] && ok "--no-swap is respected" || fail "--no-swap ignored"

[ "$FAILS" -eq 0 ] && echo "all installer checks passed" || { echo "$FAILS check(s) failed"; exit 1; }
