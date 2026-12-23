<p align="center">
  <img src="./public/funkbild-wordmark.svg" alt="Funkbild" width="300" />
</p>

<hr />

The open-source, self-hosted alternative to Medal.tv. Funkbild handles clip and
screenshot uploads, playback, editing, profiles, search, and server
administration through a single Go server and the web app it serves.

Funkbild is early and under active development. Expect sharp edges.

## Recording

Funkbild does not bundle a recorder. Upload `.mp4` clips and screenshots directly
in the browser, or record into a local folder for `alloy-sync` to upload as
private drafts. See [the recording guide](docs/recording.md) for Windows, Linux,
and macOS setups.

## Server

> [!NOTE]
> **Funkbild was called Alloy up to 1.0.0-rc.3 and does not upgrade an Alloy
> installation.** The server refuses Alloy databases. Keep the previous
> instance's [database and media together](docs/environment.md#backup-and-restore)
> and start Funkbild with a new database and empty storage directories. Every
> `ALLOY_*` variable is now `FUNKBILD_*`, and the old names are ignored. If you
> use OIDC, the redirect URI is `<public URL>/api/v1/auth/oauth/callback/oidc`.

### NixOS

The NixOS module is the recommended deployment path. Add Funkbild to your flake
inputs:

```nix
inputs.funkbild.url = "github:elster-works/funkbild/vX.Y.Z";
```

Import and enable the module:

```nix
{
  imports = [ inputs.funkbild.nixosModules.default ];

  services.funkbild-server = {
    enable = true;
    publicServerUrl = "https://funkbild.example.com";
    openFirewall = true;
    # environmentFile = "/run/secrets/funkbild.env";
  };
}
```

The module configures PostgreSQL and filesystem storage by default, and the
server applies migrations on startup. For SteamGridDB game search, artwork, and
canonical names, uncomment `environmentFile` and add a key (local games work
without it):

```sh
FUNKBILD_STEAMGRIDDB_API_KEY=replace-with-your-steamgriddb-api-key
```

### Docker Compose

Container images are published at `ghcr.io/elster-works/funkbild` (server, port
`2552`, `/data` volume) and `ghcr.io/elster-works/funkbild-ml` (optional game
classifier, port `3003`, `/cache` volume) with matching `X.Y.Z`, `latest`, and
`unstable` tags.

Start from [`compose.example.yaml`](compose.example.yaml):

```bash
curl -o compose.yaml https://raw.githubusercontent.com/elster-works/funkbild/main/compose.example.yaml
```

Edit `compose.yaml` to set `PUBLIC_SERVER_URL` to your HTTPS domain and replace
`change-me` in both `POSTGRES_PASSWORD` and `DATABASE_URL` (remove `funkbild-ml`
and `FUNKBILD_ML_URL` if you do not want upload-time game suggestions), then
start the stack:

```bash
docker compose up -d
```

Funkbild binds `127.0.0.1:2552` and requires HTTPS in production, so put a
TLS-terminating reverse proxy in front of it. See
[`docs/deployment.md`](docs/deployment.md) for reverse proxy configuration
(Caddy, Nginx, Traefik), and
[RELEASING.md](.github/RELEASING.md#container-images) for image tag conventions.

### First-run setup and accounts

Open the server in a browser to create the first (admin) account:

- **With OIDC (`FUNKBILD_OIDC_*`)**: setup uses only the provider and asks for no
  token. The first sign-in whose `funkbild_groups` claim
  (`FUNKBILD_OIDC_GROUPS_CLAIM`) contains `admin` becomes admin; everyone else is
  turned away. In Pocket ID, assign a group such as `funkbild-admins` the custom
  claim `funkbild_groups` with value `admin`. Claim values match permission group
  slugs; turn on `FUNKBILD_OIDC_MANAGE_GROUPS` to apply them on every sign-in.
- **Without OIDC**: enter the setup token logged at startup (or
  `FUNKBILD_SETUP_TOKEN`) and create the admin with a username and passkey.

Additional users can get accounts in three ways:

- Open passkey sign-up (`FUNKBILD_OPEN_REGISTRATIONS`).
- One-time invite links created under **Settings → Administration → Users**.
- First-time OIDC sign-in (`FUNKBILD_OIDC_ALLOW_SIGN_UP`).

Passkey accounts receive a one-time recovery key at creation, used under "Lost
your passkey?" on the sign-in page to register a new passkey and rotate the key.
Without it, an admin can generate a passkey link from the user's menu.

### Configuration

Sign-in, OIDC, branding, upload limits, transcoding, and game suggestions can be
configured via `FUNKBILD_*` environment variables (under
`services.funkbild-server.environment` on NixOS). Each variable sets a default that
admins can override live under **Settings → Administration** and reset back to
the environment default at any time.

For OIDC, register `<public URL>/api/v1/auth/oauth/callback/oidc` as the
redirect URI and keep `FUNKBILD_OIDC_CLIENT_SECRET` in your environment file. See
[`docs/oidc.md`](docs/oidc.md) for provider examples.

See [`.env.example`](.env.example) for common options and the guides in `docs/`:

- [`docs/environment.md`](docs/environment.md): every environment variable and
  the [backup and restore](docs/environment.md#backup-and-restore) procedure.
- [`docs/deployment.md`](docs/deployment.md): Docker Compose and reverse proxy
  configuration.
- [`docs/oidc.md`](docs/oidc.md): OpenID Connect setup and provider examples.
- [`docs/permissions.md`](docs/permissions.md): permission groups, scoped
  tokens, and storage quotas.
- [`docs/transcoding.md`](docs/transcoding.md): quality ladders, hardware
  acceleration, deferred draft renditions, and HDR.
- [`docs/recording.md`](docs/recording.md): recording clips and screenshots on
  Windows, Linux, and macOS.

### Game suggestions

The upload dialog can suggest games from clip frames using the optional
[`funkbild-ml`](machine-learning/README.md) classifier. Point `FUNKBILD_ML_URL` at it
(or set the URL under **Settings → Administration → Game suggestions**). The
default model (`elster-works/funkbild-game-classifier-v1`, ~190 MiB) is downloaded from
Hugging Face on first use. On NixOS, `services.funkbild-server.machineLearning.enable`
runs the classifier alongside the server; see
[`nix/README.md`](nix/README.md#game-classifier).

### Webhooks

Configure webhooks under **Settings → Administration → Webhooks**. Each public
clip is announced once per webhook when first encoded or made public; admins can
reannounce from a clip's menu, and authors can opt out under **Settings →
Account**. Deliveries retry up to five times and wait while paused. A rate limit
or `Retry-After` from an endpoint holds all deliveries to that webhook, and only
those, until it ends or the webhook's URL changes.

Discord and Fluxer webhooks receive the clip URL as message content for an
embedded preview. Generic webhooks receive a JSON `POST`
(`WebhookClipPublishedPayload` in [`api/openapi.yaml`](api/openapi.yaml)) with:

- `X-Funkbild-Event`: `clip.published` (or `test` for the admin test button).
- `X-Funkbild-Delivery`: stable UUID across retries for deduplication.
- `X-Funkbild-Signature`: `sha256=<hex>` HMAC-SHA256 of the raw request body when a
  signing secret is set. Verify over the exact bytes before parsing JSON.

## Development

With Nix, the dev shell provides Go, Node, pnpm, PostgreSQL, and ffmpeg and
starts a repo-local Postgres:

```bash
nix develop        # or `direnv allow`
pnpm install
pnpm dev
```

Without Nix, install Go 1.26, Node 24, pnpm 11, and ffmpeg, provide a PostgreSQL
database, copy `.env.example` to `.env`, and run `pnpm install && pnpm dev`.

`pnpm dev` starts the Go server on port `2552` (running migrations on startup)
alongside Vite at <http://localhost:5173>.

```bash
pnpm fmt           # format everything except Go
pnpm lint          # type-aware linting and i18n catalog check
pnpm typecheck     # check TypeScript packages
pnpm test:unit     # web app unit tests
pnpm verify        # format check, lint, typecheck, and unit tests
```

Server checks (run from `server/`):

```bash
gofmt -l .         # must list nothing
go vet ./...
go test ./...      # uses the dev shell's Postgres
```

Run `pnpm test:e2e` to exercise the built web app against the Go server in
Chromium (see [browser setup](web/README.md#browser-tests)), and
`nix flake check` to build the packages, run server tests, and boot the NixOS
module VM.

See [CONTRIBUTING.md](.github/CONTRIBUTING.md) for PR conventions, and the
READMEs under `server/`, `web/`, `api/`, `machine-learning/`, and `nix/` for
subsystem details.

## Contributing

Found a bug or have an idea?
[Open an issue](https://github.com/elster-works/funkbild/issues/new/choose). For security
reports, follow the [security policy](.github/SECURITY.md).

## License

[MIT](LICENSE)
