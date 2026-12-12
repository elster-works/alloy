# Alloy game classifier

## 1. Components

The Alloy server sends clip frames to `alloy-ml` for game suggestions at upload time. The [runtime guide](README.md) covers installation and configuration.

## 2. Model preparation

[alloy-ml-models](https://github.com/zekurio/alloy-ml-models) prepares the dataset, trains the classifier and exports the bundle described below. To test a local export, point `MACHINE_LEARNING_CACHE_FOLDER` at the models repository's `data/ml/model-cache` directory and request the plain model name.

## 3. Model Bundle Contract

A bundle is three files, plus `model.onnx.data` when the ONNX model stores tensors externally. `alloy-ml` finds a bundle by its model name.

### Model names

A model name is a Hugging Face repository id or a plain name. Anything else is invalid.

| Name                  | Pattern                                                                                           | Directory under `<MACHINE_LEARNING_CACHE_FOLDER>/game-classification/` |
| --------------------- | ------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------- |
| Repository id         | `^[A-Za-z0-9][A-Za-z0-9._-]{0,95}/[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`                               | `_hf/<owner>/<name>/`                                                  |
| Repository id, pinned | the same, followed by `@<revision>`, where the revision matches `[A-Za-z0-9][A-Za-z0-9._-]{0,63}` | `_hf/<owner>/<name>@<revision>/`                                       |
| Plain name            | `^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`, without `..`                                                | `<name>/`                                                              |

- `alloy-ml` downloads a repository id from Hugging Face the first time a request needs it. The three files must be at the repository root. `<revision>` is a branch, a tag or a commit sha.
- A plain name is a bundle placed in the cache folder by hand. `alloy-ml` never downloads it.
- Two names never map to one directory, and no name maps outside the cache folder. `owner/name` and `owner/name@main` are different names.
- Default model name: `zekurio/alloy-game-classifier-v1`.

### Files in a model directory

1. **`model.onnx`**
   - Self-contained ONNX model (opset 17 or 18, no dangling external tensor paths unless stored in the same directory).
   - Input tensor:
     - Name: `pixel_values`
     - Type: `float32`
     - Shape: `[batch, 3, height, width]` (RGB channels, normalized as `(pixel / 255.0 - mean) / std`).
   - Output tensors:
     - `logits`: `float32`, shape `[batch, num_classes]` (raw pre-softmax logits).
     - `embedding`: `float32`, shape `[batch, embedding_dim]` (L2-normalized feature vector).

2. **`model_config.json`**

   ```json
   {
     "schema_version": 1,
     "model_name": "alloy-game-v1",
     "architecture": "convnext_small.fb_in22k_ft_in1k",
     "input_size": [224, 224],
     "resize_mode": "direct",
     "interpolation": "bicubic",
     "mean": [0.485, 0.456, 0.406],
     "std": [0.229, 0.224, 0.225],
     "temperature": 1.0,
     "confidence_threshold": 0.35,
     "ood_energy_threshold": -5.0,
     "num_classes": 64,
     "embedding_dim": 768,
     "trained_at": "2026-12-10T18:00:00Z",
     "metrics": {
       "val_top1": 0.9,
       "test_top1": 0.89,
       "test_top5": 0.97,
       "test_macro_f1": 0.88,
       "ood_auroc": 0.93
     }
   }
   ```
   - `resize_mode`:
     - `"direct"`: resize full image directly to `(width, height)` preserving all 4 corners (HUD, minimap, killfeed).
     - `"letterbox"`: aspect-preserving resize to fit within `(width, height)` and pad symmetrically with black (`(0, 0, 0)`).
   - Inference preprocessing in `alloy-ml` MUST follow `input_size`, `resize_mode`, `interpolation`, `mean`, and `std` from `model_config.json` identically to training/validation.
   - Multi-frame aggregation: given `N` frames from one clip, run batch inference `[N, 3, H, W]`, average `logits` across the `N` frames (`mean_logits = logits.mean(axis=0)`), compute `energy = -T * logsumexp(mean_logits / T)` (where `T = temperature`), compute `probs = softmax(mean_logits / T)`, and mark `isOutOfDistribution = (top1_prob < confidence_threshold) or (energy > ood_energy_threshold)`.

3. **`labels.json`**
   ```json
   {
     "schema_version": 1,
     "labels": [
       {
         "index": 0,
         "slug": "counter-strike-2",
         "name": "Counter-Strike 2",
         "steam_appid": 730,
         "aliases": ["CS2"]
       }
     ]
   }
   ```

---

## 4. `alloy-ml` HTTP API Contract

Default listen address: `0.0.0.0:3003`.

### `GET /ping`

Returns `200 OK` with `text/plain` body `"pong"`.

### `GET /info`

Returns `200 OK` JSON:

```json
{
  "status": "ok",
  "version": "0.1.0",
  "defaultModel": "zekurio/alloy-game-classifier-v1",
  "loadedModels": ["zekurio/alloy-game-classifier-v1"],
  "availableProviders": ["CPUExecutionProvider"],
  "cacheFolder": "/cache"
}
```

### `POST /predict`

Content-Type: `multipart/form-data`.

Form fields:

- `entries` (optional JSON string, modeled on `immich-ml`):
  ```json
  {
    "game-classification": {
      "detection": {
        "modelName": "zekurio/alloy-game-classifier-v1",
        "options": {
          "topK": 5,
          "minScore": 0.1,
          "returnEmbedding": false
        }
      }
    }
  }
  ```
  When omitted, defaults to `game-classification.detection` with `MACHINE_LEARNING_DEFAULT_MODEL`, `topK=5`, `minScore=0.05`, `returnEmbedding=false`.
- `image` or `images`: 1 to 8 uploaded image files (JPEG, PNG, or WebP).

Response `200 OK` JSON:

```json
{
  "game-classification": {
    "modelName": "zekurio/alloy-game-classifier-v1",
    "framesProcessed": 4,
    "isOutOfDistribution": false,
    "oodScore": -7.42,
    "predictions": [
      {
        "slug": "counter-strike-2",
        "name": "Counter-Strike 2",
        "steamAppId": 730,
        "score": 0.942,
        "aliases": ["CS2"]
      }
    ]
  }
}
```

If `returnEmbedding: true`, includes `"embedding": [float, ...]` (mean-pooled L2-normalized embedding across frames).

`modelName` in the response is the name the request asked for.

`/predict` never waits for a download. If the model is a repository id that is not on disk, `alloy-ml` starts downloading it in the background and answers `503` at once:

```json
{
  "detail": "Model 'zekurio/alloy-game-classifier-v1' is downloading from Hugging Face and cannot be used until that is done."
}
```

Every error response is a JSON object with a `detail` field that gives the reason.

| Status | When                                                                                                                              |
| ------ | --------------------------------------------------------------------------------------------------------------------------------- |
| `400`  | Invalid model name, no image, more than 8 images, an empty image, or an image that cannot be decoded                              |
| `404`  | The repository, the revision or a required file does not exist on Hugging Face, or a plain name has no bundle in the cache folder |
| `413`  | An image is larger than 16 MiB                                                                                                    |
| `422`  | `entries` is not valid                                                                                                            |
| `500`  | The bundle on disk has a `model_config.json` or `labels.json` that cannot be used                                                 |
| `503`  | The model is downloading, its download failed, or it is missing and `HF_HUB_OFFLINE` is set                                       |

### `POST /models/prepare`

Reports the state of one model and starts its download if it is missing. It never loads the model into memory. The Alloy server calls it for the admin status page.

Request body, JSON:

```json
{ "modelName": "zekurio/alloy-game-classifier-v1" }
```

No body, `{}` and a `null` or empty `modelName` mean `MACHINE_LEARNING_DEFAULT_MODEL`.

Response `200 OK` JSON:

```json
{
  "version": "0.1.0",
  "modelName": "zekurio/alloy-game-classifier-v1",
  "state": "cached",
  "error": null,
  "config": {
    "modelName": "alloy-game-v1",
    "numClasses": 73,
    "trainedAt": "2026-12-10T17:46:15Z",
    "architecture": "convnext_small.fb_in22k_ft_in1k"
  }
}
```

- `version` is the `alloy-ml` version. `modelName` is the name the request asked for.
- `state` is one of:
  - `loaded`: the model is in memory.
  - `cached`: the bundle is complete on disk.
  - `downloading`: a download is running.
  - `failed`: the model cannot be provided now. The repository, the revision or a required file does not exist, the download failed, the model is missing while `HF_HUB_OFFLINE` is set, a plain name has no bundle, or `model_config.json` or `labels.json` cannot be used.
- `error` is one sentence that names the repository or the directory when `state` is `failed`, and `null` otherwise.
- `config` is set when `state` is `loaded` or `cached`, and `null` otherwise. It holds `model_name`, `num_classes`, `trained_at` and `architecture` from the bundle's `model_config.json`. `trainedAt` is `null` when the bundle has no `trained_at`.

An invalid model name is `400` with `detail`. A malformed body is `422`.

### Downloads

- A download belongs to the service, not to the request that started it. `alloy-ml` runs one at a time per model, and a client that disconnects does not stop it.
- `alloy-ml` fetches the files into a staging directory and renames the finished bundle to its model directory. A model directory either does not exist or is complete.
- After a failed download, `alloy-ml` answers with that failure for 60 seconds and starts no new download for the model. The first `/predict` or `/models/prepare` after that tries again.
- Shutdown cancels running downloads and deletes their staging directories.
- With `HF_HUB_OFFLINE=true`, `alloy-ml` downloads nothing.

---

## 5. Alloy Server & Web Integration Contract

### Settings

The classifier is an admin setting, `gameIdentification` in the runtime configuration (`getAdminConfig`), edited under Settings → Administration → Game suggestions and saved with `updateAdminGameIdentificationConfig`:

- `enabled` (boolean, default `true`).
- `url` (the `alloy-ml` base URL, default none; `ALLOY_ML_URL` sets the default).
- `model` (a Hugging Face repository id or a plain bundle name, default `zekurio/alloy-game-classifier-v1`; `ALLOY_ML_MODEL` sets the default).

Game identification is on while `enabled` is true and `url` is set. A saved value wins over the environment, and a change applies to the next request.

`ALLOY_ML_TIMEOUT_MS` (integer, default `10000`, range `1000..60000`) is read at startup only.

`getAdminGameIdentificationStatus` calls `alloy-ml`'s `POST /models/prepare` for the configured model and reports `disabled`, `unconfigured`, `unreachable`, `downloading`, `ready` or `failed`. The settings page polls it while a model downloads.

The API contract is `api/openapi.yaml`; the operations below are named by their `operationId`.

### `GET /api/v1/instance` (`getInstance`)

`InstanceInfo` reports whether a classifier is configured:

```ts
export type InstanceInfo = {
  version: string
  uploadLimits: UploadLimits
  gameIdentificationEnabled: boolean
}
```

`gameIdentificationEnabled` is `true` while the setting is enabled and has a URL. It says nothing about `alloy-ml` being reachable.

### `POST /api/v1/games/identify` (`identifyGame`)

- Requires an authenticated session, rate-limited to 20 requests per minute per user.
- Accepts `multipart/form-data` with 1 to 5 image files under field name `frames` (each <= 2 MiB and <= 4,194,304 pixels, total body <= 10 MiB, JPEG/PNG/WebP).
- Returns `503 game_identification_disabled` while game identification is off, `503 upstream_unavailable` if `alloy-ml` is unreachable, times out, or answers 5xx (which includes a model that is still downloading), and `502 upstream_error` for any other status or an unusable body.
- Forwards frames to `alloy-ml`'s `POST /predict`.
- Resolves each predicted game name and its aliases against the catalogue rows Alloy already has (`game`), and if there is none, searches SteamGridDB read-only to attach a matching `CatalogGameSearchResult` (`catalogMatch`) without persisting unpicked rows. The client passes `catalogMatch.id` to `resolveGame` when the user picks that suggestion.
- When `alloy-ml` marks the frames out of distribution, `isOutOfDistribution` is `true` and `items` is empty.
- Response JSON (`IdentifyGameResponse`):

  ```ts
  export type GameIdentifySuggestion = {
    name: string
    slug: string
    confidence: number
    steamAppId: number | null
    game: GameRef | null
    catalogMatch: CatalogGameSearchResult | null
  }

  export type IdentifyGameResponse = {
    modelName: string
    isOutOfDistribution: boolean
    items: GameIdentifySuggestion[]
  }
  ```
