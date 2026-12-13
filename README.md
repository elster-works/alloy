<p align="center">
  <img src="./public/alloy-wordmark.svg" alt="Alloy" width="300" />
</p>

<hr />

The open-source, self-hosted alternative to Medal.tv. Alloy handles clip and
screenshot uploads, playback, editing, profiles, search, and
server administration through a self-hosted Go server and the web app it
serves.

Alloy is early and under active development. Expect sharp edges.
See the [1.0 architecture](ARCHITECTURE.md) for deployment constraints and recovery behavior.

### Desktop app

The [desktop recording client](https://github.com/zekurio/alloy-desktop)
is a work in progress. Approve access in your browser and revoke a device
under **Settings → Account → Sessions**. The client loads the server's web
app and adds its own recording controls and local captures to the Library.
You can also upload clips and screenshots directly in a browser.

### Server

The NixOS module is the preferred deployment path. Add Alloy to your flake
inputs:

```nix
inputs.alloy.url = "github:zekurio/alloy/vX.Y.Z";
```

Then import and configure the module:

```nix
{
  imports = [ inputs.alloy.nixosModules.default ];

  services.alloy-server = {
    enable = true;
    publicServerUrl = "https://alloy.example.com";
    openFirewall = true;
    # environmentFile = "/run/secrets/alloy.env";
  };
}
```

For SteamGridDB search, artwork and canonical game names, enable the
optional environment file above and add the following key. Local games
work without it.

```sh
ALLOY_STEAMGRIDDB_API_KEY=replace-with-your-steamgriddb-api-key
```

The module supplies PostgreSQL and filesystem storage defaults, and the server
applies its database migrations on start. Open the server in a browser to
create the admin account:

- With single sign-on configured through `ALLOY_OIDC_*`, setup offers only
  the provider and asks for no token. The first sign-in whose `alloy_role`
  claim is `admin` becomes the admin, and the server turns anyone else away.
  `ALLOY_OIDC_ROLE_CLAIM` names another claim. In Pocket ID, give a group
  such as `alloy-admins` the custom claim `alloy_role` with the value
  `admin`.
- Without it, setup asks for the setup token that the server prints to its
  log, or the value of `ALLOY_SETUP_TOKEN`, and then creates the admin with a
  username and a passkey.

People get an account in one of three ways. With `ALLOY_OPEN_REGISTRATIONS`
on, anyone can sign up with a username and a passkey. With it off, an admin
makes a one-time invite link under **Settings → Administration → Users**,
and its holder signs up the same way. With `ALLOY_OIDC_ALLOW_SIGN_UP` on,
the first single sign-on of anyone the provider lets in creates their
account.

A passkey account gets a recovery key when it is made, shown once. Someone
who loses every passkey enters their username and that key under "Lost your
passkey?" on the sign-in page, creates a new passkey, and gets a new key.
Without the key, an admin can make them a passkey link from the account's
menu. See
[`.env.example`](.env.example) for authentication, storage, and transcoding
options, and [`server/ENVIRONMENT.md`](server/ENVIRONMENT.md) for every
variable.

Sign-in, single sign-on, appearance, upload limits, and transcoding can be
set with `ALLOY_*` environment variables, through
`services.alloy-server.environment` on NixOS. Each variable is a default:
admins can change the setting under **Settings → Administration**, the saved
value applies without a restart, and resetting it returns to the variable.
Single sign-on uses one OpenID Connect provider; register
`<public URL>/api/v1/auth/oauth/callback/oidc` as its redirect URI and put
`ALLOY_OIDC_CLIENT_SECRET` in the environment file.

Upload limits default to 50 MiB and 64 megapixels for screenshots, 5 MiB for
avatars, and 10 MiB for profile banners and game artwork. Screenshot limits
also apply to edits and to queued screenshots when processing starts; the
size limit covers the stored PNG as well as the original upload.

**1.0 requires a fresh installation.** The server refuses pre-1.0 databases.
Keep the previous instance's [database and media together](server/ENVIRONMENT.md#backup-and-restore)
and use a new database and empty storage directories for 1.0. Update the
registered OIDC redirect URI above. Old unversioned API links, including
media URLs in previously sent webhooks, no longer resolve.

#### Container image

The same server build is published as a container image at
`ghcr.io/zekurio/alloy`. `X.Y.Z` tags are releases, `latest` is the newest
release, and `unstable` follows `dev`. The image listens on port 2552 and
keeps clips, thumbnails, and assets under `/data`; mount a volume there. You
still need to provide PostgreSQL and the environment above. See
[RELEASING.md](.github/RELEASING.md#container-images).

#### Game suggestions

The upload dialog can suggest the game from frames of the file. This is off
until the server has the URL of an `alloy-ml` classifier, a separate service
described in
[`machine-learning/README.md`](machine-learning/README.md).
`ALLOY_ML_URL` points the server at it; an admin can also enter the URL under
**Settings → Administration**. The model is chosen there as a Hugging Face
repository. The default is `zekurio/alloy-game-classifier-v1`, and the
classifier downloads a model, about 190 MiB for the default, the first time
it is needed. On NixOS, `services.alloy-server.machineLearning.enable` runs
the classifier next to the server and sets `ALLOY_ML_URL`; see
[`nix/README.md`](nix/README.md#game-classifier).

#### Webhooks

Admins can add webhooks under **Settings → Administration → Webhooks**. A
public clip is announced once per webhook when its first encode finishes or
when its author makes it public. Re-encodes and transcoding changes never
announce again. Admins can reannounce a clip from its menu. An author's
opt-out also cancels pending deliveries at the next attempt. Deliveries
make up to five attempts, honour `Retry-After`, and wait while a webhook
is paused.

Discord and Fluxer webhooks receive the clip link as message content, which
unfurls into a playable preview. A generic webhook receives a JSON `POST`
with these headers:

- `X-Alloy-Event`: `clip.published`, or `test` for the admin test button.
- `X-Alloy-Delivery`: a UUID that stays the same across retries. Use it to
  deduplicate.
- `X-Alloy-Signature`: `sha256=<hex>`, the HMAC-SHA256 of the raw request
  body keyed with the webhook's signing secret. Sent only when a secret is
  set. Verify it over the exact bytes received, before parsing the JSON.

The `clip.published` body carries `event`, `deliveryId`, `timestamp`, a
`clip` object (`id`, `url`, `title`, `description`, `game`, `durationMs`,
`thumbnailUrl`, `videoUrl`, `createdAt`, `publishedAt`), and an `author`
object (`id`, `username`, `displayName`, `url`). The exact shape is
`WebhookClipPublishedPayload` in [`api/openapi.yaml`](api/openapi.yaml).

### Development

With Nix, the flake's dev shell provides Go, Node, pnpm, PostgreSQL, and
ffmpeg, and starts a repo-local Postgres:

```bash
nix develop        # or `direnv allow` to enter it on `cd`
pnpm install
pnpm dev
```

Without Nix: install Go 1.26, Node 24, pnpm 11, and ffmpeg, provide a
PostgreSQL database, copy `.env.example` to `.env`, then run
`pnpm install && pnpm dev`.

`pnpm dev` runs the Go server, which applies its migrations on start and
listens on port 2552, together with the Vite dev server. Open the web app at
<http://localhost:5173>.

```bash
pnpm fmt                         # format everything but Go
pnpm lint                        # run type-aware linting
pnpm typecheck                   # check every TypeScript package
pnpm verify                      # format check, lint, and typecheck
```

The server has its own checks, run from `server/`:

```bash
gofmt -l .                       # list files that need formatting
go vet ./...
go test ./...                    # uses the dev shell's Postgres
```

Run `pnpm test:e2e` to test the built web app against the Go server in
Chromium. See [browser setup](web/README.md#browser-tests).
`nix flake check` builds the packages, runs the server tests, and boots the
NixOS module in a VM.

Run `pnpm verify` and, for server changes, the Go checks before opening a
pull request. The [contributing guide](.github/CONTRIBUTING.md) covers branch,
commit, and PR conventions, and the READMEs under `server/`, `web/`, `api/`,
and `nix/` hold the deeper implementation notes.

### Contributing

Found a bug or have an idea?
[Open an issue](https://github.com/zekurio/alloy/issues/new/choose). For
security reports, follow the [security policy](.github/SECURITY.md).

### License

[MIT](LICENSE)
