#!/usr/bin/env bash
# Run the HTTP benchmark end to end: clone the seeded template database,
# build and start the server from the working tree, drive it, and stop it
# again. The label names the results file, so two runs can be compared.
set -euo pipefail

# shellcheck source=server.sh
source "$(dirname "${BASH_SOURCE[0]}")/server.sh"
shift

results="${BENCH_RESULTS:-$bench_dir/results-$label.json}"

set +e
( cd "$root/server" && go run ./bench run \
  --label "$label" \
  --base-url "$base_url" \
  --pid "$server_pid" \
  --postgres-pid "$postgres_pid" \
  --storage "$storage" \
  --revision "$revision" \
  --web-build "$web_build" \
  --out "$results" \
  "$@" )
status=$?
set -e

bench_cleanup
trap - EXIT INT TERM
exit "$status"
