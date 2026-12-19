# Deployment

Alloy can run via the NixOS module (recommended) or the published container
image (`ghcr.io/elster-works/alloy`). Both bundle the Go server, the built web app,
embedded SQL migrations, and `ffmpeg`.

For NixOS module options, multi-instance setups, and systemd sandboxing, see
[`nix/README.md`](../nix/README.md). For every environment variable and the
backup/restore procedure, see [`environment.md`](environment.md).

## Docker Compose

The container image listens on port `2552`, forces production mode
(`ALLOY_ENV=production`), and stores clips, thumbnails, and artwork under
`/data`. Production mode requires an HTTPS, non-loopback `PUBLIC_SERVER_URL`.

Image tags (`X.Y.Z`, `latest`, and `unstable` for `main`) are documented in
[`.github/RELEASING.md`](../.github/RELEASING.md#container-images).

```yaml
services:
  postgres:
    image: postgres:17-alpine
    restart: unless-stopped
    environment:
      POSTGRES_USER: alloy
      POSTGRES_PASSWORD: change-me
      POSTGRES_DB: alloy
    volumes:
      - alloy-pg:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U alloy -d alloy"]
      interval: 5s
      timeout: 5s
      retries: 10

  alloy:
    image: ghcr.io/elster-works/alloy:latest
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    ports:
      - "127.0.0.1:2552:2552"
    environment:
      PUBLIC_SERVER_URL: https://alloy.example.com
      DATABASE_URL: postgresql://alloy:change-me@postgres:5432/alloy?sslmode=disable
      # Required behind a reverse proxy so client IPs are read from X-Forwarded-For.
      ALLOY_TRUSTED_PROXIES: 127.0.0.1,::1,172.16.0.0/12
      # Optional: SteamGridDB key for game search and artwork.
      # ALLOY_STEAMGRIDDB_API_KEY: replace-me
      # Optional: point at alloy-ml for upload-time game suggestions.
      # ALLOY_ML_URL: http://alloy-ml:3003
    volumes:
      - alloy-data:/data

volumes:
  alloy-pg:
  alloy-data:
```

Health checks can probe `GET /health`, which returns `200` with
`{"status":"ok"}`.

### Adding `alloy-ml` (optional)

The game classifier does not have a prebuilt registry image. Build it from
[`machine-learning/Dockerfile`](../machine-learning/Dockerfile) and attach it on
the same Compose network:

```yaml
alloy-ml:
  build: ./machine-learning
  restart: unless-stopped
  volumes:
    - alloy-ml-cache:/cache
```

Then set `ALLOY_ML_URL: http://alloy-ml:3003` on the `alloy` service (or set it
under **Settings → Administration → Game suggestions**). See
[`machine-learning/README.md`](../machine-learning/README.md) for cache
permissions, offline bundles, and worker tuning.

## Reverse proxy

Run Alloy behind a TLS-terminating reverse proxy. Passkeys (WebAuthn) and
production cookies require HTTPS matching `PUBLIC_SERVER_URL`.

Configure these four things on your proxy:

1. **Trusted proxy IPs:** Set `ALLOY_TRUSTED_PROXIES` to the proxy's IP or CIDR
   (the NixOS module defaults to `127.0.0.1,::1`). Without it, Alloy ignores
   `X-Forwarded-For`, so rate limits and session IP logs see only the proxy's
   address.
2. **Request body size:** Video uploads are split into 32 MiB parts, and
   screenshots upload in one request (default limit 50 MiB, controlled by
   `ALLOY_UPLOAD_SCREENSHOT_MAX_BYTES`). Allow at least 64 MiB (or disable the
   proxy's body limit and let Alloy enforce its own limits).
3. **Request buffering:** Disable request buffering for upload routes if your
   proxy buffers whole bodies to disk before forwarding.
4. **SSE buffering:** Disable response buffering so the Server-Sent Events clip
   queue stream (`/api/v1/clips/queue/stream`) delivers live upload and
   transcoding progress without stalling.

### Caddy

Caddy handles TLS, streams requests without buffering, and flushes SSE responses
automatically:

```caddyfile
alloy.example.com {
    reverse_proxy 127.0.0.1:2552
}
```

### Nginx

```nginx
server {
    listen 443 ssl;
    http2 on;
    server_name alloy.example.com;

    # Let Alloy enforce upload and part size limits.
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
Traefik's container/host IP or subnet to `ALLOY_TRUSTED_PROXIES`.
