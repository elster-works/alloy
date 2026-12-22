"""FastAPI HTTP entrypoint for the funkbild-ml inference microservice."""

from __future__ import annotations

import json
import logging
import time
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from typing import Annotated, Any

from fastapi import FastAPI, File, Form, HTTPException, UploadFile
from fastapi.responses import PlainTextResponse
from pydantic import ValidationError

from funkbild_ml import __version__
from funkbild_ml.cache import ModelCache
from funkbild_ml.config import Settings
from funkbild_ml.errors import (
    InvalidBundleError,
    InvalidImageError,
    InvalidModelNameError,
    ModelNotFoundError,
    ModelUnavailableError,
)
from funkbild_ml.models.game_classifier import select_execution_providers
from funkbild_ml.schemas import (
    ClassificationOptions,
    InfoResponse,
    PredictEntries,
    PreparedModelConfig,
    PrepareRequest,
    PrepareResponse,
)
from funkbild_ml.store import Clock

logger = logging.getLogger("funkbild_ml.main")

MAX_FRAMES_PER_REQUEST = 8
MAX_FRAME_BYTES = 16 * 1024 * 1024


def create_app(
    settings: Settings | None = None,
    *,
    clock: Clock = time.monotonic,
) -> FastAPI:
    """Build a configured funkbild-ml FastAPI application.

    `clock` times the hold after a failed download; tests replace it.
    """
    settings = settings or Settings()
    cache = ModelCache(settings, clock=clock)

    @asynccontextmanager
    async def lifespan(_app: FastAPI) -> AsyncIterator[None]:
        try:
            await cache.start()
            if model := settings.machine_learning_preload_model:
                logger.info("Preloading model '%s'", model)
                await cache.preload(model)
            yield
        finally:
            await cache.stop()

    api = FastAPI(title="funkbild-ml", version=__version__, lifespan=lifespan)
    api.state.settings = settings
    api.state.cache = cache

    @api.get("/ping", response_class=PlainTextResponse)
    async def ping() -> PlainTextResponse:
        return PlainTextResponse("pong")

    @api.get("/info")
    async def info() -> InfoResponse:
        return InfoResponse(
            status="ok",
            version=__version__,
            defaultModel=settings.machine_learning_default_model,
            loadedModels=cache.loaded_models(),
            availableProviders=select_execution_providers(),
            cacheFolder=str(settings.machine_learning_cache_folder),
        )

    @api.post("/models/prepare")
    async def prepare_model(body: PrepareRequest | None = None) -> PrepareResponse:
        name = body.modelName if body else None
        try:
            status = await cache.prepare(
                name or settings.machine_learning_default_model
            )
        except InvalidModelNameError as exc:
            raise HTTPException(400, str(exc)) from exc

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
        entries: Annotated[str | None, Form()] = None,
        images: Annotated[list[UploadFile] | None, File()] = None,
    ) -> dict[str, Any]:
        model_name, options = _parse_entries(
            entries,
            default_model=settings.machine_learning_default_model,
        )

        frames = await _read_frames(images)
        try:
            result = await cache.predict(
                model_name,
                frames,
                top_k=options.topK,
                min_score=options.minScore,
            )
        except (InvalidImageError, InvalidModelNameError) as exc:
            raise HTTPException(400, str(exc)) from exc
        except ModelNotFoundError as exc:
            raise HTTPException(404, str(exc)) from exc
        except ModelUnavailableError as exc:
            # Includes ModelDownloadingError: the request does not wait.
            raise HTTPException(503, str(exc)) from exc
        except InvalidBundleError as exc:
            raise HTTPException(500, str(exc)) from exc

        return {"game-classification": result}

    return api


async def _read_frames(images: list[UploadFile] | None) -> list[bytes]:
    if not images:
        raise HTTPException(400, "At least one image file is required in 'images'.")

    frames = []
    try:
        if len(images) > MAX_FRAMES_PER_REQUEST:
            raise HTTPException(
                400,
                f"At most {MAX_FRAMES_PER_REQUEST} image frames are allowed per request.",
            )
        for upload in images:
            payload = await upload.read(MAX_FRAME_BYTES + 1)
            if not payload:
                raise HTTPException(400, "Uploaded image file is empty.")
            if len(payload) > MAX_FRAME_BYTES:
                raise HTTPException(
                    413, f"Image frame exceeds maximum size of {MAX_FRAME_BYTES} bytes."
                )
            frames.append(payload)
        return frames
    finally:
        for upload in images:
            await upload.close()


def _parse_entries(
    raw_entries: str | None,
    *,
    default_model: str,
) -> tuple[str, ClassificationOptions]:
    if raw_entries is None or not raw_entries.strip():
        return default_model, ClassificationOptions()

    try:
        parsed = PredictEntries.model_validate(json.loads(raw_entries))
    except json.JSONDecodeError as exc:
        raise HTTPException(422, f"Invalid JSON in 'entries': {exc.msg}") from exc
    except ValidationError as exc:
        raise HTTPException(422, exc.errors()) from exc

    task = parsed.game_classification
    if task is None:
        return default_model, ClassificationOptions()

    return task.detection.modelName or default_model, task.detection.options
