# funkbild-ml

`funkbild-ml` guesses which game the frames of a clip show. It is a FastAPI service that runs an exported ONNX model with ONNX Runtime and needs no PyTorch. The Funkbild server names the model in each request. `funkbild-ml` downloads that model from Hugging Face the first time a request needs it, keeps it in a cache folder, and unloads it from memory after it has been idle for a while.

## Model names

A model name is one of two things.

| Name                  | Example                                         | Directory under `<MACHINE_LEARNING_CACHE_FOLDER>/game-classification/` | Downloaded |
| --------------------- | ----------------------------------------------- | ---------------------------------------------------------------------- | ---------- |
| Repository id         | `elster-works/funkbild-game-classifier-v1`      | `_hf/elster-works/funkbild-game-classifier-v1/`                        | yes        |
| Repository id, pinned | `elster-works/funkbild-game-classifier-v1@v1.0` | `_hf/elster-works/funkbild-game-classifier-v1@v1.0/`                   | yes        |
| Plain name            | `funkbild-game-v1`                              | `funkbild-game-v1/`                                                    | no         |

A repository id is `owner/name` on Hugging Face. `@revision` pins a branch, a tag or a commit sha. It must match

```text
^[A-Za-z0-9][A-Za-z0-9._-]{0,95}/[A-Za-z0-9][A-Za-z0-9._-]{0,95}(@[A-Za-z0-9][A-Za-z0-9._-]{0,63})?$
```

A plain name has no `/`, matches `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$` and does not contain `..`. It names a bundle you put in the cache folder yourself. `funkbild-ml` never downloads a plain name.

`funkbild-ml` rejects every other name with `400`. It strips whitespace around a name before it checks it.

Two names never share a directory. Every path component starts with a letter or digit, so no name can be `.` or `..` or leave the cache folder. No plain name can be `_hf`, and `@` cannot occur inside a repository name or a revision.

`owner/name` and `owner/name@main` are different names with different directories. `funkbild-ml` resolves a branch when it downloads and does not look for newer commits afterwards. Delete the model directory to download again, or pin a tag or commit.

## Model bundle

A model directory holds these files. A repository must have them at its root.

```text
model.onnx
model_config.json
labels.json
model.onnx.data      optional, external tensor data
```

[SPEC.md](SPEC.md) describes their contents. In a bundle it downloaded, `funkbild-ml` also writes `download.json` with the repository, the revision it was asked for and the commit the files are from. It is a note for you. `funkbild-ml` does not read it, and a bundle without one works.

## Downloads

`POST /predict` and `POST /models/prepare` start a download when the model is a repository id and its directory is missing or lacks one of the three required files. No request waits for the download. It runs in the background, one at a time per model, and it continues when the client that started it disconnects.

`funkbild-ml` first looks up which commit the branch or tag points at and then fetches every file at that commit. If the branch moves during the download, the bundle is still the one of the earlier commit. An interrupted download starts over with a new lookup, so its files never complete a bundle of another commit.

`funkbild-ml` fetches `model_config.json` and `labels.json` first and checks that they parse. Then it fetches `model.onnx`, and `model.onnx.data` if the repository has one. The files go to a staging directory, `_hf/.download-<random>/`. When all of them are there, `funkbild-ml` renames the finished bundle to the model directory. A model directory therefore either does not exist or is complete. A directory that lacks a required file counts as missing, and the download replaces it.

When a download fails, `funkbild-ml` remembers the error for that model. For the next 60 seconds it answers with that error and starts no new download. The first request after that tries again.

Shutdown cancels running downloads and deletes their staging directories. If the process is killed instead, the staging directory stays, and the next start deletes it. Gunicorn workers share the disk cache. A file lock serializes downloads of each repository revision and protects staging files during worker restarts.

`huggingface-hub` does the downloading and reads its own environment variables. `HF_ENDPOINT` selects a mirror. `HF_TOKEN` gives access to private and gated repositories. `HF_HOME`, by default `~/.cache/huggingface`, must be writable, because large files arrive through Xet and Xet keeps working files there. If it cannot be writable, set `HF_HUB_DISABLE_XET=1`.

With `HF_HUB_OFFLINE=true`, `funkbild-ml` downloads nothing and serves only what is in the cache folder.

## Configuration

| Variable                                  | Default                                    | Description                                                                 |
| ----------------------------------------- | ------------------------------------------ | --------------------------------------------------------------------------- |
| `MACHINE_LEARNING_HOST`                   | `0.0.0.0`                                  | Listen address                                                              |
| `MACHINE_LEARNING_PORT`                   | `3003`                                     | Listen port                                                                 |
| `MACHINE_LEARNING_CACHE_FOLDER`           | `./cache`                                  | Folder for model bundles. Must be writable unless offline                   |
| `MACHINE_LEARNING_DEFAULT_MODEL`          | `elster-works/funkbild-game-classifier-v1` | Model name used when a request names none                                   |
| `MACHINE_LEARNING_MODEL_TTL`              | `300`                                      | Idle seconds before a model is unloaded from memory. `0` disables           |
| `MACHINE_LEARNING_MODEL_TTL_POLL_S`       | `10`                                       | Seconds between idle checks                                                 |
| `MACHINE_LEARNING_WORKERS`                | `1`                                        | Gunicorn processes. Each has a separate in-memory cache and inference pool. |
| `MACHINE_LEARNING_WORKER_TIMEOUT`         | `120`                                      | Seconds before Gunicorn replaces an unresponsive worker.                    |
| `MACHINE_LEARNING_REQUEST_THREADS`        | `4`                                        | Worker threads for model loading and inference                              |
| `MACHINE_LEARNING_MODEL_INTER_OP_THREADS` | `1`                                        | ONNX Runtime inter-op thread count                                          |
| `MACHINE_LEARNING_MODEL_INTRA_OP_THREADS` | `2`                                        | ONNX Runtime intra-op thread count                                          |
| `MACHINE_LEARNING_PRELOAD_MODEL`          | unset                                      | Model name to load into memory at startup                                   |
| `HF_HUB_OFFLINE`                          | `false`                                    | `true` forbids downloads                                                    |

If the preload model is on disk, startup waits until it is loaded. If it has to be downloaded first, startup does not wait, and `funkbild-ml` loads the model when the download is done. If it cannot be provided, `funkbild-ml` logs the reason and starts without it.

`MACHINE_LEARNING_HF_REPO` and `MACHINE_LEARNING_MODEL_URL` no longer exist. The model name is the only source of a download.

## Local development

Dataset preparation, training and ONNX export live in [funkbild-ml-models](https://github.com/elster-works/funkbild-ml-models). To use its local exports, set `MACHINE_LEARNING_CACHE_FOLDER` to the absolute path of that checkout’s `data/ml/model-cache` directory.

```bash
cd machine-learning
uv sync
MACHINE_LEARNING_CACHE_FOLDER=../data/ml/model-cache uv run funkbild-ml
```

Run the test suite. It replaces `huggingface_hub.hf_hub_download` with a fake and uses no network.

```bash
cd machine-learning
uv run pytest
```

## Docker

The container image is built from the Nix flake (`.#mlDockerImage`) and
published at `ghcr.io/elster-works/funkbild-ml` with the same `X.Y.Z`, `latest`,
and `unstable` tags as the server image. It includes nixpkgs' ONNX Runtime with
OpenVINO support and contains no model. This container downloads the default
model into the `funkbild-ml-cache` volume when the first request asks for it.

```bash
docker run --rm -p 3003:3003 -v funkbild-ml-cache:/cache ghcr.io/elster-works/funkbild-ml:latest
```

To build and load the image locally from this repository:

```bash
nix build .#mlDockerImage && docker load < result
```

The image sets `MACHINE_LEARNING_CACHE_FOLDER=/cache` and `HF_HOME=/cache/huggingface`, and runs as uid 10001. If you mount a host directory at `/cache`, that uid must be able to write to it.

To run without network access, fill the cache folder first and add `-e HF_HUB_OFFLINE=true`.

## HTTP endpoints

### `GET /ping`

Returns `200` with the plain text `pong`.

### `GET /info`

Returns the service version, the default model, the models in memory, the available ONNX Runtime providers and the cache folder.

### `POST /predict`

Takes `multipart/form-data` with 1 to 8 JPEG, PNG or WebP files under `images`, and an optional `entries` JSON field that names the model and the options. It returns the predicted games and the out-of-distribution energy score. [SPEC.md](SPEC.md) has the formats.

If the model is not on disk, `/predict` does not wait for it. It starts the download and answers `503` at once.

```json
{
  "detail": "Model 'elster-works/funkbild-game-classifier-v1' is downloading from Hugging Face and cannot be used until that is done."
}
```

Every error response is a JSON object with a `detail` field that gives the reason.

| Status | When                                                                                                                              |
| ------ | --------------------------------------------------------------------------------------------------------------------------------- |
| `400`  | Invalid model name, no image, more than 8 images, an empty image, or an image that cannot be decoded                              |
| `404`  | The repository, the revision or a required file does not exist on Hugging Face, or a plain name has no bundle in the cache folder |
| `413`  | An image is larger than 16 MiB                                                                                                    |
| `422`  | `entries` is not valid                                                                                                            |
| `500`  | The bundle on disk has a `model_config.json`, `labels.json` or `model.onnx` that cannot be used                                   |
| `503`  | The model is downloading, its download failed, or it is missing and `HF_HUB_OFFLINE` is set                                       |

### `POST /models/prepare`

Reports the state of a model and starts its download if it is missing. It never loads the model into memory. The body is JSON.

```json
{ "modelName": "elster-works/funkbild-game-classifier-v1" }
```

No body, `{}` and a `null` or empty `modelName` all mean the default model. The response is `200`.

```json
{
  "version": "0.1.0",
  "modelName": "elster-works/funkbild-game-classifier-v1",
  "state": "cached",
  "error": null,
  "config": {
    "modelName": "funkbild-game-v1",
    "numClasses": 73,
    "trainedAt": "2026-12-10T17:46:15Z",
    "architecture": "convnext_small.fb_in22k_ft_in1k"
  }
}
```

`modelName` is the name the request asked for. `config` comes from the bundle's `model_config.json`, where `trainedAt` may be `null`.

| `state`       | Meaning                                            | `error`      | `config` |
| ------------- | -------------------------------------------------- | ------------ | -------- |
| `loaded`      | The model is in memory                             | `null`       | set      |
| `cached`      | The bundle is complete on disk and not in memory   | `null`       | set      |
| `downloading` | A download is running                              | `null`       | `null`   |
| `failed`      | The model cannot be provided now. `error` says why | one sentence | `null`   |

`failed` covers a repository, revision or file that does not exist, a download that failed, a missing model while `HF_HUB_OFFLINE` is set, a plain name without a bundle, a bundle whose `model_config.json` or `labels.json` cannot be used, and a bundle that did not load. `error` names the repository or the directory. After a failed download the state stays `failed` for 60 seconds. The first call after that starts a new download and reports `downloading`.

`cached` does not say that the model works. Only loading it shows that, and `/models/prepare` never does. When `/predict` or the preload fails to load a bundle, the state is `failed` with that reason until one of the bundle's files changes or a later load succeeds. `funkbild-ml` keeps this in memory, so after a restart the state is `cached` again until something loads the model. With several Gunicorn workers the answer is that of the worker the request reached.

An invalid model name is `400` with `detail`. A body that is not JSON, is not an object, has a `modelName` that is not a string, or has an unknown field is `422`.
