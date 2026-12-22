# Nix packaging

`flake.nix` exposes the Linux server package, container images, NixOS module,
and development shell. `.#funkbild` is the Go server (`server/`) serving the
SolidJS web app (`web/`) and `.#funkbild-web` the web app alone. `.#dockerImage` is the
server's container image. `.#funkbild-ml` is the game classifier the server can
call (`machine-learning`), and `.#mlDockerImage` is its container image.

## Files

- `pnpm-deps.nix` fetches the workspace's pnpm store from the lockfile for
  `web-package.nix`.
- `web-package.nix` builds the SolidJS web app with Node 24; the output is
  `web/dist`. The API client (`web/src/api/schema.gen.ts`) is committed, so
  `api/` is not a build input; regenerate it with `pnpm --filter @funkbild/web
  gen:api` after a spec change.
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
  [Second instance](#second-instance) to run it twice and
  [Game classifier](#game-classifier) for `machineLearning`.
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
  `$XDG_RUNTIME_DIR`; the shell exposes it as `funkbild-postgres start|stop`.
  New clusters are UTF-8; see
  [Development database encoding](#development-database-encoding) for older
  ones.

The top-level `pnpmConfigHook` uses the pnpm executable in `nativeBuildInputs`.
`fetchPnpmDeps` receives that same pinned package explicitly. Neither should
select nixpkgs' default pnpm independently.

## Development database encoding

Deployments store text as UTF-8. Dev clusters created before the script asked
for it are `SQL_ASCII`, where SQL counts and compares bytes instead of
characters. The Go tests create UTF-8 databases on either kind, but `pnpm dev`
uses the cluster's own encoding. Inside the dev shell,
`psql -Atc 'show server_encoding'` prints it. To replace an old cluster and
keep its data, stop `pnpm dev` and run this from the repository root:

```sh
pg_dump -Fc -f data/funkbild-dev.dump
funkbild-postgres stop
mv data/postgres data/postgres-old
funkbild-postgres start
pg_restore --no-owner -d funkbild data/funkbild-dev.dump
```

Leave out the first and last command to start with an empty database. Delete
`data/postgres-old` once the new cluster works.

## Database port

The server, its database and the client variables in its unit (`PGHOST`,
`PGPORT`) use one port, over a Unix socket as well as over TCP. With
`database.enable`, set it as `database.port` or as
`services.postgresql.settings.port`; the module applies it to both. Setting
both to different values stops the evaluation.

With `database.enable = false`, `database.port` is the port of the server you
run. It follows `services.postgresql.settings.port` when `database.host` is
the socket directory of this host's `services.postgresql`, and is `5432`
otherwise.

## Storage outside the state directory

`storage.fs.clipsPath`, `thumbnailsPath` and `assetsPath` may be anywhere.
Before each start, the unit creates those outside `stateDir` that are missing,
with mode `0750` for the service user, and creates missing parents as root. An
existing directory gets that owner and mode at boot and on a switch. Its
contents are never changed, so files placed there earlier must be readable for
the service user.

Declare the file system a path is on in `fileSystems`. The unit then waits for
the mount and does not start without it, instead of storing files in the empty
mount point. If a directory cannot be created, such as on a read-only share or
below a directory that another user owns, the unit fails and its log names the
path. Create that directory yourself.

A `stateDir` outside `/var/lib` is not created. It must exist and belong to
the service user.

## Second instance

`lib.nixosModule { name = "funkbild-next"; }` returns the same module with its
options at `services.funkbild-next` and its unit `funkbild-next.service`;
`nixosModules.default` is `lib.nixosModule { name = "funkbild-server"; }`.
The defaults do not follow the name, so a second instance must set its own
`user` and `group`, `port`, `stateDir` (the storage paths follow it unless
set), and `database.name` and `database.user`. With the local PostgreSQL,
`database.user` must equal `user` and, for `ensureDBOwnership`,
`database.name`; both instances must keep the same `database.host`, and
follow one [port](#database-port).

```nix
imports = [ (funkbild.lib.nixosModule { name = "funkbild-next"; }) ];
services.funkbild-next = {
  enable = true;
  user = "funkbild-next";
  group = "funkbild-next";
  port = 2553;
  stateDir = "/var/lib/funkbild-next";
  database.name = "funkbild-next";
  database.user = "funkbild-next";
  publicServerUrl = "https://next.funkbild.example.com";
  environmentFile = "/run/secrets/funkbild-next.env";
};
```

## Game classifier

`machineLearning.enable` runs `funkbild-ml` as `<name>-ml.service` and points the
server at it for upload suggestions. The dedicated systemd service runs the classifier
paired with the selected Funkbild package, following the Immich package layout.
It starts at boot. Funkbild can start even if the classifier fails. Gunicorn
defaults to one worker and a 120-second timeout. Set `MACHINE_LEARNING_WORKERS`
and `MACHINE_LEARNING_WORKER_TIMEOUT` in the classifier environment to change
them. Each worker loads its own copy of a model. After five idle minutes
`MACHINE_LEARNING_MODEL_TTL` evicts the model. Set it to zero to keep models
warm. Use `MACHINE_LEARNING_PRELOAD_MODEL` to load a model at startup.

| Option under `machineLearning` | Default                                         |                                                                                                      |
| ------------------------------ | ----------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| `enable`                       | `false`                                         | Run the local unit.                                                                                  |
| `package`                      | `package.machine-learning`                      |                                                                                                      |
| `host`, `port`                 | `127.0.0.1`, `3003`                             | Listen address. A second instance needs its own port.                                                |
| `model`                        | `null`                                          | `FUNKBILD_ML_MODEL`. `null` leaves the server's default, `elster-works/funkbild-game-classifier-v1`. |
| `offline`                      | `false`                                         | Forbid downloads; see [Offline](#offline).                                                           |
| `environment`                  | `{ }`                                           | Extra variables for the unit, such as `MACHINE_LEARNING_MODEL_TTL` or `HF_ENDPOINT`.                 |
| `url`                          | the local unit's URL when `enable`, else `null` | `FUNKBILD_ML_URL`. Set it alone to use a classifier that runs elsewhere.                             |

`url` and `model` are defaults. An admin can change the classifier URL and
the model under **Settings → Administration**, and a saved value wins until
it is reset.

### Models

A model name is either a Hugging Face repository, `owner/name` or
`owner/name@revision`, or the plain name of a bundle placed by hand. The
package holds no model. The first request for a repository makes the unit
download its `model.onnx`, `model_config.json` and `labels.json` from Hugging
Face, about 190 MiB for the default model. Until a model is there, requests
for it fail, so suggestions fail while everything else works.

The unit keeps models in its cache directory, `/var/cache/<name>-ml`, under
`models`. systemd places the directory in `/var/cache/private`, which only
root can enter. Nothing clears it at a restart or reboot, so the unit
downloads each model once. A model an admin no longer uses stays until
someone empties the directory. To empty the cache, run

```sh
systemctl stop funkbild-server-ml.service
systemctl clean --what=cache funkbild-server-ml.service
systemctl start funkbild-server-ml.service
```

The unit then downloads again what it is asked for. A host that does not keep
`/var/cache` across reboots downloads again after each one unless
`/var/cache/private/<name>-ml` is persisted.

The default model takes about 190 MiB on disk and, while loaded, about
1.1 GiB of memory.

### Offline

`machineLearning.offline = true` sets `HF_HUB_OFFLINE` and gives the unit its
cache directory read-only. On a loopback `host` it also drops all the unit's
traffic but loopback. The unit then classifies with what is in the directory.
That is a model it downloaded before `offline` was set, or a bundle that root
places by hand:

```sh
install -Dm644 -t /var/cache/funkbild-server-ml/models/game-classification/my-model \
  model.onnx model_config.json labels.json
```

Set `machineLearning.model = "my-model"` to use it. This works before or
after the unit first starts and needs no restart. The files must be readable
by others, as `install -m644` leaves them.

The same command places a bundle without `offline`. The unit cannot write
next to directories that root made, so downloads fail until the tree belongs
to the unit:

```sh
chown -R --reference=/var/cache/funkbild-server-ml/ /var/cache/funkbild-server-ml/models
```

### Sandbox

The unit runs as a dynamic user under the server's sandbox (`funkbild-ml` for the
default `funkbild-server-ml.service`, and `<name>-ml` for named instances), with
these differences:

- It may map writable executable memory, because OpenVINO compiles its
  kernels at run time.
- It keeps the non-process part of `/proc`, because ONNX Runtime reads
  `/proc/cpuinfo`.
- On disk it can write only to its cache directory and a private `/tmp`.
- It may open IPv4 and IPv6 sockets only. Without Unix sockets it cannot
  reach nscd, so glibc resolves names from `/etc/hosts` and the servers in
  `/etc/resolv.conf`. That resolves `huggingface.co` with or without
  systemd-resolved. A name that only another NSS module knows, such as an
  mDNS `.local` name, does not resolve, which rules out an `HF_ENDPOINT`
  mirror on such a name.

To download, the unit connects to the DNS servers and, over HTTPS, to
`huggingface.co` and the storage hosts it redirects to. systemd filters a
unit's traffic by address, not by port or host name, and those addresses
change. So without `offline` nothing filters the unit's outgoing traffic.
With `offline` and a loopback `host` the unit has `IPAddressDeny=any` and
`IPAddressAllow=localhost`. With `offline` and any other `host` it has no
filter, because the filter would also drop the requests of the server that
the address is opened for.

The unit verifies requests to the Hub against the CA certificates of nixpkgs'
`cacert` that `funkbild-ml` is built with, not against `security.pki`. Only the
Xet transfers of large files read `/etc/ssl/certs`. For a mirror behind a
private CA, set
`environment.SSL_CERT_FILE = "/etc/ssl/certs/ca-certificates.crt"`.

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
