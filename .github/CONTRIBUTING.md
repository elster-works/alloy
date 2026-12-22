# Contributing to Funkbild

Thanks for your interest in improving Funkbild. This guide covers the workflow
for getting a change from idea to merged PR. For a tour of the codebase, see
the repository map in [AGENTS.md](../AGENTS.md).

## Before You Start

- Bug reports and feature requests go through the
  [issue templates](https://github.com/elster-works/funkbild/issues/new/choose).
- For anything beyond a small fix, open an issue first so the approach can be
  discussed before you invest time in it.
- Security issues must be reported privately; see [SECURITY.md](SECURITY.md).

## Development Setup

Nix users get the complete toolchain (Go, Node, pnpm, PostgreSQL, ffmpeg) plus a repo-local Postgres from the flake's dev shell:

```bash
nix develop        # or `direnv allow` to enter it on `cd`
pnpm install
pnpm dev
```

For non-Nix setups, install Go 1.26, Node 24, pnpm 11 (the repo pins
`pnpm@11.24.0` via `packageManager`, so `corepack enable` is enough), and
ffmpeg, provide a local PostgreSQL database, and copy the env template:

```bash
pnpm install
cp .env.example .env
pnpm dev
```

`pnpm dev` starts the Go server, which applies its migrations on start, plus
the Vite dev server for the web app at <http://localhost:5173>.

Never use npm, yarn, or Bun in this repo.

## Branches and Commits

- `main` is the only long-lived branch; feature branches target `main`.
  Releases are tagged from `main` by maintainers (see
  [RELEASING.md](RELEASING.md)).
- Keep branch names short and hyphen-separated: `session-recovery`,
  `fix/scroll-state`. A prefix such as `fix/` or `feat/` is optional.
- Commits and PR titles use conventional commit style: `type(scope): summary`
  with types `feat`, `fix`, `perf`, `docs`, `chore`, `refactor`, or `test`, e.g.
  `fix(web): keep scroll position on feed refresh`.

## Code Style

Formatting is oxfmt and linting is oxlint (not Prettier/ESLint); TypeScript is
strict ESM.
Don't hand-format. Run the root commands:

```bash
pnpm fmt        # format
pnpm lint       # lint (type-aware; no-console is an error)
pnpm typecheck  # tsc --noEmit in the web app and the lint rules
pnpm test:unit  # unit tests of the web app and the release script
```

Go is formatted with gofmt. Run the server's checks from `server/`, inside the
dev shell so the tests find its Postgres:

```bash
gofmt -l .      # must list nothing
go vet ./...
go test ./...
```

Run `pnpm test:e2e` for [browser workflows](../web/README.md#browser-tests).
Manually check affected workflows and describe the validation in the PR.
See [the server README](../server/README.md) for Go test setup.

## Submitting a PR

1. Run `pnpm verify` for formatting, lint, type checking and unit tests. For
   server changes, also run the Go checks above.
2. Open the PR against `main` and fill in the pull request template, including
   how you verified the change.
3. The PR gets one `changelog:*` label, which picks its section in the
   release notes, or `changelog:skip` when it needs no release note. A
   maintainer adds it if you can't.
4. CI audits dependencies, checks formatting, lint, types and the generated
   API client, runs the unit tests, and runs browser tests against the built
   app. The server job
   runs gofmt, `go vet`, a build, and `go test` against Postgres. Changes
   that touch the server, the API spec, the web app, the classifier runtime,
   Nix files, the lockfile, or the root manifests also
   run `nix flake check`, enter the development shell, and boot the
   container image.

Releases are tagged from `main` by maintainers; see
[RELEASING.md](RELEASING.md) for the release process.
