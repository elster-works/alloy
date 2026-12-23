"""Models in memory: lazy loading, inference on a threadpool, and TTL unloading."""

from __future__ import annotations

import asyncio
import logging
import time
from collections.abc import Sequence
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from typing import Any, Literal
from weakref import WeakValueDictionary

from funkbild_ml.config import Settings
from funkbild_ml.errors import (
    InvalidBundleError,
    ModelDownloadingError,
    ModelNotFoundError,
    ModelUnavailableError,
    summarize,
)
from funkbild_ml.models.game_classifier import GameClassifier, read_bundle_metadata
from funkbild_ml.names import ModelRef, parse_model_name
from funkbild_ml.schemas import ModelConfig
from funkbild_ml.store import BundleFingerprint, Clock, ModelStore, bundle_fingerprint

logger = logging.getLogger("funkbild_ml.cache")


@dataclass(frozen=True)
class ModelStatus:
    """Where a model stands, as `POST /models/prepare` reports it."""

    model_name: str
    state: Literal["loaded", "cached", "downloading", "failed"]
    error: str | None = None
    config: ModelConfig | None = None


@dataclass
class _CachedEntry:
    model: GameClassifier
    last_used: float
    in_use: int = 0


@dataclass(frozen=True)
class _LoadFailure:
    """Why a bundle did not load, and which files that is true of."""

    fingerprint: BundleFingerprint
    message: str


class ModelCache:
    """Loads models from the store on first use and unloads them when idle.

    A bundle can be complete and well described and still hold a model ONNX
    Runtime refuses. Only loading shows that, so the outcome of the last load
    is kept for `prepare`, which does not load anything itself.
    """

    def __init__(self, settings: Settings, *, clock: Clock = time.monotonic) -> None:
        self._settings = settings
        self._store = ModelStore(settings, clock=clock)
        self._entries: dict[str, _CachedEntry] = {}
        self._load_failures: dict[str, _LoadFailure] = {}
        self._locks: WeakValueDictionary[str, asyncio.Lock] = WeakValueDictionary()
        self._executor = ThreadPoolExecutor(
            max_workers=settings.machine_learning_request_threads,
            thread_name_prefix="funkbild-ml-worker",
        )
        self._sweeper_task: asyncio.Task[None] | None = None
        self._preload_tasks: set[asyncio.Task[None]] = set()

    def loaded_models(self) -> list[str]:
        return sorted(self._entries)

    async def start(self) -> None:
        """Clear interrupted downloads and start the TTL sweeper when TTL unloading is on."""
        self._store.remove_stale_staging()
        if self._settings.machine_learning_model_ttl <= 0:
            return
        if self._sweeper_task is not None and not self._sweeper_task.done():
            return
        self._sweeper_task = asyncio.create_task(
            self._ttl_sweeper_loop(),
            name="funkbild-ml-ttl-sweeper",
        )

    async def stop(self) -> None:
        """Cancel downloads, stop the TTL sweeper, unload every model, close the worker pool."""
        for task in self._preload_tasks:
            task.cancel()
        await asyncio.gather(*self._preload_tasks, return_exceptions=True)
        await self._store.stop()

        if self._sweeper_task is not None:
            self._sweeper_task.cancel()
            await asyncio.gather(self._sweeper_task, return_exceptions=True)
            self._sweeper_task = None

        self._executor.shutdown()
        for name in list(self._entries):
            self._unload(name)

    async def preload(self, model_name: str) -> None:
        """Load a model into memory now, or once its download is done.

        A model that cannot be provided is logged, not raised: the service
        starts without it and `POST /models/prepare` reports why.
        """
        try:
            ref = parse_model_name(model_name)
            await self._load(ref)
        except ModelDownloadingError:
            logger.info("Model '%s' will be loaded when its download is done", ref.name)
            task = asyncio.create_task(
                self._load_after_download(ref),
                name=f"funkbild-ml-preload-{ref.name}",
            )
            self._preload_tasks.add(task)
            task.add_done_callback(self._preload_tasks.discard)
        except Exception:
            logger.exception("Cannot preload model '%s'", model_name)

    async def prepare(self, model_name: str) -> ModelStatus:
        """Report a model's state, starting its download if it is missing.

        Never loads the model into memory. "cached" therefore says that the
        files are there, not that the model works. Once a load has failed, the
        state is "failed" until the files change or a load succeeds.
        """
        ref = parse_model_name(model_name)
        entry = self._entries.get(ref.name)
        if entry is not None:
            return ModelStatus(ref.name, "loaded", config=entry.model.config)
        try:
            model_path = self._store.locate(ref)
            config, _labels = await asyncio.to_thread(read_bundle_metadata, model_path)
            failure = self._load_failures.get(ref.name)
            if failure is not None:
                fingerprint = await asyncio.to_thread(bundle_fingerprint, model_path)
                if failure.fingerprint == fingerprint:
                    return ModelStatus(ref.name, "failed", error=failure.message)
                self._load_failures.pop(ref.name, None)
        except ModelDownloadingError:
            return ModelStatus(ref.name, "downloading")
        except (ModelNotFoundError, ModelUnavailableError, InvalidBundleError) as exc:
            return ModelStatus(ref.name, "failed", error=str(exc))
        return ModelStatus(ref.name, "cached", config=config)

    def _unload(self, name: str) -> None:
        self._entries.pop(name).model.close()
        logger.info("Unloaded model '%s'", name)

    async def predict(
        self,
        model_name: str,
        frames: Sequence[bytes],
        *,
        top_k: int,
        min_score: float,
    ) -> dict[str, Any]:
        """Load the model if needed and run batched inference on the worker threadpool.

        A model that is not on disk is not waited for: its download starts in
        the background and this raises ModelDownloadingError.
        """
        ref = parse_model_name(model_name)
        # No await between looking up the model and pinning it for the worker.
        entry = self._entries.get(ref.name) or await self._load(ref)
        entry.in_use += 1
        prediction = asyncio.get_running_loop().run_in_executor(
            self._executor,
            lambda: entry.model.predict(
                frames,
                model_name=ref.name,
                top_k=top_k,
                min_score=min_score,
            ),
        )
        # Cancelling the HTTP handler cannot stop an inference thread.
        # Keep its model in use until the worker actually finishes.
        prediction.add_done_callback(lambda _: self._release_entry(entry))
        return await asyncio.shield(prediction)

    async def _load_after_download(self, ref: ModelRef) -> None:
        await self._store.wait_for_download(ref)
        try:
            await self._load(ref)
        except (ModelNotFoundError, ModelUnavailableError, InvalidBundleError) as exc:
            logger.error("Cannot preload model '%s': %s", ref.name, exc)
        except Exception:
            logger.exception("Cannot preload model '%s'", ref.name)

    async def _load(self, ref: ModelRef) -> _CachedEntry:
        model_name = ref.name
        # Only loading awaits work. Concurrent callers share the lock for
        # that load, then the weak reference lets it go.
        async with self._locks.setdefault(model_name, asyncio.Lock()):
            entry = self._entries.get(model_name)
            if entry is not None:
                entry.last_used = time.monotonic()
                return entry

            model_path = self._store.locate(ref)
            # Taken before the load: files replaced while it runs are not the
            # ones it failed on.
            fingerprint = await asyncio.to_thread(bundle_fingerprint, model_path)
            loop = asyncio.get_running_loop()
            try:
                classifier = await loop.run_in_executor(
                    self._executor,
                    lambda: GameClassifier(
                        model_path,
                        inter_op_threads=self._settings.machine_learning_model_inter_op_threads,
                        intra_op_threads=self._settings.machine_learning_model_intra_op_threads,
                    ),
                )
            except Exception as exc:
                message = (
                    str(exc)
                    if isinstance(exc, InvalidBundleError)
                    else f"Model '{model_name}' could not be loaded: {summarize(exc)}."
                )
                self._load_failures[model_name] = _LoadFailure(fingerprint, message)
                logger.error("Cannot load model '%s': %s", model_name, message)
                raise
            self._load_failures.pop(model_name, None)
            entry = _CachedEntry(classifier, time.monotonic())
            self._entries[model_name] = entry
            logger.info(
                "Loaded model '%s' from %s with providers %s",
                model_name,
                model_path,
                classifier.providers,
            )
            return entry

    def _release_entry(self, entry: _CachedEntry) -> None:
        entry.in_use -= 1
        entry.last_used = time.monotonic()

    async def _ttl_sweeper_loop(self) -> None:
        while True:
            await asyncio.sleep(self._settings.machine_learning_model_ttl_poll_s)
            cutoff = time.monotonic() - self._settings.machine_learning_model_ttl
            # All entry mutations run on this event loop. No await between
            # checking the last user and removing the model.
            for name, entry in list(self._entries.items()):
                if entry.in_use == 0 and entry.last_used <= cutoff:
                    self._unload(name)
