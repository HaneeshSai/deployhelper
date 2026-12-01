#!/usr/bin/env bash
# deployhelper installer
#
#   curl -fsSL https://deployhelper.haneesh.site/install.sh | sudo bash
#
# Options (add after `bash -s --`):
#   --tools=git,caddy,node,postgres   what to install besides the agent (default: all four; "none" skips)
#   --password[=PASSWORD]             set the console's owner password now (asks for it if you give no value)
#   --public                          listen on every network interface (needs a password; see below)
#   --no-swap                         don't add a swap file on small servers
#   --uninstall                       remove the agent, keep your data and apps
#
# The console includes a root terminal, so it is protected by one owner password
# (stored hashed, never in the agent's settings file). Give it with --password, or
# leave it out and choose it on first visit. By default the console listens on
# 127.0.0.1 only and you reach it through an SSH tunnel; --public listens on the
# network too, and then the password is what stands between the internet and a
# root shell, so choose a long one.
set -euo pipefail

BASE_URL="${DEPLOYHELPER_BASE_URL:-https://deployhelper.haneesh.site}"
PREFIX="${DEPLOYHELPER_PREFIX:-}" # tests install under a scratch directory instead of /
TEST="${DEPLOYHELPER_TEST:-0}"     # tests skip root, systemd and package installs
TOOLS="git,caddy,node,postgres"
PUBLIC=0
SWAP=1
UNINSTALL=0
ASK_PASSWORD=0
PASSWORD="${DEPLOYHELPER_PASSWORD:-}"

usage() { sed -n '2,20p' "$0" 2>/dev/null | sed 's/^# \{0,1\}//'; }
say()  { printf '\033[1;32m==>\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

for arg in "$@"; do
  case "$arg" in
    --tools=*)   TOOLS="${arg#--tools=}" ;;
    --public)    PUBLIC=1 ;;
    --password)  ASK_PASSWORD=1 ;;
    --password=*) PASSWORD="${arg#--password=}" ;;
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

sha256() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi; }
for c in curl tar gzip; do command -v "$c" >/dev/null 2>&1 || die "$c is required but not installed"; done

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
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

say "installing version $VERSION"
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
unset_env() { [ -f "$ENV_FILE" ] && sed -i "/^$1=/d" "$ENV_FILE" || true; }

# The login is the owner password (see deployhelperd passwd). It is never put in
# this file: the installer hands it to the agent, which stores only a hash.
set_env DEPLOYHELPER_AUTH password
unset_env DEPLOYHELPER_PASSWORD
set_env DEPLOYHELPER_DATA_DIR "$DATA_DIR"
set_env DEPLOYHELPER_APPS_DIR "$APPS_DIR"
set_env DEPLOYHELPER_WEB_DIR "$WEB_DIR"
set_env DEPLOYHELPER_CADDYFILE "$PREFIX/etc/caddy/Caddyfile"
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
    printf 'Choose the console password (8-72 characters): ' >/dev/tty; IFS= read -rs a </dev/tty; printf '\n' >/dev/tty
    printf 'Repeat it: ' >/dev/tty;                                     IFS= read -rs b </dev/tty; printf '\n' >/dev/tty
    if [ "${#a}" -lt 8 ] || [ "${#a}" -gt 72 ]; then warn "use between 8 and 72 characters"; continue; fi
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
    || die "could not set the password (it must be 8 to 72 characters)"
  PASSWORD=""
}
[ "$ASK_PASSWORD" = 1 ] && [ -z "$PASSWORD" ] && ask_password
if [ "$TEST" != 1 ]; then apply_password; fi

ensure_swap

if [ "$TEST" != 1 ] && [ -n "$TOOLS" ] && [ "$TOOLS" != none ]; then
  say "setting up the basics: $TOOLS"
  DEPLOYHELPER_DATA_DIR="$DATA_DIR" DEPLOYHELPER_APPS_DIR="$APPS_DIR" "$BIN" setup --tools "$TOOLS" \
    || warn "some tools didn't install; you can retry them from the console's System page"
fi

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

[Install]
WantedBy=multi-user.target
UNITFILE

if [ "$TEST" = 1 ]; then
  say "test mode: files are under ${PREFIX:-/}; skipped systemd, packages and the health check"
  exit 0
fi

say "starting the agent"
systemctl daemon-reload
systemctl enable deployhelper-agent >/dev/null 2>&1
systemctl restart deployhelper-agent

READY=0
for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:$PORT/api/system/info" >/dev/null 2>&1; then READY=1; break; fi
  sleep 1
done
if [ "$READY" != 1 ]; then
  journalctl -u deployhelper-agent -n 25 --no-pager >&2 || true
  die "the agent didn't come up; the log above says why"
fi

IP="$(curl -fsS --max-time 4 https://api.ipify.org 2>/dev/null || hostname -I 2>/dev/null | awk '{print $1}')"
IP="${IP:-YOUR_SERVER_IP}"
LOGIN_USER="${SUDO_USER:-root}"

echo
say "deployhelper $VERSION is running"
echo
CONFIGURED=0
if [ -n "$(curl -fsS "http://127.0.0.1:$PORT/api/auth/status" 2>/dev/null | grep -o '"configured":true')" ]; then CONFIGURED=1; fi
if [ "$PUBLIC" = 1 ]; then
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
