"""End-to-end tests for the alloy-ml FastAPI + ONNX Runtime service."""

from __future__ import annotations

import asyncio
import json
import math
import threading
import time
from pathlib import Path

import pytest
from fastapi.testclient import TestClient

from alloy_ml.cache import ModelCache
from alloy_ml.main import create_app
from alloy_ml.models import GameClassifier
from tests.helpers import make_image_bytes as _make_image_bytes
from tests.helpers import make_settings
from tests.helpers import write_test_model_bundle as _write_test_model_bundle


def test_ping_and_info(tmp_path: Path) -> None:
    _write_test_model_bundle(tmp_path)
    settings = make_settings(tmp_path)
    app = create_app(settings)

    with TestClient(app) as client:
        ping = client.get("/ping")
        assert ping.status_code == 200
        assert ping.text == "pong"

        info = client.get("/info")
        assert info.status_code == 200
        payload = info.json()
        assert payload["status"] == "ok"
        assert payload["version"] == "0.1.0"
        assert payload["defaultModel"] == "alloy-game-v1"
        assert payload["loadedModels"] == []
        assert "CPUExecutionProvider" in payload["availableProviders"]
        assert payload["cacheFolder"] == str(tmp_path)


def test_predict_single_image_and_letterbox(tmp_path: Path) -> None:
    _write_test_model_bundle(tmp_path, "alloy-game-v1", resize_mode="direct")
    _write_test_model_bundle(
        tmp_path,
        "alloy-game-letterbox",
        resize_mode="letterbox",
        interpolation="bilinear",
    )
    settings = make_settings(tmp_path)
    app = create_app(settings)

    red_png = _make_image_bytes((255, 0, 0), fmt="PNG")
    green_jpeg = _make_image_bytes((0, 255, 0), size=(64, 16), fmt="JPEG")

    with TestClient(app) as client:
        res = client.post(
            "/predict",
            files={"image": ("frame.png", red_png, "image/png")},
        )
        assert res.status_code == 200
        result = res.json()["game-classification"]
        assert result["modelName"] == "alloy-game-v1"
        assert result["framesProcessed"] == 1
        assert result["isOutOfDistribution"] is False
        assert "embedding" not in result
        assert result["predictions"][0]["slug"] == "counter-strike-2"
        assert result["predictions"][0]["name"] == "Counter-Strike 2"
        assert result["predictions"][0]["steamAppId"] == 730
        assert result["predictions"][0]["aliases"] == ["CS2"]
        assert result["predictions"][0]["score"] > 0.99

        entries = json.dumps(
            {
                "game-classification": {
                    "detection": {
                        "modelName": "alloy-game-letterbox",
                        "options": {"topK": 2, "minScore": 0.0},
                    }
                }
            }
        )
        res_lb = client.post(
            "/predict",
            data={"entries": entries},
            files={"image": ("wide.jpg", green_jpeg, "image/jpeg")},
        )
        assert res_lb.status_code == 200
        lb_result = res_lb.json()["game-classification"]
        assert lb_result["modelName"] == "alloy-game-letterbox"
        assert lb_result["predictions"][0]["slug"] == "valorant"
        assert lb_result["predictions"][0]["steamAppId"] is None
        assert len(lb_result["predictions"]) == 2


def test_predict_multi_frame_batch(tmp_path: Path) -> None:
    _write_test_model_bundle(tmp_path)
    settings = make_settings(tmp_path)
    app = create_app(settings)

    red_dominant = _make_image_bytes((255, 0, 180), fmt="JPEG")
    blue_dominant = _make_image_bytes((180, 0, 255), fmt="WEBP")

    entries = json.dumps(
        {
            "game-classification": {
                "detection": {
                    "modelName": "alloy-game-v1",
                    "options": {"topK": 2, "minScore": 0.01},
                }
            }
        }
    )

    with TestClient(app) as client:
        res = client.post(
            "/predict",
            data={"entries": entries},
            files=[
                ("images", ("f1.jpg", red_dominant, "image/jpeg")),
                ("images", ("f2.jpg", red_dominant, "image/jpeg")),
                ("images", ("f3.webp", blue_dominant, "image/webp")),
            ],
        )
        assert res.status_code == 200
        result = res.json()["game-classification"]
        assert result["framesProcessed"] == 3
        assert result["isOutOfDistribution"] is False
        assert len(result["predictions"]) == 2
        assert result["predictions"][0]["slug"] == "counter-strike-2"
        assert result["predictions"][1]["slug"] == "elden-ring"
        assert result["predictions"][0]["score"] > result["predictions"][1]["score"]


def test_predict_missing_plain_model_returns_404(tmp_path: Path) -> None:
    settings = make_settings(tmp_path)
    app = create_app(settings)
    valid_png = _make_image_bytes((255, 0, 0), fmt="PNG")

    with TestClient(app) as client:
        res = client.post(
            "/predict",
            files={"image": ("f.png", valid_png, "image/png")},
        )
        assert res.status_code == 404


def test_predict_ood_detection(tmp_path: Path) -> None:
    _write_test_model_bundle(tmp_path)
    settings = make_settings(tmp_path)
    app = create_app(settings)

    # Neutral gray normalizes near 0, giving near-zero logits and high energy.
    gray = _make_image_bytes((128, 128, 128), fmt="PNG")

    with TestClient(app) as client:
        res = client.post(
            "/predict",
            files={"image": ("gray.png", gray, "image/png")},
        )
        assert res.status_code == 200
        result = res.json()["game-classification"]
        assert result["isOutOfDistribution"] is True
        assert result["oodScore"] > -3.0


def test_predict_return_embedding(tmp_path: Path) -> None:
    _write_test_model_bundle(tmp_path)
    settings = make_settings(tmp_path)
    app = create_app(settings)

    red = _make_image_bytes((255, 0, 0), fmt="PNG")
    green = _make_image_bytes((0, 255, 0), fmt="PNG")
    entries = json.dumps(
        {
            "game-classification": {
                "detection": {
                    "options": {"returnEmbedding": True},
                }
            }
        }
    )

    with TestClient(app) as client:
        res = client.post(
            "/predict",
            data={"entries": entries},
            files=[
                ("images", ("f1.png", red, "image/png")),
                ("images", ("f2.png", green, "image/png")),
            ],
        )
        assert res.status_code == 200
        result = res.json()["game-classification"]
        assert "embedding" in result
        embedding = result["embedding"]
        assert len(embedding) == 4
        norm = math.sqrt(sum(v * v for v in embedding))
        assert math.isclose(norm, 1.0, rel_tol=1e-4)


def test_predict_rejects_invalid_inputs_and_offline_missing_model(
    tmp_path: Path,
) -> None:
    _write_test_model_bundle(tmp_path)
    settings = make_settings(
        tmp_path,
        hf_hub_offline=True,
    )
    app = create_app(settings)

    valid_png = _make_image_bytes((255, 0, 0), fmt="PNG")

    with TestClient(app) as client:
        # Invalid image bytes -> 400
        bad = client.post(
            "/predict",
            files={"image": ("broken.jpg", b"not-an-image", "image/jpeg")},
        )
        assert bad.status_code == 400

        # No image -> 400
        empty = client.post("/predict")
        assert empty.status_code == 400

        # More than 8 frames -> 400
        too_many = client.post(
            "/predict",
            files=[
                ("images", (f"f{i}.png", valid_png, "image/png")) for i in range(9)
            ],
        )
        assert too_many.status_code == 400

        # Invalid entries JSON -> 422
        bad_entries = client.post(
            "/predict",
            data={"entries": "{not-json"},
            files={"image": ("f.png", valid_png, "image/png")},
        )
        assert bad_entries.status_code == 422

        # Path traversal model name -> 400
        traversal = client.post(
            "/predict",
            data={
                "entries": json.dumps(
                    {
                        "game-classification": {
                            "detection": {"modelName": "../escape"}
                        }
                    }
                )
            },
            files={"image": ("f.png", valid_png, "image/png")},
        )
        assert traversal.status_code == 400

        # Missing model under HF_HUB_OFFLINE=true -> 503
        offline_missing = client.post(
            "/predict",
            data={
                "entries": json.dumps(
                    {
                        "game-classification": {
                            "detection": {"modelName": "missing-model"}
                        }
                    }
                )
            },
            files={"image": ("f.png", valid_png, "image/png")},
        )
        assert offline_missing.status_code == 503


def test_ttl_auto_unload_and_reload(tmp_path: Path) -> None:
    _write_test_model_bundle(tmp_path)
    settings = make_settings(
        tmp_path,
        machine_learning_model_ttl=0.2,
        machine_learning_model_ttl_poll_s=0.05,
    )
    app = create_app(settings)
    red = _make_image_bytes((255, 0, 0), fmt="PNG")

    with TestClient(app) as client:
        first = client.post(
            "/predict",
            files={"image": ("f.png", red, "image/png")},
        )
        assert first.status_code == 200
        assert client.get("/info").json()["loadedModels"] == ["alloy-game-v1"]

        # Wait for the TTL sweeper to unload the idle model.
        deadline = time.monotonic() + 2.0
        while time.monotonic() < deadline:
            if client.get("/info").json()["loadedModels"] == []:
                break
            time.sleep(0.05)
        assert client.get("/info").json()["loadedModels"] == []

        # A subsequent request transparently reloads the model from cache.
        second = client.post(
            "/predict",
            files={"image": ("f.png", red, "image/png")},
        )
        assert second.status_code == 200
        assert (
            second.json()["game-classification"]["predictions"][0]["slug"]
            == "counter-strike-2"
        )
        assert client.get("/info").json()["loadedModels"] == ["alloy-game-v1"]


def test_cancelled_request_keeps_running_inference_alive(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    _write_test_model_bundle(tmp_path)
    settings = make_settings(
        tmp_path, machine_learning_model_ttl=0.05, machine_learning_model_ttl_poll_s=0.01
    )
    started = threading.Event()
    finish = threading.Event()

    def predict(*args, **kwargs):
        started.set()
        finish.wait(5)
        return {}

    monkeypatch.setattr(GameClassifier, "predict", predict)

    async def scenario() -> None:
        cache = ModelCache(settings)
        await cache.start()
        try:
            task = asyncio.create_task(
                cache.predict("alloy-game-v1", [], top_k=1, min_score=0, return_embedding=False)
            )
            assert await asyncio.to_thread(started.wait, 5)
            task.cancel()
            with pytest.raises(asyncio.CancelledError):
                await task
            await asyncio.sleep(0.15)
            assert not cache.idle()
            finish.set()
            async with asyncio.timeout(3):
                while not cache.idle():
                    await asyncio.sleep(0.01)
        finally:
            finish.set()
            await cache.stop()

    asyncio.run(scenario())


def test_preload_model_on_startup(tmp_path: Path) -> None:
    _write_test_model_bundle(tmp_path)
    settings = make_settings(
        tmp_path,
        machine_learning_preload_model="alloy-game-v1",
    )
    app = create_app(settings)

    with TestClient(app) as client:
        assert client.get("/info").json()["loadedModels"] == ["alloy-game-v1"]
