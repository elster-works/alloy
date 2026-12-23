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

from funkbild_ml.errors import InvalidBundleError, InvalidImageError, summarize
from funkbild_ml.schemas import LabelEntry, LabelsFile, ModelConfig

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
    available = ort.get_available_providers()
    selected = [provider for provider in PREFERRED_PROVIDERS if provider in available]
    return selected or available or ["CPUExecutionProvider"]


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
    if len(labels) != config.num_classes or any(
        entry.index != i for i, entry in enumerate(labels)
    ):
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

        self._mean = np.array(self.config.mean, dtype=np.float32)
        self._std = np.array(self.config.std, dtype=np.float32)
        self._resample = INTERPOLATION_MAP[self.config.interpolation]

        sess_options = ort.SessionOptions()
        sess_options.inter_op_num_threads = inter_op_threads
        sess_options.intra_op_num_threads = intra_op_threads
        sess_options.execution_mode = ort.ExecutionMode.ORT_SEQUENTIAL
        sess_options.graph_optimization_level = (
            ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        )

        self.providers = select_execution_providers()
        try:
            self._session: ort.InferenceSession | None = ort.InferenceSession(
                str(onnx_path),
                sess_options=sess_options,
                providers=self.providers,
            )
        except Exception as exc:
            raise InvalidBundleError(model_dir, summarize(exc)) from exc

        inputs = {item.name: item.shape for item in self._session.get_inputs()}
        outputs = {item.name: item.shape for item in self._session.get_outputs()}
        if "pixel_values" not in inputs:
            raise InvalidBundleError(
                model_dir,
                f"ONNX model is missing expected input 'pixel_values'; found {sorted(inputs)}",
            )
        pixel_shape = inputs["pixel_values"]
        if len(pixel_shape) != 4 or (
            isinstance(pixel_shape[1], int) and pixel_shape[1] != 3
        ):
            raise InvalidBundleError(
                model_dir,
                f"ONNX model expects pixel_values shape {pixel_shape}, "
                f"expected 4D NCHW with 3 channels",
            )
        # Either side may be open in the export, which then takes any size.
        size = pixel_shape[-2:]
        if any(
            isinstance(side, int) and side != configured
            for side, configured in zip(size, self.config.input_size, strict=True)
        ):
            raise InvalidBundleError(
                model_dir,
                f"ONNX model takes images of {size}, but input_size is "
                f"{list(self.config.input_size)}",
            )
        if "logits" not in outputs:
            raise InvalidBundleError(
                model_dir,
                f"ONNX model is missing expected output 'logits'; found {sorted(outputs)}",
            )
        logits_shape = outputs["logits"]
        if len(logits_shape) != 2:
            raise InvalidBundleError(
                model_dir,
                f"ONNX model outputs logits shape {logits_shape}, expected 2D [batch, classes]",
            )
        # The export may leave the size open, in which case predict() checks it.
        classes = logits_shape[-1]
        if isinstance(classes, int) and classes != self.config.num_classes:
            raise InvalidBundleError(
                model_dir,
                f"ONNX model tells {classes} classes apart, but num_classes is "
                f"{self.config.num_classes}",
            )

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
                ImageOps.exif_transpose(opened, in_place=True)
                rgb = opened if opened.mode == "RGB" else opened.convert("RGB")
                pixels = np.array(self._resize(rgb), dtype=np.float32)
        except InvalidImageError:
            raise
        except (UnidentifiedImageError, OSError, ValueError) as exc:
            raise InvalidImageError(f"Could not decode image: {exc}") from exc

        pixels /= 255.0
        pixels -= self._mean
        pixels /= self._std
        return pixels.transpose(2, 0, 1)

    def _resize(self, img: Image.Image) -> Image.Image:
        target_h, target_w = self.config.input_size
        if self.config.resize_mode == "direct":
            return img.resize((target_w, target_h), resample=self._resample)

        scale = min(target_w / img.width, target_h / img.height)
        new_w = max(1, round(img.width * scale))
        new_h = max(1, round(img.height * scale))
        fitted = img.resize((new_w, new_h), resample=self._resample)
        canvas = Image.new("RGB", (target_w, target_h), (0, 0, 0))
        canvas.paste(fitted, ((target_w - new_w) // 2, (target_h - new_h) // 2))
        return canvas

    def predict(
        self,
        frames: Sequence[bytes],
        *,
        model_name: str,
        top_k: int = 5,
        min_score: float = 0.05,
    ) -> dict[str, Any]:
        """Run batched multi-frame inference and aggregate logits across frames."""
        if not frames:
            raise InvalidImageError("At least one image frame is required.")
        session = self._session
        if session is None:
            raise RuntimeError("Model session has been unloaded.")

        # Size one contiguous ONNX input from the first decoded frame.
        first = self.preprocess_image(frames[0])
        batch = np.empty((len(frames), *first.shape), dtype=first.dtype)
        batch[0] = first
        for i in range(1, len(frames)):
            batch[i] = self.preprocess_image(frames[i])
        (output,) = session.run(["logits"], {"pixel_values": batch})
        logits = np.asarray(output, dtype=np.float64)
        if logits.ndim != 2 or logits.shape[1] != self.config.num_classes:
            raise RuntimeError(
                f"Unexpected logits shape {logits.shape}; expected ({len(frames)}, {self.config.num_classes})"
            )

        temperature = self.config.temperature
        scaled = logits.mean(axis=0) / temperature
        max_scaled = float(np.max(scaled))
        exp_scaled = np.exp(scaled - max_scaled)
        sum_exp = float(np.sum(exp_scaled))
        energy = -temperature * (max_scaled + float(np.log(sum_exp)))
        probs = exp_scaled / sum_exp

        is_ood = (
            float(np.max(probs)) < self.config.confidence_threshold
            or energy > self.config.ood_energy_threshold
        )

        ranked_indices = np.argsort(-probs)[:top_k]
        predictions: list[dict[str, Any]] = []
        for idx in ranked_indices:
            score = float(probs[idx])
            if score < min_score:
                continue
            label = self.labels[idx]
            predictions.append(
                {
                    "slug": label.slug,
                    "name": label.name,
                    "steamAppId": label.steam_appid,
                    "score": round(score, 6),
                    "aliases": list(label.aliases),
                }
            )

        return {
            "modelName": model_name,
            "framesProcessed": len(frames),
            "isOutOfDistribution": is_ood,
            "oodScore": round(energy, 6),
            "predictions": predictions,
        }
