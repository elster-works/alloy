#!/usr/bin/env bash
# Repo-local Postgres shared by every dev shell of this checkout. It listens
# only on a Unix socket under the shell's runtime directory, so nothing can
# collide with a system-wide Postgres. `start` reuses the running server or
# starts one; `stop` shuts it down.
set -eu

data="$DEVSHELL_ROOT/data/postgres"
# Must match PGHOST in dev-shell.nix.
run="$DEVSHELL_RUNTIME/postgres"
db=funkbild
user=postgres

# The server accepts connections on the socket.
ready() {
  pg_isready -h "$run" -U "$user" -d "$db" >/dev/null 2>&1
}

# A server from this data directory is alive, reachable or not.
running() {
  [ -s "$data/postmaster.pid" ] || return 1
  pid="$(sed -n '1p' "$data/postmaster.pid")"
  [ -n "$pid" ] || return 1
  kill -0 "$pid" >/dev/null 2>&1
}

start() {
  # The socket, lock and log are private to this user: the cluster trusts
  # every connection.
  mkdir -p "$data" "$run"
  chmod 700 "$run"

  # Serialize startup across shells. The lock is released when this script
  # exits, so nothing started below may inherit fd 9.
  exec 9>"$run/lock"
  if ! flock -w 30 9; then
    echo "Timed out waiting for Funkbild dev Postgres startup lock" >&2
    echo "If no other shell is starting, run 'funkbild-postgres stop' and try again." >&2
    exit 1
  fi

  if ready; then
    return 0
  fi
  # Alive but not answering on our socket: restart it with the current
  # options.
  if running; then
    pg_ctl -D "$data" -w stop >/dev/null
  fi

  if [ ! -s "$data/PG_VERSION" ]; then
    # Without a locale, initdb would fall back to SQL_ASCII, which counts and
    # compares bytes where a UTF-8 deployment sees characters.
    initdb -D "$data" -U "$user" --auth=trust --no-locale --encoding=UTF8 >/dev/null 9>&-
  fi

  # No TCP listener. direnv captures hook output on extra file descriptors:
  # close them for the daemon starter so Postgres cannot keep `direnv export`
  # alive.
  pg_ctl \
    -D "$data" \
    -l "$run/postgres.log" \
    -o "-c listen_addresses='' -c unix_socket_directories='$run' -c unix_socket_permissions=0700" \
    -w \
    -t 30 \
    start \
    >/dev/null \
    3>&- 4>&- 5>&- 6>&- 7>&- 8>&- 9>&-

  createdb -h "$run" -U "$user" "$db" >/dev/null 2>&1 9>&- || true
}

stop() {
  if running; then
    pg_ctl -D "$data" -w stop >/dev/null
  fi
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  *)
    echo "usage: funkbild-postgres start|stop" >&2
    exit 2
    ;;
esac
