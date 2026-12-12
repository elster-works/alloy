# Nix packaging

`flake.nix` exposes the Linux server package, container image, NixOS module,
and development shell. `.#alloy` is the Go server (`server/`) serving the
SolidJS web app (`web/`); `.#alloy-server` is the same package under its
earlier name, and `.#alloy-web` the web app alone. `.#dockerImage` is the
server's container image. `.#alloy-ml` is the game classifier the server can
call (`machine-learning`).

## Files

- `pnpm-deps.nix` fetches the workspace's pnpm store from the lockfile for
  `web-package.nix`.
- `web-package.nix` builds the SolidJS web app with Node 24; the output is
  `web/dist`. The API client (`web/src/api/schema.gen.ts`) is committed, so
  `api/` is not a build input; regenerate it with `pnpm --filter @alloy/web
  gen:api` after a spec change.
- `server-package.nix` builds the Go server with `buildGoModule`: a static
  binary (`CGO_ENABLED=0`) with the migrations embedded, the version from
  `package.json` stamped into `internal/server.Version`, and ffmpeg on its
  PATH (override `ffmpegPackage` for another build). The flake's `alloy`
  serves `alloy-web` through `WEB_DIST_DIR`; `.override { webDist = null; }`
  builds an API-only server.
- `ml-package.nix` builds `alloy-ml` with nixpkgs' Python packages and runs
  its pytest suite, which needs no network. It uses Python 3.13 because
  `pyproject.toml` excludes 3.14. nixpkgs' ONNX Runtime includes the OpenVINO
  provider, which `alloy-ml` prefers over the plain CPU one.
- `server-tests.nix` is the `alloy-server-tests` check: `gofmt -l`,
  `go vet ./...` and `go test ./...` against a throwaway Postgres in the
  build sandbox, with ffmpeg on PATH so the media tests run.
- `pnpm.nix` reads the exact pnpm version from `package.json` and overrides
  the explicit `pnpm_11` builder. Both packaging and the development shell
  import it. Do not replace this builder with the moving `pkgs.pnpm` alias.
- `source.nix` excludes local state and generated artifacts from the build
  source, including nested workspace outputs.
- `module.nix` defines `services.alloy-server`, including PostgreSQL,
  storage, credentials, and systemd hardening. See
  [Second instance](#second-instance) to run it twice,
  [Game classifier](#game-classifier) for `machineLearning`, and
  [Upgrading from the Node server](#upgrading-from-the-node-server) for a
  host that ran the earlier implementation.
- `module-test.nix` holds the module's two checks. `nixos-module-eval`
  evaluates configurations: production-mode and HTTPS enforcement, including
  environment overrides, the default package, the sandbox and limits on the
  unit, the refusal of the removed `implementation` option, and what
  `machineLearning` adds to the server and as a unit. `nixos-module-vm`
  boots the module in a VM, uploads a clip through the API and waits for its
  renditions, so the sandbox is exercised by the server, Postgres and
  ffmpeg. It also gates the unit's `systemd-analyze security` exposure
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
  `$XDG_RUNTIME_DIR`; the shell exposes it as `alloy-postgres start|stop`.

The top-level `pnpmConfigHook` uses the pnpm executable in `nativeBuildInputs`.
`fetchPnpmDeps` receives that same pinned package explicitly. Neither should
select nixpkgs' default pnpm independently.

## Second instance

`lib.nixosModule { name = "alloy-next"; }` returns the same module with its
options at `services.alloy-next` and its unit `alloy-next.service`;
`nixosModules.default` is `lib.nixosModule { name = "alloy-server"; }`.
The defaults do not follow the name, so a second instance must set its own
`user` and `group`, `port`, `stateDir` (the storage paths follow it unless
set), and `database.name` and `database.user`. With the local PostgreSQL,
`database.user` must equal `user` and, for `ensureDBOwnership`,
`database.name`; both instances must keep the same `database.host`.

```nix
imports = [ (alloy.lib.nixosModule { name = "alloy-next"; }) ];
services.alloy-next = {
  enable = true;
  user = "alloy-next";
  group = "alloy-next";
  port = 2553;
  stateDir = "/var/lib/alloy-next";
  database.name = "alloy-next";
  database.user = "alloy-next";
  publicServerUrl = "https://next.alloy.example.com";
  environmentFile = "/run/secrets/alloy-next.env";
};
```

## Game classifier

`machineLearning.enable` runs `alloy-ml` as `<name>-ml.service` and points the
server at it for upload suggestions. With the default address or `::1`,
systemd holds the port open as `<name>-ml.socket`. The first request starts
the classifier, so it pays for Python startup. After five idle minutes the
process exits and releases its memory. Downloads and their retry delays
survive client disconnects. Health checks that keep calling `/ping` also
keep the process running.

`MACHINE_LEARNING_MODEL_TTL` controls both model eviction and the idle
timeout. Set it to `0` to keep the process and models warm after first use.
Setting `MACHINE_LEARNING_PRELOAD_MODEL`, overriding the bind address or
port through `environment`, or using another host starts the service at
boot and keeps it running. Alloy can start even if the classifier fails.

| Option under `machineLearning` | Default                                         |                                                                                           |
| ------------------------------ | ----------------------------------------------- | ----------------------------------------------------------------------------------------- |
| `enable`                       | `false`                                         | Run the local unit.                                                                       |
| `package`                      | the flake's `alloy-ml`                          |                                                                                           |
| `host`, `port`                 | `127.0.0.1`, `3003`                             | Listen address. A second instance needs its own port.                                     |
| `model`                        | `null`                                          | `ALLOY_ML_MODEL`. `null` leaves the server's default, `zekurio/alloy-game-classifier-v1`. |
| `offline`                      | `false`                                         | Forbid downloads; see [Offline](#offline).                                                |
| `environment`                  | `{ }`                                           | Extra variables for the unit, such as `MACHINE_LEARNING_MODEL_TTL` or `HF_ENDPOINT`.      |
| `url`                          | the local unit's URL when `enable`, else `null` | `ALLOY_ML_URL`. Set it alone to use a classifier that runs elsewhere.                     |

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
someone empties the directory. For the default socket setup, run

```sh
systemctl stop alloy-server-ml.socket alloy-server-ml.service
systemctl clean --what=cache alloy-server-ml.service
systemctl start alloy-server-ml.socket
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
install -Dm644 -t /var/cache/alloy-server-ml/models/game-classification/my-model \
  model.onnx model_config.json labels.json
```

Set `machineLearning.model = "my-model"` to use it. This works before or
after the unit first starts and needs no restart. The files must be readable
by others, as `install -m644` leaves them.

The same command places a bundle without `offline`. The unit cannot write
next to directories that root made, so downloads fail until the tree belongs
to the unit:

```sh
chown -R --reference=/var/cache/alloy-server-ml/ /var/cache/alloy-server-ml/models
```

### Sandbox

The unit runs as a dynamic user under the server's sandbox, with these
differences:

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
`cacert` that `alloy-ml` is built with, not against `security.pki`. Only the
Xet transfers of large files read `/etc/ssl/certs`. For a mirror behind a
private CA, set
`environment.SSL_CERT_FILE = "/etc/ssl/certs/ca-certificates.crt"`.

## Upgrading from the Node server

Releases up to 0.1.8 ran a Node server with a React web app through this
module, and development builds chose between the two servers with
`implementation`. A host on such a configuration changes as follows when its
flake input moves past the removal:

- `implementation` is gone. A configuration that still sets it fails to
  evaluate with a message; delete the line.
- `package` defaults to the Go server, which continues from the same
  database and storage. It applies its own migrations at the first start,
  and they are not reversible: back up the database first if going back
  must stay possible.
- The unit runs under a stricter sandbox than the Node server had: no
  capabilities, a system call filter, restricted address families,
  protected kernel interfaces and, without `accelerationDevices`, no
  writable executable memory.
- `environment.ALLOY_MIGRATIONS_DIR` is no longer read and draws a warning.
  Every other option and variable keeps its meaning. The unit sets
  `ALLOY_ENV`, so `NODE_ENV` is only checked, never read.
- The web app is the SolidJS one and the API lives under `/api/v1`. Old
  clip links, embeds and the OIDC redirect URI keep working.

## Updating pnpm or dependencies

Keep the exact pnpm version in `package.json`; `pnpm/action-setup` in the
workflows reads it from there. When changing it, update the
tarball hash in `pnpm.nix` too. A major-version change also requires reviewing
the Nix builder interface.

Install with the pinned pnpm and commit any intended lockfile changes. If the
dependency store changes, regenerate `hash` in `pnpm-deps.nix`:

1. Temporarily set `hash` to `""`.
2. Run `nix build .#alloy-web --print-build-logs` on an x86_64-linux builder.
3. Copy the reported `got: sha256-...` hash into `hash`.
4. Rebuild with the real hash and run `nix flake check`.

A stale hash goes unnoticed while the old output is still in the store;
`nix build .#alloy-web.pnpmDeps --rebuild` refetches it and reports a mismatch.

Pinning pnpm does not pin nixpkgs' fetcher implementation, so a nixpkgs update
still needs a package build.

## Updating Go dependencies

After a change to `server/go.mod` or `server/go.sum`, regenerate `vendorHash`
in `server-package.nix` the same way as the pnpm `hash`: set it to `""`, run
`nix build .#alloy`, and copy the reported hash. The test check reuses
the package's vendored modules.

## Validation

```sh
pnpm verify
nix flake check
nix build .#alloy
nix build .#alloy-web
nix build .#alloy-ml
nix develop --command pg_isready
```

Entering the dev shell runs its hook, which creates `.env` and starts
Postgres; `pg_isready` then confirms it answers. The `nix` workflow does the
same.

On a non-Linux host, `nix flake check` skips the Linux checks. Use
`nix flake check --all-systems --no-build` to evaluate them, and a Linux
builder for the full check and package build. Evaluation alone does not
validate the dependency hash or offline install.
