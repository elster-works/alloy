# Benchmark harness

Two fixed workloads against the server, and a comparison of two runs of
each:

- the **HTTP workload** measures throughput, latency, wire bytes, server and
  database CPU, and resident memory, one endpoint at a time;
- the **browser journey** drives the production web build through one
  visit in Chromium and measures requests, wire bytes, main-thread time,
  memory, and the waits a person feels: first paint, first video frame,
  seeks.

Everything runs in `nix develop`. Both workloads build the web app from the
working tree first (the app shell is part of the HTTP workload), so a run
never measures an older bundle. `BENCH_SKIP_WEB_BUILD=1` keeps the build
that is there.

Run on a quiet machine. Requests per second, latencies and the browser
timings all move when something else uses the CPU; bytes, request counts
and CPU time per request hold up better.

## Seed

From the repository root:

```sh
nix develop -c bash -c 'cd server && go run ./bench seed --database-url "$DATABASE_URL" --name alloy_bench_seed --storage ../data/bench/storage'
```

Recreates `alloy_bench_seed`, applies the embedded migrations and inserts
deterministic rows. It runs `ANALYZE` so clones start with the same query
planner statistics, then writes `seed.json` and `sessions.json` alongside the
generated MP4, JPEG and WebP files. `data/bench/` is git-ignored.

Almost every clip shares one two-second test pattern, which keeps the seed
small. Three showcase clips lead both feed orders with production-shaped
media: a 30-second 1080p60 source at 12 Mbit/s with a long GOP, and the
poster, poster variants and rendition ladder that `internal/media` makes
from it with the built-in settings. Re-seed after a change to the media
pipeline. The journey plays whichever file the player picks and reports it
(`file`), so a pipeline change shows up only in the steps that play the
file it changed.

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
identity responses. The figures:

- `rps` and the latencies count answers that succeeded. A scenario with a
  failed request, also one during its one-request check or its warmup, is
  reported as failed with the status or error, has no figures, and makes
  the run exit non-zero. Redirects are not followed and count as failures.
- No request starts after the measured time, and those in flight run to
  their end. `rps` is over the time until the last answer.
- `wire B/req` is what the client read off its connections per answer:
  status line, headers, chunk framing and the encoded body.
- `cpu ms/req` is the server process. `db cpu ms/req` is every Postgres
  process of the instance, so it includes work other databases on the same
  instance did meanwhile. It shows `-` when the backends' times could not
  be read.

The two view scenarios use different accounts, so neither changes what
the other measures. In `view` one account views every clip once before the
warmup; every measured request is then a repeat, which the server only
looks up. `view_first` posts views that are new, the write path. It stops
when its accounts have seen every clip, has no warmup, and fails unless the
view counts of four clips went up by exactly the number of accounts that
viewed them.

## Browser journey

Needs Chromium with H.264 and AAC. From the repository root, in the dev
shell:

```sh
nix shell nixpkgs#chromium -c bash -c 'CHROMIUM_PATH="$(command -v chromium)" server/bench/journey.sh baseline'
```

Without `CHROMIUM_PATH` it uses Google Chrome. The run starts the server the
same way as the HTTP workload and writes `data/bench/journey-<label>.json`.
`--runs 5` sets how many journeys the medians come from; every sample is in
the file too.

Each journey starts with an empty browser profile on a 25 Mbit/s link with a
40 ms round trip, and takes these steps as an anonymous visitor:

| Step          | What happens                                                                                                                                          |
| ------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------- |
| `cold_feed`   | Load `/` and wait for the first screen of thumbnails.                                                                                                 |
| `open_clip`   | Click the first card (a showcase clip) and watch for five seconds.                                                                                    |
| `scrub`       | Pause, seek to six positions, then drag the timeline end to end.                                                                                      |
| `next_clip`   | Step to the next clip and watch for five seconds.                                                                                                     |
| `close_clip`  | Move the pointer out of the way and close the viewer with Escape.                                                                                     |
| `hover_card`  | Move onto the third showcase card, rest there for three seconds, leave.                                                                               |
| `warm_feed`   | Load `/` again, now with a warm HTTP cache.                                                                                                           |
| `reopen_clip` | Open the second clip again, watch for five seconds, close. It was watched and never scrubbed, so what the cache holds of it is the same in every run. |
| `scroll_feed` | Scroll six screens down the feed, the pointer at the edge of the list.                                                                                |
| `shared_link` | A second visitor with an empty profile of their own opens the first clip's address, as from a link somebody sent, and stays for five seconds.         |
| `server`      | Server and database CPU time for the journey through the feed, without the `shared_link` visit.                                                       |

What each step reports:

- `requests` and `wire_kb` (KiB), in total and by kind (document, script,
  style, font, image, api, media): what Chromium's DevTools protocol
  reports as received from the network, as the page sees it. It is not a
  packet capture. A request counts once it has received bytes, so cache
  hits that needed no revalidation are not counted. Bytes belong to the
  step in which they arrived, so a video still downloading shows up in the
  following step.
- `corrected_kb` and `unsettled_kb` say how firm `wire_kb` is. A finished
  request reports its total, and `corrected_kb` is how much that moved
  into or out of the step. `unsettled_kb` was charged by requests that
  never reported a total: canceled ones, such as a video the page let go
  of, and those open when the browser closed.
- `http_requests`, `http_media_requests` and `http_not_modified`: HTTP
  exchanges the server answered, from its access log, by the step that
  started them. The page counts one request where the browser's cache
  makes several: a revalidation, then each range of a video it lacks. Use
  these for round trips.
- `main_thread_ms`: time the renderer's main thread spent in tasks of any
  kind. `script_ms` and `layout_ms` (layout plus style) are parts of it.
- `heap_mb` after a forced garbage collection, and `dom_nodes`.
- Feed steps: `first_contentful_paint_ms`, `largest_contentful_paint_ms`
  and `first_screen_ready_ms` (the thumbnails in view have loaded).
- Clip steps: `first_frame_ms` (the click, as the page receives it, to the
  first frame of the viewer's video) and `first_frame_presented` (frames
  the video had shown by then; 1 means the timing caught the first).
  After the five seconds: `video_height`, `buffered_s`, `played_s`
  (progress since the first frame) and `file`: `source`, or the rendition,
  such as `renditions/720p`. A video that does not play fails the journey.
- `scrub`: `seek_median_ms` and `seek_max_ms` (a seek to the frame at its
  target on screen; a seek that never shows it fails the journey). For the
  drag: `drag_ms`, `drag_frames_shown` (distinct frames while the pointer
  was down), `drag_lag_s` (how far the frame on screen was from the spot
  under the pointer, averaged over the drag) and `drag_settle_ms` (release
  to the frame at the released position; zero when it was already shown).
- `hover_card`: `preview_played_s`, how far a hover preview got.
- `shared_link`: `first_contentful_paint_ms`, and the clip figures with
  `first_frame_ms` counted from the start of the navigation. No click
  starts this video, so the browser decides whether it plays: `played_s`
  may be zero, and a video that does not play does not fail the step.

Server and database CPU are measured around each journey. A figure that
could not be read in one journey is left out of it, and the median is over
the journeys that have it.

## Compare

Run once before a change and once after it, with different labels, then:

```sh
(cd server && go run ./bench compare ../data/bench/results-baseline.json ../data/bench/results-change.json)
(cd web && node bench/journey.ts compare ../data/bench/journey-baseline.json ../data/bench/journey-change.json)
```

Both refuse runs that did not measure the same thing: different seed rows
or media files, different settings, or a different browser or version of
the journey. HTTP runs also have to agree on their scenarios, in order,
because each leaves rows and warm caches behind for the next. One run may
go on with scenarios the other lacks. Each results file records the commit
(`+changes` for a modified tree) and a hash of every file of the web build
it measured.
