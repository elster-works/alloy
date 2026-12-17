# Benchmark harness

Two fixed workloads against the server, and a comparison of two runs of
each:

- the **HTTP workload** measures throughput, latency, wire bytes, server and
  database CPU, and resident memory, one endpoint at a time;
- the **browser journey** drives the production web build through one
  visit in Chromium and measures requests, wire bytes, main-thread time,
  memory, and the waits a person feels: first paint, first video frame,
  seeks.

Everything runs in `nix develop`. Both workloads need the web build
(`pnpm build:web`): the app shell is part of the HTTP workload.

## Seed

From `server/`:

```sh
nix develop -c go run ./bench seed --database-url "$DATABASE_URL" --name alloy_bench_seed --storage ../data/bench/storage
```

Recreates `alloy_bench_seed`, applies the embedded migrations and inserts
deterministic rows. It runs `ANALYZE` so clones start with the same query
planner statistics, then writes `seed.json` and `sessions.json` alongside the
generated MP4, JPEG and WebP files. `data/bench/` is git-ignored.

Almost every clip shares one two-second test pattern, which keeps the seed
small. Three showcase clips lead both feed orders with production-shaped
media: a 30-second 1080p60 source at 12 Mbit/s, and the poster, poster
variants and rendition ladder that `internal/media` makes from it with the
built-in settings. Re-seed after a change to the media pipeline so the
journey plays what the pipeline now produces.

## HTTP workload

From the repository root, in the dev shell:

```sh
server/bench/run.sh baseline --duration 10s
```

The first argument is a label for the run. Each run clones `alloy_bench_seed`
to `alloy_bench_run`, builds `server/cmd/alloy` from the working tree in a temp
directory, starts it on a free port, waits for `/health`, benchmarks every
scenario, and writes `data/bench/results-<label>.json`. Flags: `--only name,name`,
`--concurrency 64`, `--warmup 2s`, `--duration 10s`, `--accept-encoding ""`.
The database and server log (`data/bench/server-<label>.log`) are kept; the
next run recreates the database.

Requests carry a browser's `Accept-Encoding` by default, so the run takes
the path real traffic takes; pass `--accept-encoding ""` to measure
identity responses. `wire B/req` is the response as sent: the encoded body
plus the status line and headers. `db cpu ms/req` is the CPU time of every
Postgres process over the scenario, so it includes work other databases on
the same instance did meanwhile; run on a quiet machine.

Scenarios that fail the one-request verify pass are reported and skipped with the failing status and body.

## Browser journey

Needs Chromium with H.264 and AAC. From the repository root, in the dev
shell:

```sh
nix shell nixpkgs#chromium -c bash -c 'CHROMIUM_PATH="$(command -v chromium)" server/bench/journey.sh baseline'
```

Without `CHROMIUM_PATH` it uses Google Chrome. The run starts the server the
same way as the HTTP workload and writes `data/bench/journey-<label>.json`.
`--runs 3` sets how many journeys the medians come from.

Each journey starts with an empty browser profile on a 25 Mbit/s link with a
40 ms round trip, and takes these steps as an anonymous visitor:

| Step          | What happens                                                       |
| ------------- | ------------------------------------------------------------------ |
| `cold_feed`   | Load `/` and wait for the first screen of thumbnails.              |
| `open_clip`   | Click the first card (a showcase clip) and watch for five seconds. |
| `scrub`       | Pause, seek to six positions, then drag the timeline end to end.   |
| `next_clip`   | Step to the next clip and watch for five seconds.                  |
| `close_clip`  | Close the viewer.                                                  |
| `warm_feed`   | Load `/` again, now with a warm HTTP cache.                        |
| `reopen_clip` | Open the first clip again.                                         |
| `scroll_feed` | Close it and scroll three screens down the feed.                   |
| `server`      | Server and database CPU time for the whole journey.                |

Every step reports the requests and kilobytes that reached the network (by
kind: document, script, style, font, image, api, media), the main-thread
time, and the heap and DOM size it leaves behind. Cache hits cost nothing
and are not counted. The timings are `first_contentful_paint_ms`,
`largest_contentful_paint_ms`, `first_screen_ready_ms` (the thumbnails in
view have loaded), `first_frame_ms` (click to the first video frame on
screen), `seek_median_ms` and `seek_max_ms` (seek to its frame on screen),
and `drag_frames_shown` (distinct frames presented during the drag: more
means the picture follows the pointer more closely).

## Compare

Run once before a change and once after it, with different labels, then:

```sh
(cd server && go run ./bench compare ../data/bench/results-baseline.json ../data/bench/results-change.json)
(cd web && node bench/journey.ts compare ../data/bench/journey-baseline.json ../data/bench/journey-change.json)
```
