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

# The console password reaches the agent on stdin only: never on a command line, never in the env file.
d="$(mktemp -d)"
cat > "$d/deployhelperd" <<'FAKE'
#!/bin/sh
echo "args: $*" > "$FAKE_OUT.args"
cat > "$FAKE_OUT.stdin"
FAKE
chmod +x "$d/deployhelperd"
(
  export FAKE_OUT="$d/out"
  BIN="$d/deployhelperd" DATA_DIR="$d/data" APPS_DIR="$d/apps" PASSWORD='s3cret pass phrase' TEST=0
  say() { :; }; die() { echo "die: $*" >&2; exit 1; }
  eval "$(sed -n '/^apply_password() {/,/^}/p' scripts/install.sh)"
  apply_password
  [ -z "$PASSWORD" ] || exit 3
) >/dev/null 2>&1
rc=$?
[ "$rc" -eq 0 ] && [ "$(cat "$d/out.stdin" 2>/dev/null)" = "s3cret pass phrase" ] && ok "the password is handed to the agent on stdin" || fail "password handoff (rc=$rc, stdin=$(cat "$d/out.stdin" 2>/dev/null))"
grep -q "s3cret" "$d/out.args" && fail "the password appeared on the agent's command line" || ok "the password is not on any command line"
grep -qE '^(\s*)set_env DEPLOYHELPER_PASSWORD|DEPLOYHELPER_PASSWORD=\$PASSWORD' scripts/install.sh && fail "the installer writes the password into the env file" || ok "the password is never written to the agent's env file"

# ---- the console's own domain ----
# Load the domain helpers from the real installer. Nothing here asks a question or
# touches the network: have_tty says "no terminal" and the IP is fixed.
domain_fn() { sed -n "/^# ---- the console.s own domain/,/^SERVER_IP=\"\"\$/p" scripts/install.sh | sed '$d'; }
in_domain_env() { # runs the given shell snippet with the helpers loaded
  ( say() { :; }; warn() { echo "warn: $*" >&2; }; die() { echo "die: $*" >&2; exit 1; }
    TEST=1 NO_DOMAIN=0 DOMAIN="" PASSWORD="" ASK_PASSWORD=0 PUBLIC=0
    eval "$(domain_fn)"
    have_tty() { return 1; }; server_ip() { echo 203.0.113.10; }
    eval "$1" ) 2>&1
}

names="$(in_domain_env 'for d in devops.skaralink.com skaralink.com a.b.skaralink.com skaralink.co.in devops.skaralink.co.in example.co.uk x.example.co.uk; do printf "%s=%s " "$d" "$(dns_name $d)"; done')"
[ "$names" = "devops.skaralink.com=devops skaralink.com=@ a.b.skaralink.com=a skaralink.co.in=@ devops.skaralink.co.in=devops example.co.uk=@ x.example.co.uk=x " ] && ok "the DNS record name is worked out (subdomain label, or @ for a bare domain)" || fail "dns_name: $names"

bad=""
for d in devops.skaralink.com a.io sub.example.co.uk; do in_domain_env "valid_domain $d" >/dev/null || bad="$bad accepted-no:$d"; done
for d in Devops.com "a b.com" localhost -a.com a..com a.c "a.com;rm" 'a$(id).com'; do in_domain_env "valid_domain '$d'" >/dev/null && bad="$bad accepted:$d"; done
[ -z "$bad" ] && ok "domain names are validated (no shell characters, spaces or capitals)" || fail "valid_domain:$bad"

help="$(in_domain_env 'DOMAIN=devops.skaralink.com SERVER_IP=203.0.113.10; print_dns_help')"
[[ "$help" == *"Type    A"* && "$help" == *"Name    devops"* && "$help" == *"Value   203.0.113.10"* && "$help" == *"skaralink.com"* && "$help" == *"grey cloud"* ]] && ok "the DNS instructions show the record type, name and this server's IP" || fail "dns help: $help"

out="$(in_domain_env 'DOMAIN=devops.skaralink.com; plan_domain; echo "rc=$?"')"
[[ "$out" == *"needs a password"* && "$out" != *"rc=0"* ]] && ok "a domain without a password (and no terminal to ask on) is refused" || fail "password rule: $out"
out="$(in_domain_env 'DOMAIN=devops.skaralink.com PASSWORD="a long passphrase"; plan_domain; echo "domain=$DOMAIN ask=$ASK_PASSWORD"')"
[[ "$out" == *"domain=devops.skaralink.com ask=0"* && "$out" == *"Name    devops"* ]] && ok "with a password given, the domain is accepted and the DNS record is shown" || fail "plan with password: $out"
out="$(in_domain_env 'DOMAIN=Devops.SkaraLink.com PASSWORD="a long passphrase"; plan_domain; echo "domain=$DOMAIN"')"
[[ "$out" == *"domain=devops.skaralink.com"* ]] && ok "capitals in the domain are folded to lower case" || fail "case folding: $out"
out="$(in_domain_env 'DOMAIN="evil;reboot" PASSWORD="a long passphrase"; plan_domain; echo "rc=$?"')"
[[ "$out" == *"isn't a valid domain name"* ]] && ok "a bad domain stops the install before anything is changed" || fail "bad domain: $out"
out="$(in_domain_env 'DOMAIN=devops.skaralink.com PASSWORD="a long passphrase" PUBLIC=1; plan_domain; echo "public=$PUBLIC"')"
[[ "$out" == *"public=0"* ]] && ok "--public is dropped when a domain is given (the console stays on 127.0.0.1)" || fail "public with domain: $out"
out="$(in_domain_env 'NO_DOMAIN=1 DOMAIN=devops.skaralink.com; plan_domain; echo "domain=[$DOMAIN]"')"
[[ "$out" == *"domain=[]"* ]] && ok "--no-domain skips it" || fail "no-domain: $out"

# DNS check: right address passes; a wrong or missing one is reported (no terminal here, so it moves on).
fake="$(mktemp -d)"
printf '#!/bin/sh\necho "%s STREAM $2"\n' "203.0.113.10" > "$fake/getent"; chmod +x "$fake/getent"
out="$(PATH="$fake:$PATH" in_domain_env 'DOMAIN=devops.skaralink.com SERVER_IP=203.0.113.10; wait_for_dns && echo MATCH')"
[[ "$out" == *MATCH* ]] && ok "DNS pointing at this server is recognised" || fail "dns match: $out"
printf '#!/bin/sh\necho "198.51.100.77 STREAM $2"\n' > "$fake/getent"
out="$(PATH="$fake:$PATH" in_domain_env 'DOMAIN=devops.skaralink.com SERVER_IP=203.0.113.10; wait_for_dns || echo "NOTE=$DNS_NOTE"')"
[[ "$out" == *"points at 198.51.100.77, not at this server"* ]] && ok "DNS pointing elsewhere is reported, without blocking an unattended install" || fail "dns mismatch: $out"
printf '#!/bin/sh\nexit 2\n' > "$fake/getent"
out="$(PATH="$fake:$PATH" in_domain_env 'DOMAIN=devops.skaralink.com SERVER_IP=203.0.113.10; wait_for_dns || echo "NOTE=$DNS_NOTE"')"
[[ "$out" == *"doesn't resolve yet"* ]] && ok "a name that doesn't resolve yet is reported" || fail "dns missing: $out"

# Which program holds ports 80/443 (so Caddy isn't added next to it).
printf '#!/bin/sh\ncat <<SS\nLISTEN 0 511 0.0.0.0:80 0.0.0.0:* users:(("nginx",pid=812,fd=6))\nLISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:(("sshd",pid=700,fd=3))\nSS\n' > "$fake/ss"; chmod +x "$fake/ss"
out="$(PATH="$fake:$PATH" in_domain_env 'web_holder')"
[ "$out" = nginx ] && ok "the program already on port 80/443 is named" || fail "web_holder: $out"
printf '#!/bin/sh\necho "LISTEN 0 128 0.0.0.0:8080 0.0.0.0:* users:((\\"node\\",pid=1,fd=3))"\n' > "$fake/ss"
out="$(PATH="$fake:$PATH" in_domain_env 'web_holder')"
[ -z "$out" ] && ok "other ports (8080) don't count as a web server" || fail "web_holder other port: $out"

# The finished script must never print the password or put the domain into a command unquoted.
! grep -nE 'echo .*\$PASSWORD|printf .*\$PASSWORD' scripts/install.sh | grep -v 'apply_password\|%s\\n' >/dev/null && ok "the password is never echoed" || fail "password echoed somewhere"

[ "$FAILS" -eq 0 ] && echo "all installer checks passed" || { echo "$FAILS check(s) failed"; exit 1; }
