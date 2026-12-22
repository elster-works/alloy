# Environment variables

The server reads these once at startup. `internal/env` parses the
deploy-time variables and fails boot on an invalid value. `internal/config`
reads the admin-setting variables as defaults and layers saved values from
Postgres on top. Every variable is optional unless the table says otherwise.

## Deploy-time

| Variable                                   | Type                                 | Default                 | Required | Purpose                                                                                               |
| ------------------------------------------ | ------------------------------------ | ----------------------- | -------- | ----------------------------------------------------------------------------------------------------- |
| `FUNKBILD_ENV`                             | `development` or `production`        | `production`            | No       | Selects production mode, which requires an HTTPS, non-loopback `PUBLIC_SERVER_URL`.                   |
| `DATABASE_URL`                             | `postgres://` or `postgresql://` URL | none                    | Yes      | Postgres connection URL; migrations run against it at startup.                                        |
| `PUBLIC_SERVER_URL`                        | URL                                  | `http://localhost:2552` | No       | Public HTTP(S) origin. Required in production. No path, credentials, query or fragment.               |
| `PORT`                                     | integer, 1 to 65535                  | `2552`                  | No       | Port the server listens on.                                                                           |
| `WEB_DIST_DIR`                             | path                                 | empty                   | No       | Built web app to serve; empty serves the API only.                                                    |
| `TRUSTED_ORIGINS`                          | comma-separated origins              | empty                   | No       | Origins whose pages may call the API; writes need the [same site](deployment.md#trusted-origins).     |
| `FUNKBILD_TRUSTED_PROXIES`                 | comma-separated IPs or CIDRs         | empty                   | No       | Peers allowed to report the client address through `X-Forwarded-For`; unset trusts nobody.            |
| `FUNKBILD_OAUTH_AVATAR_ALLOW_PRIVATE_URLS` | boolean                              | `false`                 | No       | Disables the SSRF guard that refuses provider avatar URLs on private or loopback addresses.           |
| `FUNKBILD_STORAGE_FS_CLIPS_PATH`           | path                                 | `storage/clips`         | No       | Filesystem root for clip sources and renditions.                                                      |
| `FUNKBILD_STORAGE_FS_THUMBNAILS_PATH`      | path                                 | `storage/thumbnails`    | No       | Filesystem root for thumbnails and posters.                                                           |
| `FUNKBILD_STORAGE_FS_ASSETS_PATH`          | path                                 | `storage/assets`        | No       | Filesystem root for user and game artwork.                                                            |
| `FUNKBILD_FFMPEG_PATH`                     | path                                 | empty                   | No       | Explicit ffmpeg binary; empty tries a jellyfin-ffmpeg install, then `ffmpeg` on `PATH`.               |
| `FUNKBILD_FFPROBE_PATH`                    | path                                 | empty                   | No       | Explicit ffprobe binary; empty uses the sibling of the resolved ffmpeg, then `ffprobe` on `PATH`.     |
| `FUNKBILD_TRANSCODE_CONCURRENCY`           | integer, 1 to 16                     | `1`                     | No       | How many encodes the media queue may run at once.                                                     |
| `FUNKBILD_TRANSCODE_THREADS`               | integer, 0 to 64                     | `0`                     | No       | Software encoder threads per ffmpeg run; `0` lets ffmpeg pick.                                        |
| `FUNKBILD_STEAMGRIDDB_API_KEY`             | string                               | none                    | No       | Optional SteamGridDB key for game search, artwork and canonical names.                                |
| `FUNKBILD_ML_TIMEOUT_MS`                   | integer, 1000 to 60000               | `10000`                 | No       | How long one classification request to `funkbild-ml` may take, in milliseconds; read at startup only. |
| `FUNKBILD_SETUP_TOKEN`                     | string, at least 32 chars            | empty                   | No       | Fixed first-run setup token; empty generates one.                                                     |
| `LOG_FORMAT`                               | string                               | empty                   | No       | `json` selects one JSON object per log line; any other value logs human-readable lines.               |
| `FUNKBILD_DB_POOL_MAX`                     | integer, 1 to 1000                   | `25`                    | No       | Pool size. The server lock takes one connection more, so budget up to 26 per server by default.       |

## Admin settings

Each variable sets a default. A value saved in the admin settings wins until
an admin resets it, which hands the setting back to the variable.

### Sign-in

| Variable                          | Type    | Default | Required | Purpose                                             |
| --------------------------------- | ------- | ------- | -------- | --------------------------------------------------- |
| `FUNKBILD_OPEN_REGISTRATIONS`     | boolean | `false` | No       | Lets anyone sign up with a passkey.                 |
| `FUNKBILD_PASSKEY_ENABLED`        | boolean | `true`  | No       | Turns passkeys on for sign-up and sign-in.          |
| `FUNKBILD_REQUIRE_AUTH_TO_BROWSE` | boolean | `true`  | No       | Requires sign-in to browse browse-gated operations. |

### OpenID Connect

| Variable                           | Type                                          | Default              | Required | Purpose                                                                               |
| ---------------------------------- | --------------------------------------------- | -------------------- | -------- | ------------------------------------------------------------------------------------- |
| `FUNKBILD_OIDC_ENABLED`            | boolean                                       | `false`              | No       | Enables the provider.                                                                 |
| `FUNKBILD_OIDC_DISPLAY_NAME`       | string                                        | `SSO`                | No       | Name shown on the sign-in button.                                                     |
| `FUNKBILD_OIDC_CLIENT_ID`          | string                                        | empty                | No       | OAuth client ID.                                                                      |
| `FUNKBILD_OIDC_ISSUER_URL`         | URL                                           | empty                | No       | Issuer, or the full URL of its discovery document.                                    |
| `FUNKBILD_OIDC_AUTHORIZATION_URL`  | URL                                           | empty                | No       | Authorization endpoint when no issuer is set.                                         |
| `FUNKBILD_OIDC_TOKEN_URL`          | URL                                           | empty                | No       | Token endpoint when no issuer is set.                                                 |
| `FUNKBILD_OIDC_USERINFO_URL`       | URL                                           | empty                | No       | Userinfo endpoint when no issuer is set and userinfo is fetched.                      |
| `FUNKBILD_OIDC_SCOPES`             | comma- or space-separated list                | `openid profile`     | No       | Scopes requested at the authorization endpoint; `openid` is required.                 |
| `FUNKBILD_OIDC_ALLOW_SIGN_UP`      | boolean                                       | `false`              | No       | Creates an account on the first sign-in of an unlinked identity.                      |
| `FUNKBILD_OIDC_MANAGE_USERNAMES`   | boolean                                       | `false`              | No       | Sets linked users' usernames from the username claim on every sign-in and locks them. |
| `FUNKBILD_OIDC_MANAGE_GROUPS`      | boolean                                       | `false`              | No       | Sets linked users' permission groups from the groups claim on every sign-in.          |
| `FUNKBILD_OIDC_MANAGE_QUOTAS`      | boolean                                       | `false`              | No       | Syncs linked users' per-user storage quota override from the quota claim on sign-in.  |
| `FUNKBILD_OIDC_PKCE`               | boolean                                       | `true`               | No       | Sends a PKCE challenge.                                                               |
| `FUNKBILD_OIDC_TOKEN_AUTH_METHOD`  | `client_secret_post` or `client_secret_basic` | `client_secret_post` | No       | How the client authenticates at the token endpoint.                                   |
| `FUNKBILD_OIDC_FETCH_USERINFO`     | boolean                                       | `true`               | No       | Fetches the userinfo endpoint after the code exchange.                                |
| `FUNKBILD_OIDC_AUTH_PARAMS`        | JSON object                                   | `{}`                 | No       | Extra authorization request parameters; the variable is their only source.            |
| `FUNKBILD_OIDC_UID_CLAIM`          | string                                        | `sub`                | No       | Claim that holds the identity's unique ID.                                            |
| `FUNKBILD_OIDC_USERNAME_CLAIM`     | string                                        | `preferred_username` | No       | Claim that holds the username.                                                        |
| `FUNKBILD_OIDC_AVATAR_CLAIM`       | string                                        | `picture`            | No       | Claim that holds the avatar URL.                                                      |
| `FUNKBILD_OIDC_QUOTA_CLAIM`        | string                                        | `funkbild_quota`     | No       | Claim that holds a per-user storage quota override in GiB or `unlimited`.             |
| `FUNKBILD_OIDC_GROUPS_CLAIM`       | string                                        | `funkbild_groups`    | No       | Claim whose values name permission groups.                                            |
| `FUNKBILD_OIDC_CLIENT_SECRET`      | string                                        | none                 | No       | OAuth client secret; mutually exclusive with the `_FILE` form.                        |
| `FUNKBILD_OIDC_CLIENT_SECRET_FILE` | path                                          | none                 | No       | File whose trimmed content is the client secret.                                      |

### Appearance

| Variable                               | Type    | Default | Required | Purpose                                                                 |
| -------------------------------------- | ------- | ------- | -------- | ----------------------------------------------------------------------- |
| `FUNKBILD_LOGIN_SPLASH_ENABLED`        | boolean | `false` | No       | Shows rotating public clips on the login page instead of a dot pattern. |
| `FUNKBILD_LOGIN_SPLASH_BLUR_PX`        | number  | `24`    | No       | Blur radius of the login splash backdrop.                               |
| `FUNKBILD_LOGIN_SPLASH_DARKEN_OPACITY` | number  | `0.8`   | No       | Darkening opacity of the login splash backdrop.                         |

### Transcoding

| Variable                                   | Type                                              | Default               | Required | Purpose                                                                            |
| ------------------------------------------ | ------------------------------------------------- | --------------------- | -------- | ---------------------------------------------------------------------------------- |
| `FUNKBILD_TRANSCODE_VIDEO_CODEC`           | `h264`, `hevc` or `av1`                           | `h264`                | No       | Default video codec of every rendition tier.                                       |
| `FUNKBILD_TRANSCODE_HARDWARE_ACCELERATION` | `none`, `nvenc`, `qsv`, `vaapi` or `videotoolbox` | `none`                | No       | Hardware encoder used for renditions.                                              |
| `FUNKBILD_TRANSCODE_VAAPI_DEVICE`          | path                                              | `/dev/dri/renderD128` | No       | VAAPI render device.                                                               |
| `FUNKBILD_TRANSCODE_AUDIO_BITRATE_KBPS`    | integer                                           | `128`                 | No       | Audio bitrate of every rendition.                                                  |
| `FUNKBILD_TRANSCODE_TIERS`                 | JSON array of tiers                               | 1080p, 720p, 480p     | No       | Tiers specify `height`, `maxFps`, `maxrateKbps` and optional `codec`, `og`, `hdr`. |

Every eligible tier produces SDR. Set `"hdr": true` on a tier to also encode a
10-bit version for PQ and HLG sources. AV1 tiers use AV1 for HDR. H.264 and
HEVC tiers use HEVC Main 10. Both versions use the tier's bitrate.
The extra rendition uses additional storage and encoding time. SDR conversion
requires FFmpeg with `zscale` and `tonemap`. When HDR is first enabled, the
queue probes older clips and rebuilds the ladder for HDR sources.

### Upload limits

| Variable                                | Type    | Default    | Required | Purpose                                 |
| --------------------------------------- | ------- | ---------- | -------- | --------------------------------------- |
| `FUNKBILD_UPLOAD_SCREENSHOT_MAX_BYTES`  | integer | `52428800` | No       | Byte limit for an uploaded screenshot.  |
| `FUNKBILD_UPLOAD_SCREENSHOT_MAX_PIXELS` | integer | `64000000` | No       | Pixel limit for an uploaded screenshot. |
| `FUNKBILD_UPLOAD_AVATAR_MAX_BYTES`      | integer | `5242880`  | No       | Byte limit for an avatar upload.        |
| `FUNKBILD_UPLOAD_BANNER_MAX_BYTES`      | integer | `10485760` | No       | Byte limit for a banner upload.         |
| `FUNKBILD_UPLOAD_GAME_ASSET_MAX_BYTES`  | integer | `10485760` | No       | Byte limit for admin game artwork.      |

### Limits

| Variable                               | Type                 | Default | Required | Purpose                                                                                              |
| -------------------------------------- | -------------------- | ------- | -------- | ---------------------------------------------------------------------------------------------------- |
| `FUNKBILD_DEFAULT_STORAGE_QUOTA_BYTES` | integer              | none    | No       | Quota of all accounts, old and new, without one of their own or from a group; unset means unlimited. |
| `FUNKBILD_UPLOAD_TTL_SEC`              | integer, 60 to 86400 | `900`   | No       | How long an upload ticket stays valid after it is issued.                                            |

### Game identification

Upload-time game suggestions from a `funkbild-ml` classifier. They are on while
the setting is enabled and a URL is set. Enabled has no variable: it is on
until an admin turns it off. `FUNKBILD_ML_TIMEOUT_MS` is a deploy-time variable.

Picking a file to upload sends up to four JPEG frames of the video, or a small
copy of the screenshot, each at most 512 pixels on its longest side, to the
server and on to this classifier before the upload is posted. Whoever runs the
host in `FUNKBILD_ML_URL` receives these images.

| Variable            | Type                        | Default                                    | Required | Purpose                                                                                                                                                                               |
| ------------------- | --------------------------- | ------------------------------------------ | -------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `FUNKBILD_ML_URL`   | `http://` or `https://` URL | none                                       | No       | Base URL of the classifier, without userinfo, query or fragment.                                                                                                                      |
| `FUNKBILD_ML_MODEL` | string                      | `elster-works/funkbild-game-classifier-v1` | No       | Model the classifier is asked for: a Hugging Face repository (`owner/name`, optionally `@revision`) it downloads on first use, or the name of a bundle placed in its model directory. |

## Test-only

These are read by tests, not by the running server.

| Variable                     | Type | Default | Required | Purpose                                                                            |
| ---------------------------- | ---- | ------- | -------- | ---------------------------------------------------------------------------------- |
| `FUNKBILD_TEST_DATABASE_URL` | URL  | none    | No       | Database for `testutil`; preferred over `DATABASE_URL`. Tests skip without either. |

## Backup and restore

Keep the database and files together. The database holds accounts, access
rules, settings and storage keys. Originals, edits, renditions, thumbnails
and artwork live on disk. A database dump alone cannot recover them.

1. Record the deployed version, configuration and storage paths. Keep a
   protected copy of the secrets needed to run that version.
2. Finish active uploads, then stop every Funkbild server using the database
   and storage. Leave PostgreSQL running. Keep Funkbild stopped until both the
   database dump and file copy or snapshot are complete.
3. With PostgreSQL client tools configured for the Funkbild database, take a
   custom-format dump. Include every schema. For example,
   with `PGHOST`, `PGUSER` and `PGDATABASE` set and a new private backup
   directory as the working directory, run `pg_dump -Fc -f funkbild.dump`.
4. Copy the full trees at `FUNKBILD_STORAGE_FS_CLIPS_PATH`,
   `FUNKBILD_STORAGE_FS_THUMBNAILS_PATH` and `FUNKBILD_STORAGE_FS_ASSETS_PATH`,
   preserving relative paths and permissions. The NixOS defaults are under
   `/var/lib/funkbild/storage`. The container defaults are under `/data`.
5. Restore into an **empty, separate database** owned by the Funkbild role.
   With the same PostgreSQL connection settings and `PGUSER` set to that
   role, run `pg_restore --exit-on-error --single-transaction --no-owner
   --no-privileges --dbname=funkbild_restore funkbild.dump`. Substitute the new
   database name. Restore the three trees to separate paths writable by
   the service account.
6. Point an isolated instance at the restored database and files. Block
   outbound deliveries so queued webhooks cannot reach real recipients.
   Start the intended version, check the migration logs, sign in, and
   verify playback, thumbnails and private links as both owner and visitor.

To roll back an upgrade, stop the upgraded instance and restore the
pre-upgrade dump, files and configuration together with the old binary.
Keep the upgraded data separately. Writes since the backup will be absent
from the restored instance.
