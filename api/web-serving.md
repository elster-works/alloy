# Serving the web app (everything outside `/api`)

How the server answers requests that are not API calls: the built web app,
its static files, the per-request `index.html` (app shell), the clip
permalink metadata for link-preview crawlers, and the headers every response
carries. Implemented in `server/internal/web` and
`server/internal/web/linkpreview`.

`<origin>` below is the configured public server URL (`PUBLIC_SERVER_URL`).
Every absolute URL the server writes into HTML is built from it with a path
starting with `/`, so a path component in `PUBLIC_SERVER_URL` is dropped.
Production requires an `https:` URL that is not a loopback host.

## 1. Mounting and route order

1. The web build directory is `WEB_DIST_DIR`, resolved against the process
   working directory. The Nix package sets it to `$out/share/alloy/web`.
   When it is empty the server serves the API only and every other path
   gets the plain-text 404 (section 6).
2. At startup the server reads `<dist>/index.html` once and keeps it in
   memory, and indexes the files under `<dist>/assets/` and the fixed
   static files. A file changed or added on disk is not seen until restart.
3. If `index.html` does not exist: in production startup fails with
   `Web build not found at <dir>; run the web build or set WEB_DIST_DIR.`;
   outside production no web routes are registered. In development the Vite
   dev server serves the app and proxies `/api`.
4. Matching order: the API routes (`/api/v1/...` and the unversioned
   aliases listed in `api/README.md`), `GET /health`, and
   `GET /.well-known/alloy` first, then
   `/assets/*`, then the fixed static files, then a catch-all that serves
   the app shell. The web routes answer only `GET` and `HEAD`. Any other
   method on a non-API path gets the plain-text 404 (section 6).

## 2. Hashed build assets: `GET|HEAD /assets/*`

These are the web build's files, not uploaded images (those are served by
the API under `/api/v1/assets/users/...` and `/api/v1/assets/games/...`).

- Looks the percent-decoded request path up among the files indexed under
  `<dist>/assets/` at startup. A path that names no regular file there,
  including one that would escape the directory, gets the plain-text 404.
  There is no fallback to the app shell under `/assets/`.
- `Cache-Control: public, max-age=31536000, immutable`. Every file here has
  a content hash in its name, and new deploys reference new names through
  `index.html`.
- No `ETag`, no `Last-Modified`, no conditional requests, no `Range`.
- `Content-Type` is chosen from the extension of the requested path (not of
  a precompressed variant):

  | Extension       | Content-Type                      |
  | --------------- | --------------------------------- |
  | `.html`         | `text/html; charset=utf-8`        |
  | `.css`          | `text/css; charset=utf-8`         |
  | `.js`, `.mjs`   | `text/javascript; charset=utf-8`  |
  | `.json`         | `application/json; charset=utf-8` |
  | `.png`          | `image/png`                       |
  | `.jpg`, `.jpeg` | `image/jpeg`                      |
  | `.svg`          | `image/svg+xml`                   |
  | `.webp`         | `image/webp`                      |
  | `.ico`          | `image/x-icon`                    |
  | `.txt`          | `text/plain; charset=utf-8`       |
  | `.woff2`        | `font/woff2`                      |
  | `.woff`         | `font/woff`                       |
  | anything else   | `application/octet-stream`        |

  `.webmanifest` is precompressible (below) but has no entry here, so it is
  served as `application/octet-stream`.

- **Precompressed variants.** For paths ending in `.css`, `.js`, `.json`,
  `.svg`, `.txt` or `.webmanifest`:
  - Always add `Vary: Accept-Encoding`, appended to any existing `Vary`,
    even when the uncompressed file is sent.
  - Parse `Accept-Encoding` as a comma list. Each entry is lower-cased and
    split at `;`. An entry with `q=0` is refused; any other `q` counts as
    accepted, and q-values do not rank. `*` is not expanded.
  - If `br` is accepted and `<file>.br` exists, send it with
    `Content-Encoding: br`. Otherwise, if `gzip` is accepted and
    `<file>.gz` exists, send that with `Content-Encoding: gzip`. Otherwise
    send the plain file.
  - `Content-Length` is the size of the file actually sent.
  - The web build writes `.br` and `.gz` only for files of at least
    1024 bytes, and only when the compressed form is smaller. `index.html`
    is never precompressed.
- `HEAD` sends the same headers without a body.
- A `.br` or `.gz` file next to a precompressible file is only a variant of
  it: a direct request for `/assets/x.js.br` gets the plain-text 404.

## 3. Fixed static files

Served from the build root (Vite copies the repository's `public/` there).
Each one answers `GET` and `HEAD` with `Cache-Control: public, max-age=86400`
(these names carry no hash), the content type from the table above, and the
same 404 rule if the file is missing.

| Request path            | File served              |
| ----------------------- | ------------------------ |
| `/logo.png`             | `logo.png`               |
| `/logo.svg`             | `logo.svg`               |
| `/apple-touch-icon.png` | `apple-touch-icon.png`   |
| `/favicon.ico`          | `logo.png` (`image/png`) |
| `/robots.txt`           | `robots.txt`             |

No other file in the build root is served directly: a request for
`/alloy-wordmark.svg` or `/index.html` gets the app shell (section 4).
`robots.txt` and `logo.svg` take the precompression path described in
section 2.

## 4. App shell: every other `GET|HEAD` path

Steps, in order:

1. A pathname that starts with `/api/` never reaches this step: an unknown
   API path gets the JSON error of section 6, never HTML, `/health` is
   the probe endpoint, and `/.well-known/alloy` is the discovery document.
   `/api` without a trailing slash and `/health/` get
   the app shell.
2. Compute the clip head (section 5). It is non-empty only for a clip
   permalink whose clip an anonymous visitor may see.
3. **Sign-in gate.** If the instance setting "require sign-in to browse" is
   on, and the pathname is not exactly one of `/login`, `/setup`,
   `/sign-up`, `/enroll`, `/recover`, `/device/authorize` (no trailing slash),
   and the clip head is empty, the user needs a session. Without one, or when
   the session user's status is not `active`, answer
   `302 Found` with `Location: /login` (no return-path parameter). This is
   why a shared permalink to a public or unlisted clip still renders, with
   its preview tags, on a gated instance, while every other page redirects.
   (`/recovery-key` is not on the list, so anonymous visitors there are
   redirected too.)
4. Headers: `Content-Type: text/html; charset=utf-8`, `Cache-Control: no-cache`.
   The confirmation page and active device sessions use
   `Cache-Control: private, no-store`. The shell checks the session cookie
   to select its policy even when browsing is public. On `HEAD` the
   response ends here, with no body and no
   `Content-Length`.
5. Build the body from the in-memory `index.html`:
   1. **Nonce.** Replace every occurrence of `__ALLOY_CSP_NONCE__` with the
      request's CSP nonce, HTML-escaped (section 7). The template uses it as
      `<script nonce="__ALLOY_CSP_NONCE__">` on the inline theme script.
      This step runs first, so clip text inserted later is never rewritten.
   2. **Head.** If the clip head is non-empty, replace the first region that
      matches `<!-- alloy:head -->` … `<!-- /alloy:head -->` (markers
      included; non-greedy, across lines) with the clip head. The default
      region in the template holds `<title>alloy</title>`, a description,
      `og:site_name`, `og:title`, `og:description`, `twitter:card`
      (`summary_large_image`), `twitter:title` and `twitter:description`.
      Replacing the whole region means crawlers never see the defaults beside
      the clip tags. With an empty head the region, markers included, stays
      as is.
   3. **Bootstrap.** Replace the first occurrence of
      `<!-- alloy:bootstrap -->` (placed just before the module script at the
      end of `<body>`) with:

      ```html
      <script nonce="NONCE">
        globalThis.__ALLOY_PUBLIC_CONFIG__ = JSON
      </script>
      ```

      `NONCE` is the same HTML-escaped nonce. `JSON` is the public auth
      config, `PublicAuthConfig` (the same object, built by the same function,
      as the body of `getPublicAuthConfig`):

      ```json
      {
        "setupRequired": false,
        "openRegistrations": true,
        "passkeyEnabled": true,
        "requireAuthToBrowse": false,
        "oidc": { "displayName": "…", "allowSignUp": true },
        "loginSplash": { "enabled": true, "blurPx": 0, "darkenOpacity": 0 },
        "accentColors": { "light": "#rrggbb", "dark": null }
      }
      ```

      `oidc` is `null` unless OIDC sign-in is enabled and usable. The JSON
      is compact, then escaped: every `<` becomes
      `\u003c`, every U+2028 becomes `\u2028`, every U+2029 becomes
      `\u2029`. Nothing else is escaped, and no HTML escaping is applied
      inside the script. Only public, non-secret values go here. The web app
      reads `globalThis.__ALLOY_PUBLIC_CONFIG__` once at boot and deletes it,
      which saves a blocking config request on first paint.

   4. Replacement text is inserted literally. `$&`-style patterns in config
      or clip text must not be interpreted.
6. Status `200`. The body is not precompressed.

## 5. Clip permalink metadata (Open Graph, Twitter, oEmbed discovery)

**Permalink pattern.** A pathname is a clip permalink when it matches
`^/games/[^/]+/clips/([^/]+)/?$`. Capture group 1 is the clip id, used
verbatim with no decoding. The game segment is not checked: any slug,
including `uncategorised`, selects the same clip. Only the path selects the
clip; the query is ignored. No other page URL (`/library/clips/{id}`,
`/u/{username}`, …) gets clip metadata.

**Which clips get tags.** The clip is loaded as an anonymous visitor would
see it: it must exist, have status `ready` and privacy `public` or
`unlisted`, and its author must not be disabled. Otherwise the head is empty
and the defaults stay. The same rule applies to the sign-in gate bypass
(section 4) and to the oEmbed endpoint. Database errors, including an id
that is not a UUID, are logged and give an empty head (never a 500).

**Tags.** Joined with `"\n    "`. Every attribute value is HTML-escaped
(`&`→`&amp;`, `<`→`&lt;`, `>`→`&gt;`, `"`→`&quot;`; the single quote is not
escaped). In order:

```html
<title>{title} | alloy</title>
<link rel="alternate" type="application/json+oembed" href="{oembedUrl}" />
<meta name="theme-color" content="{accentHex}" />
<meta property="og:site_name" content="{username} on alloy" />
<meta property="og:type" content="video.other | website" />
<meta property="og:url" content="{permalink}" />
<meta property="og:title" content="{title}" />
<meta property="og:image" content="{posterUrl}" />
<!-- only with a poster -->
<meta property="og:video" content="{videoUrl}" />
<!-- only with a video -->
<meta property="og:video:url" content="{videoUrl}" />
<!-- only with a video -->
<meta property="og:video:secure_url" content="{videoUrl}" />
<!-- only with a video whose URL starts with https: -->
<meta property="og:video:type" content="{videoType}" />
<!-- only with a video -->
<meta property="og:video:width" content="{w}" />
<!-- only with a video and a non-zero, non-null width -->
<meta property="og:video:height" content="{h}" />
<!-- only with a video and a non-zero, non-null height -->
<meta name="twitter:card" content="summary_large_image | summary" />
<meta name="twitter:title" content="{title}" />
<meta name="twitter:image" content="{posterUrl}" />
<!-- only with a poster -->
```

No description tags are emitted for clips.

- `{title}`: the clip title. In `<title>` it is HTML-escaped as well.
- `{permalink}`: canonical share URL,
  `<origin>/games/{encodeURIComponent(game slug, or "uncategorised" when the clip has no game)}/clips/{encodeURIComponent(clipId)}`.
  It may differ from the requested URL (other slug, trailing slash).
- `{oembedUrl}`: `<origin>/api/v1/oembed?url={permalink, form-urlencoded}`
  (unversioned alias: `<origin>/api/oembed?url=…`). The encoding is
  `application/x-www-form-urlencoded` (`:` → `%3A`, `/` → `%2F`).
- `{username}`: the author's username; `og:site_name` matches the oEmbed
  `provider_name`.
- `og:type`: `video.other` when a video URL exists (below), else `website`.
  A screenshot is always `website`.
- `twitter:card`: `summary_large_image` when a poster exists, else
  `summary`.
- `{accentHex}`: a stable per-game colour. Take the game name (the linked
  game's name, else the clip's free-text game name), trimmed. If it is
  non-empty, `hue = stableHash(name) mod 360`; otherwise `hue = 220`.
  `stableHash` iterates over UTF-16 code units: `h = (h*31 + unit) mod 2^32`,
  starting at 0. Convert OKLCH(L=0.7, C=0.15, hue) to sRGB hex
  (`oklchToHex` in `web/src/lib/contracts.ts`): OKLab → LMS → linear
  sRGB with Ottosson's matrices, sRGB transfer function, clamp to [0,1],
  round each channel to 0–255, then lower-case `#rrggbb`.
- `{posterUrl}`: present when the clip has a thumbnail:
  `<origin>/api/v1/clips/{clipId}/media/thumbnail?v={thumbVersion}`
  (unversioned alias: `<origin>/api/clips/{clipId}/thumbnail?v=…`). The
  full JPEG, without `w`.
- **Video URL**, emitted only for `mediaKind: video`:
  1. If a rendition has the `og` flag:
     `<origin>/api/v1/clips/{clipId}/media/renditions/{name}?v={renditionVersion}`
     (unversioned alias:
     `<origin>/api/clips/{clipId}/rendition/{name}/file.mp4?v=…`),
     with type `video/mp4` and the rendition's width and height.
  2. Otherwise the playback file, when its codec string is broadly
     decodable (first codec starts with `avc1.`, every other codec starts
     with `mp4a.40.`). The playback file is the trim cut if one exists,
     else the stored source, and the source qualifies only when its content
     type is `video/mp4` or `video/webm`. URL:
     `<origin>/api/v1/clips/{clipId}/media/source?v={sourceVersion}`
     (unversioned alias: `<origin>/api/clips/{clipId}/source/file?v=…`).
     Type is `video/mp4` for a cut, else the source content type. Width and
     height are the clip's.
  3. Otherwise there is no video: no `og:video*` tags, and `og:type` is
     `website`.

  Every `v` value is the 16-hex asset version (first 16 hex characters of
  the SHA-256 of the storage key), equal to the Clip JSON's `thumbVersion`,
  `renditions[].version` and `sourceVersion`. The `clip.published` webhook's
  `thumbnailUrl` and `videoUrl` are built by the same functions, so they
  carry the same v1 URLs.

**Anonymous reachability.** Crawlers fetch these media URLs without cookies.
The thumbnail, source and rendition media routes, `GET` of a clip's JSON,
`POST` of its view, and the oEmbed endpoint therefore stay reachable while
"require sign-in to browse" is on. The handlers still apply clip privacy.
None of them is browse-gated, on its v1 path or its unversioned alias.

## 6. 404 behaviour

- Missing files under `/assets/`, missing fixed static files, and every
  request outside `/api/` whose method no route answers (for example
  `POST /` or `POST /health`) get the plain-text 404: `404`,
  `Content-Type: text/plain; charset=UTF-8`, body `404 Not Found`.
- Under `/api/` the answer is the standard JSON error body: `404 not_found`
  for an unknown path, `405 method_not_allowed` for a known path asked with
  another method.
- Any other unknown page path gets the app shell with `200`; the web app
  renders its own not-found view. A permalink to a clip that does not exist
  or is not visible also gets `200` with the default head (or `302` to
  `/login` when the gate applies).

## 7. Headers on every response (API, media and web alike)

Applied by global middleware to every response, including the app shell,
static files, media, `/health`, errors and 404s:

- `X-Request-Id`: the inbound `X-Request-Id` when it matches
  `^[\w-]{1,64}$`, else 8 random hex characters (the first 8 of a random
  UUID).
- CORS: when `Origin` is one of `TRUSTED_ORIGINS`, send
  `Access-Control-Allow-Origin: <that origin>` and
  `Access-Control-Allow-Credentials: true`; any other origin gets neither.
  `OPTIONS` preflights from a trusted origin get
  `Access-Control-Allow-Methods: GET,HEAD,PUT,POST,DELETE,PATCH` and echo
  `Access-Control-Request-Headers` as `Access-Control-Allow-Headers`.
  Every response carries `Vary: Origin`, whether or not the request has an
  `Origin` header: public media is cacheable, so a shared cache must not
  reuse a response made without `Origin` for a trusted cross-origin request.
- Client deadlines: a request body on an operation with the default 1 MiB
  limit must arrive within 60 s of the request headers. Upload bodies (part
  uploads, image uploads) must keep making progress: at least 256 KiB every
  60 s. A client that stalls past either is answered `408` without a body
  and the connection is closed. Long responses (clip and image media, static
  files, the clips archive, the queue event stream) must be read at the same
  rate: each 256 KiB, or each event, accepted within 60 s, or the connection
  is closed; a player resumes with a `Range` request. Any other response
  must be written within 10 minutes.
- Security headers:

  | Header                              | Value         |
  | ----------------------------------- | ------------- |
  | `Content-Security-Policy`           | see below     |
  | `Referrer-Policy`                   | `same-origin` |
  | `X-Content-Type-Options`            | `nosniff`     |
  | `X-DNS-Prefetch-Control`            | `off`         |
  | `X-Download-Options`                | `noopen`      |
  | `X-Frame-Options`                   | `SAMEORIGIN`  |
  | `X-Permitted-Cross-Domain-Policies` | `none`        |
  | `X-XSS-Protection`                  | `0`           |

  `X-Powered-By` is not sent. Deliberately absent:
  `Strict-Transport-Security` (the reverse proxy's job),
  `Cross-Origin-Opener-Policy` (OAuth popups), `Cross-Origin-Resource-Policy`
  (cross-origin media embeds), `Origin-Agent-Cluster`,
  `Cross-Origin-Embedder-Policy`, `Permissions-Policy`.

  `Referrer-Policy` is `same-origin`, not `no-referrer`, because under
  `no-referrer` browsers send `Origin: null` on same-origin POSTs and the
  CSRF origin check would reject them.

- **Content-Security-Policy**, exactly (directives in this order, separated
  by `; `):

  ```
  default-src 'self'; script-src 'self' 'nonce-NONCE'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; media-src 'self' blob:; connect-src 'self'; font-src 'self'; object-src 'none'; frame-src 'none'; frame-ancestors 'self'; base-uri 'self'; form-action 'self'
  ```

  The app shell carries the policy in this form. `NONCE` is fresh for every
  shell response: 16 random bytes in standard base64 (with `+`, `/` and `=`
  padding), and the shell injects the same value (section 4). Every other
  response (API, media, static files, errors) carries the same policy
  without the `'nonce-NONCE'` source, since nothing there can use one. `img-src https:` allows OAuth avatars and SteamGridDB
  artwork.

  The shell has two narrowly scoped exceptions for native client integration.

  - The browser confirmation document at `/device/authorize` uses
    `frame-ancestors 'none'` and `X-Frame-Options: DENY`. Its `form-action`
    also allows `http://127.0.0.1:*/callback` for the server redirect.
    The sign-in redirects use `Referrer-Policy: no-referrer`.
  - For an active device session, the shell permits image previews from
    `/thumbnail/` and `/media/` and video previews from `/media/` on
    `http://127.0.0.1:*`. The native host authorizes the preview requests.
    `connect-src` stays `'self'` for every session. Uploads and exports of
    local captures run in the native client. Ordinary browser sessions
    retain the default policy.

## 8. `HEAD`

Every `GET` route also answers `HEAD` with the same status and headers and no
body: static files and build assets (with `Content-Length`), the app shell
(no `Content-Length`; the sign-in redirect still applies), and the media
routes. The server must not open the file for a `HEAD`.

## 9. Unversioned aliases of the URLs written into HTML

| Where                         | v1                                                       | Unversioned alias                                       |
| ----------------------------- | -------------------------------------------------------- | ------------------------------------------------------- |
| oEmbed discovery `<link>`     | `<origin>/api/v1/oembed?url=…`                           | `<origin>/api/oembed?url=…`                             |
| `og:image`, `twitter:image`   | `<origin>/api/v1/clips/{id}/media/thumbnail?v=…`         | `<origin>/api/clips/{id}/thumbnail?v=…`                 |
| `og:video*` (og rendition)    | `<origin>/api/v1/clips/{id}/media/renditions/{name}?v=…` | `<origin>/api/clips/{id}/rendition/{name}/file.mp4?v=…` |
| `og:video*` (source fallback) | `<origin>/api/v1/clips/{id}/media/source?v=…`            | `<origin>/api/clips/{id}/source/file?v=…`               |

The server writes only the v1 URLs into new HTML and webhook payloads. The
aliases stay served, read-only ("Unversioned aliases" in `api/README.md`),
because crawlers, chat apps and webhook receivers cached them.

Page URLs are outside `/api` and have no alias: `og:url`
(`/games/{slug}/clips/{id}`), the oEmbed `provider_url` (`/u/{username}`) and
the sign-in redirect (`/login`).
