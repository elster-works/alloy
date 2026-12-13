"""Model bundles on disk, and the background downloads that put them there."""

from __future__ import annotations

import asyncio
import fcntl
import hashlib
import logging
import os
import shutil
import tempfile
import threading
import time
from collections.abc import Callable
from dataclasses import dataclass
from pathlib import Path

import huggingface_hub
from huggingface_hub import errors as hf_errors

from alloy_ml.config import Settings
from alloy_ml.errors import (
    InvalidBundleError,
    ModelDownloadingError,
    ModelNotFoundError,
    ModelUnavailableError,
    summarize,
)
from alloy_ml.models.game_classifier import read_bundle_metadata
from alloy_ml.names import REPOSITORY_FOLDER, ModelRef

logger = logging.getLogger("alloy_ml.store")

TASK_NAME = "game-classification"
REQUIRED_MODEL_FILES: tuple[str, ...] = (
    "model.onnx",
    "model_config.json",
    "labels.json",
)
OPTIONAL_MODEL_FILES: tuple[str, ...] = ("model.onnx.data",)

# How long a failed download keeps the next one from starting.
RETRY_HOLD_S = 60.0

# Staging directories sit next to the owner directories of downloaded bundles.
# An owner starts with a letter or digit, so the two cannot be confused.
STAGING_PREFIX = ".download-"

Clock = Callable[[], float]
_FailureType = type[ModelNotFoundError | ModelUnavailableError]


class _DownloadCancelled(Exception):
    """Raised in the download thread once its download was cancelled."""


@dataclass
class _Download:
    task: asyncio.Task[None]
    cancelled: threading.Event


@dataclass(frozen=True)
class _Failure:
    error_type: _FailureType
    message: str
    at: float


class ModelStore:
    """Finds bundles in the cache folder and downloads missing ones in the background.

    A download belongs to the store, not to the request that started it: no
    request waits for it and cancelling a request does not stop it. Files are
    fetched into a staging directory and the finished bundle is renamed into
    place, so a model directory either does not exist or is complete.
    """

    def __init__(self, settings: Settings, *, clock: Clock = time.monotonic) -> None:
        self._root = settings.machine_learning_cache_folder / TASK_NAME
        self._offline = settings.hf_hub_offline
        self._clock = clock
        self._downloads: dict[str, _Download] = {}
        self._failures: dict[str, _Failure] = {}

    def model_dir(self, ref: ModelRef) -> Path:
        return self._root / ref.directory

    def locate(self, ref: ModelRef) -> Path:
        """Return the directory of a bundle that is complete on disk.

        Otherwise raise why it is not there, after starting a download if one
        may start: ModelDownloadingError while a download runs,
        ModelNotFoundError or ModelUnavailableError when there is none to wait for.
        """
        target = self.model_dir(ref)
        if _is_complete(target):
            return target

        if ref.name in self._downloads:
            raise _downloading(ref)
        if self._offline:
            raise ModelUnavailableError(
                f"Model '{ref.name}' is not in {target} and HF_HUB_OFFLINE is set."
            )
        if ref.repo_id is None:
            raise ModelNotFoundError(
                f"Model '{ref.name}' has no bundle in {target}, and a name "
                "without '/' is not downloaded."
            )

        failure = self._failures.get(ref.name)
        if failure is not None and self._clock() - failure.at < RETRY_HOLD_S:
            raise failure.error_type(failure.message)

        cancelled = threading.Event()
        task = asyncio.create_task(
            self._download(ref, cancelled),
            name=f"alloy-ml-download-{ref.name}",
        )
        self._downloads[ref.name] = _Download(task=task, cancelled=cancelled)
        raise _downloading(ref)

    async def wait_for_download(self, ref: ModelRef) -> None:
        """Wait until no download of this model is running. Never cancels it."""
        download = self._downloads.get(ref.name)
        if download is not None:
            await asyncio.wait({download.task})

    def remove_stale_staging(self) -> None:
        """Delete staging directories a killed process left behind."""
        if self._offline:
            return
        parent = self._root / REPOSITORY_FOLDER
        for stale in parent.glob(f"{STAGING_PREFIX}*"):
            key = stale.name.removeprefix(STAGING_PREFIX).split("-", 1)[0]
            with (parent / f".lock-{key}").open("a") as lock:
                try:
                    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                except BlockingIOError:
                    continue
                logger.info("Removing interrupted download %s", stale)
                shutil.rmtree(stale, ignore_errors=True)

    async def stop(self) -> None:
        """Cancel every download and remove its staging directory."""
        downloads = list(self._downloads.values())
        self._downloads.clear()
        for download in downloads:
            # Set here as well: a task cancelled before its first step never
            # runs its own handler.
            download.cancelled.set()
            download.task.cancel()
        await asyncio.gather(
            *(download.task for download in downloads),
            return_exceptions=True,
        )

    async def _download(self, ref: ModelRef, cancelled: threading.Event) -> None:
        assert ref.repo_id is not None
        loop = asyncio.get_running_loop()
        target = self.model_dir(ref)
        staging: Path | None = None
        lock = None
        started = time.monotonic()
        logger.info("Downloading model '%s' to %s", ref.name, target)
        try:
            staging_parent = self._root / REPOSITORY_FOLDER
            staging_parent.mkdir(parents=True, exist_ok=True)
            # Gunicorn workers share the cache. Keep one stable lock inode per
            # model, including while a worker is publishing or cleaning up.
            key = hashlib.sha256(ref.name.encode()).hexdigest()
            lock = (staging_parent / f".lock-{key}").open("a")
            while True:
                try:
                    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except BlockingIOError:
                    await asyncio.sleep(0.1)
            if _is_complete(target):
                return
            staging = Path(tempfile.mkdtemp(prefix=f"{STAGING_PREFIX}{key}-", dir=staging_parent))

            # A thread of our own, and a daemon: the interpreter does not wait
            # for it at exit, so a shutdown is not held up by a large file.
            fetched: asyncio.Future[Path] = loop.create_future()
            threading.Thread(
                target=_fetch_in_thread,
                args=(ref, staging, cancelled, loop, fetched),
                name="alloy-ml-download",
                daemon=True,
            ).start()
            bundle = await fetched

            _move_into_place(bundle, target, staging)
            self._failures.pop(ref.name, None)
            logger.info(
                "Downloaded model '%s' in %.1f s",
                ref.name,
                time.monotonic() - started,
            )
        except asyncio.CancelledError:
            # The thread cannot be interrupted. It sees this flag before its
            # next file and removes what it wrote after the cleanup below.
            cancelled.set()
            logger.info("Cancelled the download of model '%s'", ref.name)
            raise
        except (ModelNotFoundError, ModelUnavailableError) as exc:
            self._remember_failure(ref, type(exc), str(exc))
        except Exception as exc:
            logger.exception("Unexpected error while downloading '%s'", ref.name)
            self._remember_failure(
                ref,
                ModelUnavailableError,
                f"The download of model '{ref.name}' failed: {summarize(exc)}.",
            )
        finally:
            self._downloads.pop(ref.name, None)
            if staging is not None:
                shutil.rmtree(staging, ignore_errors=True)
            if lock is not None:
                lock.close()

    def _remember_failure(
        self,
        ref: ModelRef,
        error_type: _FailureType,
        message: str,
    ) -> None:
        logger.warning("%s", message)
        self._failures[ref.name] = _Failure(error_type, message, self._clock())


def _downloading(ref: ModelRef) -> ModelDownloadingError:
    return ModelDownloadingError(
        f"Model '{ref.name}' is downloading from Hugging Face and cannot be "
        "used until that is done."
    )


def _is_complete(model_dir: Path) -> bool:
    return all((model_dir / filename).is_file() for filename in REQUIRED_MODEL_FILES)


def _move_into_place(bundle: Path, target: Path, staging: Path) -> None:
    """Rename a finished bundle to its model directory."""
    if _is_complete(target):
        # Someone put the bundle there while this download ran. Keep theirs.
        return
    target.parent.mkdir(parents=True, exist_ok=True)
    if target.exists():
        # What is there lacks a required file. Move it out of the way first:
        # a rename cannot replace a directory that has entries.
        os.rename(target, staging / "replaced")
    os.rename(bundle, target)


def _fetch_in_thread(
    ref: ModelRef,
    staging: Path,
    cancelled: threading.Event,
    loop: asyncio.AbstractEventLoop,
    fetched: asyncio.Future[Path],
) -> None:
    bundle: Path | None = None
    error: Exception | None = None
    try:
        bundle = _fetch_bundle(ref, staging, cancelled)
    except Exception as exc:
        error = exc

    def settle() -> None:
        if fetched.done():
            return
        if bundle is not None:
            fetched.set_result(bundle)
        else:
            assert error is not None
            fetched.set_exception(error)

    try:
        if not cancelled.is_set():
            loop.call_soon_threadsafe(settle)
            return
    except RuntimeError:
        # The event loop is closed: the service has stopped.
        pass
    # Nobody waits for the result. The task removed the staging directory when
    # it was cancelled; remove what this thread wrote to it after that.
    shutil.rmtree(staging, ignore_errors=True)


def _fetch_bundle(ref: ModelRef, staging: Path, cancelled: threading.Event) -> Path:
    """Download one repository's bundle into `staging` and return its directory."""
    repo_id = ref.repo_id
    assert repo_id is not None
    repository = f"Hugging Face repository '{repo_id}'"
    # huggingface-hub writes each file to `local_dir/<filename>` and keeps its
    # own bookkeeping in `local_dir/.cache`, which is why the bundle is put
    # together in a second directory.
    download_dir = staging / "download"
    fetched: list[str] = []

    def fetch(filename: str, *, required: bool = True) -> None:
        if cancelled.is_set():
            raise _DownloadCancelled
        try:
            huggingface_hub.hf_hub_download(
                repo_id=repo_id,
                filename=filename,
                revision=ref.revision,
                local_dir=download_dir,
            )
        except (hf_errors.RepositoryNotFoundError, hf_errors.HFValidationError) as exc:
            raise ModelNotFoundError(
                f"{repository} was not found, or it is private or gated and "
                "this service has no token that may read it."
            ) from exc
        except hf_errors.RevisionNotFoundError as exc:
            raise ModelNotFoundError(
                f"{repository} has no revision '{ref.revision or 'main'}'."
            ) from exc
        except hf_errors.LocalEntryNotFoundError as exc:
            # huggingface-hub's name for "the Hub did not answer".
            raise ModelUnavailableError(
                f"{repository} could not be reached: {summarize(exc.__cause__ or exc)}."
            ) from exc
        except hf_errors.EntryNotFoundError as exc:
            if not required:
                return
            raise ModelNotFoundError(
                f"{repository} has no file '{filename}' at its root."
            ) from exc
        except Exception as exc:
            raise ModelUnavailableError(
                f"The download of '{filename}' from {repository} failed: {summarize(exc)}."
            ) from exc
        fetched.append(filename)

    # The small files first: a repository that holds no usable bundle fails
    # before the model itself is fetched.
    fetch("model_config.json")
    fetch("labels.json")
    try:
        read_bundle_metadata(download_dir)
    except InvalidBundleError as exc:
        raise ModelUnavailableError(
            f"{repository} holds a bundle that cannot be used: {exc.reason}"
        ) from exc
    fetch("model.onnx")
    for filename in OPTIONAL_MODEL_FILES:
        fetch(filename, required=False)

    if cancelled.is_set():
        raise _DownloadCancelled
    bundle = staging / "bundle"
    bundle.mkdir()
    for filename in fetched:
        os.replace(download_dir / filename, bundle / filename)
        _sync(bundle / filename)
    _sync(bundle)
    return bundle


def _sync(path: Path) -> None:
    """Flush a file or directory to disk, so that the rename which publishes a
    bundle cannot outlive its contents in a power failure."""
    fd = os.open(path, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)
