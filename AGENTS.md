# Alloy

Alloy is a self-hosted Medal.tv alternative built as a Go API server and a
SolidJS web app. The desktop recording client lives in a separate repository
(`alloy-desktop`, currently WIP).

Use each directory's README for subsystem-specific setup and conventions.
Refactor when it simplifies the requested change.
Leave unrelated working-tree changes alone.

## Repository map

- `server`: Go API server, media pipeline, storage, queues, and the SQL
  migrations it embeds (`server/migrations`).
- `api`: `openapi.yaml`, the `/api/v1` contract, and its conventions.
- `web`: SolidJS 2 web app (`@alloy/web`, Vite), with its English-keyed
  message catalogs in `web/src/i18n`.
- `machine-learning`: the `alloy-ml` service for game suggestions at upload.
  Dataset preparation and training live in [alloy-ml-models](https://github.com/zekurio/alloy-ml-models).
- `scripts`: release tooling. `tools/oxlint`: custom lint rules.
  `nix`: packages, NixOS module, and dev shell.

## Development

- Use Node 24 and `pnpm@11.24.0`, not npm, Yarn, or Bun, and Go from the dev
  shell (`nix develop`). Prefer root scripts; use
  `pnpm --filter @alloy/<package> <script>` for package-specific work.
- Run `pnpm verify` before completing TypeScript changes. For server changes,
  run `gofmt -l .` (it must list nothing), `go vet ./...`, and `go test ./...`
  in `server/`, inside the dev shell: the tests use its Postgres and skip
  without a database.
- `pnpm test:e2e` runs Playwright against the Go server and a test database.
  See `web/README.md` for Chromium setup. Validate affected workflows manually.
- For schema changes, add `server/migrations/NNNN_descriptive_name.sql` with
  the next number and its entry in `server/migrations/meta/_journal.json`, as
  `server/README.md` describes. Never edit a migration after it merges; add a
  new one instead.
- For Nix changes, run `nix flake check`. Build `.#alloy` only when needed.

## Boundaries

- The web/server contract is `api/openapi.yaml`. Change the spec first, then
  the server, then regenerate the web types with
  `pnpm --filter @alloy/web gen:api`; never edit `web/src/api/schema.gen.ts`
  by hand. Validate runtime inputs; use plain TypeScript types otherwise.

## Pull requests

Target `dev` and use it for diffs. Follow `.github/CONTRIBUTING.md` for conventions.
Attach before/after screenshots to UI PRs rather than committing them.
Use one `changelog:*` label, or `changelog:skip` when no release note is needed.
