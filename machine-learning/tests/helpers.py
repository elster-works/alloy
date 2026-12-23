"""Shared fixtures for the funkbild-ml tests: bundles, images, and a fake Hugging Face."""

from __future__ import annotations

import hashlib
import json
import shutil
import threading
import time
from collections.abc import Callable
from io import BytesIO
from pathlib import Path
from typing import Any

import numpy as np
import onnx
from fastapi.testclient import TestClient
from httpx import Response
from huggingface_hub import errors as hf_errors
from onnx import TensorProto, helper, numpy_helper
from PIL import Image

from funkbild_ml.config import Settings

PLAIN_MODEL = "alloy-game-v1"
REPO_MODEL = "elster-works/funkbild-game-classifier-v1"


def make_settings(cache_root: Path, **overrides: Any) -> Settings:
    """Settings for a test: a plain default model and no TTL unless overridden."""
    values: dict[str, Any] = {
        "machine_learning_cache_folder": cache_root,
        "machine_learning_default_model": PLAIN_MODEL,
        "machine_learning_model_ttl": 0,
        "hf_hub_offline": False,
    }
    return Settings(**(values | overrides))


def write_test_model_bundle(
    cache_root: Path,
    model_name: str = PLAIN_MODEL,
    *,
    resize_mode: str = "direct",
    interpolation: str = "bicubic",
) -> Path:
    """Create a minimal valid bundle for a plain model name in a cache folder."""
    return write_bundle(
        cache_root / "game-classification" / model_name,
        model_name,
        resize_mode=resize_mode,
        interpolation=interpolation,
    )


def write_bundle(
    model_dir: Path,
    model_name: str = PLAIN_MODEL,
    *,
    resize_mode: str = "direct",
    interpolation: str = "bicubic",
) -> Path:
    """Create a minimal valid ONNX opset 17 model bundle matching SPEC.md."""
    model_dir.mkdir(parents=True, exist_ok=True)

    # GlobalAveragePool -> Flatten -> linear classifier & 4-D embedding.
    w_logits = np.diag([6.0, 6.0, 6.0]).astype(np.float32)
    w_emb = np.array(
        [
            [1.0, 0.2, 0.0, 0.5],
            [0.0, 1.0, 0.2, 0.5],
            [0.2, 0.0, 1.0, 0.5],
        ],
        dtype=np.float32,
    )
    b_emb = np.array([0.1, 0.1, 0.1, 0.1], dtype=np.float32)

    pixel_values = helper.make_tensor_value_info(
        "pixel_values",
        TensorProto.FLOAT,
        ["batch", 3, 16, 16],
    )
    logits = helper.make_tensor_value_info(
        "logits",
        TensorProto.FLOAT,
        ["batch", 3],
    )
    embedding = helper.make_tensor_value_info(
        "embedding",
        TensorProto.FLOAT,
        ["batch", 4],
    )

    nodes = [
        helper.make_node("GlobalAveragePool", ["pixel_values"], ["pooled"]),
        helper.make_node("Flatten", ["pooled"], ["rgb_mean"], axis=1),
        helper.make_node("MatMul", ["rgb_mean", "w_logits"], ["logits"]),
        helper.make_node("MatMul", ["rgb_mean", "w_emb"], ["emb_proj"]),
        helper.make_node("Add", ["emb_proj", "b_emb"], ["emb_biased"]),
        helper.make_node(
            "LpNormalization",
            ["emb_biased"],
            ["embedding"],
            axis=1,
            p=2,
        ),
    ]

    graph = helper.make_graph(
        nodes,
        "funkbild_game_test_model",
        [pixel_values],
        [logits, embedding],
        initializer=[
            numpy_helper.from_array(w_logits, name="w_logits"),
            numpy_helper.from_array(w_emb, name="w_emb"),
            numpy_helper.from_array(b_emb, name="b_emb"),
        ],
    )
    model = helper.make_model(
        graph,
        opset_imports=[helper.make_opsetid("", 17)],
        ir_version=9,
    )
    onnx.checker.check_model(model)
    onnx.save(model, str(model_dir / "model.onnx"))

    model_config = {
        "schema_version": 1,
        "model_name": model_name,
        "architecture": "test_rgb_linear",
        "input_size": [16, 16],
        "resize_mode": resize_mode,
        "interpolation": interpolation,
        "mean": [0.5, 0.5, 0.5],
        "std": [0.5, 0.5, 0.5],
        "temperature": 1.0,
        "confidence_threshold": 0.45,
        "ood_energy_threshold": -3.0,
        "num_classes": 3,
        "embedding_dim": 4,
        "trained_at": "2026-12-10T18:00:00Z",
        "metrics": {"val_top1": 1.0},
    }
    (model_dir / "model_config.json").write_text(
        json.dumps(model_config),
        encoding="utf-8",
    )

    labels = {
        "schema_version": 1,
        "labels": [
            {
                "index": 0,
                "slug": "counter-strike-2",
                "name": "Counter-Strike 2",
                "steam_appid": 730,
                "aliases": ["CS2"],
            },
            {
                "index": 1,
                "slug": "valorant",
                "name": "Valorant",
                "steam_appid": None,
                "aliases": ["VAL"],
            },
            {
                "index": 2,
                "slug": "elden-ring",
                "name": "Elden Ring",
                "steam_appid": 1245620,
                "aliases": [],
            },
        ],
    }
    (model_dir / "labels.json").write_text(
        json.dumps(labels),
        encoding="utf-8",
    )
    return model_dir


def make_image_bytes(
    color: tuple[int, int, int],
    *,
    size: tuple[int, int] = (32, 24),
    fmt: str = "PNG",
) -> bytes:
    img = Image.new("RGB", size, color)
    buf = BytesIO()
    img.save(buf, format=fmt)
    return buf.getvalue()


RED_PNG = make_image_bytes((255, 0, 0))


def prediction_data(**detection: Any) -> dict[str, str]:
    return {"entries": json.dumps({"game-classification": {"detection": detection}})}


def predict(
    client: TestClient, name: str | None = None, *, image: bytes = RED_PNG
) -> Response:
    data = prediction_data(modelName=name) if name is not None else {}
    return client.post(
        "/predict", data=data, files={"images": ("frame.png", image, "image/png")}
    )


def wait_until(condition: Callable[[], bool], *, timeout: float = 5.0) -> None:
    deadline = time.monotonic() + timeout
    while not condition():
        assert time.monotonic() < deadline, "condition was not met in time"
        time.sleep(0.01)


def hub_error(error_type: type[Exception], message: str) -> Exception:
    """Build a huggingface-hub error without the HTTP response its constructor wants."""
    error = error_type.__new__(error_type)
    error.args = (message,)
    return error


class FakeHub:
    """Stands in for `huggingface_hub.hf_hub_download`. Nothing here uses the network.

    `repos` maps a repository id, or `id@revision`, to a directory whose files
    the repository holds at that revision. Each directory is one commit, which
    can be asked for by `commit()` too, also after its name points elsewhere.
    While `error` is set every call raises it. Clearing `gate` blocks calls for
    `block_on` until it is set again.
    """

    def __init__(self) -> None:
        self.repos: dict[str, Path] = {}
        self._commits: dict[str, Path] = {}
        self.calls: list[tuple[str, str]] = []
        self.error: Exception | None = None
        self.block_on = "model.onnx"
        self.gate = threading.Event()
        self.gate.set()
        self.blocked = threading.Event()

    def downloads_of(self, filename: str) -> int:
        return sum(1 for _name, called in self.calls if called == filename)

    def commit(self, name: str) -> str:
        """The commit a repository id, or `id@revision`, points at now."""
        source = self.repos[name]
        commit = hashlib.sha1(str(source).encode()).hexdigest()
        self._commits[f"{name.partition('@')[0]}@{commit}"] = source
        return commit

    def hf_hub_download(
        self,
        repo_id: str,
        filename: str,
        *,
        revision: str | None = None,
        cache_dir: str | Path,
        **_unused: Any,
    ) -> str:
        name = f"{repo_id}@{revision}" if revision else repo_id
        self.calls.append((name, filename))
        if filename == self.block_on and not self.gate.is_set():
            self.blocked.set()
            if not self.gate.wait(timeout=30):
                raise TimeoutError("the test never released the download")
        if self.error is not None:
            raise self.error
        if repo_id not in {known.partition("@")[0] for known in self.repos}:
            raise hub_error(hf_errors.RepositoryNotFoundError, "404 Client Error.")
        if name in self.repos:
            commit = self.commit(name)
        elif name in self._commits:
            commit = str(revision)
        else:
            raise hub_error(hf_errors.RevisionNotFoundError, "404 Client Error.")
        source = self._commits[f"{repo_id}@{commit}"] / filename
        if not source.is_file():
            raise hub_error(hf_errors.RemoteEntryNotFoundError, "404 Client Error.")
        # huggingface-hub's cache layout: the file goes to `blobs`, and the
        # commit's snapshot links to it.
        storage = Path(cache_dir) / f"models--{repo_id.replace('/', '--')}"
        blob = storage / "blobs" / hashlib.sha1(source.read_bytes()).hexdigest()
        pointer = storage / "snapshots" / commit / filename
        blob.parent.mkdir(parents=True, exist_ok=True)
        pointer.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(source, blob)
        pointer.symlink_to(Path("../../blobs") / blob.name)
        return str(pointer)
