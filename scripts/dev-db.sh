#!/usr/bin/env bash
# Local dev Postgres for deployhelper logins. Runs a private cluster inside
# the repo (.local/pg) as the current user: no sudo, and it never touches a
# system Postgres. Loopback only, trust auth, so DEV USE ONLY.
#
#   scripts/dev-db.sh start|stop|status
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BASE="$ROOT/.local/pg"
PGDATA="$BASE/data"
PORT="${DEPLOYHELPER_PG_PORT:-5433}"
DB_USER="deployhelper"
DB_NAME="deployhelper"

# Arch puts the server binaries on PATH; Debian/Ubuntu keep them versioned.
if ! command -v initdb >/dev/null 2>&1; then
  for d in /usr/lib/postgresql/*/bin; do [ -x "$d/initdb" ] && PATH="$d:$PATH"; done
fi
for bin in initdb pg_ctl psql createdb; do
  command -v "$bin" >/dev/null 2>&1 || { echo "missing $bin: install the PostgreSQL server package" >&2; exit 1; }
done

running() { pg_ctl -D "$PGDATA" status >/dev/null 2>&1; }

start() {
  mkdir -p "$BASE"
  if [ ! -f "$PGDATA/PG_VERSION" ]; then
    echo "==> initialising cluster in $PGDATA"
    initdb -D "$PGDATA" --username="$DB_USER" --auth=trust --encoding=UTF8 >/dev/null
    cat >> "$PGDATA/postgresql.conf" <<CONF
port = $PORT
listen_addresses = '127.0.0.1'
unix_socket_directories = ''
CONF
  fi

  if running; then
    echo "==> postgres already running on :$PORT"
  else
    echo "==> starting postgres on 127.0.0.1:$PORT"
    pg_ctl -D "$PGDATA" -l "$BASE/postgres.log" -w start >/dev/null
  fi

  if ! psql -h 127.0.0.1 -p "$PORT" -U "$DB_USER" -d postgres -tAc \
      "SELECT 1 FROM pg_database WHERE datname = '$DB_NAME'" | grep -q 1; then
    echo "==> creating database $DB_NAME"
    createdb -h 127.0.0.1 -p "$PORT" -U "$DB_USER" "$DB_NAME"
  fi

  echo "DATABASE_URL=postgres://$DB_USER@127.0.0.1:$PORT/$DB_NAME?sslmode=disable"
}

case "${1:-}" in
  start)  start ;;
  stop)   if running; then pg_ctl -D "$PGDATA" -m fast -w stop >/dev/null && echo "stopped"; else echo "not running"; fi ;;
  status) if running; then echo "running on :$PORT"; else echo "stopped"; fi ;;
  *) echo "usage: $0 start|stop|status" >&2; exit 1 ;;
esac
