# Funkbild

Funkbild is a self-hosted Medal.tv alternative built as a Go API server and a
SolidJS web app. The desktop recording client lives in a separate repository
(`alloy-desktop`, currently WIP).

Read each directory's README for subsystem-specific setup and conventions.
Refactor when it simplifies the requested change. Leave unrelated working-tree
changes alone.

## Repository map

- `server`: Go API server, media pipeline, storage, queues, and embedded SQL
  migrations (`server/migrations`).
- `docs`: user and operator documentation (environment variables, deployment,
  OIDC, permissions/quotas, transcoding, and recording guides).
- `api`: `openapi.yaml`, the `/api/v1` contract, and its conventions.
- `web`: SolidJS 2 web app (`@funkbild/web`, Vite) with English-keyed message
  catalogs in `web/src/i18n`.
- `machine-learning`: `funkbild-ml` game-classifier service for upload suggestions.
  Dataset preparation and training live in
  [alloy-ml-models](https://github.com/zekurio/alloy-ml-models).
- `nix`: packages, container image, NixOS module, and development shell.
- `tools/oxlint`: custom lint rules. `scripts`: release tooling.

## Development

- Use Node 24 and the pinned `pnpm` from `package.json` (never npm, Yarn, or
  Bun), and Go from `nix develop`. Prefer root scripts; run web-only scripts
  with `pnpm --filter @funkbild/web <script>`.
- TypeScript changes: run `pnpm verify` (formatting, lint, catalog check,
  typecheck).
- Go changes (`server/`, inside `nix develop` so Postgres is running): run
  `gofmt -l .` (must list nothing), `go vet ./...`, and `go test ./...` (tests
  skip without a database).
- Browser tests: run `pnpm test:e2e` (see `web/README.md#browser-tests` for
  Chromium setup) and manually check affected workflows.
- Classifier changes (`machine-learning/`): run `uv run pytest`.
- Nix changes: run `nix flake check`. Build `.#funkbild` only when needed.

## Boundaries

- **API contract**: `api/openapi.yaml` is the source of truth for `/api/v1`.
  Update the spec first, then the server, then regenerate web types with
  `pnpm --filter @funkbild/web gen:api`. Never edit `web/src/api/schema.gen.ts` by
  hand. Validate runtime inputs; use plain TypeScript types otherwise.
- **Brand assets**: [elster-works/alloy-brand](https://github.com/elster-works/alloy-brand)
  is the source of truth for the shared icons and mark geometry. Its wordmark
  still spells the old name, so it isn't synced; show "Funkbild" as text.
  Local copies stay checked in (`public/` and `web/src/ui/brand/`) and are
  pinned in `brand.json`. Refresh with `pnpm brand:sync` (or
  `python3 scripts/sync-brand.py --update [ref]`) and check with
  `pnpm brand:check`.
- **Migrations**: for every schema change, add a new
  `server/migrations/NNNN_descriptive_name.sql` with the next number (see
  `server/README.md`). Never edit a merged migration.

## Pull requests

Target `main` and diff against it. Follow `.github/CONTRIBUTING.md` for branch,
commit, and PR conventions. Attach before/after screenshots to UI PRs rather
than committing them. Use one `changelog:*` label, or `changelog:skip` when no
release note is needed.
