#!/usr/bin/env bash
# deployhelper installer
#
#   curl -fsSL https://deployhelper.haneesh.site/install.sh | sudo bash
#
# Options (add after `bash -s --`):
#   --tools=git,caddy,node,postgres   what to install besides the agent (default: all four on a
#                                     first install, nothing on an upgrade; "none" skips)
#   --password[=PASSWORD]             set the console's owner password now (asks for it if you give no value)
#   --domain=NAME                     put the console on its own HTTPS address, e.g. devops.example.com
#                                     (asked for in a terminal if you leave it out; --no-domain skips the question)
#   --public                          listen on every network interface (needs a password; see below)
#   --no-public                       on an upgrade: go back to 127.0.0.1 only
#   --no-swap                         don't add a swap file on small servers
#   --uninstall                       remove the agent, keep your data and apps
#
# The console includes a root terminal, so it is protected by one owner password
# (stored hashed, never in the agent's settings file). Give it with --password, or
# leave it out and choose it on first visit. By default the console listens on
# 127.0.0.1 only and you reach it through an SSH tunnel; --public listens on the
# network too, and then the password is what stands between the internet and a
# root shell, so choose a long one.
#
# With a domain, the installer tells you which DNS record to add and the server's
# IP, installs Caddy if nothing else holds ports 80/443 (or reuses the Caddy you
# have, adding only one site to its Caddyfile), and serves the console at
# https://NAME with an automatic certificate. The console stays on 127.0.0.1;
# only the password stands in front of it, so a password is required.
# Tools already on the server (Node, PostgreSQL, Caddy, ...) are detected and left alone.
set -euo pipefail

BASE_URL="${DEPLOYHELPER_BASE_URL:-https://deployhelper.haneesh.site}"
PREFIX="${DEPLOYHELPER_PREFIX:-}" # tests install under a scratch directory instead of /
TEST="${DEPLOYHELPER_TEST:-0}"     # tests skip root, systemd and package installs
TOOLS=""
PUBLIC=0
NO_PUBLIC=0
SWAP=1
UNINSTALL=0
ASK_PASSWORD=0
PASSWORD="${DEPLOYHELPER_PASSWORD:-}"
DOMAIN="${DEPLOYHELPER_DOMAIN:-}"
NO_DOMAIN=0

usage() { sed -n '2,33p' "$0" 2>/dev/null | sed 's/^# \{0,1\}//'; }
say()  { printf '\033[1;32m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

for arg in "$@"; do
  case "$arg" in
    --tools=*)   TOOLS="${arg#--tools=}" ;;
    --public)    PUBLIC=1 ;;
    --no-public) NO_PUBLIC=1 ;;
    --password)  ASK_PASSWORD=1 ;;
    --password=*) PASSWORD="${arg#--password=}" ;;
    --domain=*)  DOMAIN="${arg#--domain=}" ;;
    --no-domain) NO_DOMAIN=1 ;;
    --no-swap)   SWAP=0 ;;
    --uninstall) UNINSTALL=1 ;;
    -h|--help)   usage; exit 0 ;;
    *) die "unknown option: $arg (try --help)" ;;
  esac
done

BIN="$PREFIX/usr/local/bin/deployhelperd"
WEB_DIR="$PREFIX/opt/deployhelper/web"
DATA_DIR="$PREFIX/var/lib/deployhelper"
APPS_DIR="$PREFIX/srv/deployhelper/apps"
ETC_DIR="$PREFIX/etc/deployhelper"
ENV_FILE="$ETC_DIR/agent.env"
UNIT="$PREFIX/etc/systemd/system/deployhelper-agent.service"
PORT=8099

[ "$(uname -s)" = Linux ] || die "deployhelper installs on Linux servers only"
if [ "$TEST" != 1 ]; then
  [ "$(id -u)" -eq 0 ] || die "run this as root: curl -fsSL $BASE_URL/install.sh | sudo bash"
  command -v systemctl >/dev/null 2>&1 || die "systemd is required (this server doesn't seem to use it)"
fi

# An agent that is already here is being upgraded.
UPGRADE=0
if [ -x "$BIN" ] && [ -f "$UNIT" ]; then UPGRADE=1; fi
# Keep a password-protected public console public: webhooks may be pointed straight at
# its port. One that was open with no login is closed, as before.
if [ "$UPGRADE" = 1 ] && [ "$NO_PUBLIC" != 1 ] && grep -qs '^DEPLOYHELPER_AUTH=password$' "$ENV_FILE" \
   && grep -qs '^DEPLOYHELPER_ADDR=0\.0\.0\.0:' "$ENV_FILE"; then
  PUBLIC=1
fi

# A frontend build can need close to a gigabyte, so on a small server with no
# swap it freezes the whole machine. Add a 2 GB swap file when RAM is under 2 GB.
# The paths are overridable so the decision logic can be tested without root.
ensure_swap() {
  [ "$SWAP" = 1 ] || return 0
  if [ "$TEST" = 1 ] && [ -z "${DEPLOYHELPER_TEST_SWAP:-}" ]; then return 0; fi
  local meminfo="${DEPLOYHELPER_MEMINFO:-/proc/meminfo}" swapfile="${DEPLOYHELPER_SWAPFILE:-/swapfile}"
  local fstab="${DEPLOYHELPER_FSTAB:-/etc/fstab}" dfdir="${DEPLOYHELPER_DFDIR:-/}"
  local mem_kb swap_kb free_kb
  mem_kb="$(awk '/^MemTotal:/ {print $2}' "$meminfo")"
  swap_kb="$(awk '/^SwapTotal:/ {print $2}' "$meminfo")"
  [ "${mem_kb:-0}" -lt 2000000 ] || return 0   # 2 GB or more: fine as it is
  [ "${swap_kb:-0}" -eq 0 ] || return 0        # already has swap
  if [ -e "$swapfile" ]; then warn "$swapfile exists but isn't in use; leaving it alone"; return 0; fi
  free_kb="$(df --output=avail -k "$dfdir" | tail -n 1 | tr -d ' ')"
  if [ "${free_kb:-0}" -lt 6000000 ]; then warn "not enough free disk space to add swap; long builds may freeze this server"; return 0; fi

  say "this server has little memory and no swap; adding a 2 GB swap file so builds don't freeze it"
  if ! { fallocate -l 2G "$swapfile" 2>/dev/null || dd if=/dev/zero of="$swapfile" bs=1M count=2048 status=none; }; then
    rm -f "$swapfile"; warn "could not create the swap file"; return 0
  fi
  chmod 600 "$swapfile"
  if mkswap "$swapfile" >/dev/null && swapon "$swapfile"; then
    grep -q "^$swapfile " "$fstab" 2>/dev/null || echo "$swapfile none swap sw 0 0" >> "$fstab"
  else
    rm -f "$swapfile"; warn "could not turn the swap file on"
  fi
}

sysctl_do() { [ "$TEST" = 1 ] || systemctl "$@"; }

if [ "$UNINSTALL" = 1 ]; then
  say "removing the deployhelper agent"
  # Take the console's own site out of Caddy first, or Caddy keeps pointing a domain
  # at a port nothing listens on. Your own Caddy sites are not touched.
  if [ -x "$BIN" ] && [ "$TEST" != 1 ]; then
    DEPLOYHELPER_ENV_FILE="$ENV_FILE" "$BIN" domain clear >/dev/null 2>&1 || true
  fi
  sysctl_do disable --now deployhelper-agent 2>/dev/null || true
  rm -f "$UNIT" "$BIN"
  rm -rf "$PREFIX/opt/deployhelper"
  sysctl_do daemon-reload
  say "done. Kept: $DATA_DIR (settings), $APPS_DIR (your apps), $ETC_DIR, and any tools it installed."
  exit 0
fi

case "$(uname -m)" in
  x86_64|amd64)  ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "unsupported CPU architecture: $(uname -m) (amd64 and arm64 are supported)" ;;
esac

# ---- the console's own domain (optional) ------------------------------------
# The script itself arrives through a pipe (curl | bash), so questions are asked
# on the terminal directly. No terminal (automation) means no questions.
have_tty() { ( : </dev/tty ) 2>/dev/null; }

valid_domain() { [[ "$1" =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{1,62}$ ]] && [ "${#1}" -le 253 ]; }

# dns_name is what goes in the "Name" / "Host" box of a DNS panel: the part in
# front of the zone, or @ for a bare domain (example.com, example.co.uk).
dns_name() {
  local d="$1" n
  n="$(awk -F. '{print NF}' <<<"$d")"
  case "$d" in
    *.co.*|*.com.*|*.org.*|*.net.*|*.gov.*|*.ac.*|*.edu.*) if [ "$n" -le 3 ]; then echo "@"; return; fi ;;
  esac
  if [ "$n" -le 2 ]; then echo "@"; else echo "${d%%.*}"; fi
}

server_ip() {
  if [ -n "${DEPLOYHELPER_TEST_IP:-}" ]; then echo "$DEPLOYHELPER_TEST_IP"; return; fi
  curl -fsS --max-time 4 https://api.ipify.org 2>/dev/null \
    || curl -fsS --max-time 4 https://ifconfig.me 2>/dev/null \
    || hostname -I 2>/dev/null | awk '{print $1}'
}

# resolve_domain prints the IPv4 address a name points at right now, or nothing.
resolve_domain() { { getent ahostsv4 "$1" 2>/dev/null | awk 'NR==1 {print $1}'; } || true; }

# web_holder prints the program that already listens on port 80 or 443, if any.
web_holder() {
  { ss -ltnp 2>/dev/null | awk '$4 ~ /[:.](80|443)$/' | grep -o 'users:(("[^"]*"' | head -n1 | cut -d'"' -f2; } || true
}

print_dns_help() {
  local name zone; name="$(dns_name "$DOMAIN")"
  if [ "$name" = "@" ]; then zone="$DOMAIN"; else zone="${DOMAIN#*.}"; fi
  echo
  printf '\033[1;36m  Point %s at this server\033[0m\n' "$DOMAIN"
  echo "  At the company that manages the DNS for $zone (your registrar, Cloudflare, ...), add this record:"
  echo
  echo "      Type    A"
  if [ "$name" = "@" ]; then echo "      Name    @"; else echo "      Name    $name        (if the panel wants the full name, use $DOMAIN)"; fi
  echo "      Value   $SERVER_IP        (this server's IP)"
  echo "      TTL     Auto (or 300)"
  echo
  echo "  On Cloudflare, set the record to \"DNS only\" (grey cloud) so the HTTPS certificate can be issued."
  echo "  You can add it now, while the install runs; it is checked at the end."
  echo
}

ask_domain() {
  have_tty || return 0
  local a tries=0
  printf '\nGive the console its own web address (HTTPS, protected by the password)?\n' >/dev/tty
  while [ "$tries" -lt 3 ]; do
    printf 'Domain, like devops.example.com (press Enter to skip): ' >/dev/tty
    IFS= read -r a </dev/tty || return 0
    a="$(printf '%s' "$a" | tr 'A-Z' 'a-z' | tr -d ' ')"
    [ -n "$a" ] || return 0
    if valid_domain "$a"; then DOMAIN="$a"; return 0; fi
    warn "that doesn't look like a domain name; try again, or press Enter to skip"
    tries=$((tries + 1))
  done
}

# wait_for_dns checks that the name points at this server. In a terminal it waits
# for you to add the record; without one it just notes the state and moves on,
# because Caddy keeps retrying and gets the certificate as soon as DNS is right.
wait_for_dns() {
  local got ans
  while :; do
    got="$(resolve_domain "$DOMAIN")"
    if [ -n "$got" ] && [ "$got" = "$SERVER_IP" ]; then say "DNS is set: $DOMAIN -> $got"; return 0; fi
    if [ -n "$got" ]; then DNS_NOTE="$DOMAIN points at $got, not at this server ($SERVER_IP)"; else DNS_NOTE="$DOMAIN doesn't resolve yet"; fi
    if have_tty; then
      echo; warn "$DNS_NOTE"
      print_dns_help
      echo "  (If $DOMAIN is on Cloudflare with the orange cloud on, a different address is expected: type go.)" >/dev/tty
      printf '  Press Enter to check again, or type go to continue anyway: ' >/dev/tty
      IFS= read -r ans </dev/tty || return 1
      if [ "$ans" = go ]; then return 1; fi
    else
      warn "$DNS_NOTE; continuing. Caddy keeps retrying and gets the certificate once the record exists."
      return 1
    fi
  done
}

# plan_domain decides what the domain means for this install: it checks the name,
# makes sure a password will be set (the console is about to face the internet),
# and shows the DNS record to add.
plan_domain() {
  if [ "$NO_DOMAIN" = 1 ]; then DOMAIN=""; return 0; fi
  if [ -z "$DOMAIN" ] && [ "$TEST" != 1 ] && [ "$UPGRADE" != 1 ]; then ask_domain; fi
  [ -n "$DOMAIN" ] || return 0
  DOMAIN="$(printf '%s' "$DOMAIN" | tr 'A-Z' 'a-z')"
  valid_domain "$DOMAIN" || die "'$DOMAIN' isn't a valid domain name (use something like devops.example.com)"
  # A domain puts the console on the internet, so the password is not optional.
  if [ -z "$PASSWORD" ] && [ "$ASK_PASSWORD" != 1 ]; then
    have_tty || die "a domain puts the console on the internet, so it needs a password: add --password=VALUE (or run this in a terminal and it will ask)"
    ASK_PASSWORD=1
  fi
  if [ "$PUBLIC" = 1 ]; then warn "--public isn't needed with a domain: the console stays on 127.0.0.1 and Caddy serves it over HTTPS"; PUBLIC=0; fi
  SERVER_IP="$(server_ip)"; SERVER_IP="${SERVER_IP:-YOUR_SERVER_IP}"
  print_dns_help
}

SERVER_IP=""
DNS_NOTE=""
# Checked before anything is stopped or replaced, so a refused password can't leave
# an existing agent switched off halfway through an upgrade.
if [ -n "$PASSWORD" ] && { [ "${#PASSWORD}" -lt 12 ] || [ "${#PASSWORD}" -gt 72 ]; }; then
  die "the password must be 12 to 72 characters (nothing was changed)"
fi
plan_domain

sha256() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi; }
for c in curl tar gzip; do command -v "$c" >/dev/null 2>&1 || die "$c is required but not installed"; done

TMP="$(mktemp -d)"
NEED_RESTORE=0
finish() {
  if [ "$NEED_RESTORE" = 1 ]; then
    NEED_RESTORE=0
    if restore_previous; then
      warn "the upgrade didn't finish, so the previous version was put back and started"
    else
      warn "the upgrade didn't finish and the previous version couldn't be put back; run the installer again"
    fi
  fi
  rm -rf "$TMP"
}
trap finish EXIT
fetch() { curl -fsSL --retry 3 --connect-timeout 15 "$1" -o "$2" || die "could not download $1"; }

say "downloading deployhelper for linux/$ARCH"
PKG="deployhelper-linux-$ARCH.tar.gz"
fetch "$BASE_URL/dl/SHA256SUMS" "$TMP/SHA256SUMS"
fetch "$BASE_URL/dl/$PKG" "$TMP/$PKG"
WANT="$(awk -v f="$PKG" '$2 == f {print $1}' "$TMP/SHA256SUMS")"
[ -n "$WANT" ] || die "no checksum published for $PKG"
[ "$WANT" = "$(sha256 "$TMP/$PKG")" ] || die "the download is corrupt (checksum mismatch); try again"

mkdir -p "$TMP/x"
tar -xzf "$TMP/$PKG" -C "$TMP/x"
[ -x "$TMP/x/deployhelperd" ] && [ -d "$TMP/x/web" ] || die "the download doesn't contain what was expected"
VERSION="$(cat "$TMP/x/VERSION" 2>/dev/null || echo unknown)"

write_unit() {
install -d -m 755 "$(dirname "$UNIT")"
cat > "$UNIT" <<UNITFILE
[Unit]
Description=deployhelper control-plane agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=$ENV_FILE
ExecStart=$BIN
Restart=on-failure
RestartSec=3
# If the server runs out of memory, stop a build before the agent. (Builds set
# their own score back up, so they are not protected by this.)
OOMScoreAdjust=-500
OOMPolicy=continue
# Restarting the agent must not stop what was started through it: a process manager
# such as pm2 launched from a build or from the terminal lives in the agent's group.
KillMode=process

[Install]
WantedBy=multi-user.target
UNITFILE
}

# An upgrade keeps the version it replaces until the new one has answered.
PREV=""
save_previous() {
  PREV="$TMP/previous"
  mkdir -p "$PREV"
  cp -p "$BIN" "$PREV/deployhelperd"
  if [ -f "$ENV_FILE" ]; then cp -p "$ENV_FILE" "$PREV/agent.env"; fi
  if [ -d "$WEB_DIR" ]; then cp -Rp "$WEB_DIR" "$PREV/web"; fi
}
restore_previous() {
  [ -n "$PREV" ] && [ -f "$PREV/deployhelperd" ] || return 1
  sysctl_do stop deployhelper-agent 2>/dev/null || true
  install -m 755 "$PREV/deployhelperd" "$BIN"
  if [ -f "$PREV/agent.env" ]; then cp -p "$PREV/agent.env" "$ENV_FILE"; fi
  if [ -d "$PREV/web" ]; then rm -rf "$WEB_DIR"; cp -Rp "$PREV/web" "$WEB_DIR"; fi
  sysctl_do start deployhelper-agent
}

say "installing version $VERSION"
# The unit is written before the old agent stops: an older unit would stop everything
# running under the agent with it, such as a backend started from its terminal.
write_unit
sysctl_do daemon-reload
if [ "$UPGRADE" = 1 ]; then save_previous; NEED_RESTORE=1; fi
sysctl_do stop deployhelper-agent 2>/dev/null || true # an upgrade replaces a running agent
install -d -m 755 "$(dirname "$BIN")"
install -m 755 "$TMP/x/deployhelperd" "$BIN"
rm -rf "$WEB_DIR"
install -d -m 755 "$WEB_DIR"
cp -R "$TMP/x/web/." "$WEB_DIR/"
install -d -m 700 "$DATA_DIR"
install -d -m 755 "$APPS_DIR" "$ETC_DIR"

# The agent's settings. Managed keys are rewritten on every run; anything else
# you add to this file is left alone.
set_env()   { local k="$1" v="$2"; touch "$ENV_FILE"; chmod 600 "$ENV_FILE"
              if grep -q "^$k=" "$ENV_FILE"; then sed -i "s|^$k=.*|$k=$v|" "$ENV_FILE"; else echo "$k=$v" >> "$ENV_FILE"; fi; }
# set_default keeps a value you chose; set_env always writes.
set_default() { grep -q "^$1=" "$ENV_FILE" 2>/dev/null || set_env "$1" "$2"; }
unset_env() { [ -f "$ENV_FILE" ] && sed -i "/^$1=/d" "$ENV_FILE" || true; }

# The login is the owner password (see deployhelperd passwd). It is never put in
# this file: the installer hands it to the agent, which stores only a hash.
set_env DEPLOYHELPER_AUTH password
unset_env DEPLOYHELPER_PASSWORD
set_env DEPLOYHELPER_DATA_DIR "$DATA_DIR"
set_default DEPLOYHELPER_APPS_DIR "$APPS_DIR"
set_env DEPLOYHELPER_WEB_DIR "$WEB_DIR"
set_default DEPLOYHELPER_CADDYFILE "$PREFIX/etc/caddy/Caddyfile"
unset_env DEPLOYHELPER_ALLOW_PUBLIC_NOAUTH
if [ "$PUBLIC" = 1 ]; then
  set_env DEPLOYHELPER_ADDR "0.0.0.0:$PORT"
else
  set_env DEPLOYHELPER_ADDR "127.0.0.1:$PORT"
fi

# ask_password reads the owner password twice from the terminal (not from the
# pipe the script itself came in on), without echoing it.
ask_password() {
  [ -r /dev/tty ] || die "--password needs a terminal to ask on; give it as --password=VALUE or set DEPLOYHELPER_PASSWORD"
  local a b
  while :; do
    printf 'Choose the console password (12-72 characters): ' >/dev/tty; IFS= read -rs a </dev/tty; printf '\n' >/dev/tty
    printf 'Repeat it: ' >/dev/tty;                                     IFS= read -rs b </dev/tty; printf '\n' >/dev/tty
    if [ "${#a}" -lt 12 ] || [ "${#a}" -gt 72 ]; then warn "use between 12 and 72 characters"; continue; fi
    [ "$a" = "$b" ] && break
    warn "the two passwords differ, try again"
  done
  PASSWORD="$a"
}

# apply_password stores the password (as a hash) in the agent's database.
apply_password() {
  [ -n "$PASSWORD" ] || return 0
  say "setting the console password"
  printf '%s\n' "$PASSWORD" | DEPLOYHELPER_DATA_DIR="$DATA_DIR" DEPLOYHELPER_APPS_DIR="$APPS_DIR" "$BIN" passwd --stdin \
    || die "could not set the password (it must be 12 to 72 characters)"
  PASSWORD=""
}
[ "$ASK_PASSWORD" = 1 ] && [ -z "$PASSWORD" ] && ask_password
if [ "$TEST" != 1 ]; then apply_password; fi

# An upgrade changes deployhelper only. Packages and swap belong to the first install:
# running the package manager again can upgrade libraries and restart services.
if [ "$UPGRADE" != 1 ]; then
  TOOLS="${TOOLS:-git,caddy,node,postgres}"
  ensure_swap
fi

if [ "$TEST" != 1 ] && [ -n "$TOOLS" ] && [ "$TOOLS" != none ]; then
  say "setting up the basics: $TOOLS"
  DEPLOYHELPER_DATA_DIR="$DATA_DIR" DEPLOYHELPER_APPS_DIR="$APPS_DIR" "$BIN" setup --tools "$TOOLS" \
    || warn "some tools didn't install; you can retry them from the console's System page"
fi

# Caddy is what serves the domain over HTTPS. Reuse the one that is there; install
# one only if the server has none and ports 80/443 are free. If another web server
# holds them, nothing is installed or changed: the instructions at the end show how
# to point that server at the console.
CADDY_READY=0
WEB_HOLDER=""
if [ -n "$DOMAIN" ] && [ "$TEST" != 1 ]; then
  if command -v caddy >/dev/null 2>&1; then
    CADDY_READY=1
  else
    WEB_HOLDER="$(web_holder)"
    if [ -n "$WEB_HOLDER" ]; then
      warn "ports 80/443 are already used by $WEB_HOLDER, so Caddy isn't added next to it"
    else
      say "installing Caddy, which serves $DOMAIN over HTTPS"
      DEPLOYHELPER_DATA_DIR="$DATA_DIR" DEPLOYHELPER_APPS_DIR="$APPS_DIR" "$BIN" setup --tools caddy \
        || warn "Caddy didn't install"
      if command -v caddy >/dev/null 2>&1; then CADDY_READY=1; fi
    fi
  fi
fi

if [ "$TEST" = 1 ]; then
  NEED_RESTORE=0
  say "test mode: files are under ${PREFIX:-/}; skipped systemd, packages and the health check"
  exit 0
fi

say "starting the agent"
systemctl daemon-reload
systemctl enable deployhelper-agent >/dev/null 2>&1
systemctl restart deployhelper-agent || true # the check below reports and recovers

READY=0
# /api/auth/status answers without a sign-in. (Any other API path answers 401 now
# that the console has a password, which would look like "not up".)
for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:$PORT/api/auth/status" >/dev/null 2>&1; then READY=1; break; fi
  sleep 1
done
if [ "$READY" != 1 ]; then
  journalctl -u deployhelper-agent -n 25 --no-pager >&2 || true
  die "the agent didn't come up; the log above says why"
fi
NEED_RESTORE=0

IP="${SERVER_IP:-$(server_ip)}"
IP="${IP:-YOUR_SERVER_IP}"
LOGIN_USER="${SUDO_USER:-root}"

# Put the console on its domain: the console site goes into Caddy's Caddyfile next
# to your own sites (which are not touched), Caddy validates it first, and the old
# file is kept if Caddy refuses.
DOMAIN_OK=0
if [ -n "$DOMAIN" ] && [ "$CADDY_READY" = 1 ]; then
  wait_for_dns || true
  say "putting the console on https://$DOMAIN"
  if DEPLOYHELPER_ENV_FILE="$ENV_FILE" "$BIN" domain set "$DOMAIN"; then
    DOMAIN_OK=1
  else
    warn "couldn't set up $DOMAIN in Caddy (the reason is above). The console still works through the SSH tunnel below; retry with:  sudo $BIN domain set $DOMAIN"
  fi
fi

echo
say "deployhelper $VERSION is running"
echo
CONFIGURED=0
if [ -n "$(curl -fsS "http://127.0.0.1:$PORT/api/auth/status" 2>/dev/null | grep -o '"configured":true')" ]; then CONFIGURED=1; fi
if [ "$DOMAIN_OK" = 1 ]; then
  printf '\033[1;32m  Open  https://%s\033[0m\n' "$DOMAIN"
  echo "  and sign in with the password you set. Nobody gets in without it."
  if [ -n "$DNS_NOTE" ]; then
    echo
    warn "$DNS_NOTE"
    print_dns_help
    echo "  Until that record exists the page won't load. Caddy keeps retrying and gets the HTTPS certificate"
    echo "  by itself once it does (progress: journalctl -u caddy -f). Meanwhile use the SSH tunnel below."
  else
    echo "  The first visit can take a few seconds while Caddy finishes the HTTPS certificate."
  fi
  echo
  echo "  From your own computer you can also use an SSH tunnel:"
  echo "    ssh -L $PORT:127.0.0.1:$PORT $LOGIN_USER@$IP    then  http://localhost:$PORT"
elif [ -n "$DOMAIN" ]; then
  if [ -n "$WEB_HOLDER" ]; then
    printf '\033[1;33m  %s already serves ports 80/443 on this server, so deployhelper did not add Caddy next to it.\033[0m\n' "$WEB_HOLDER"
  fi
  echo "  To put the console on https://$DOMAIN, point your existing web server at 127.0.0.1:$PORT."
  echo "  For nginx, add this server block (then get the certificate with: certbot --nginx -d $DOMAIN):"
  echo
  echo "    server {"
  echo "        listen 80;"
  echo "        server_name $DOMAIN;"
  echo "        location / {"
  echo "            proxy_pass http://127.0.0.1:$PORT;"
  echo "            proxy_http_version 1.1;"
  echo "            proxy_set_header Host \$host;"
  echo "            proxy_set_header X-Forwarded-For \$remote_addr;"
  echo "            proxy_set_header X-Forwarded-Proto \$scheme;"
  echo "            proxy_set_header Upgrade \$http_upgrade;"
  echo "            proxy_set_header Connection \"upgrade\";"
  echo "        }"
  echo "    }"
  echo
  echo "  (The terminal and live logs need the Upgrade lines. Other web servers: proxy everything to 127.0.0.1:$PORT"
  echo "  with WebSocket support and pass the visitor's address in X-Forwarded-For.)"
  echo
  echo "  Until then, use the SSH tunnel:"
  echo "    ssh -L $PORT:127.0.0.1:$PORT $LOGIN_USER@$IP    then  http://localhost:$PORT"
elif [ "$PUBLIC" = 1 ]; then
  echo "  The console is at http://$IP:$PORT"
  if [ "$CONFIGURED" = 1 ]; then
    echo "  Sign in with the password you set. It guards a root terminal, so keep it long"
    echo "  and put the console behind HTTPS before you rely on it."
  else
    printf '\033[1;33m  No password is set yet.\033[0m Anyone who opens that address first could choose one,\n'
    echo "  so the console asks for this one-time setup code:"
    echo
    echo "    $(cat "$DATA_DIR/setup-code" 2>/dev/null || echo 'see: journalctl -u deployhelper-agent | grep "setup code"')"
    echo
    echo "  Or set it right now on this server:  sudo $BIN passwd"
  fi
else
  echo "  Open the console from your own computer:"
  echo
  echo "    ssh -L $PORT:127.0.0.1:$PORT $LOGIN_USER@$IP"
  echo "    then visit  http://localhost:$PORT"
  if [ "$CONFIGURED" = 1 ]; then
    echo "  and sign in with the password you set."
  else
    echo "  and choose a password on first visit (or run:  sudo $BIN passwd)."
  fi
fi
echo
echo "  Forgot the password?  sudo $BIN passwd   (run it on the server)"
echo
echo "  Status:     systemctl status deployhelper-agent"
echo "  Logs:       journalctl -u deployhelper-agent -f"
echo "  Uninstall:  curl -fsSL $BASE_URL/install.sh | sudo bash -s -- --uninstall"
