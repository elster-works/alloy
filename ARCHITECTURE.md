# Alloy 1.0 architecture

Alloy targets a single self-hosted installation. One Go process serves the
SolidJS application, handles API requests and runs background jobs. Postgres
holds metadata and durable work. Three local directories hold clips,
thumbnails and assets. The optional Python classifier runs separately.

## Ownership and recovery

Startup recovery can clear temporary files and reclaim jobs left by a dead
process. Running it alongside another server could erase an active encode.
Before migrations or cleanup the server takes a Postgres advisory lock on a
dedicated connection and locks each storage directory with `flock`. A conflict
aborts startup. The server binds the HTTP port before starting workers, so
a port conflict cannot trigger cleanup. The lock connection watches for
disconnects and sends a ping every ten idle seconds. A disconnect or a ping
that fails to return within five seconds stops the server.

- Budget one connection beyond the query pool. Use a direct connection or
  session pooling. Transaction pooling can move the lock to a different
  session.
- Use distinct, non-overlapping local directories. Locks apply to the
  directory itself and cannot detect a second root nested underneath it.
- Stop the old process before starting its replacement. Upgrades have a
  downtime window. Back up and restore the
  [database and media together](server/ENVIRONMENT.md#backup-and-restore).

The 1.0 baseline requires a fresh installation. The server refuses pre-1.0
databases and leaves their contents in place. Future migrations are ordered,
transactional and append-only. A filename or checksum mismatch stops startup.
Timestamps use Postgres microsecond precision. Public JSON dates show
milliseconds, but pagination cursors retain the full sort key to avoid
skipping rows. See [migrations](server/README.md#migrations).

## Boundaries and configuration

The [OpenAPI document](api/openapi.yaml) defines the public `/api/v1` API.
The web client uses generated TypeScript declarations. Go handlers validate
requests at runtime, delegate to [domain packages](server/README.md#layout)
and keep SQL near the code that owns each operation. Route and response
tests check the contract against the running handlers.

The Go server uses the standard library for HTTP, routing, logging and
cryptography. Keeping the build free of cgo and a web framework simplifies
static packaging. The [Go module](server/go.mod) still uses pgx for Postgres
and x/text for Unicode handling. The contract tests also use YAML and JSON
Schema libraries. Media processing requires ffmpeg and ffprobe at runtime.

Serve the application at the root of its public origin. Share links point to
clip pages. Raw media URLs include the API version. Register
`https://<host>/api/v1/auth/oauth/callback/oidc` with the OIDC provider.
The unversioned API aliases are gone.

Deployment settings control the public origin, database, storage and process
environment. For settings exposed to admins, a saved Postgres value takes
precedence over the environment default, which takes precedence over the
built-in value. Reset a saved setting to follow the deployment default again.
See [environment settings](server/ENVIRONMENT.md).

## Accounts and clients

Passkeys and OIDC support interactive sign-in. Recovery keys and enrollment
links restore access. A desktop device gets its own revocable session after
browser approval. The browser shares one session read across concurrent
refreshes. A newer sign-in, sign-out or profile write invalidates an older
read so it cannot overwrite the new state.

The [WebAuthn package](server/internal/webauthn) owns challenge handling,
CBOR and COSE parsing, and the checks that bind a response to its origin and
relying party. It delegates signature verification to Go's crypto libraries.
This keeps the supported credential formats narrow and avoids an additional
authentication framework. We maintain the parser, browser interoperability
and conformance tests ourselves. Alloy requests no device attestation and
makes no trust claim about authenticator manufacturers.

Suspension is reversible. Deletion disables the account, records the request
and revokes every web and device session in one transaction, after checking
that an admin can still sign in. Once committed, deletion continues even if
the request disconnects or the server restarts. A worker checks for pending
requests at startup and every minute. It removes clips individually, then
detaches views and removes the account. A persistent storage or database
failure requires operator attention. The deletion request remains queued.

## Media and announcements

Resumable upload tickets survive interrupted transfers. Each ticket belongs
to a clip. The foreign key prevents orphaned tickets. The deletion path
captures staged storage keys before the rows disappear so the worker can
still remove the files.

Postgres tracks media work and retries. In-process workers run ffmpeg and
reconcile unfinished work on restart. Encoding fingerprints include the effective
settings and relevant source properties. The storage deletion ledger lets
the server commit database changes before retrying filesystem cleanup.
Freed space can lag behind a deletion.

A webhook delivery rechecks visibility and the author's opt-out before each
attempt. An opt-out cannot recall a message already in flight. A crash after
a receiver accepts a request can cause a repeat delivery. Generic receivers
should deduplicate by `X-Alloy-Delivery`.

## Discovery and classification

Recent uses publication order. Top uses live view counts, so a clip can move
across a cursor between page requests. Use Recent for chronological browsing.
The local game catalogue and manual entries work without credentials.
SteamGridDB adds external lookups and artwork when configured.

Postgres runs substring searches with `ILIKE`. The `pg_trgm` extension
lets GIN indexes narrow matches on clip text, game names, slugs and
usernames without a separate search service. The indexes consume disk space
and add work on writes. Short searches may still scan rows. The database
must provide `pg_trgm`. Install it ahead of startup if the migration role
cannot create the extension.

[Alloy ML](machine-learning/README.md) accepts frames and classification
options through the [entries API](machine-learning/SPEC.md). Keep this
service on a private network. The server can accept uploads while the model
is unavailable. A failed preload is logged and a later request can retry.
The disk cache persists across worker restarts. Each Gunicorn worker holds
its own ONNX sessions and unloads idle models. More workers can increase
throughput at the cost of more memory and additional cold starts.

## Packaging and verification

The [NixOS module](nix/README.md#game-classifier) pairs the classifier with
the selected server package and runs it as a dedicated service when enabled.
The server container uses the same packaged Go binary and web assets.
Container deployments manage Postgres, persistent volumes and the optional
classifier separately.

Use the Postgres-backed Go tests for transactions, recovery and API behavior,
Playwright for browser and desktop integration, and the NixOS VM for service
startup, media processing and classifier lifecycle. These checks use
controlled providers and test bundles. Verify provider registration, model
quality and hardware acceleration in the intended deployment.
