# Deployment

Funkbild can run via the NixOS module (recommended) or the published container
image (`ghcr.io/elster-works/funkbild`). Both bundle the Go server, the built web app,
embedded SQL migrations, and `ffmpeg`.

For NixOS module options, multi-instance setups, and systemd sandboxing, see
[`nixos.md`](nixos.md). For first-run admin setup and accounts, see
[`setup.md`](setup.md). For every environment variable and the backup/restore
procedure, see [`environment.md`](environment.md).

## Docker Compose

The container image listens on port `2552`, forces production mode
(`FUNKBILD_ENV=production`), and stores clips, thumbnails, and artwork under
`/data`. Production mode requires an HTTPS, non-loopback `PUBLIC_SERVER_URL`.
A ready-to-copy stack (including `funkbild-ml`) lives at
[`compose.example.yaml`](../compose.example.yaml).

Image tags (`X.Y.Z`, `latest`, and `unstable` for `main`) are documented in
[`.github/RELEASING.md`](../.github/RELEASING.md#container-images).

```yaml
services:
  postgres:
    image: postgres:17-alpine
    restart: unless-stopped
    environment:
      POSTGRES_USER: funkbild
      POSTGRES_PASSWORD: change-me
      POSTGRES_DB: funkbild
    volumes:
      - funkbild-pg:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U funkbild -d funkbild"]
      interval: 5s
      timeout: 5s
      retries: 10

  funkbild:
    image: ghcr.io/elster-works/funkbild:latest
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    ports:
      - "127.0.0.1:2552:2552"
    environment:
      PUBLIC_SERVER_URL: https://funkbild.example.com
      DATABASE_URL: postgresql://funkbild:change-me@postgres:5432/funkbild?sslmode=disable
      # Required behind a reverse proxy so client IPs are read from X-Forwarded-For.
      FUNKBILD_TRUSTED_PROXIES: 127.0.0.1,::1,172.16.0.0/12
      # Optional: SteamGridDB key for game search and artwork.
      # FUNKBILD_STEAMGRIDDB_API_KEY: replace-me
      # Optional: point at funkbild-ml for upload-time game suggestions.
      # FUNKBILD_ML_URL: http://funkbild-ml:3003
    volumes:
      - funkbild-data:/data

volumes:
  funkbild-pg:
  funkbild-data:
```

Health checks can probe `GET /health`, which returns `200` with
`{"status":"ok"}`.

### Adding `funkbild-ml` (optional)

Attach the published `ghcr.io/elster-works/funkbild-ml` image on the same
Compose network (it shares the `X.Y.Z`, `latest`, and `unstable` tags with the
server image):

```yaml
funkbild-ml:
  image: ghcr.io/elster-works/funkbild-ml:latest
  restart: unless-stopped
  volumes:
    - funkbild-ml-cache:/cache
```

Declare `funkbild-ml-cache:` under the top-level `volumes:` key, then set
`FUNKBILD_ML_URL: http://funkbild-ml:3003` on the `funkbild` service (or set it
under **Settings → Administration → Game suggestions**). The default model
(`elster-works/funkbild-game-classifier-v1`, ~190 MiB) is downloaded from
Hugging Face on first use. On NixOS,
`services.funkbild-server.machineLearning.enable` runs the classifier alongside
the server; see [`nixos.md`](nixos.md#game-classifier). See
[`machine-learning/README.md`](../machine-learning/README.md) for cache
permissions, offline bundles, and worker tuning.

## Reverse proxy

Run Funkbild behind a TLS-terminating reverse proxy. Passkeys (WebAuthn) and
production cookies require HTTPS matching `PUBLIC_SERVER_URL`.

Configure these four things on your proxy:

1. **Trusted proxy IPs:** Set `FUNKBILD_TRUSTED_PROXIES` to the proxy's IP or CIDR
   (the NixOS module defaults to `127.0.0.1,::1`). Without it, Funkbild ignores
   `X-Forwarded-For`, so rate limits and session IP logs see only the proxy's
   address.
2. **Request body size:** Video uploads are split into 32 MiB parts, and
   screenshots upload in one request (default limit 50 MiB, controlled by
   `FUNKBILD_UPLOAD_SCREENSHOT_MAX_BYTES`). Allow at least 64 MiB (or disable the
   proxy's body limit and let Funkbild enforce its own limits).
3. **Request buffering:** Disable request buffering for upload routes if your
   proxy buffers whole bodies to disk before forwarding.
4. **SSE buffering:** Disable response buffering so the Server-Sent Events clip
   queue stream (`/api/v1/me/clip-queue/events`) delivers live upload and
   transcoding progress without stalling.

### Caddy

Caddy handles TLS, streams requests without buffering, and flushes SSE responses
automatically:

```caddyfile
funkbild.example.com {
    reverse_proxy 127.0.0.1:2552
}
```

### Nginx

```nginx
server {
    listen 443 ssl;
    http2 on;
    server_name funkbild.example.com;

    # Let Funkbild enforce upload and part size limits.
    client_max_body_size 0;

    location / {
        proxy_pass http://127.0.0.1:2552;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        proxy_request_buffering off;
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
```

`proxy_read_timeout 1h` keeps the SSE queue connection from closing prematurely.

### Traefik

Traefik streams responses (including SSE) when response flushing is enabled and
imposes no body size cap unless a `buffering` middleware adds one. Forward
requests to port `2552` over HTTP with TLS terminated at the entrypoint, and add
Traefik's container/host IP or subnet to `FUNKBILD_TRUSTED_PROXIES`.

## Trusted origins

`TRUSTED_ORIGINS` lets pages on other origins call the API from the browser. You
do not need it for the web app Funkbild serves itself.

| The page's origin                                                                                       | May read | May change data |
| ------------------------------------------------------------------------------------------------------- | -------- | --------------- |
| Trusted, same site as `PUBLIC_SERVER_URL` (`https://tools.example.com` and `https://clips.example.com`) | Yes      | Yes             |
| Trusted, another site (`https://tools.example.org` and `https://clips.example.com`)                     | Yes      | No              |
| Not trusted                                                                                             | No       | No              |

Two origins are on the same site when they share the scheme and the registrable
domain (`example.com`). Subdomains and ports do not matter, so
`http://localhost:5173` and `http://localhost:2552` are on the same site, while
`http://127.0.0.1:5173` and `http://localhost:2552` are not.

This limit cannot be turned off. Browsers do not send the session cookie
(`SameSite=Lax`) with requests from another site, so such a page also reads only
what an anonymous visitor sees. A write from there, and the browser's preflight
for it, answers `403 forbidden` with a message that says so. To write from a
server, a script or a native app, use a
[personal API token or device session](permissions.md#device-sessions-and-personal-api-tokens);
the restriction applies only to browsers.
