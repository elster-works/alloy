"""End-to-end tests for the funkbild-ml FastAPI + ONNX Runtime service."""

from __future__ import annotations

import asyncio
import json
import threading
from pathlib import Path
from typing import Any

import pytest
from fastapi.testclient import TestClient

from funkbild_ml import __version__
from funkbild_ml.cache import ModelCache
from funkbild_ml.main import create_app
from funkbild_ml.models import GameClassifier
from tests.helpers import (
    PLAIN_MODEL,
    RED_PNG,
    make_image_bytes,
    make_settings,
    predict,
    prediction_data,
    wait_until,
    write_test_model_bundle,
)


def test_ping_and_info(tmp_path: Path) -> None:
    with TestClient(create_app(make_settings(tmp_path))) as client:
        ping = client.get("/ping")
        assert ping.status_code == 200
        assert ping.text == "pong"

        info = client.get("/info")
        assert info.status_code == 200
        payload = info.json()
        assert payload["status"] == "ok"
        assert payload["version"] == __version__
        assert payload["defaultModel"] == PLAIN_MODEL
        assert payload["loadedModels"] == []
        assert "CPUExecutionProvider" in payload["availableProviders"]
        assert payload["cacheFolder"] == str(tmp_path)


def test_predict_single_image_and_letterbox(tmp_path: Path) -> None:
    write_test_model_bundle(tmp_path)
    write_test_model_bundle(
        tmp_path,
        "alloy-game-letterbox",
        resize_mode="letterbox",
        interpolation="bilinear",
    )
    green_jpeg = make_image_bytes((0, 255, 0), size=(64, 16), fmt="JPEG")

    with TestClient(create_app(make_settings(tmp_path))) as client:
        res = predict(client)
        assert res.status_code == 200
        result = res.json()["game-classification"]
        assert result["modelName"] == PLAIN_MODEL
        assert result["framesProcessed"] == 1
        assert result["isOutOfDistribution"] is False
        assert "embedding" not in result
        assert result["predictions"][0]["slug"] == "counter-strike-2"
        assert result["predictions"][0]["name"] == "Counter-Strike 2"
        assert result["predictions"][0]["steamAppId"] == 730
        assert result["predictions"][0]["aliases"] == ["CS2"]
        assert result["predictions"][0]["score"] > 0.99

        res_lb = client.post(
            "/predict",
            data=prediction_data(
                modelName="alloy-game-letterbox", options={"topK": 2, "minScore": 0.0}
            ),
            files={"images": ("wide.jpg", green_jpeg, "image/jpeg")},
        )
        assert res_lb.status_code == 200
        lb_result = res_lb.json()["game-classification"]
        assert lb_result["modelName"] == "alloy-game-letterbox"
        assert lb_result["predictions"][0]["slug"] == "valorant"
        assert lb_result["predictions"][0]["steamAppId"] is None
        assert len(lb_result["predictions"]) == 2


def test_predict_multi_frame_batch(tmp_path: Path) -> None:
    write_test_model_bundle(tmp_path)
    red_dominant = make_image_bytes((255, 0, 180), fmt="JPEG")
    blue_dominant = make_image_bytes((180, 0, 255), fmt="WEBP")

    with TestClient(create_app(make_settings(tmp_path))) as client:
        res = client.post(
            "/predict",
            data=prediction_data(
                modelName=PLAIN_MODEL, options={"topK": 2, "minScore": 0.01}
            ),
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


def test_predict_ood_detection(tmp_path: Path) -> None:
    write_test_model_bundle(tmp_path)
    # Neutral gray normalizes near 0, giving near-zero logits and high energy.
    gray = make_image_bytes((128, 128, 128))

    with TestClient(create_app(make_settings(tmp_path))) as client:
        res = predict(client, image=gray)
        assert res.status_code == 200
        result = res.json()["game-classification"]
        assert result["isOutOfDistribution"] is True
        assert result["oodScore"] > -3.0


def status(client: TestClient) -> dict[str, Any]:
    """What `POST /models/prepare` says about the default model."""
    response = client.post("/models/prepare")
    assert response.status_code == 200, response.text
    return response.json()


def test_failed_preload_keeps_service_available(tmp_path: Path) -> None:
    model = write_test_model_bundle(tmp_path)
    (model / "model.onnx").write_bytes(b"corrupt")
    settings = make_settings(tmp_path, machine_learning_preload_model=PLAIN_MODEL)
    with TestClient(create_app(settings)) as client:
        assert client.get("/ping").text == "pong"
        assert client.get("/info").json()["loadedModels"] == []
        # Nothing asked for the model yet, but the preload has shown its fault.
        assert status(client)["state"] == "failed"
        assert predict(client).status_code == 500
        write_test_model_bundle(tmp_path)
        assert predict(client).status_code == 200


def test_load_failure_is_reported_until_the_bundle_changes(tmp_path: Path) -> None:
    model = write_test_model_bundle(tmp_path)
    (model / "model.onnx").write_bytes(b"corrupt")
    with TestClient(create_app(make_settings(tmp_path))) as client:
        # Its description is fine, and nothing has loaded it yet.
        before = status(client)
        assert before["state"] == "cached"
        assert before["config"]["numClasses"] == 3

        result = predict(client)
        assert result.status_code == 500
        failed = status(client)
        assert failed["state"] == "failed"
        assert failed["config"] is None
        assert failed["error"] == result.json()["detail"]
        assert failed["error"].startswith(f"The bundle in {model} cannot be used: ")
        # Asking again, or failing again, does not turn it back.
        assert status(client) == failed
        assert predict(client).status_code == 500
        assert status(client) == failed

        # Another broken file is a bundle nobody has tried.
        (model / "model.onnx").write_bytes(b"still corrupt")
        assert status(client)["state"] == "cached"
        assert predict(client).status_code == 500
        assert status(client)["state"] == "failed"

        write_test_model_bundle(tmp_path)
        assert status(client)["state"] == "cached"
        assert predict(client).status_code == 200
        assert status(client)["state"] == "loaded"


def test_load_failure_is_cleared_by_a_load_that_succeeds(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    write_test_model_bundle(tmp_path)
    settings = make_settings(
        tmp_path,
        machine_learning_model_ttl=0.1,
        machine_learning_model_ttl_poll_s=0.02,
    )

    def out_of_memory(*_args: Any, **_kwargs: Any) -> None:
        raise MemoryError("out of memory")

    with TestClient(create_app(settings), raise_server_exceptions=False) as client:
        with monkeypatch.context() as patched:
            patched.setattr("funkbild_ml.cache.GameClassifier", out_of_memory)
            assert predict(client).status_code == 500
        failed = status(client)
        assert failed["state"] == "failed"
        assert failed["error"] == (
            f"Model '{PLAIN_MODEL}' could not be loaded: out of memory."
        )

        # The files never changed, and this time they load.
        assert predict(client).status_code == 200
        wait_until(lambda: client.get("/info").json()["loadedModels"] == [], timeout=2)
        assert status(client)["state"] == "cached"


def test_model_with_another_number_of_classes_does_not_load(tmp_path: Path) -> None:
    model = write_test_model_bundle(tmp_path)
    config = json.loads((model / "model_config.json").read_text())
    labels = json.loads((model / "labels.json").read_text())
    config["num_classes"] = 2
    labels["labels"].pop()
    (model / "model_config.json").write_text(json.dumps(config))
    (model / "labels.json").write_text(json.dumps(labels))

    with TestClient(create_app(make_settings(tmp_path))) as client:
        assert status(client)["state"] == "cached"
        assert predict(client).status_code == 500
        failed = status(client)
        assert failed["state"] == "failed"
        assert "ONNX model tells 3 classes apart" in failed["error"]


def test_predict_rejects_invalid_inputs(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    write_test_model_bundle(tmp_path)
    monkeypatch.setattr("funkbild_ml.main.MAX_FRAME_BYTES", len(RED_PNG))
    with TestClient(create_app(make_settings(tmp_path))) as client:
        assert client.post("/predict").status_code == 400
        assert predict(client, image=b"").status_code == 400
        assert predict(client, image=b"not-an-image").status_code == 400
        assert predict(client, image=RED_PNG + b"x").status_code == 413

        frame = ("images", ("frame.png", RED_PNG, "image/png"))
        assert client.post("/predict", files=[frame] * 8).status_code == 200
        assert client.post("/predict", files=[frame] * 9).status_code == 400

        for data in ({"entries": "{not-json"}, prediction_data(options={"topK": 0})):
            response = client.post("/predict", data=data, files=[frame])
            assert response.status_code == 422, response.text


def test_ttl_auto_unload_and_reload(tmp_path: Path) -> None:
    write_test_model_bundle(tmp_path)
    settings = make_settings(
        tmp_path,
        machine_learning_model_ttl=0.2,
        machine_learning_model_ttl_poll_s=0.05,
    )
    with TestClient(create_app(settings)) as client:
        assert predict(client).status_code == 200
        assert client.get("/info").json()["loadedModels"] == [PLAIN_MODEL]
        wait_until(lambda: client.get("/info").json()["loadedModels"] == [], timeout=2)

        # A subsequent request transparently reloads the model from cache.
        second = predict(client)
        assert second.status_code == 200
        predictions = second.json()["game-classification"]["predictions"]
        assert predictions[0]["slug"] == "counter-strike-2"
        assert client.get("/info").json()["loadedModels"] == [PLAIN_MODEL]


def test_cancelled_request_keeps_running_inference_alive(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    write_test_model_bundle(tmp_path)
    settings = make_settings(
        tmp_path,
        machine_learning_model_ttl=0.05,
        machine_learning_model_ttl_poll_s=0.01,
    )
    started = threading.Event()
    finish = threading.Event()

    def blocked_prediction(*args, **kwargs):
        started.set()
        finish.wait(5)
        return {}

    monkeypatch.setattr(GameClassifier, "predict", blocked_prediction)

    async def scenario() -> None:
        cache = ModelCache(settings)
        await cache.start()
        try:
            task = asyncio.create_task(
                cache.predict(PLAIN_MODEL, [], top_k=1, min_score=0)
            )
            assert await asyncio.to_thread(started.wait, 5)
            task.cancel()
            with pytest.raises(asyncio.CancelledError):
                await task
            await asyncio.sleep(0.15)
            assert cache.loaded_models()
            finish.set()
            async with asyncio.timeout(3):
                while cache.loaded_models():
                    await asyncio.sleep(0.01)
        finally:
            finish.set()
            await cache.stop()

    asyncio.run(scenario())


def test_preload_model_on_startup(tmp_path: Path) -> None:
    write_test_model_bundle(tmp_path)
    settings = make_settings(tmp_path, machine_learning_preload_model=PLAIN_MODEL)
    with TestClient(create_app(settings)) as client:
        assert client.get("/info").json()["loadedModels"] == ["alloy-game-v1"]


def test_gunicorn_config_disables_control_socket(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    from funkbild_ml.__main__ import Classifier

    monkeypatch.setenv("MACHINE_LEARNING_HOST", "::1")
    monkeypatch.setenv("MACHINE_LEARNING_PORT", "3456")
    monkeypatch.setenv("MACHINE_LEARNING_WORKERS", "2")
    monkeypatch.setenv("MACHINE_LEARNING_WORKER_TIMEOUT", "90")

    app = Classifier()
    assert app.cfg.bind == ["[::1]:3456"]
    assert app.cfg.workers == 2
    assert app.cfg.timeout == 90
    assert app.cfg.worker_class_str == "uvicorn_worker.UvicornWorker"
    if "control_socket_disable" in app.cfg.settings:
        assert app.cfg.control_socket_disable is True


def test_model_with_another_input_size_does_not_load(tmp_path: Path) -> None:
    model = write_test_model_bundle(tmp_path)
    config = json.loads((model / "model_config.json").read_text())
    config["input_size"] = [16, 32]
    (model / "model_config.json").write_text(json.dumps(config))

    with TestClient(create_app(make_settings(tmp_path))) as client:
        assert predict(client).status_code == 500
        failed = status(client)
        assert failed["state"] == "failed"
        assert "ONNX model takes images of [16, 16]" in failed["error"]
