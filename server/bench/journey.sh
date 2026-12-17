#!/usr/bin/env bash
# Run the browser journey end to end: clone the seeded template database,
# build and start the server from the working tree with the web build, drive
# the app in Chromium, and stop the server again. The label names the
# results file, so two runs can be compared.
set -euo pipefail

# shellcheck source=server.sh
source "$(dirname "${BASH_SOURCE[0]}")/server.sh"
shift

results="${BENCH_RESULTS:-$bench_dir/journey-$label.json}"

set +e
( cd "$root/web" && node bench/journey.ts run \
  --label "$label" \
  --base-url "$base_url" \
  --pid "$server_pid" \
  --postgres-pid "$postgres_pid" \
  --storage "$storage" \
  --server-log "$log" \
  --revision "$revision" \
  --web-build "$web_build" \
  --out "$results" \
  "$@" )
status=$?
set -e

bench_cleanup
trap - EXIT INT TERM
exit "$status"
