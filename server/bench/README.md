# Benchmark harness

A fixed HTTP workload against the server, measuring throughput, latency, CPU
and resident memory, and a comparison of two runs. Everything runs in
`nix develop`.

## Seed

From `server/`:

```sh
nix develop -c go run ./bench seed --database-url "$DATABASE_URL" --name funkbild_bench_seed --storage ../data/bench/storage
```

Recreates `funkbild_bench_seed`, applies the embedded migrations and inserts
deterministic rows. It runs `ANALYZE` so clones start with the same query
planner statistics, then writes `seed.json` and `sessions.json` alongside the
generated MP4, JPEG and WebP files. `data/bench/` is git-ignored.

## Run

From the repository root, in the dev shell:

```sh
server/bench/run.sh baseline --duration 10s
```

The first argument is a label for the run. Each run clones `funkbild_bench_seed`
to `funkbild_bench_run`, builds `server/cmd/funkbild` from the working tree in a temp
directory, starts it on a free port, waits for `/health`, benchmarks every
scenario, and writes `data/bench/results-<label>.json`. Flags: `--only name,name`,
`--concurrency 64`, `--warmup 2s`, `--duration 10s`. The database and server log
(`data/bench/server-<label>.log`) are kept; the next run recreates the database.

## Compare

Run once before a change and once after it, with different labels, then:

```sh
(cd server && go run ./bench compare ../data/bench/results-baseline.json ../data/bench/results-change.json)
```

Scenarios that fail the one-request verify pass are reported and skipped with the failing status and body.
