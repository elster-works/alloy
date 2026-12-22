#!/usr/bin/env bash
# Run the benchmark end to end: clone the seeded template database, build and
# start the server from the working tree, drive it, and stop it again. The
# label names the results file, so two runs can be compared.
set -euo pipefail

usage() {
  echo "usage: $0 <label> [extra args for 'go run ./bench run']" >&2
  exit 2
}

label="${1:-}"
[[ "$label" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || usage
shift

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
bench_dir="$root/data/bench"
storage="${BENCH_STORAGE:-$bench_dir/storage}"
results="${BENCH_RESULTS:-$bench_dir/results-$label.json}"
log="$bench_dir/server-$label.log"
db="funkbild_bench_run"

if [[ -z "${DATABASE_URL:-}" ]]; then
  echo "DATABASE_URL is not set; run inside 'nix develop'" >&2
  exit 2
fi
if [[ ! -f "$storage/seed.json" ]]; then
  echo "missing seeded storage at $storage" >&2
  echo "run: nix develop -c bash -c 'cd server && go run ./bench seed --database-url \"\$DATABASE_URL\" --name funkbild_bench_seed --storage ../data/bench/storage'" >&2
  exit 2
fi
mkdir -p "$bench_dir"

# Swap the database name in the admin URL but keep its query string, which in
# the dev shell carries the checkout-local Postgres socket path.
case "$DATABASE_URL" in
  *\?*) db_base="${DATABASE_URL%%\?*}"; db_query="?${DATABASE_URL#*\?}" ;;
  *) db_base="$DATABASE_URL"; db_query="" ;;
esac
db_prefix="${db_base%/*}"
if [[ "$db_prefix" == "$db_base" ]]; then
  echo "DATABASE_URL has no database name: $DATABASE_URL" >&2
  exit 2
fi
target_url="${db_prefix}/${db}${db_query}"

echo "fresh database $db from funkbild_bench_seed"
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -q -c "drop database if exists \"$db\" with (force);" >/dev/null
if ! createdb --maintenance-db="$DATABASE_URL" -T funkbild_bench_seed "$db"; then
  echo "could not clone funkbild_bench_seed; run the seed command from server/bench/README.md first" >&2
  exit 2
fi

find_port() {
  local port
  for _ in $(seq 1 100); do
    port=$((20000 + RANDOM % 25000))
    if ! (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
      echo "$port"
      return 0
    fi
  done
  return 1
}
port="$(find_port)"
[[ -n "$port" ]] || { echo "could not find a free port" >&2; exit 2; }

env_args=(
  "DATABASE_URL=$target_url"
  "PORT=$port"
  "PUBLIC_SERVER_URL=http://localhost:$port"
  "FUNKBILD_STORAGE_FS_CLIPS_PATH=$storage/clips"
  "FUNKBILD_STORAGE_FS_THUMBNAILS_PATH=$storage/thumbnails"
  "FUNKBILD_STORAGE_FS_ASSETS_PATH=$storage/assets"
  "FUNKBILD_ENV=development"
  "FUNKBILD_STEAMGRIDDB_API_KEY="
  "FUNKBILD_REQUIRE_AUTH_TO_BROWSE=false"
  "LOG_FORMAT=json"
)

build_dir=""
server_pid=""
cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill -TERM "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  if [[ -n "$build_dir" ]]; then
    rm -rf "$build_dir"
  fi
}
trap cleanup EXIT INT TERM

build_dir="$(mktemp -d "${TMPDIR:-/tmp}/funkbild-bench.XXXXXX")"
( cd "$root/server" && go build -o "$build_dir/funkbild" ./cmd/funkbild )

echo "starting server on port $port (log: $log)"
env -u FUNKBILD_SETUP_TOKEN "${env_args[@]}" "$build_dir/funkbild" >"$log" 2>&1 &
server_pid=$!

ready=0
for _ in $(seq 1 150); do
  if ! kill -0 "$server_pid" 2>/dev/null; then
    break
  fi
  if curl -fsS --max-time 1 "http://127.0.0.1:$port/health" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.1
done
if [[ "$ready" -ne 1 ]]; then
  echo "server did not become healthy; last log lines:" >&2
  tail -n 80 "$log" >&2 || true
  exit 1
fi

set +e
( cd "$root/server" && go run ./bench run \
  --label "$label" \
  --base-url "http://127.0.0.1:$port" \
  --pid "$server_pid" \
  --storage "$storage" \
  --out "$results" \
  "$@" )
status=$?
set -e

cleanup
trap - EXIT INT TERM
exit "$status"
