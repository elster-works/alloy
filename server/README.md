# Funkbild server

The API server, in Go. It implements `api/openapi.yaml` (conventions in
`api/README.md`), runs the media pipeline, and serves the built web app.

## Layout

Core packages:

- `internal/httpx` — route table, error model, JSON, validation, middleware,
  rate limits and client IP resolution.
- `internal/db` — Postgres pool, migrations, and transaction and error helpers.
- `internal/auth` — tokens, sessions, cookies and request authentication.
- `internal/env` — deploy-time environment, parsed once at startup; also fills
  unset variables from `.env` outside production.
- `internal/jsonx` — JSON string encoding shared by HTTP responses and logs.
- `internal/logx` — slog handler, human-readable or one JSON object per line.
- `internal/work` — serial workers and batched session and challenge expiry.
- `internal/testutil` — per-test Postgres databases and HTTP fixtures.
- `internal/spectest` — compares registered routes and recorded responses with
  `api/openapi.yaml`.

Domain packages:

- `internal/accounts` — the signed-in user's own resources: avatar and banner,
  themes, storage usage, archive, bulk clip deletion and account deletion.
- `internal/blurhash` — encodes and validates BlurHash placeholders.
- `internal/clips` — clip reads, listings, shared metadata and mutation
  rules, media requests, and the upload queue's event hub.
- `internal/clipops` — changes to existing clips: updates, trims, re-encodes,
  deletion, views, re-announcements and queue dismissal.
- `internal/clipops/clipopstest` — stand-ins for clipops collaborators in tests.
- `internal/config` — admin-editable settings: built-in value, then the
  `FUNKBILD_*` default, then the value saved in Postgres. The OIDC auth params
  come from the environment alone.
- `internal/cursor` — opaque list cursor codec.
- `internal/games` — game catalogue resolved from SteamGridDB or authored by
  admins, including artwork storage and name lookup.
- `internal/identity` — accounts, usernames, sign-in methods and their rules,
  account state, passkeys, recovery keys, linked OIDC accounts and setup.
- `internal/imageupload` — spools, validates and re-encodes profile images and game artwork.
- `internal/media` — ffmpeg and ffprobe wrapper: probing, renditions, cuts,
  posters, thumbnails, BlurHashes, capability probes and remote image fetches.
- `internal/mediaqueue` — clip media queue worker and the claim, heartbeat,
  retry and recovery store behind it.
- `internal/ml` — client for `funkbild-ml`, the game classifier behind upload-time
  game identification: classifying frames and asking whether a model is ready.
- `internal/oidc` — OpenID Connect relying party: discovery, code exchange,
  claim validation and the guarded avatar fetch.
- `internal/profiles` — public profiles, listings, user search, blocks and the
  discovery reads that span clips, games and users.
- `internal/remoteimage` — bounded downloads for game artwork and OIDC avatars.
- `internal/storage` — filesystem object store under three roots, with a
  durable deletion ledger and quotas.
- `internal/uploads` — clip upload lifecycle: tickets, resumable parts,
  finalize, expiry worker and the in-request media edits.
- `internal/users` — public user details embedded in other domains' responses.
- `internal/web` — serves everything outside `/api`: the built web app's
  assets, static files and the app shell.
- `internal/web/linkpreview` — Open Graph, Twitter and oEmbed-discovery tags
  for clip permalinks.
- `internal/webauthn` — passkey ceremonies: registration and authentication
  options, CBOR/COSE parsing, signature verification and challenge expiry.
- `internal/webhooks` — webhook table, delivery ledger and outbox, request
  signing, and the delivery worker with retries.

HTTP handler packages (`internal/api/*`):

- `internal/api/adminapi` — admin games and runtime config, the transcoding
  capability probe, the game classifier's status, and public instance
  metadata.
- `internal/api/adminusersapi` — user administration: accounts with storage
  use, role, status and quota changes, deletion, invites and recovery links.
- `internal/api/authapi` — the sign-in surface: sessions, passkey and OIDC
  flows, recovery, passkey links and first-run setup.
- `internal/api/clipsapi` — clip operations outside the upload lifecycle,
  including the upload-queue event stream.
- `internal/api/discoveryapi` — feed and chips, search, hashtags, public game
  reads, picker and upload-time identification, profiles, user search and
  blocks.
- `internal/api/meapi` — the account half of the `me` tag: profile, themes,
  storage, self-disable and reactivation, deletion and profile assets.
- `internal/api/mediaapi` — the `media` tag: clip bytes, user and game image
  assets and the oEmbed document.
- `internal/api/passkeys` — registration shared by sign-in and account security.
- `internal/api/securityapi` — the signed-in user's sessions, passkeys,
  recovery key and linked OIDC accounts.
- `internal/api/uploadsapi` — the clip upload lifecycle: create, parts,
  complete, cancel, discard, finalize and fail.
- `internal/api/webhooksapi` — the admin webhook operations.

Composition root:

- `cmd/funkbild` — main: load the environment, build the app, run until SIGTERM.
- `internal/server` — builds every subsystem, registers the routes, and runs
  the HTTP server and background workers until shutdown.
- `migrations` — embedded SQL migrations.

Domain packages form a DAG and never import `internal/api/...` or
`internal/server`. For each handler package in `internal/api/<x>api`,
`internal/server` fills in the `API` struct and calls `Register` on it.

## Conventions

Register each route with its OpenAPI `operationId`.

```go
public := httpx.Use(a.Sessions.BrowseGate(a.Config.RequireAuthToBrowse))
r.Handle("getGame", "GET", "/games/{slug}", a.getGame, public)
```

A test compares the registered operations with `api/openapi.yaml`, so the
two cannot drift. Auth is per route, through middleware of `auth.Sessions`:

- `RequireActive()` admits any session or Bearer token of an active account.
  `RequirePerm(p)` and `RequireAnyPerm(p, q)` also ask for a permission.
- `RequireWeb()` admits only a browser session and `RequireBearer()` only a
  token. `RequireWebAny()` admits a disabled account's browser session too.
- `BrowseGate(...)` is for operations marked `x-browse-gated`.
- `Optional()` and `OptionalWeb()` mark a route that answers without a session
  but reads one with `Get`, `GetBearer` or `ReadViewer` (`GetWeb` only for
  `OptionalWeb()`). Reading a credential the route does not declare panics.

Each of them sets `httpx.Middleware.Access`, the rule it enforces. The router
combines them into `Route.Access`, and the test compares that with `security`,
`x-permissions` and `x-browse-permissions` in the spec.

Body size defaults to 1 MiB; uploads pass `httpx.MaxBody`.

**Handlers** return an error instead of writing one. Return
`httpx.NotFound()`, `httpx.Conflict("...").WithCode("username_taken")` and
so on for API errors; any other error is logged and becomes a 500. Validate
with `httpx.NewValidator` / `httpx.NewQuery` so a client sees every issue.

**JSON.** Response structs are hand-written with `json` tags matching the
spec exactly. Timestamps are `httpx.Time`. Lists are `httpx.NewPage` or
`httpx.NewItems`; a nil slice must still encode as `[]`. PATCH bodies use
`httpx.Optional[T]` to tell an absent field from `null`.

**SQL.** Write SQL directly with pgx, without an ORM or query builder. Keep
queries next to the code that runs them. Read multiple rows in one query with
`db.Collect` or `db.ForEach`. Use `db.Tx` for transactions and accept
`db.Querier` to work inside or outside one. Sessions use UTC. Quote the
`user` table name.

**Concurrency.** One process owns request handling and the media queue, so
in-process locks and rate limiters are correct. Pass `context.Context` from
the request; background work gets its context from its worker.

**Errors and logs.** Wrap with `fmt.Errorf("...: %w", err)`. Log through
`slog` with a `scope` attribute (`log.With("scope", "queue")`).

**Dependencies.** The standard library first. A new module needs a reason;
cgo is off (`CGO_ENABLED=0`) and stays off. Image work goes through ffmpeg,
which the server needs anyway, rather than a native imaging library.

**Comments** say why, not what.

## Running

Inside the Nix dev shell, from the repository root:

```sh
nix develop -c bash -c 'cd server && go run ./cmd/funkbild'
```

The server reads its environment once at startup and fails at boot on an
invalid value. Set `DATABASE_URL` to a Postgres URL. The binary defaults to
production and requires a public HTTPS origin in `PUBLIC_SERVER_URL`.
The dev shell and `pnpm dev:server` set `FUNKBILD_ENV=development` to load
unset variables from the nearest `.env`. The shell also provides Postgres
and storage paths. A SteamGridDB key enables the external catalogue.

Run one server per database and give it three distinct, dedicated local
storage directories. Before migration or recovery, Funkbild takes a Postgres
session advisory lock and exclusive filesystem locks on all three directories.
Use a direct or session-pooled database connection and a filesystem supporting
`flock`. Budget one database connection beyond the pool. If the lock session
disconnects, the server stops. See [`docs/environment.md`](../docs/environment.md)
for every variable.

## Testing

```sh
nix develop -c bash -c 'cd server && go test ./...'
nix develop -c bash -c 'cd server && env CGO_ENABLED=1 go test -race ./...'
```

`go test ./...` needs the dev Postgres, which `nix develop` starts. `-race`
needs cgo, so pass `CGO_ENABLED=1`; the dev shell sets `CGO_ENABLED=0` for
normal builds. Tests that need a database call `testutil.DB(t)`, which clones
a migrated template database per test and drops it afterwards; without a
database URL the test is skipped. Test databases are UTF-8 like a deployment's,
whatever the cluster's own encoding is (see
[`nix/README.md`](../nix/README.md#development-database-encoding) for old dev
clusters). Handler tests build a router with only their
own package's routes and drive it over HTTP with `testutil.ServeSite`.

## Migrations

The binary embeds `migrations/NNNN_descriptive_name.sql` files. Start with
`0001_baseline.sql` and add the next consecutive number for each change.
Use ordinary transactional PostgreSQL statements. The server applies all
pending files in one transaction at startup and records their names and
SHA-256 hashes in `public.funkbild_migration`. A changed, missing or newer
migration stops startup. Never edit a merged migration.

Databases from Alloy, as the project was called before the rename, are refused
before any schema changes. Use a fresh database and empty storage directories.
