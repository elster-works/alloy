"""ONNX Runtime game classifier with config-driven preprocessing and OOD scoring."""

from __future__ import annotations

import gc
import json
from collections.abc import Sequence
from io import BytesIO
from pathlib import Path
from typing import Any, TypeVar

import numpy as np
import onnxruntime as ort
from PIL import Image, ImageOps, UnidentifiedImageError
from pydantic import BaseModel, ValidationError

from alloy_ml.errors import InvalidBundleError, InvalidImageError, summarize
from alloy_ml.schemas import LabelEntry, LabelsFile, ModelConfig

PREFERRED_PROVIDERS: tuple[str, ...] = (
    "CUDAExecutionProvider",
    "OpenVINOExecutionProvider",
    "CoreMLExecutionProvider",
    "CPUExecutionProvider",
)

SUPPORTED_IMAGE_FORMATS: frozenset[str] = frozenset({"JPEG", "PNG", "WEBP"})

INTERPOLATION_MAP: dict[str, Image.Resampling] = {
    "bicubic": Image.Resampling.BICUBIC,
    "bilinear": Image.Resampling.BILINEAR,
}

_Schema = TypeVar("_Schema", bound=BaseModel)


def select_execution_providers() -> list[str]:
    """Return available ONNX Runtime execution providers in priority order."""
    available = set(ort.get_available_providers())
    selected = [provider for provider in PREFERRED_PROVIDERS if provider in available]
    if selected:
        return selected
    fallback = list(ort.get_available_providers())
    return fallback if fallback else ["CPUExecutionProvider"]


def _read_bundle_file(model_dir: Path, filename: str, schema: type[_Schema]) -> _Schema:
    try:
        raw = json.loads((model_dir / filename).read_text(encoding="utf-8"))
        return schema.model_validate(raw)
    except ValidationError as exc:
        first = exc.errors(include_url=False)[0]
        where = ".".join(str(part) for part in first["loc"])
        reason = f"{where}: {first['msg']}" if where else first["msg"]
    except OSError as exc:
        reason = exc.strerror or summarize(exc)
    except ValueError as exc:
        reason = summarize(exc)
    raise InvalidBundleError(model_dir, f"{filename}: {reason.rstrip('.')}.")


def read_bundle_metadata(model_dir: Path) -> tuple[ModelConfig, list[LabelEntry]]:
    """Read `model_config.json` and `labels.json`, with the labels in index order.

    Raises InvalidBundleError when a file is missing, is not valid JSON, does
    not match its schema, or the labels do not number 0..num_classes-1.
    """
    config = _read_bundle_file(model_dir, "model_config.json", ModelConfig)
    labels_file = _read_bundle_file(model_dir, "labels.json", LabelsFile)
    labels = sorted(labels_file.labels, key=lambda entry: entry.index)
    if [entry.index for entry in labels] != list(range(config.num_classes)):
        raise InvalidBundleError(
            model_dir,
            f"labels.json: the indices are not exactly 0..{config.num_classes - 1} "
            f"(num_classes is {config.num_classes}).",
        )
    return config, labels


class GameClassifier:
    """Loads an exported ONNX game classifier bundle and runs multi-frame inference."""

    def __init__(
        self,
        model_dir: Path,
        *,
        inter_op_threads: int = 1,
        intra_op_threads: int = 2,
    ) -> None:
        self.model_dir = model_dir
        onnx_path = model_dir / "model.onnx"
        if not onnx_path.is_file():
            raise FileNotFoundError(f"Missing required model file: {onnx_path}")

        self.config, self.labels = read_bundle_metadata(model_dir)

        self._mean = np.array(self.config.mean, dtype=np.float32).reshape(1, 1, 3)
        self._std = np.array(self.config.std, dtype=np.float32).reshape(1, 1, 3)
        self._resample = INTERPOLATION_MAP[self.config.interpolation]
        self._target_height, self._target_width = self.config.input_size

        sess_options = ort.SessionOptions()
        sess_options.inter_op_num_threads = inter_op_threads
        sess_options.intra_op_num_threads = intra_op_threads
        sess_options.execution_mode = ort.ExecutionMode.ORT_SEQUENTIAL
        sess_options.graph_optimization_level = (
            ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        )

        self.providers = select_execution_providers()
        self._session: ort.InferenceSession | None = ort.InferenceSession(
            str(onnx_path),
            sess_options=sess_options,
            providers=self.providers,
        )

        input_names = {item.name for item in self._session.get_inputs()}
        output_names = {item.name for item in self._session.get_outputs()}
        if "pixel_values" not in input_names:
            raise ValueError(
                f"ONNX model is missing expected input 'pixel_values'; found {sorted(input_names)}"
            )
        if "logits" not in output_names:
            raise ValueError(
                f"ONNX model is missing expected output 'logits'; found {sorted(output_names)}"
            )
        self._has_embedding = "embedding" in output_names

    @property
    def is_loaded(self) -> bool:
        return self._session is not None

    def close(self) -> None:
        """Release the ONNX Runtime session and free model memory."""
        self._session = None
        gc.collect()

    def preprocess_image(self, image_bytes: bytes) -> np.ndarray:
        """Decode, orient, resize, and normalize one image frame to CHW float32."""
        if not image_bytes:
            raise InvalidImageError("Empty image payload.")

        try:
            with Image.open(BytesIO(image_bytes)) as opened:
                img_format = (opened.format or "").upper()
                if img_format not in SUPPORTED_IMAGE_FORMATS:
                    raise InvalidImageError(
                        f"Unsupported image format '{img_format or 'unknown'}'. Expected JPEG, PNG, or WebP."
                    )
                opened.load()
                oriented = ImageOps.exif_transpose(opened)
                rgb = oriented.convert("RGB") if oriented.mode != "RGB" else oriented
                resized = self._resize(rgb)
                arr = np.asarray(resized, dtype=np.float32) / 255.0
        except InvalidImageError:
            raise
        except (UnidentifiedImageError, OSError, ValueError) as exc:
            raise InvalidImageError(f"Could not decode image: {exc}") from exc

        normalized = (arr - self._mean) / self._std
        return np.transpose(normalized, (2, 0, 1))

    def _resize(self, img: Image.Image) -> Image.Image:
        target_w = self._target_width
        target_h = self._target_height
        if self.config.resize_mode == "direct":
            return img.resize((target_w, target_h), resample=self._resample)

        scale = min(target_w / img.width, target_h / img.height)
        new_w = max(1, round(img.width * scale))
        new_h = max(1, round(img.height * scale))
        fitted = img.resize((new_w, new_h), resample=self._resample)
        canvas = Image.new("RGB", (target_w, target_h), (0, 0, 0))
        pad_x = (target_w - new_w) // 2
        pad_y = (target_h - new_h) // 2
        canvas.paste(fitted, (pad_x, pad_y))
        return canvas

    def predict(
        self,
        frames: Sequence[bytes],
        *,
        model_name: str,
        top_k: int = 5,
        min_score: float = 0.05,
        return_embedding: bool = False,
    ) -> dict[str, Any]:
        """Run batched multi-frame inference and aggregate logits across frames."""
        if not frames:
            raise InvalidImageError("At least one image frame is required.")
        session = self._session
        if session is None:
            raise RuntimeError("Model session has been unloaded.")

        tensors = [self.preprocess_image(frame) for frame in frames]
        batch = np.ascontiguousarray(np.stack(tensors, axis=0), dtype=np.float32)

        output_names = (
            ["logits", "embedding"]
            if return_embedding and self._has_embedding
            else ["logits"]
        )
        outputs = session.run(output_names, {"pixel_values": batch})

        logits = np.asarray(outputs[0], dtype=np.float64)
        if logits.ndim != 2 or logits.shape[1] != self.config.num_classes:
            raise RuntimeError(
                f"Unexpected logits shape {logits.shape}; expected ({len(frames)}, {self.config.num_classes})"
            )

        mean_logits = logits.mean(axis=0)
        temperature = float(self.config.temperature)
        scaled = mean_logits / temperature
        max_scaled = float(np.max(scaled))
        exp_scaled = np.exp(scaled - max_scaled)
        sum_exp = float(np.sum(exp_scaled))
        logsumexp = max_scaled + float(np.log(sum_exp))
        energy = -temperature * logsumexp
        probs = exp_scaled / sum_exp

        top1_prob = float(np.max(probs))
        is_ood = bool(
            (top1_prob < self.config.confidence_threshold)
            or (energy > self.config.ood_energy_threshold)
        )

        ranked_indices = np.argsort(-probs)[:top_k]
        predictions: list[dict[str, Any]] = []
        for idx in ranked_indices:
            score = float(probs[int(idx)])
            if score < min_score:
                continue
            label = self.labels[int(idx)]
            predictions.append(
                {
                    "slug": label.slug,
                    "name": label.name,
                    "steamAppId": label.steam_appid,
                    "score": round(score, 6),
                    "aliases": list(label.aliases),
                }
            )

        result: dict[str, Any] = {
            "modelName": model_name,
            "framesProcessed": len(frames),
            "isOutOfDistribution": is_ood,
            "oodScore": round(float(energy), 6),
            "predictions": predictions,
        }

        if return_embedding and self._has_embedding and len(outputs) > 1:
            embeddings = np.asarray(outputs[1], dtype=np.float64)
            mean_embedding = embeddings.mean(axis=0)
            norm = float(np.linalg.norm(mean_embedding))
            if norm > 0.0:
                mean_embedding = mean_embedding / norm
            result["embedding"] = [float(v) for v in mean_embedding.tolist()]

        return result
