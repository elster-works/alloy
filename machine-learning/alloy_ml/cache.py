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

from alloy_ml.config import Settings
from alloy_ml.errors import (
    InvalidBundleError,
    ModelDownloadingError,
    ModelNotFoundError,
    ModelUnavailableError,
)
from alloy_ml.models.game_classifier import GameClassifier, read_bundle_metadata
from alloy_ml.names import ModelRef, parse_model_name
from alloy_ml.schemas import ModelConfig
from alloy_ml.store import Clock, ModelStore

logger = logging.getLogger("alloy_ml.cache")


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


class ModelCache:
    """Loads models from the store on first use and unloads them when idle."""

    def __init__(self, settings: Settings, *, clock: Clock = time.monotonic) -> None:
        self._settings = settings
        self._store = ModelStore(settings, clock=clock)
        self._entries: dict[str, _CachedEntry] = {}
        self._locks: WeakValueDictionary[str, asyncio.Lock] = WeakValueDictionary()
        self._executor = ThreadPoolExecutor(
            max_workers=settings.machine_learning_request_threads,
            thread_name_prefix="alloy-ml-worker",
        )
        self._sweeper_task: asyncio.Task[None] | None = None
        self._preload_tasks: set[asyncio.Task[None]] = set()

    def loaded_models(self) -> list[str]:
        return sorted(self._entries.keys())

    async def start(self) -> None:
        """Clear interrupted downloads and start the TTL sweeper when TTL unloading is on."""
        self._store.remove_stale_staging()
        if self._settings.machine_learning_model_ttl <= 0:
            return
        if self._sweeper_task is not None and not self._sweeper_task.done():
            return
        self._sweeper_task = asyncio.create_task(
            self._ttl_sweeper_loop(),
            name="alloy-ml-ttl-sweeper",
        )

    async def stop(self) -> None:
        """Cancel downloads, stop the TTL sweeper, unload every model, close the worker pool."""
        for task in list(self._preload_tasks):
            task.cancel()
        await asyncio.gather(*self._preload_tasks, return_exceptions=True)
        await self._store.stop()

        if self._sweeper_task is not None:
            self._sweeper_task.cancel()
            await asyncio.gather(self._sweeper_task, return_exceptions=True)
            self._sweeper_task = None

        self._executor.shutdown(wait=True, cancel_futures=False)
        for name in list(self._entries):
            self._unload(name)

    def idle(self) -> bool:
        return not self._entries and not self._preload_tasks and not self._store.busy()

    async def preload(self, model_name: str) -> None:
        """Load a model into memory now, or once its download is done.

        A model that cannot be provided is logged, not raised: the service
        starts without it and `POST /models/prepare` reports why.
        """
        ref = parse_model_name(model_name)
        try:
            await self._load(ref)
        except ModelDownloadingError:
            logger.info("Model '%s' will be loaded when its download is done", ref.name)
            task = asyncio.create_task(
                self._load_after_download(ref),
                name=f"alloy-ml-preload-{ref.name}",
            )
            self._preload_tasks.add(task)
            task.add_done_callback(self._preload_tasks.discard)
        except (ModelNotFoundError, ModelUnavailableError) as exc:
            logger.error("Cannot preload model '%s': %s", ref.name, exc)

    async def prepare(self, model_name: str) -> ModelStatus:
        """Report a model's state, starting its download if it is missing.

        Never loads the model into memory.
        """
        ref = parse_model_name(model_name)
        entry = self._entries.get(ref.name)
        if entry is not None:
            return ModelStatus(ref.name, "loaded", config=entry.model.config)
        try:
            model_path = self._store.locate(ref)
            config, _labels = await asyncio.to_thread(read_bundle_metadata, model_path)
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
        return_embedding: bool,
    ) -> dict[str, Any]:
        """Load the model if needed and run batched inference on the worker threadpool.

        A model that is not on disk is not waited for: its download starts in
        the background and this raises ModelDownloadingError.
        """
        ref = parse_model_name(model_name)
        entry = await self._acquire_entry(ref)
        prediction = asyncio.get_running_loop().run_in_executor(
            self._executor,
            lambda: entry.model.predict(
                frames,
                model_name=ref.name,
                top_k=top_k,
                min_score=min_score,
                return_embedding=return_embedding,
            ),
        )
        # Cancelling the HTTP handler cannot stop an inference thread.
        # Keep its model in use until the worker actually finishes.
        prediction.add_done_callback(lambda _: self._release_entry(entry))
        return await asyncio.shield(prediction)

    async def _load(self, ref: ModelRef) -> None:
        entry = await self._acquire_entry(ref)
        self._release_entry(entry)

    async def _load_after_download(self, ref: ModelRef) -> None:
        await self._store.wait_for_download(ref)
        try:
            await self._load(ref)
        except (ModelNotFoundError, ModelUnavailableError, InvalidBundleError) as exc:
            logger.error("Cannot preload model '%s': %s", ref.name, exc)
        except Exception:
            logger.exception("Cannot preload model '%s'", ref.name)

    async def _acquire_entry(self, ref: ModelRef) -> _CachedEntry:
        model_name = ref.name
        # Only loading awaits work. Concurrent callers share the lock for
        # that load, then the weak reference lets it go.
        async with self._locks.setdefault(model_name, asyncio.Lock()):
            entry = self._entries.get(model_name)
            if entry is not None:
                entry.in_use += 1
                entry.last_used = time.monotonic()
                return entry

            model_path = self._store.locate(ref)
            loop = asyncio.get_running_loop()
            classifier = await loop.run_in_executor(
                self._executor,
                lambda: GameClassifier(
                    model_path,
                    inter_op_threads=self._settings.machine_learning_model_inter_op_threads,
                    intra_op_threads=self._settings.machine_learning_model_intra_op_threads,
                ),
            )
            entry = _CachedEntry(
                model=classifier,
                last_used=time.monotonic(),
                in_use=1,
            )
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
