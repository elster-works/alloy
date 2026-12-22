# Funkbild HTTP API

`openapi.yaml` in this directory is the contract between the Go server
(`server/`) and every client. The server implements it; clients are written
against it. Change the spec first, then the code.

## Versioning

- Every endpoint lives under `/api/v1`. A breaking change ships as `/api/v2`
  beside it; additive changes (new endpoints, new optional fields, new enum
  values clients must tolerate) stay in v1.
- `GET /health` is the unversioned probe endpoint. It is not part of the
  spec and answers `200` with `{ "status": "ok" }`.
- `GET /.well-known/funkbild` is the unversioned instance discovery document. It
  needs no authentication, allows cross-origin reads, and returns
  `{ "product": "funkbild", "version": "...", "apiVersion": 1, "endpoints": { "api": "<origin>/api/v1", "web": "<origin>" } }`.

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
documented as optional. A request body that is `null` itself answers
`400 validation_failed`; whether a field in it may be `null` is up to the
operation. `maxLength` counts Unicode code points, as JSON Schema defines it.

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
| 501    | `not_implemented` (the server does not offer what the request asks for)   |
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

**Auth.** Session cookie (`sessionCookie`) or `Authorization: Bearer <token>`
(`bearerAuth`, for native and CLI clients). State-changing browser
requests must be same-origin, or same-site from a trusted origin
(`Sec-Fetch-Site` / `Origin` check); there is no CSRF token. A write from a page
on another site is `403 forbidden` even from a trusted origin, and so is its
preflight. Each operation lists the credentials it accepts in `security`:

| `security`                                | Who may call                                                  |
| ----------------------------------------- | ------------------------------------------------------------- |
| `[]`                                      | Anyone. The operation ignores the session.                    |
| `[{sessionCookie: []}]`                   | A browser session. A Bearer token gets `401`.                 |
| `[{bearerAuth: []}]`                      | A device or personal API token. A browser session gets `401`. |
| `[{sessionCookie: []}, {bearerAuth: []}]` | Either. A request that carries both is judged by its token.   |

An empty object (`{}`) as the first entry also allows anonymous access.
Otherwise the account must be active, unless the operation says that it accepts
a disabled account.

Extensions on operations:

- `x-permissions` lists the permissions the caller needs. `anyOf` means one of
  them suffices, `allOf` means all are needed. Without it, `security` alone
  decides. A Bearer token holds a permission only when both the
  token and its account do. The description says so when the rule depends on
  the target, for example on who owns a clip.
- `x-browse-gated: true` marks an operation that is public by default but needs
  an active session while the instance setting "require sign-in to browse" is
  on. `x-browse-permissions` lists what that session needs, in the form of
  `x-permissions`; without it the answer is `401`.
- `x-rate-limit: "<n> per <window> per <key>"` documents a limit.

A test compares `security`, `x-permissions` and `x-browse-permissions` of every
operation with the route the server registers.

**Bearer challenges.** Every `401` of an operation that accepts `bearerAuth`
carries `WWW-Authenticate` (RFC 6750). A client decides by its `error`:

| `WWW-Authenticate`                                                        | Meaning                                                                         |
| ------------------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| `Bearer realm="funkbild"`                                                 | The request carried no token. Sign in.                                          |
| `Bearer realm="funkbild", error="invalid_token", ...`                     | The token is unknown, expired or revoked. Drop it and sign in again.            |
| `Bearer realm="funkbild", error="insufficient_scope", scope="clips:read"` | The token is live but lacks a permission. Ask for a token that has `scope` too. |

`insufficient_scope` also comes with the `403` of an operation whose
`x-permissions` the token does not meet. `scope` is absent when the account does
not hold a sufficient permission either, so a new token would not help. An
operation that accepts only the session cookie sends no challenge.

**Cookies.** All are `HttpOnly` unless noted and `SameSite=Lax`, with
`Secure` when the server runs in production or `PUBLIC_SERVER_URL` is
`https`. Clearing a cookie sends the same name and Path with an empty value
and `Max-Age=0`.

| Name                            | Path                               | Max-Age          | Value                                      |
| ------------------------------- | ---------------------------------- | ---------------- | ------------------------------------------ |
| `funkbild_session`              | `/`                                | 34560000 (400 d) | session token (32 random bytes, base64url) |
| `funkbild_is_authenticated`     | `/`, not `HttpOnly`                | 34560000 (400 d) | `true`, for page JS                        |
| `funkbild_account_reactivation` | `/api/v1/auth/reactivate`          | 600              | reactivation token                         |
| `funkbild_oauth_state_oidc`     | `/api/v1/auth/oauth/callback/oidc` | 600              | browser nonce of the OIDC state            |
| `funkbild_oauth_pending_link`   | `/api/v1/auth/oauth/pending`       | 600              | pending-link token                         |
| `funkbild_setup_access`         | `/api`                             | 3600             | SHA-256 digest of the setup token, hex     |
| `funkbild_viewer`               | `/`                                | 31536000 (1 y)   | anonymous viewer id (UUID)                 |

"Set session cookies" means setting
`funkbild_session` and `funkbild_is_authenticated` together; "clear session
cookies" clears both and `funkbild_account_reactivation`.

**Caching.** Responses are `Cache-Control: private, no-store` with
`Vary: Cookie` unless the operation documents otherwise.

**Operation ids.** `camelCase` verb-noun, unique: `listFeed`, `getClip`,
`createClip`, `updateMe`. Each operation has exactly one tag, its domain.

**Schemas.** Named in `components.schemas`, `PascalCase`. A request body
schema is named `<Operation>Request` when it is not a resource itself.

## Device sign-in & API tokens

Permissions are shared across permission groups, device sessions, and personal
API tokens. Every Bearer token's effective permissions are the intersection of
the token's granted permissions and its user's current group permissions.
Account security operations (passkeys, recovery key, linked accounts, session
and token management, self-disable/delete) always require a browser cookie
session.

A native client starts with `GET /.well-known/funkbild` to confirm
`product: "funkbild"` and learn the instance's `endpoints.api` and
`endpoints.web` URLs, then checks `GET /api/v1/instance/auth` for
`setupRequired`. The client and server can have different release versions.

1. Bind an ephemeral port on IPv4 loopback (`127.0.0.1`). Open
   `GET /api/v1/auth/device/authorize` in the system browser with a random
   `state`, `redirect_uri=http://127.0.0.1:<port>/callback`, a fresh PKCE
   `code_challenge`,
   `code_challenge_method=S256`, a space-separated `scope` of requested
   permissions (e.g. `clips:upload_draft clips:read`), and optionally
   `device_name`. Keep the verifier in the native process.
2. The browser signs in normally. On the confirmation page
   (`/device/authorize`), the user reviews the device name and requested
   permissions, toggles which permissions to grant (capped to their own
   account permissions), and approves or declines. Only approval by that
   account can create a code. A decline returns `error=access_denied` and the
   original state to the validated callback.
3. Check the returned state before accepting a code or cancellation. Exchange
   the code within two minutes using `POST /api/v1/auth/device/token` with
   JSON `{ code, codeVerifier, redirectUri, deviceName? }`. Use the exact
   callback from step 1. Send no cookies or browser headers. The code is
   single-use and the approving session must still be active. The response
   returns `{ sessionToken, permissions, expiresAt }`.
4. Send `Authorization: Bearer <token>` only to the selected server's API.
   Keep the token out of browser JavaScript. Both device tokens and personal
   API tokens (`funkbild_pat_...`, created via `POST /api/v1/me/tokens`) can
   inspect and revoke themselves through `GET` / `DELETE /api/v1/auth/token`.
   `GET /api/v1/auth/session` is for the browser: it reads only the cookie and
   answers `null` to a token.

`http://[::1]:<port>/callback` is refused with `400`. The consent page's
Content-Security-Policy has to name the callback, and a policy cannot name an
IPv6 address, so the browser would block the redirect after the user approves.
