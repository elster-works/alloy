#!/usr/bin/env bash
# Shared by run.sh and journey.sh; source it, do not run it. It clones the
# seeded template database, builds the server from the working tree and
# starts it with the seeded storage and the web build, then stops it and
# removes the binary when the caller exits.
#
# Sets: root, bench_dir, storage, label, log, port, base_url, server_pid,
# postgres_pid, revision, web_build.

bench_usage() {
  echo "usage: $0 <label> [extra args]" >&2
  exit 2
}

label="${1:-}"
[[ "$label" =~ ^[a-z0-9][a-z0-9_-]*$ ]] || bench_usage

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
bench_dir="$root/data/bench"
storage="${BENCH_STORAGE:-$bench_dir/storage}"
log="$bench_dir/server-$label.log"
db="alloy_bench_run"

if [[ -z "${DATABASE_URL:-}" ]]; then
  echo "DATABASE_URL is not set; run inside 'nix develop'" >&2
  exit 2
fi
if [[ ! -f "$storage/seed.json" ]]; then
  echo "missing seeded storage at $storage" >&2
  echo "run: nix develop -c bash -c 'cd server && go run ./bench seed --database-url \"\$DATABASE_URL\" --name alloy_bench_seed --storage ../data/bench/storage'" >&2
  exit 2
fi
mkdir -p "$bench_dir"

# The app shell is part of the workload, and the journey needs the app.
# Build it from the working tree, so a run never measures an older bundle.
if [[ -z "${BENCH_SKIP_WEB_BUILD:-}" ]]; then
  echo "building the web app"
  if ! ( cd "$root" && pnpm build:web ) >"$bench_dir/web-build-$label.log" 2>&1; then
    echo "web build failed; see $bench_dir/web-build-$label.log" >&2
    exit 2
  fi
fi
if [[ ! -f "$root/web/dist/index.html" ]]; then
  echo "missing web build at $root/web/dist; run: pnpm build:web" >&2
  exit 2
fi

# What is being measured: the commit, whether the tree differs from it, and
# the web build (a hash over every file in it, by name).
revision="$(git -C "$root" rev-parse --short HEAD 2>/dev/null || echo unknown)"
if [[ -n "$(git -C "$root" status --porcelain 2>/dev/null)" ]]; then
  revision="$revision+changes"
fi
web_build="$(cd "$root/web/dist" && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -c1-12)"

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

echo "fresh database $db from alloy_bench_seed"
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -q -c "drop database if exists \"$db\" with (force);" >/dev/null 2>&1
if ! createdb --maintenance-db="$DATABASE_URL" -T alloy_bench_seed "$db"; then
  echo "could not clone alloy_bench_seed; run the seed command from server/bench/README.md first" >&2
  exit 2
fi

# The postmaster's pid, so the run can add up the CPU time of its backends.
# Zero (not measured) when the database is not on this machine.
postgres_pid=0
if data_directory="$(psql "$DATABASE_URL" -Atc 'show data_directory' 2>/dev/null)" && [[ -r "$data_directory/postmaster.pid" ]]; then
  postgres_pid="$(head -n 1 "$data_directory/postmaster.pid")"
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
base_url="http://127.0.0.1:$port"

env_args=(
  "DATABASE_URL=$target_url"
  "PORT=$port"
  "PUBLIC_SERVER_URL=http://localhost:$port"
  "ALLOY_STORAGE_FS_CLIPS_PATH=$storage/clips"
  "ALLOY_STORAGE_FS_THUMBNAILS_PATH=$storage/thumbnails"
  "ALLOY_STORAGE_FS_ASSETS_PATH=$storage/assets"
  "WEB_DIST_DIR=$root/web/dist"
  "ALLOY_ENV=development"
  "ALLOY_STEAMGRIDDB_API_KEY="
  "ALLOY_REQUIRE_AUTH_TO_BROWSE=false"
  "LOG_FORMAT=json"
)

build_dir=""
server_pid=""
bench_cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill -TERM "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
    server_pid=""
  fi
  if [[ -n "$build_dir" ]]; then
    rm -rf "$build_dir"
    build_dir=""
  fi
}
trap bench_cleanup EXIT INT TERM

build_dir="$(mktemp -d "${TMPDIR:-/tmp}/alloy-bench.XXXXXX")"
( cd "$root/server" && go build -o "$build_dir/alloy" ./cmd/alloy )

echo "starting server on port $port (log: $log)"
env -u ALLOY_SETUP_TOKEN "${env_args[@]}" "$build_dir/alloy" >"$log" 2>&1 &
server_pid=$!

ready=0
for _ in $(seq 1 150); do
  if ! kill -0 "$server_pid" 2>/dev/null; then
    break
  fi
  if curl -fsS --max-time 1 "$base_url/health" >/dev/null 2>&1; then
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
