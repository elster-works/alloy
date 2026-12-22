# Releasing

Funkbild has a single long-lived branch (`main`) for stable releases and release candidates.
Releases are cut on demand by the **publish** workflow, tagged `vX.Y.Z` or `vX.Y.Z-rc.N`, and
named after the tag.

Server distribution is handled by the Nix flake package and NixOS module. We do
not attach server artifacts to GitHub Releases. The same Nix build is also
published as a container image (see [Container images](#container-images)).

## Cutting a release

Dispatch the **publish** workflow from the Actions tab (it only runs on
`main`). Pick a `bump` of `patch`, `minor`, or `major`, or set an exact
`version` override. The workflow then:

1. Reads the published releases and chooses the version. If they cannot be
   read, the run fails. It does not treat the version as unpublished.
2. Prepares the version commit locally on `main`. When resuming an unpublished
   tag, it checks out the existing tagged commit. If container images of this
   version from another commit exist, the run stops here.
3. Checks formatting, lint, types and the generated API client. It runs the
   unit tests, Go vet, the server tests against PostgreSQL, and the Chromium
   workflows against the production web build on that same commit.
4. For a new tag, pushes the verified commit and tag `vX.Y.Z` atomically.
   If `main` moved ahead during testing, the push fails and the next dispatch
   tests the new head.
5. Builds and pushes the server and classifier container images tagged with the
   release version, unless an earlier attempt already pushed them from this
   commit. Then it publishes the GitHub Release with categorized generated
   notes.
6. Makes a stable release the latest one on GitHub and moves the `latest`
   container image tags to it, if no newer stable version is published.

`scripts/release.mjs` makes these decisions; `pnpm test:unit` tests it.

## Release candidates

Set an exact version such as `1.0.0-rc.1`. The workflow marks the GitHub
Release as a prerelease and publishes the versioned image without moving
`latest`. After a published candidate, specify the next version explicitly,
for example `1.0.0-rc.2` or `1.0.0`.

## Backfills

A version older than the newest published stable release or the version on
`main` needs the `backfill` input as well. Examples are `1.1.5` once `1.2.0` is
out, and `1.2.1` while `main` is at `2.0.0-rc.1`. Without the input the run
stops, since such a version is more often a typing error. The version commit of
a backfill is reachable from its tag only, so `main` keeps the newer version.

GitHub's latest release and both `latest` image tags move only to the newest
stable version. In these examples, `1.2.1` becomes the latest and `1.1.5` does
not.

The workflow builds a new tag from `main`. To release a fix for an older line
instead, commit it there with that version in `package.json`, push the tag
`vX.Y.Z` yourself, and dispatch **publish** with the same `version` and
`backfill`. It then releases the tagged commit.

## Container images

Container images are built from the flake and pushed to GitHub Container
Registry:

- `ghcr.io/elster-works/funkbild` (`.#dockerImage`): the server image. Exposes
  port 2552 and stores uploads in the `/data` volume.
- `ghcr.io/elster-works/funkbild-ml` (`.#mlDockerImage`): the optional game
  classifier image. Exposes port 3003 and stores downloaded models in the
  `/cache` volume.

Both images share the same three kinds of tags:

| Tag        | Pushed by                | Meaning                                                                                |
| ---------- | ------------------------ | -------------------------------------------------------------------------------------- |
| `X.Y.Z`    | **publish**, `image` job | The release `vX.Y.Z` (no `v` prefix). Built from the tagged commit; never overwritten. |
| `latest`   | **publish**, `promote`   | Points at the newest stable release. Moves only after the GitHub Release is published. |
| `unstable` | **dev image** workflow   | The head of `main`. Rebuilt on every merge that touches image inputs.                  |

`unstable` is not a release: it carries the version checked into `main` (the
last release's version), so it is not a pinned or reproducible reference.
Docs-only merges do not rebuild it. Pin `X.Y.Z` (or an image digest) for
anything you want to stay put.

Images built from a clean checkout name their commit in the
`org.opencontainers.image.revision` label.

If a publish run fails after the `image` job, `X.Y.Z` can exist while
`latest` and the GitHub Release do not. Dispatching **publish** again converges
as described under [Recovery](#recovery). It keeps an image whose label names
the release commit and stops at one that names another commit or none.

## Changelog policy

The publish workflow asks GitHub for notes on the pull requests merged since
the last release, sorted into the categories in `.github/release.yml`. Give
each pull request one `changelog:*` label; `changelog:skip` excludes it from
release notes, and a pull request without a label is listed under "Other
changes". Commits pushed to `main` without a pull request appear only in the
notes' "Full Changelog" comparison.

## Version policy

The checked-in version in `package.json` is the source of truth and always
matches the newest release tag that is not a [backfill](#backfills). The
publish workflow is the only thing that bumps it. The server reports it in `GET /api/v1/instance`, the web app shows
it in its settings, and the Nix packages of the server and the web app and
the container image tag use it.

## Recovery

The workflow converges on finishing a pending release instead of duplicating
it:

- If validation fails, the workflow leaves the remote branch and tags
  unchanged. Fix `main` and dispatch again.
- A run fails after the release commit and tag were pushed: dispatch again.
  Preflight detects that the checked-in version has no published release and
  finishes it from the exact tagged commit instead of bumping again. For a
  backfill, set the same `version` and `backfill` again, as `main` does not
  know about it.
- The run stopped because the releases or images could not be read: nothing was
  changed in that step. Dispatch again once GitHub answers.
- A release was published with bad notes: delete the release and keep the tag,
  then dispatch again. The images stay as they are.
- The images of a version are from another commit, for example because its tag
  was deleted and `main` moved on: release the next version.
- Only `promote` failed: the release is published, so dispatching again would
  cut the next release. Re-run the failed job from the workflow run instead. It
  leaves `latest` alone if a newer stable version was published meanwhile.
