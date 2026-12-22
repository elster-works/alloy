"""Model bundles on disk, and the background downloads that put them there."""

from __future__ import annotations

import asyncio
import fcntl
import hashlib
import json
import logging
import os
import shutil
import tempfile
import threading
import time
from collections.abc import Callable
from concurrent.futures import Future
from dataclasses import dataclass
from pathlib import Path

import huggingface_hub
from huggingface_hub import errors as hf_errors

from funkbild_ml.config import Settings
from funkbild_ml.errors import (
    InvalidBundleError,
    ModelDownloadingError,
    ModelNotFoundError,
    ModelUnavailableError,
    summarize,
)
from funkbild_ml.models.game_classifier import read_bundle_metadata
from funkbild_ml.names import REPOSITORY_FOLDER, ModelRef

logger = logging.getLogger("funkbild_ml.store")

TASK_NAME = "game-classification"
REQUIRED_MODEL_FILES = ("model.onnx", "model_config.json", "labels.json")
OPTIONAL_MODEL_FILES = ("model.onnx.data",)

# Written next to the files of a downloaded bundle: where they came from.
DOWNLOAD_RECORD = "download.json"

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
            name=f"funkbild-ml-download-{ref.name}",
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
            staging = Path(
                tempfile.mkdtemp(prefix=f"{STAGING_PREFIX}{key}-", dir=staging_parent)
            )

            bundle, commit = await _fetch_in_thread(ref, staging, cancelled)
            _move_into_place(bundle, target, staging)
            self._failures.pop(ref.name, None)
            logger.info(
                "Downloaded model '%s' at commit %s in %.1f s",
                ref.name,
                commit,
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


# Identifies the files of a bundle without reading them.
BundleFingerprint = tuple[tuple[str, int, int, int, int], ...]


def bundle_fingerprint(model_dir: Path) -> BundleFingerprint:
    """Return a value that changes when a file of the bundle is replaced or edited.

    The change time is part of it, so making an unreadable file readable
    counts as a change too.
    """
    fingerprint = []
    for filename in REQUIRED_MODEL_FILES + OPTIONAL_MODEL_FILES:
        try:
            stat = (model_dir / filename).stat()
        except OSError:
            continue
        fingerprint.append(
            (filename, stat.st_ino, stat.st_size, stat.st_mtime_ns, stat.st_ctime_ns)
        )
    return tuple(fingerprint)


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


async def _fetch_in_thread(
    ref: ModelRef, staging: Path, cancelled: threading.Event
) -> tuple[Path, str]:
    loop = asyncio.get_running_loop()
    fetched: Future[tuple[Path, str]] = Future()

    def run() -> None:
        if not fetched.set_running_or_notify_cancel():
            return
        try:
            fetched.set_result(_fetch_bundle(ref, staging, cancelled))
        except Exception as exc:  # noqa: BLE001 - Forward every worker error to the waiting task.
            fetched.set_exception(exc)
        finally:
            # The task may have cleaned up before this thread finished writing.
            if cancelled.is_set() or loop.is_closed():
                shutil.rmtree(staging, ignore_errors=True)

    # A slow file must not hold up the event loop or interpreter on shutdown.
    threading.Thread(target=run, name="funkbild-ml-download", daemon=True).start()
    return await asyncio.wrap_future(fetched)


def _fetch_bundle(
    ref: ModelRef, staging: Path, cancelled: threading.Event
) -> tuple[Path, str]:
    """Download one repository's bundle into `staging`.

    Returns the bundle's directory and the commit every file in it is from.
    """
    repo_id = ref.repo_id
    assert repo_id is not None
    repository = f"Hugging Face repository '{repo_id}'"

    def fetch(filename: str, revision: str | None, cache_dir: Path) -> Path | None:
        """Download one file to `<repository>/snapshots/<commit>/<filename>`, the
        layout of huggingface-hub's cache. Returns None for a missing optional file.
        """
        if cancelled.is_set():
            raise _DownloadCancelled
        try:
            return Path(
                huggingface_hub.hf_hub_download(
                    repo_id=repo_id,
                    filename=filename,
                    revision=revision,
                    cache_dir=cache_dir,
                )
            )
        except (hf_errors.RepositoryNotFoundError, hf_errors.HFValidationError) as exc:
            raise ModelNotFoundError(
                f"{repository} was not found, or it is private or gated and "
                "this service has no token that may read it."
            ) from exc
        except hf_errors.RevisionNotFoundError as exc:
            raise ModelNotFoundError(
                f"{repository} has no revision '{revision or 'main'}'."
            ) from exc
        except hf_errors.LocalEntryNotFoundError as exc:
            # huggingface-hub's name for "the Hub did not answer".
            raise ModelUnavailableError(
                f"{repository} could not be reached: {summarize(exc.__cause__ or exc)}."
            ) from exc
        except hf_errors.EntryNotFoundError as exc:
            if filename in OPTIONAL_MODEL_FILES:
                return None
            raise ModelNotFoundError(
                f"{repository} has no file '{filename}' at its root."
            ) from exc
        except Exception as exc:
            raise ModelUnavailableError(
                f"The download of '{filename}' from {repository} failed: {summarize(exc)}."
            ) from exc

    # A branch or tag can move between two requests, and labels in another
    # order still pass every check. So the revision is looked up once, through
    # the smallest file, and every file of the bundle is fetched at its commit.
    described = fetch("model_config.json", ref.revision, staging / "revision")
    assert described is not None
    commit = described.parent.name

    fetched: dict[str, Path] = {}

    def fetch_at_commit(filename: str) -> None:
        path = fetch(filename, commit, staging / "download")
        if path is None:
            return
        if path.parent.name != commit:
            raise ModelUnavailableError(
                f"{repository} answered with '{filename}' of commit "
                f"{path.parent.name} instead of {commit}."
            )
        fetched[filename] = path

    # The small files first: a repository that holds no usable bundle fails
    # before the model itself is fetched.
    fetch_at_commit("model_config.json")
    fetch_at_commit("labels.json")
    try:
        read_bundle_metadata(fetched["model_config.json"].parent)
    except InvalidBundleError as exc:
        raise ModelUnavailableError(
            f"{repository} holds a bundle that cannot be used: {exc.reason}"
        ) from exc
    fetch_at_commit("model.onnx")
    for filename in OPTIONAL_MODEL_FILES:
        fetch_at_commit(filename)

    if cancelled.is_set():
        raise _DownloadCancelled
    bundle = staging / "bundle"
    bundle.mkdir()
    for filename, path in fetched.items():
        # A snapshot holds links into huggingface-hub's blob store. Move the
        # file itself.
        os.replace(path.resolve(), bundle / filename)
        _sync(bundle / filename)
    record = {"repository": repo_id, "revision": ref.revision, "commit": commit}
    (bundle / DOWNLOAD_RECORD).write_text(
        json.dumps(record, indent=2) + "\n", encoding="utf-8"
    )
    _sync(bundle / DOWNLOAD_RECORD)
    _sync(bundle)
    return bundle, commit


def _sync(path: Path) -> None:
    """Flush a file or directory to disk, so that the rename which publishes a
    bundle cannot outlive its contents in a power failure."""
    fd = os.open(path, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)
