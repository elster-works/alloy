<p align="center">
  <img src="./public/funkbild-wordmark.svg" alt="Funkbild" width="300" />
</p>

<hr />

A self-hosted alternative to Medal.tv. Funkbild runs as a single Go server and
web app for uploading, trimming, and sharing game clips and screenshots.

Funkbild is early and under active development. Expect sharp edges. It does not
bundle a recorder. Upload `.mp4` clips and screenshots in the browser, or record
into a local folder and let `funkbild-sync` upload them as private drafts. See
[the recording guide](docs/recording.md) for Windows, Linux, and macOS setups.

## NixOS

The NixOS module is the recommended way to run Funkbild. Add the flake input:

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

The module configures PostgreSQL and local storage by default, and the server
applies migrations on startup. For SteamGridDB game search and artwork,
uncomment `environmentFile` and add a key:

```sh
FUNKBILD_STEAMGRIDDB_API_KEY=replace-with-your-steamgriddb-api-key
```

Local games still work without a key. See [`docs/nixos.md`](docs/nixos.md) for
more module options, including the optional game classifier.

## Docker Compose

Container images are published at `ghcr.io/elster-works/funkbild` for the server
and `ghcr.io/elster-works/funkbild-ml` for the optional game classifier, with
`X.Y.Z`, `latest`, and `unstable` tags.

Download [`compose.example.yaml`](compose.example.yaml):

```bash
curl -o compose.yaml https://raw.githubusercontent.com/elster-works/funkbild/main/compose.example.yaml
```

Set `PUBLIC_SERVER_URL` to your HTTPS domain and replace `change-me` in both
`POSTGRES_PASSWORD` and `DATABASE_URL`. Remove `funkbild-ml` and
`FUNKBILD_ML_URL` if you do not want upload-time game suggestions. Then start
the stack:

```bash
docker compose up -d
```

Funkbild binds `127.0.0.1:2552` and requires HTTPS in production, so put a
TLS-terminating reverse proxy in front of it. See
[`docs/deployment.md`](docs/deployment.md) for Caddy, Nginx, and Traefik
examples.

## Documentation

- [`docs/setup.md`](docs/setup.md): first-run admin setup, accounts, passkey
  recovery, and live configuration.
- [`docs/nixos.md`](docs/nixos.md): NixOS module options, multi-instance setups,
  custom storage paths, and the game classifier unit.
- [`docs/deployment.md`](docs/deployment.md): Docker Compose details,
  `funkbild-ml`, reverse proxies, and trusted origins.
- [`docs/environment.md`](docs/environment.md): every `FUNKBILD_*` environment
  variable and backup and restore.
- [`docs/oidc.md`](docs/oidc.md): OpenID Connect setup and provider examples.
- [`docs/permissions.md`](docs/permissions.md): permission groups, scoped
  tokens, and storage quotas.
- [`docs/transcoding.md`](docs/transcoding.md): quality ladders, hardware
  acceleration, deferred draft renditions, and HDR.
- [`docs/webhooks.md`](docs/webhooks.md): Discord, Fluxer, and generic
  clip-published webhooks.
- [`docs/recording.md`](docs/recording.md): recording clips and screenshots on
  Windows, Linux, and macOS.

## Contributing

Found a bug or have an idea?
[Open an issue](https://github.com/elster-works/funkbild/issues/new/choose). For
development setup and PR guidelines, see
[CONTRIBUTING.md](.github/CONTRIBUTING.md). Report security issues through the
[security policy](.github/SECURITY.md).

## License

[MIT](LICENSE)
