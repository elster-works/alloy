"""FastAPI HTTP entrypoint for the alloy-ml inference microservice."""

from __future__ import annotations

import json
import logging
import os
import socket
import time
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from typing import Any

import uvicorn
from fastapi import Body, FastAPI, File, Form, HTTPException, UploadFile
from fastapi.responses import PlainTextResponse
from pydantic import ValidationError

from alloy_ml import __version__
from alloy_ml.cache import ModelCache
from alloy_ml.config import Settings
from alloy_ml.errors import (
    InvalidBundleError,
    InvalidImageError,
    InvalidModelNameError,
    ModelNotFoundError,
    ModelUnavailableError,
)
from alloy_ml.models.game_classifier import select_execution_providers
from alloy_ml.schemas import (
    ClassificationOptions,
    InfoResponse,
    PredictEntries,
    PreparedModelConfig,
    PrepareRequest,
    PrepareResponse,
)
from alloy_ml.store import Clock

logger = logging.getLogger("alloy_ml.main")

MAX_FRAMES_PER_REQUEST = 8
MAX_FRAME_BYTES = 16 * 1024 * 1024


def create_app(
    settings: Settings | None = None,
    *,
    clock: Clock = time.monotonic,
) -> FastAPI:
    """Build a configured alloy-ml FastAPI application.

    `clock` times the hold after a failed download; tests replace it.
    """
    runtime_settings = settings or Settings()
    cache = ModelCache(runtime_settings, clock=clock)

    @asynccontextmanager
    async def lifespan(_app: FastAPI) -> AsyncIterator[None]:
        await cache.start()
        if runtime_settings.machine_learning_preload_model:
            logger.info(
                "Preloading model '%s'",
                runtime_settings.machine_learning_preload_model,
            )
            await cache.preload(runtime_settings.machine_learning_preload_model)
        try:
            yield
        finally:
            await cache.stop()

    api = FastAPI(
        title="alloy-ml",
        version=__version__,
        lifespan=lifespan,
    )
    api.state.settings = runtime_settings
    api.state.cache = cache

    @api.get("/ping", response_class=PlainTextResponse)
    async def ping() -> PlainTextResponse:
        return PlainTextResponse("pong")

    @api.get("/info", response_model=InfoResponse)
    async def info() -> InfoResponse:
        return InfoResponse(
            status="ok",
            version=__version__,
            defaultModel=runtime_settings.machine_learning_default_model,
            loadedModels=cache.loaded_models(),
            availableProviders=select_execution_providers(),
            cacheFolder=str(runtime_settings.machine_learning_cache_folder),
        )

    @api.post("/models/prepare", response_model=PrepareResponse)
    async def prepare_model(
        body: PrepareRequest | None = Body(default=None),
    ) -> PrepareResponse:
        model_name = (
            body.modelName if body is not None else None
        ) or runtime_settings.machine_learning_default_model
        try:
            status = await cache.prepare(model_name)
        except InvalidModelNameError as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc

        config = status.config
        return PrepareResponse(
            version=__version__,
            modelName=status.model_name,
            state=status.state,
            error=status.error,
            config=None
            if config is None
            else PreparedModelConfig(
                modelName=config.model_name,
                numClasses=config.num_classes,
                trainedAt=config.trained_at,
                architecture=config.architecture,
            ),
        )

    @api.post("/predict")
    async def predict(
        entries: str | None = Form(default=None),
        image: list[UploadFile] | None = File(default=None),
        images: list[UploadFile] | None = File(default=None),
    ) -> dict[str, Any]:
        model_name, options = _parse_entries(
            entries,
            default_model=runtime_settings.machine_learning_default_model,
        )

        uploads = [*(image or []), *(images or [])]
        if not uploads:
            raise HTTPException(
                status_code=400,
                detail="At least one image file is required in 'image' or 'images'.",
            )
        if len(uploads) > MAX_FRAMES_PER_REQUEST:
            raise HTTPException(
                status_code=400,
                detail=f"At most {MAX_FRAMES_PER_REQUEST} image frames are allowed per request.",
            )

        frames: list[bytes] = []
        try:
            for upload in uploads:
                payload = await upload.read(MAX_FRAME_BYTES + 1)
                if not payload:
                    raise HTTPException(
                        status_code=400,
                        detail="Uploaded image file is empty.",
                    )
                if len(payload) > MAX_FRAME_BYTES:
                    raise HTTPException(
                        status_code=413,
                        detail=f"Image frame exceeds maximum size of {MAX_FRAME_BYTES} bytes.",
                    )
                frames.append(payload)
        finally:
            for upload in uploads:
                await upload.close()

        try:
            result = await cache.predict(
                model_name,
                frames,
                top_k=options.topK,
                min_score=options.minScore,
                return_embedding=options.returnEmbedding,
            )
        except (InvalidImageError, InvalidModelNameError) as exc:
            raise HTTPException(status_code=400, detail=str(exc)) from exc
        except ModelNotFoundError as exc:
            raise HTTPException(status_code=404, detail=str(exc)) from exc
        except ModelUnavailableError as exc:
            # Includes ModelDownloadingError: the request does not wait.
            raise HTTPException(status_code=503, detail=str(exc)) from exc
        except InvalidBundleError as exc:
            raise HTTPException(status_code=500, detail=str(exc)) from exc

        return {"game-classification": result}

    return api


def _parse_entries(
    raw_entries: str | None,
    *,
    default_model: str,
) -> tuple[str, ClassificationOptions]:
    if raw_entries is None or not raw_entries.strip():
        return default_model, ClassificationOptions()

    try:
        decoded = json.loads(raw_entries)
    except json.JSONDecodeError as exc:
        raise HTTPException(
            status_code=422,
            detail=f"Invalid JSON in 'entries': {exc.msg}",
        ) from exc

    try:
        parsed = PredictEntries.model_validate(decoded)
    except ValidationError as exc:
        raise HTTPException(
            status_code=422,
            detail=exc.errors(),
        ) from exc

    task = parsed.game_classification
    if task is None:
        return default_model, ClassificationOptions()

    model_name = task.detection.modelName or default_model
    return model_name, task.detection.options


app = create_app()


def _configure_logging() -> None:
    """Print alloy-ml's own log lines. uvicorn only sets up its own loggers,
    and without a handler Python drops everything below WARNING."""
    handler = logging.StreamHandler()
    handler.setFormatter(logging.Formatter("%(levelname)s:     %(message)s"))
    package_logger = logging.getLogger("alloy_ml")
    package_logger.addHandler(handler)
    package_logger.setLevel(logging.INFO)
    package_logger.propagate = False


class _ActivatedServer(uvicorn.Server):
    """Leave the listener with systemd once all requests and models are idle."""

    def __init__(self, api: FastAPI) -> None:
        super().__init__(uvicorn.Config(api))
        self.cache: ModelCache = api.state.cache
        self.ttl = api.state.settings.machine_learning_model_ttl
        self.last_active = time.monotonic()
        self.requests = 0

    async def on_tick(self, counter: int) -> bool:
        if await super().on_tick(counter):
            return True
        if not self.ttl or counter % 10:
            return False

        state = self.server_state
        now = time.monotonic()
        # A short request may start and finish between ticks.
        if state.connections or state.tasks or state.total_requests != self.requests:
            self.requests = state.total_requests
            self.last_active = now
            return False
        return now - self.last_active >= self.ttl and self.cache.idle()


def run() -> None:
    _configure_logging()
    if os.getenv("LISTEN_PID") == str(os.getpid()) and os.getenv("LISTEN_FDS") == "1":
        # systemd passes the first listening socket as descriptor 3.
        with socket.socket(fileno=3) as listener:
            _ActivatedServer(app).run(sockets=[listener])
        return

    settings = app.state.settings
    uvicorn.run(app, host=settings.machine_learning_host, port=settings.machine_learning_port)
