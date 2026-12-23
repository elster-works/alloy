"""Domain error types raised by funkbild-ml internals."""

from __future__ import annotations

from pathlib import Path


class InvalidModelNameError(ValueError):
    """Raised when a model name is neither a plain name nor a repository id."""


class InvalidImageError(ValueError):
    """Raised when an uploaded image cannot be decoded or uses an unsupported format."""


class ModelNotFoundError(LookupError):
    """Raised when a model does not exist: no bundle on disk for a plain name,
    or no such repository, revision or file on Hugging Face."""


class ModelUnavailableError(RuntimeError):
    """Raised when a model cannot be provided right now: offline mode without a
    local copy, or a download that failed."""


class ModelDownloadingError(ModelUnavailableError):
    """Raised when a model is not on disk yet and its download is running."""


class InvalidBundleError(Exception):
    """Raised when a file of a bundle cannot be used: its description, its labels
    or the model itself."""

    def __init__(self, model_dir: Path, reason: str) -> None:
        super().__init__(f"The bundle in {model_dir} cannot be used: {reason}")
        self.model_dir = model_dir
        self.reason = reason


def summarize(exc: BaseException) -> str:
    """Return the first line of an error's message, to quote inside a sentence."""
    lines = str(exc).strip().splitlines()
    first = lines[0].strip().rstrip(".") if lines else ""
    return first or type(exc).__name__
