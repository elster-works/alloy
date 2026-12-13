"""Background downloads, `POST /models/prepare`, and `POST /predict` while a model is missing."""

from __future__ import annotations

import asyncio
import json
import threading
import time
from collections.abc import Callable
from pathlib import Path
from typing import Any

import pytest
from fastapi.testclient import TestClient
from huggingface_hub import errors as hf_errors

from alloy_ml import __version__
from alloy_ml.cache import ModelCache
from alloy_ml.config import Settings
from alloy_ml.errors import ModelDownloadingError
from alloy_ml.main import create_app
from tests.helpers import (
    PLAIN_MODEL,
    REPO_MODEL,
    FakeHub,
    hub_error,
    make_image_bytes,
    make_settings,
    write_bundle,
    write_test_model_bundle,
)

RED_PNG = make_image_bytes((255, 0, 0))
BUNDLE_FILES = {"model.onnx", "model_config.json", "labels.json"}


class FakeClock:
    def __init__(self) -> None:
        self.now = 1000.0

    def __call__(self) -> float:
        return self.now


def wait_until(condition: Callable[[], bool], *, timeout: float = 5.0) -> None:
    deadline = time.monotonic() + timeout
    while not condition():
        assert time.monotonic() < deadline, "condition was not met in time"
        time.sleep(0.01)


def download_threads() -> list[threading.Thread]:
    return [t for t in threading.enumerate() if t.name == "alloy-ml-download"]


def prepare(client: TestClient, name: str | None = None) -> dict[str, Any]:
    response = client.post(
        "/models/prepare",
        json=None if name is None else {"modelName": name},
    )
    assert response.status_code == 200, response.text
    return response.json()


def wait_for_state(client: TestClient, name: str, state: str) -> dict[str, Any]:
    """Poll `/models/prepare` until the download that is running has ended."""
    deadline = time.monotonic() + 5.0
    while True:
        body = prepare(client, name)
        if body["state"] != "downloading":
            assert body["state"] == state, body
            return body
        assert time.monotonic() < deadline, body
        time.sleep(0.01)


def predict(client: TestClient, name: str | None = None) -> Any:
    data = {}
    if name is not None:
        entries = {"game-classification": {"detection": {"modelName": name}}}
        data = {"entries": json.dumps(entries)}
    return client.post(
        "/predict",
        data=data,
        files={"images": ("frame.png", RED_PNG, "image/png")},
    )


def repo_dir(cache_root: Path, name: str = REPO_MODEL) -> Path:
    owner, leaf = name.split("/")
    return cache_root / "game-classification" / "_hf" / owner / leaf


def staging_dirs(cache_root: Path) -> list[Path]:
    return list((cache_root / "game-classification" / "_hf").glob(".download-*"))


# --- a download that works ----------------------------------------------------


def test_default_model_is_the_published_repository(
    cache_root: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.delenv("MACHINE_LEARNING_DEFAULT_MODEL", raising=False)
    settings = Settings(machine_learning_cache_folder=cache_root, hf_hub_offline=True)
    assert settings.machine_learning_default_model == "zekurio/alloy-game-classifier-v1"
    assert not hasattr(settings, "machine_learning_hf_repo")
    assert not hasattr(settings, "machine_learning_model_url")


def test_prepare_downloads_a_repository_then_predict_uses_it(
    cache_root: Path, hub: FakeHub
) -> None:
    app = create_app(make_settings(cache_root))

    with TestClient(app) as client:
        first = prepare(client, REPO_MODEL)
        assert first == {
            "version": __version__,
            "modelName": REPO_MODEL,
            "state": "downloading",
            "error": None,
            "config": None,
        }

        cached = wait_for_state(client, REPO_MODEL, "cached")
        assert cached == {
            "version": __version__,
            "modelName": REPO_MODEL,
            "state": "cached",
            "error": None,
            "config": {
                "modelName": "alloy-game-v1",
                "numClasses": 3,
                "trainedAt": "2026-12-10T18:00:00Z",
                "architecture": "test_rgb_linear",
            },
        }
        # Preparing does not load the model.
        assert client.get("/info").json()["loadedModels"] == []

        model_dir = repo_dir(cache_root)
        assert {path.name for path in model_dir.iterdir()} == BUNDLE_FILES
        assert staging_dirs(cache_root) == []
        assert hub.calls == [
            (REPO_MODEL, "model_config.json"),
            (REPO_MODEL, "labels.json"),
            (REPO_MODEL, "model.onnx"),
            (REPO_MODEL, "model.onnx.data"),
        ]

        result = predict(client, REPO_MODEL)
        assert result.status_code == 200
        body = result.json()["game-classification"]
        assert body["modelName"] == REPO_MODEL
        assert body["predictions"][0]["slug"] == "counter-strike-2"

        loaded = prepare(client, REPO_MODEL)
        assert loaded["state"] == "loaded"
        assert loaded["error"] is None
        assert loaded["config"] == cached["config"]
        assert client.get("/info").json()["loadedModels"] == [REPO_MODEL]

        # Nothing is fetched again once the bundle is on disk.
        assert len(hub.calls) == 4


def test_predict_answers_503_while_downloading_and_200_afterwards(
    cache_root: Path, hub: FakeHub
) -> None:
    app = create_app(
        make_settings(cache_root, machine_learning_default_model=REPO_MODEL)
    )
    hub.gate.clear()

    with TestClient(app) as client:
        started = time.monotonic()
        first = predict(client)
        assert time.monotonic() - started < 2.0
        assert first.status_code == 503
        assert first.json() == {
            "detail": (
                f"Model '{REPO_MODEL}' is downloading from Hugging Face and "
                "cannot be used until that is done."
            )
        }

        assert hub.blocked.wait(timeout=5)
        # The model directory does not exist while its files are arriving.
        assert not repo_dir(cache_root).exists()
        assert len(staging_dirs(cache_root)) == 1
        assert predict(client).status_code == 503
        assert prepare(client)["state"] == "downloading"

        hub.gate.set()
        wait_for_state(client, REPO_MODEL, "cached")

        done = predict(client)
        assert done.status_code == 200
        assert done.json()["game-classification"]["modelName"] == REPO_MODEL

    # Three requests asked for the model; it was downloaded once.
    assert hub.downloads_of("model.onnx") == 1


def test_optional_external_data_file_is_downloaded(
    cache_root: Path, hub: FakeHub
) -> None:
    (hub.repos[REPO_MODEL] / "model.onnx.data").write_bytes(b"external tensors")
    app = create_app(make_settings(cache_root))

    with TestClient(app) as client:
        prepare(client, REPO_MODEL)
        wait_for_state(client, REPO_MODEL, "cached")

    model_dir = repo_dir(cache_root)
    assert {path.name for path in model_dir.iterdir()} == BUNDLE_FILES | {
        "model.onnx.data"
    }
    assert (model_dir / "model.onnx.data").read_bytes() == b"external tensors"


def test_revision_gets_its_own_directory(
    cache_root: Path, hub: FakeHub, tmp_path: Path
) -> None:
    pinned = f"{REPO_MODEL}@v2"
    hub.repos[pinned] = write_bundle(tmp_path / "hub-v2", "alloy-game-v2")
    app = create_app(make_settings(cache_root))

    with TestClient(app) as client:
        prepare(client, REPO_MODEL)
        prepare(client, pinned)
        assert wait_for_state(client, REPO_MODEL, "cached")["config"]["modelName"] == (
            "alloy-game-v1"
        )
        body = wait_for_state(client, pinned, "cached")
        assert body["modelName"] == pinned
        assert body["config"]["modelName"] == "alloy-game-v2"
        assert (
            predict(client, pinned).json()["game-classification"]["modelName"] == pinned
        )

    assert repo_dir(cache_root).is_dir()
    assert repo_dir(cache_root, pinned).is_dir()
    assert (pinned, "model.onnx") in hub.calls


def test_incomplete_directory_is_replaced_by_the_download(
    cache_root: Path, hub: FakeHub
) -> None:
    model_dir = repo_dir(cache_root)
    model_dir.mkdir(parents=True)
    (model_dir / "model.onnx").write_bytes(b"half a model")
    app = create_app(make_settings(cache_root))

    with TestClient(app) as client:
        assert prepare(client, REPO_MODEL)["state"] == "downloading"
        wait_for_state(client, REPO_MODEL, "cached")
        assert predict(client, REPO_MODEL).status_code == 200

    assert {path.name for path in model_dir.iterdir()} == BUNDLE_FILES
    assert staging_dirs(cache_root) == []


# --- downloads that fail ------------------------------------------------------


def test_missing_repository_is_404(cache_root: Path, hub: FakeHub) -> None:
    app = create_app(make_settings(cache_root))
    name = "nobody/no-such-model"

    with TestClient(app) as client:
        assert prepare(client, name)["state"] == "downloading"
        failed = wait_for_state(client, name, "failed")
        assert failed["config"] is None
        assert failed["error"] == (
            "Hugging Face repository 'nobody/no-such-model' was not found, or it "
            "is private or gated and this service has no token that may read it."
        )

        result = predict(client, name)
        assert result.status_code == 404
        assert result.json() == {"detail": failed["error"]}

    # Lock files persist, but no partial model can be served.
    assert staging_dirs(cache_root) == []
    assert not repo_dir(cache_root, name).exists()
    assert hub.calls == [(name, "model_config.json")]


def test_missing_revision_is_404(cache_root: Path) -> None:
    app = create_app(make_settings(cache_root))
    name = f"{REPO_MODEL}@no-such-tag"

    with TestClient(app) as client:
        prepare(client, name)
        failed = wait_for_state(client, name, "failed")
        assert failed["error"] == (
            f"Hugging Face repository '{REPO_MODEL}' has no revision 'no-such-tag'."
        )
        assert predict(client, name).status_code == 404


@pytest.mark.parametrize("missing", ["model_config.json", "labels.json", "model.onnx"])
def test_missing_required_file_is_404(
    cache_root: Path, hub: FakeHub, missing: str
) -> None:
    (hub.repos[REPO_MODEL] / missing).unlink()
    app = create_app(make_settings(cache_root))

    with TestClient(app) as client:
        prepare(client, REPO_MODEL)
        failed = wait_for_state(client, REPO_MODEL, "failed")
        assert failed["error"] == (
            f"Hugging Face repository '{REPO_MODEL}' has no file '{missing}' at its root."
        )
        result = predict(client, REPO_MODEL)
        assert result.status_code == 404
        assert result.json() == {"detail": failed["error"]}

    assert not repo_dir(cache_root).exists()
    assert staging_dirs(cache_root) == []


def test_repository_with_an_unusable_bundle_fails_before_the_model_is_fetched(
    cache_root: Path, hub: FakeHub
) -> None:
    (hub.repos[REPO_MODEL] / "model_config.json").write_text('{"model_name": "x"}')
    app = create_app(make_settings(cache_root))

    with TestClient(app) as client:
        prepare(client, REPO_MODEL)
        failed = wait_for_state(client, REPO_MODEL, "failed")
        assert failed["error"] == (
            f"Hugging Face repository '{REPO_MODEL}' holds a bundle that cannot "
            "be used: model_config.json: input_size: Field required."
        )
        assert predict(client, REPO_MODEL).status_code == 503

    assert hub.downloads_of("model.onnx") == 0
    assert not repo_dir(cache_root).exists()


_REPOSITORY = f"Hugging Face repository '{REPO_MODEL}'"


@pytest.mark.parametrize(
    ("error", "message"),
    [
        (
            OSError("connection reset by peer"),
            f"The download of 'model_config.json' from {_REPOSITORY} failed: "
            + "connection reset by peer.",
        ),
        (
            hub_error(hf_errors.HfHubHTTPError, "502 Server Error.\n\nBad Gateway"),
            f"The download of 'model_config.json' from {_REPOSITORY} failed: "
            + "502 Server Error.",
        ),
        (
            hf_errors.LocalEntryNotFoundError("No answer and no local copy."),
            f"{_REPOSITORY} could not be reached: No answer and no local copy.",
        ),
    ],
)
def test_failed_download_is_held_for_60_seconds_then_retried(
    cache_root: Path, hub: FakeHub, error: Exception, message: str
) -> None:
    clock = FakeClock()
    app = create_app(make_settings(cache_root), clock=clock)
    hub.error = error

    with TestClient(app) as client:
        assert prepare(client, REPO_MODEL)["state"] == "downloading"
        failed = wait_for_state(client, REPO_MODEL, "failed")
        assert failed["error"] == message
        assert failed["config"] is None
        assert len(hub.calls) == 1

        # Inside the hold nothing is tried again, whoever asks.
        hub.error = None
        clock.now += 59.0
        result = predict(client, REPO_MODEL)
        assert result.status_code == 503
        assert result.json() == {"detail": message}
        assert prepare(client, REPO_MODEL) == failed
        assert len(hub.calls) == 1
        wait_until(lambda: download_threads() == [])

        # After it, the next call starts a new download.
        clock.now += 1.0
        retried = predict(client, REPO_MODEL)
        assert retried.status_code == 503
        assert "is downloading" in retried.json()["detail"]
        wait_for_state(client, REPO_MODEL, "cached")
        assert predict(client, REPO_MODEL).status_code == 200

    assert hub.downloads_of("model_config.json") == 2
    assert hub.downloads_of("model.onnx") == 1


def test_second_failure_starts_a_new_hold(cache_root: Path, hub: FakeHub) -> None:
    clock = FakeClock()
    app = create_app(make_settings(cache_root), clock=clock)
    hub.error = OSError("first")

    with TestClient(app) as client:
        prepare(client, REPO_MODEL)
        assert "first" in wait_for_state(client, REPO_MODEL, "failed")["error"]

        clock.now += 60.0
        hub.error = OSError("second")
        assert prepare(client, REPO_MODEL)["state"] == "downloading"
        assert "second" in wait_for_state(client, REPO_MODEL, "failed")["error"]
        assert len(hub.calls) == 2

        clock.now += 59.0
        assert prepare(client, REPO_MODEL)["state"] == "failed"
        assert len(hub.calls) == 2


# --- who owns a download ------------------------------------------------------


def test_concurrent_requests_share_one_download(cache_root: Path, hub: FakeHub) -> None:
    hub.gate.clear()

    async def scenario() -> None:
        cache = ModelCache(make_settings(cache_root))
        await cache.start()
        try:
            predictions = [
                cache.predict(
                    REPO_MODEL,
                    [RED_PNG],
                    top_k=5,
                    min_score=0.0,
                )
                for _ in range(8)
            ]
            preparations = [cache.prepare(REPO_MODEL) for _ in range(8)]
            results = await asyncio.gather(
                *predictions, *preparations, return_exceptions=True
            )
            assert all(isinstance(r, ModelDownloadingError) for r in results[:8])
            assert [r.state for r in results[8:]] == ["downloading"] * 8

            assert await asyncio.to_thread(hub.blocked.wait, 5)
            assert len(download_threads()) == 1
            hub.gate.set()
            while (await cache.prepare(REPO_MODEL)).state == "downloading":
                await asyncio.sleep(0.01)
            assert (await cache.prepare(REPO_MODEL)).state == "cached"
        finally:
            await cache.stop()

    asyncio.run(asyncio.wait_for(scenario(), timeout=20))
    assert hub.downloads_of("model_config.json") == 1
    assert hub.downloads_of("model.onnx") == 1


def test_cancelling_the_request_that_started_a_download_does_not_stop_it(
    cache_root: Path, hub: FakeHub
) -> None:
    hub.gate.clear()

    async def scenario() -> None:
        cache = ModelCache(make_settings(cache_root))
        await cache.start()
        try:

            async def request() -> None:
                # Like a handler whose client hangs up while it is still working.
                assert (await cache.prepare(REPO_MODEL)).state == "downloading"
                await asyncio.sleep(3600)

            starter = asyncio.create_task(request())
            assert await asyncio.to_thread(hub.blocked.wait, 5)
            starter.cancel()
            with pytest.raises(asyncio.CancelledError):
                await starter

            # The download is still running and still completes.
            assert (await cache.prepare(REPO_MODEL)).state == "downloading"
            assert len(staging_dirs(cache_root)) == 1
            hub.gate.set()
            while (await cache.prepare(REPO_MODEL)).state == "downloading":
                await asyncio.sleep(0.01)
            assert (await cache.prepare(REPO_MODEL)).state == "cached"
        finally:
            await cache.stop()

    asyncio.run(asyncio.wait_for(scenario(), timeout=20))
    assert {path.name for path in repo_dir(cache_root).iterdir()} == BUNDLE_FILES
    assert hub.downloads_of("model.onnx") == 1


def test_timed_out_request_does_not_stop_the_download(
    cache_root: Path, hub: FakeHub
) -> None:
    hub.gate.clear()

    async def scenario() -> None:
        cache = ModelCache(make_settings(cache_root))
        await cache.start()
        try:
            with pytest.raises(TimeoutError):
                async with asyncio.timeout(0.05):
                    with pytest.raises(ModelDownloadingError):
                        await cache.predict(
                            REPO_MODEL,
                            [RED_PNG],
                            top_k=5,
                            min_score=0.0,
                        )
                    await asyncio.sleep(3600)

            hub.gate.set()
            while (await cache.prepare(REPO_MODEL)).state == "downloading":
                await asyncio.sleep(0.01)
            result = await cache.predict(
                REPO_MODEL,
                [RED_PNG],
                top_k=1,
                min_score=0.0,
            )
            assert result["predictions"][0]["slug"] == "counter-strike-2"
        finally:
            await cache.stop()

    asyncio.run(asyncio.wait_for(scenario(), timeout=20))


# --- shutdown -----------------------------------------------------------------


def test_shutdown_during_a_download_leaves_no_model_directory(
    cache_root: Path, hub: FakeHub
) -> None:
    app = create_app(make_settings(cache_root))
    hub.gate.clear()

    with TestClient(app) as client:
        assert prepare(client, REPO_MODEL)["state"] == "downloading"
        assert hub.blocked.wait(timeout=5)
        assert len(staging_dirs(cache_root)) == 1
        stopping = time.monotonic()

    # The service stopped without waiting for the file that was in flight.
    assert time.monotonic() - stopping < 2.0
    assert len(download_threads()) == 1
    assert staging_dirs(cache_root) == []
    assert not repo_dir(cache_root).exists()

    # The download thread then gets its file, sees it was cancelled, and does
    # not leave it behind.
    hub.gate.set()
    wait_until(lambda: download_threads() == [])
    assert staging_dirs(cache_root) == []
    assert not repo_dir(cache_root).exists()
    assert hub.downloads_of("model.onnx") == 1
    assert hub.downloads_of("model.onnx.data") == 0

    # A new start downloads from scratch.
    with TestClient(create_app(make_settings(cache_root))) as client:
        prepare(client, REPO_MODEL)
        wait_for_state(client, REPO_MODEL, "cached")
        assert predict(client, REPO_MODEL).status_code == 200


def test_download_thread_that_outlives_a_stop_removes_what_it_wrote(
    cache_root: Path, hub: FakeHub
) -> None:
    hub.gate.clear()

    async def scenario() -> None:
        cache = ModelCache(make_settings(cache_root))
        await cache.start()
        assert (await cache.prepare(REPO_MODEL)).state == "downloading"
        assert await asyncio.to_thread(hub.blocked.wait, 5)
        await cache.stop()
        assert staging_dirs(cache_root) == []

        # The event loop is still running when the thread gets its file.
        hub.gate.set()
        while download_threads():
            await asyncio.sleep(0.01)
        await asyncio.sleep(0.05)

    asyncio.run(asyncio.wait_for(scenario(), timeout=20))
    assert staging_dirs(cache_root) == []
    assert not repo_dir(cache_root).exists()


def test_workers_share_download_and_preserve_live_staging(cache_root: Path, hub: FakeHub) -> None:
    hub.gate.clear()
    with TestClient(create_app(make_settings(cache_root))) as first:
        assert prepare(first, REPO_MODEL)["state"] == "downloading"
        assert hub.blocked.wait(5)
        active = staging_dirs(cache_root)
        with TestClient(create_app(make_settings(cache_root))) as second:
            assert prepare(second, REPO_MODEL)["state"] == "downloading"
            assert staging_dirs(cache_root) == active
            hub.gate.set()
            wait_for_state(first, REPO_MODEL, "cached")
            wait_for_state(second, REPO_MODEL, "cached")
    assert hub.downloads_of("model.onnx") == 1
    assert staging_dirs(cache_root) == []


def test_startup_removes_staging_left_by_a_killed_process(cache_root: Path) -> None:
    stale = cache_root / "game-classification" / "_hf" / ".download-abc123" / "download"
    stale.mkdir(parents=True)
    (stale / "model.onnx").write_bytes(b"partial")
    kept = write_test_model_bundle(cache_root)

    with TestClient(create_app(make_settings(cache_root))) as client:
        assert staging_dirs(cache_root) == []
        assert prepare(client, PLAIN_MODEL)["state"] == "cached"
    assert kept.is_dir()


def test_preload_loads_the_model_once_its_download_is_done(
    cache_root: Path, hub: FakeHub
) -> None:
    app = create_app(
        make_settings(cache_root, machine_learning_preload_model=REPO_MODEL)
    )
    hub.gate.clear()

    with TestClient(app) as client:
        # Startup did not wait for the download.
        assert client.get("/ping").text == "pong"
        assert client.get("/info").json()["loadedModels"] == []
        hub.gate.set()
        wait_until(lambda: client.get("/info").json()["loadedModels"] == [REPO_MODEL])
        assert prepare(client, REPO_MODEL)["state"] == "loaded"


def test_preload_of_a_model_that_cannot_be_provided_does_not_stop_startup(
    cache_root: Path,
) -> None:
    settings = make_settings(
        cache_root,
        machine_learning_preload_model=REPO_MODEL,
        hf_hub_offline=True,
    )
    with TestClient(create_app(settings)) as client:
        assert client.get("/ping").text == "pong"
        assert prepare(client, REPO_MODEL)["state"] == "failed"


# --- POST /models/prepare -----------------------------------------------------


def test_prepare_without_a_name_means_the_default_model(cache_root: Path) -> None:
    write_test_model_bundle(cache_root)
    app = create_app(make_settings(cache_root))

    with TestClient(app) as client:
        for response in (
            client.post("/models/prepare"),
            client.post("/models/prepare", json={}),
            client.post("/models/prepare", json={"modelName": None}),
            client.post("/models/prepare", json={"modelName": ""}),
            client.post(
                "/models/prepare",
                content=b"",
                headers={"Content-Type": "application/json"},
            ),
        ):
            assert response.status_code == 200, response.text
            body = response.json()
            assert body["modelName"] == PLAIN_MODEL
            assert body["state"] == "cached"
            assert body["config"]["numClasses"] == 3


def test_prepare_reports_cached_and_loaded_for_a_plain_name(cache_root: Path) -> None:
    write_test_model_bundle(cache_root)
    app = create_app(make_settings(cache_root))

    with TestClient(app) as client:
        cached = prepare(client, f"  {PLAIN_MODEL} ")
        assert cached == {
            "version": __version__,
            "modelName": PLAIN_MODEL,
            "state": "cached",
            "error": None,
            "config": {
                "modelName": PLAIN_MODEL,
                "numClasses": 3,
                "trainedAt": "2026-12-10T18:00:00Z",
                "architecture": "test_rgb_linear",
            },
        }
        assert predict(client).status_code == 200
        assert prepare(client, PLAIN_MODEL) == {**cached, "state": "loaded"}


def test_prepare_reports_null_for_a_bundle_without_a_training_date(
    cache_root: Path,
) -> None:
    model_dir = write_test_model_bundle(cache_root)
    config = json.loads((model_dir / "model_config.json").read_text())
    del config["trained_at"], config["architecture"]
    (model_dir / "model_config.json").write_text(json.dumps(config))

    with TestClient(create_app(make_settings(cache_root))) as client:
        assert prepare(client)["config"] == {
            "modelName": PLAIN_MODEL,
            "numClasses": 3,
            "trainedAt": None,
            "architecture": "unknown",
        }


def test_prepare_fails_for_a_plain_name_without_a_bundle(
    cache_root: Path, hub: FakeHub
) -> None:
    with TestClient(create_app(make_settings(cache_root))) as client:
        body = prepare(client, "not-here")
        assert body["state"] == "failed"
        assert body["config"] is None
        assert body["error"] == (
            f"Model 'not-here' has no bundle in "
            f"{cache_root / 'game-classification' / 'not-here'}, and a name "
            "without '/' is not downloaded."
        )
        result = predict(client, "not-here")
        assert result.status_code == 404
        assert result.json() == {"detail": body["error"]}

    # A plain name is never looked up on Hugging Face.
    assert hub.calls == []


@pytest.mark.parametrize(
    ("filename", "content", "reason"),
    [
        (
            "model_config.json",
            "{not json",
            "model_config.json: Expecting property name",
        ),
        ("model_config.json", "[]", "model_config.json: Input should be"),
        (
            "model_config.json",
            '{"model_name": "x"}',
            "model_config.json: input_size: Field required.",
        ),
        (
            "labels.json",
            '{"labels": "none"}',
            "labels.json: labels: Input should be a valid list.",
        ),
        (
            "labels.json",
            '{"labels": []}',
            "labels.json: the indices are not exactly 0..2 (num_classes is 3).",
        ),
    ],
)
def test_prepare_fails_for_a_bundle_that_does_not_parse(
    cache_root: Path, filename: str, content: str, reason: str
) -> None:
    model_dir = write_test_model_bundle(cache_root)
    (model_dir / filename).write_text(content)

    with TestClient(create_app(make_settings(cache_root))) as client:
        body = prepare(client)
        assert body["state"] == "failed"
        assert body["config"] is None
        assert body["error"].startswith(f"The bundle in {model_dir} cannot be used: ")
        assert reason in body["error"]

        result = predict(client)
        assert result.status_code == 500
        assert result.json() == {"detail": body["error"]}


def test_prepare_answers_422_for_a_malformed_body(cache_root: Path) -> None:
    with TestClient(create_app(make_settings(cache_root))) as client:
        for kwargs in (
            {"content": b"{not json", "headers": {"Content-Type": "application/json"}},
            {"json": ["alloy-game-v1"]},
            {"json": "alloy-game-v1"},
            {"json": {"modelName": 5}},
            {"json": {"modelName": ["a"]}},
            {"json": {"model": "alloy-game-v1"}},
        ):
            response = client.post("/models/prepare", **kwargs)
            assert response.status_code == 422, (kwargs, response.text)


# --- offline ------------------------------------------------------------------


def test_offline_serves_a_repository_that_is_on_disk(
    cache_root: Path, hub: FakeHub
) -> None:
    write_bundle(repo_dir(cache_root))
    settings = make_settings(
        cache_root,
        machine_learning_default_model=REPO_MODEL,
        hf_hub_offline=True,
    )

    with TestClient(create_app(settings)) as client:
        assert prepare(client)["state"] == "cached"
        result = predict(client)
        assert result.status_code == 200
        assert result.json()["game-classification"]["modelName"] == REPO_MODEL
        assert prepare(client)["state"] == "loaded"

    assert hub.calls == []


def test_offline_does_not_download_a_missing_repository(
    cache_root: Path, hub: FakeHub
) -> None:
    settings = make_settings(cache_root, hf_hub_offline=True)

    with TestClient(create_app(settings)) as client:
        body = prepare(client, REPO_MODEL)
        assert body["state"] == "failed"
        assert body["config"] is None
        assert body["error"] == (
            f"Model '{REPO_MODEL}' is not in {repo_dir(cache_root)} and "
            "HF_HUB_OFFLINE is set."
        )
        result = predict(client, REPO_MODEL)
        assert result.status_code == 503
        assert result.json() == {"detail": body["error"]}

    assert hub.calls == []
    assert download_threads() == []
    assert not cache_root.exists()


def test_offline_setting_is_read_from_the_environment(
    cache_root: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setenv("HF_HUB_OFFLINE", "true")
    assert Settings(machine_learning_cache_folder=cache_root).hf_hub_offline is True
    monkeypatch.setenv("HF_HUB_OFFLINE", "0")
    assert Settings(machine_learning_cache_folder=cache_root).hf_hub_offline is False
