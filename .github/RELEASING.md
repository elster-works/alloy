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
   read, the run fails rather than treating a version as unpublished.
2. Prepares the version commit locally on `main`. When resuming an unpublished
   tag, it checks out the existing tagged commit.
3. Checks formatting, lint, types and the generated API client. It runs the
   unit tests, Go vet, the server tests against PostgreSQL, and the Chromium
   workflows against the production web build on that same commit.
4. For a new tag, pushes the verified commit and tag `vX.Y.Z` atomically.
   If `main` moved ahead during testing, the push fails and the next dispatch
   tests the new head.
5. Builds and pushes the server and classifier container images tagged with the
   release version, then publishes the GitHub Release with categorized generated
   notes.
6. Makes a stable release the latest one on GitHub and moves the `latest`
   container image tags to it, unless a newer stable version is already
   published.

## Release candidates

Set an exact version such as `1.0.0-rc.1`. The workflow marks the GitHub
Release as a prerelease and publishes the versioned image without moving
`latest`. After a published candidate, specify the next version explicitly,
for example `1.0.0-rc.2` or `1.0.0`.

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

## Changelog policy

The publish workflow asks GitHub for notes on the pull requests merged since
the last release, sorted into the categories in `.github/release.yml`. Give
each pull request one `changelog:*` label; `changelog:skip` excludes it from
release notes, and a pull request without a label is listed under "Other
changes". Commits pushed to `main` without a pull request appear only in the
notes' "Full Changelog" comparison.

## Version policy

The checked-in version in `package.json` is the source of truth and always
matches the latest release tag. The publish workflow is the only thing that
bumps it. The server reports it in `GET /api/v1/instance`, the web app shows
it in its settings, and the Nix packages of the server and the web app and
the container image tag use it.

## Recovery

The workflow converges on finishing a pending release instead of duplicating
it:

- If validation fails, the workflow leaves the remote branch and tags
  unchanged. Fix `main` and dispatch again.
- A run fails after the release commit and tag were pushed: dispatch again.
  Preflight detects that the checked-in version has no published release and
  finishes it from the exact tagged commit instead of bumping again.
- The run stopped because the releases could not be read: nothing was changed.
  Dispatch again once GitHub answers.
- A release was published with bad notes: delete the release and keep the tag,
  then dispatch again.
- Only `promote` failed: the release is published, so dispatching again would
  cut the next release. Re-run the failed job from the workflow run instead. It
  leaves `latest` alone if a newer stable version was published meanwhile.
