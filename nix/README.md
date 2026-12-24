# Nix packaging

`flake.nix` exposes the server package, container images, and NixOS module for
`x86_64-linux`, and the development shell for `x86_64-linux` and
`aarch64-darwin`. `.#funkbild` is the Go server (`server/`) serving the
SolidJS web app (`web/`) and `.#funkbild-web` the web app alone. `.#dockerImage` is the
server's container image. `.#funkbild-ml` is the game classifier the server can
call (`machine-learning`), and `.#mlDockerImage` is its container image.

## Files

- `pnpm-deps.nix` fetches the workspace's pnpm store from the lockfile for
  `web-package.nix`.
- `web-package.nix` builds the SolidJS web app with Node 24; the output is
  `web/dist`. The API client (`web/src/api/schema.gen.ts`) is committed, so
  `api/` is not a build input; regenerate it with `pnpm gen:api` after a spec change.
- `server-package.nix` builds the Go server with `buildGoModule`: a static
  binary (`CGO_ENABLED=0`) with the migrations embedded, the version from
  `package.json` stamped into `internal/server.Version`, and ffmpeg on its
  PATH (override `ffmpegPackage` for another build). The flake's `funkbild`
  serves `funkbild-web` through `WEB_DIST_DIR`; `.override { webDist = null; }`
  builds an API-only server.
- `ml-package.nix` builds `funkbild-ml` with nixpkgs' Python packages and runs
  its pytest suite, which needs no network. nixpkgs' ONNX Runtime includes the
  OpenVINO provider, which `funkbild-ml` prefers over the plain CPU one.
- `server-tests.nix` is the `funkbild-server-tests` check: `gofmt -l`,
  `go vet ./...` and `go test ./...` against a throwaway Postgres in the
  build sandbox, with ffmpeg on PATH so the media tests run.
- `pnpm.nix` reads the exact pnpm version from `package.json` and overrides
  the explicit `pnpm_11` builder. Both packaging and the development shell
  import it. Do not replace this builder with the moving `pkgs.pnpm` alias.
- `source.nix` excludes local state and generated artifacts from the build
  source, including nested workspace outputs.
- `module.nix` defines `services.funkbild-server`, including PostgreSQL,
  storage, credentials, and systemd hardening. See
  [`docs/nixos.md`](../docs/nixos.md) for module options, running a second
  instance, and `machineLearning`.
- `module-test.nix` holds the module's two checks. `nixos-module-eval`
  evaluates configurations: production-mode and HTTPS enforcement, including
  environment overrides, the default package, the sandbox and limits on the
  unit, the database port as each side sees it, storage paths, and what
  `machineLearning` adds to the server and as a unit. `nixos-module-vm`
  boots the module in a VM, uploads a clip through the API and waits for its
  renditions, so the sandbox is exercised by the server, Postgres and
  ffmpeg. PostgreSQL listens on a port other than the default, and the storage
  is partly in directories that do not exist yet. It also gates the unit's
  `systemd-analyze security` exposure
  score, and runs a second, named instance next to the first (see below).
  Both run a classifier unit. One is offline and gets a bundle placed by
  hand; the other downloads the same bundle from an nginx that stands in for
  Hugging Face. The bundle comes from `write_bundle` in the classifier's
  `tests/helpers.py`.
- `dev-shell.nix` is the development shell (`nix develop`, or direnv through
  `.envrc`). It builds from the same nixpkgs as the packages.
- `dev-dotenv.sh` and `dev-postgres.sh` back its entry hook. The first creates
  `.env` from `.env.example` with generated local secrets. The second runs
  the repo-local Postgres from `data/postgres` on a Unix socket under
  `$XDG_RUNTIME_DIR`, or `/tmp` where that is unset, as on macOS; the shell
  exposes it as `funkbild-postgres start|stop`.

The top-level `pnpmConfigHook` uses the pnpm executable in `nativeBuildInputs`.
`fetchPnpmDeps` receives that same pinned package explicitly. Neither should
select nixpkgs' default pnpm independently.

## Updating pnpm or dependencies

Keep the exact pnpm version in `package.json`; `pnpm/action-setup` in the
workflows reads it from there. When changing it, update the
tarball hash in `pnpm.nix` too. A major-version change also requires reviewing
the Nix builder interface.

Install with the pinned pnpm and commit any intended lockfile changes. If the
dependency store changes, regenerate `hash` in `pnpm-deps.nix`:

1. Temporarily set `hash` to `""`.
2. Run `nix build .#funkbild-web --print-build-logs` on an x86_64-linux builder.
3. Copy the reported `got: sha256-...` hash into `hash`.
4. Rebuild with the real hash and run `nix flake check`.

A stale hash goes unnoticed while the old output is still in the store;
`nix build .#funkbild-web.pnpmDeps --rebuild` refetches it and reports a mismatch.

Pinning pnpm does not pin nixpkgs' fetcher implementation, so a nixpkgs update
still needs a package build.

## Updating Go dependencies

After a change to `server/go.mod` or `server/go.sum`, regenerate `vendorHash`
in `server-package.nix` the same way as the pnpm `hash`: set it to `""`, run
`nix build .#funkbild`, and copy the reported hash. The test check reuses
the package's vendored modules.

## Validation

```sh
pnpm verify
nix flake check
nix build .#funkbild
nix build .#funkbild-web
nix build .#funkbild-ml
nix build .#dockerImage
nix build .#mlDockerImage
nix develop --command pg_isready
```

Entering the dev shell runs its hook, which creates `.env` and starts
Postgres; `pg_isready` then confirms it answers. The `nix` workflow does the
same.

On a non-Linux host, `nix flake check` skips the Linux checks. Use
`nix flake check --all-systems --no-build` to evaluate them, and a Linux
builder for the full check and package build. Evaluation alone does not
validate the dependency hash or offline install.
