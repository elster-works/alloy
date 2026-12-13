# Alloy HTTP API

`openapi.yaml` in this directory is the contract between the Go server
(`server/`) and every client. The server implements it; clients are written
against it. Change the spec first, then the code.

## Versioning

- Every endpoint lives under `/api/v1`. A breaking change ships as `/api/v2`
  beside it; additive changes (new endpoints, new optional fields, new enum
  values clients must tolerate) stay in v1.
- `GET /health` is the unversioned probe endpoint. It is not part of the
  spec and answers `200` with `{ "status": "ok" }`.
- `GET /.well-known/alloy` is the unversioned instance discovery document. It
  needs no authentication, allows cross-origin reads, and returns
  `{ "product": "alloy", "version": "...", "apiVersion": 1, "endpoints": { "api": "<origin>/api/v1", "web": "<origin>" } }`.
- A few URLs outside `/api/v1` stay as unversioned aliases; see
  Unversioned aliases.

## Conventions

**Resources.** Plural nouns, kebab-case path segments, `{camelCase}` path
parameters. The signed-in account is `/me`; `/users/{username}` is always
another user's public profile, so a user named "me" is not special anywhere
else.

**Methods.**

| Method   | Use                                                                             | Success                                                         |
| -------- | ------------------------------------------------------------------------------- | --------------------------------------------------------------- |
| `GET`    | Read. Never changes state.                                                      | `200`                                                           |
| `POST`   | Create a resource, or run an action: `POST /x/{id}/verb`.                       | `201` created, `200` action with a result, `204` action without |
| `PUT`    | Replace or upsert at a known URL, including singleton file uploads. Idempotent. | `200` with the resource, or `204`                               |
| `PATCH`  | Partial update. Absent fields are untouched.                                    | `200` with the resource                                         |
| `DELETE` | Remove. Idempotent where the resource allows it.                                | `204`                                                           |

No `{ "success": true }` or `{ "deleted": true }` bodies: an action with
nothing to return answers `204`.

**JSON.** `camelCase` fields. Timestamps are RFC 3339 UTC strings
(`2026-01-31T12:00:00.000Z`), never Unix numbers. Durations carry their unit
in the name (`durationMs`, `ttlSec`). IDs are opaque strings. Absent optional
values are `null` in responses rather than omitted, unless the field is
documented as optional.

**Errors.** Every non-2xx response has this body, with
`Content-Type: application/json`:

```json
{ "error": { "code": "not_found", "message": "Clip not found" } }
```

`code` is a stable `snake_case` identifier clients branch on; `message` is
English text for logs and fallbacks. `details` is optional and
code-specific. Generic codes, one per status:

| Status | Code                                                                      |
| ------ | ------------------------------------------------------------------------- |
| 400    | `bad_request`                                                             |
| 400    | `validation_failed` (`details.issues: [{ path, message }]`)               |
| 400    | `invalid_cursor`                                                          |
| 401    | `unauthorized`                                                            |
| 403    | `forbidden`                                                               |
| 404    | `not_found`                                                               |
| 405    | `method_not_allowed`                                                      |
| 409    | `conflict`                                                                |
| 410    | `gone`                                                                    |
| 413    | `payload_too_large`                                                       |
| 415    | `unsupported_media_type`                                                  |
| 416    | `range_not_satisfiable` (with `Content-Range: bytes */<size>`)            |
| 429    | `rate_limited` (with `Retry-After`)                                       |
| 500    | `internal` (message carries the request id)                               |
| 502    | `upstream_error` (an upstream service such as SteamGridDB answered badly) |
| 503    | `upstream_unavailable` (an upstream service is unreachable or refusing)   |
| 507    | `insufficient_storage`                                                    |

An operation may define more specific codes for the same status (for example
`account_banned` on 403, `account_reactivation_required` on 409,
`username_taken` on 409) whenever a client must tell the cases apart. A
condition has one code everywhere it occurs. Each operation lists its
specific codes, never the generic ones, in an operation-level map from status
to codes:

```yaml
x-error-codes:
  "409": [username_taken, account_deletion_in_progress]
```

`429 rate_limited` also answers an image upload (avatar, banner, screenshot,
game artwork) or a poster request that arrives while the server's image
workers and their queue are full; retry after `Retry-After`.

A path parameter that is not well-formed (an id that is not a UUID, for
example) is `400 validation_failed` with the parameter's name as the issue
path; `404 not_found` means a well-formed id that names nothing the caller
may see. The asset paths (`/assets/...`) and the embed route are the
exception: there a malformed segment is `404`, as for any other unknown file.
Clip media under `/clips/{clipId}/media/...` follows the rule.

Each status in the map also appears in the operation's `responses`.
`components.responses` holds one shared response per generic status
(`BadRequest`, `NotFound`, `RateLimited`, ...), each with the error body.

**Lists.** Every list is `{ "items": [...], "nextCursor": string | null }`
and takes `limit` and `cursor` query parameters. A cursor is opaque; send
back what the server returned. A list that can never page still uses
`items`, with `nextCursor` omitted from its schema, and takes no `cursor`.
Exceptions: `search` answers `{ clips, games, users }`, and
`listAdminUsers` adds `total`.

**Uploads.** A file upload sends the raw bytes as the request body with its
real `Content-Type` (`image/png`, `application/octet-stream` for clip
parts). No multipart forms, except where one request must carry several
files with metadata.

**Auth.** Session cookie (`sessionCookie` security scheme). State-changing
requests must be same-origin or come from a trusted origin (`Sec-Fetch-Site`
/ `Origin` check); there is no CSRF token. Every operation declares
`security` in one of three forms:

- `security: []` — never looks at the session.
- `security: [{}, { sessionCookie: [] }]` — the session is optional but
  changes the result (visibility, viewer state, the browse gate).
- `security: [{ sessionCookie: [] }]` — an active session is required.

Extensions on operations:

- `x-required-role: admin` — admin session required.
- `x-browse-gated: true` — public by default, but requires an active
  session while the instance setting "require sign-in to browse" is on.
- `x-rate-limit: "<n> per <window> per <key>"` — documented limits.

**Cookies.** All are `HttpOnly` unless noted and `SameSite=Lax`, with
`Secure` when the server runs in production or `PUBLIC_SERVER_URL` is
`https`. Clearing a cookie sends the same name and Path with an empty value
and `Max-Age=0`.

| Name                         | Path                         | Max-Age          | Value                                      |
| ---------------------------- | ---------------------------- | ---------------- | ------------------------------------------ |
| `alloy_session`              | `/`                          | 34560000 (400 d) | session token (32 random bytes, base64url) |
| `alloy_is_authenticated`     | `/`, not `HttpOnly`          | 34560000 (400 d) | `true`, for page JS                        |
| `alloy_account_reactivation` | `/api/v1/auth/reactivate`    | 600              | reactivation token                         |
| `alloy_oauth_state_oidc`     | `/api`                       | 600              | browser nonce of the OIDC state            |
| `alloy_oauth_pending_link`   | `/api/v1/auth/oauth/pending` | 600              | pending-link token                         |
| `alloy_setup_access`         | `/api`                       | 3600             | the setup token                            |
| `alloy_viewer`               | `/`                          | 31536000 (1 y)   | anonymous viewer id (UUID)                 |

`alloy_oauth_state_oidc` has Path `/api` so it reaches both the v1 callback
and its unversioned alias. "Set session cookies" means setting
`alloy_session` and `alloy_is_authenticated` together; "clear session
cookies" clears both and `alloy_account_reactivation`.

**Caching.** Responses are `Cache-Control: private, no-store` with
`Vary: Cookie` unless the operation documents otherwise.

**Operation ids.** `camelCase` verb-noun, unique: `listFeed`, `getClip`,
`createClip`, `updateMe`. Each operation has exactly one tag, its domain.

**Schemas.** Named in `components.schemas`, `PascalCase`. A request body
schema is named `<Operation>Request` when it is not a resource itself.

## Device sign-in

A native client starts with `GET /.well-known/alloy` to confirm
`product: "alloy"` and learn the instance's `endpoints.api` and
`endpoints.web` URLs, then checks `GET /api/v1/instance/auth` for
`setupRequired`. The client and server can have different release versions.

1. Bind an ephemeral port on IPv4 loopback. Open
   `GET /api/v1/auth/device/authorize` in the system browser with a random
   `state`, `redirect_uri=http://127.0.0.1:<port>/callback`, a fresh PKCE
   `code_challenge` and `code_challenge_method=S256`. Keep the verifier in
   the native process.
2. The browser signs in normally. On the confirmation page
   (`/device/authorize`), the user approves or declines access for the
   displayed account. The page submits a URL-encoded form to the same API
   endpoint. Only approval by that account can create a code. A decline
   returns `error=access_denied` and the original state to the validated
   callback.
3. Check the returned state before accepting a code or cancellation. Exchange
   the code within two minutes using `POST /api/v1/auth/device/token` with
   JSON `{ code, codeVerifier, redirectUri, deviceName? }`. Use the exact
   callback from step 1. Send no cookies or browser headers. The code is
   single-use and the approving session must still be active.
4. Install the returned token as the HttpOnly `alloy_session` cookie for the
   selected server. Keep it out of renderer JavaScript. The device session
   can be revoked independently in account settings. Downloads use
   `GET /api/v1/clips/{clipId}/media/download` with that session.

## Unversioned aliases

Some URLs that predate `/api/v1` are stored or embedded outside the server:
identity provider redirect URIs, link-preview caches (Discord), and sent
webhook payloads. The server keeps them as unversioned, read-only aliases
that answer exactly like the v1 operation. New responses never emit them.

| Unversioned alias                                     | v1 operation                                |
| ----------------------------------------------------- | ------------------------------------------- |
| `GET /api/auth/oauth2/callback/oidc`                  | `handleOAuthCallback` (`provider` = `oidc`) |
| `GET\|HEAD /api/assets/users/{key}`                   | `getUserAsset`                              |
| `GET\|HEAD /api/assets/games/{key}`                   | `getGameAsset`                              |
| `GET\|HEAD /api/clips/{id}/thumbnail`                 | `getClipThumbnail`                          |
| `GET\|HEAD /api/clips/{id}/source/file`               | `getClipSource`                             |
| `GET\|HEAD /api/clips/{id}/rendition/{name}/file.mp4` | `getClipRendition`                          |
| `GET /api/oembed`                                     | `getOEmbed`                                 |

The OIDC callback alias is the exception to "never emitted": it stays the
`redirect_uri` the server sends, because identity providers have it
registered. Stored asset URLs are rewritten from `/api/assets/...` to
`/api/v1/assets/...` by a database migration, so JSON always carries v1
URLs.
