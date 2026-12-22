"""Model names: what a client may ask for, and where each name lives on disk."""

from __future__ import annotations

import re
from dataclasses import dataclass
from pathlib import PurePosixPath

from funkbild_ml.errors import InvalidModelNameError

# A bundle placed by hand. It is never downloaded.
PLAIN_NAME_RE = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,127}")

# A Hugging Face repository id, optionally pinned to a branch, tag or commit.
REPOSITORY_NAME_RE = re.compile(
    r"(?P<owner>[A-Za-z0-9][A-Za-z0-9._-]{0,95})"
    r"/(?P<repo>[A-Za-z0-9][A-Za-z0-9._-]{0,95})"
    r"(?:@(?P<revision>[A-Za-z0-9][A-Za-z0-9._-]{0,63}))?"
)

# Parent directory of every downloaded bundle. A plain name starts with a
# letter or digit, so no plain name can be this directory or sit inside it.
REPOSITORY_FOLDER = "_hf"


@dataclass(frozen=True)
class ModelRef:
    """A validated model name."""

    name: str
    """The name as the client gave it, without surrounding whitespace."""

    directory: PurePosixPath
    """Where the bundle lives, relative to `<cache>/game-classification/`."""

    repo_id: str | None = None
    """`owner/name` on Hugging Face, or None for a plain name."""

    revision: str | None = None
    """Branch, tag or commit to download, or None for the default branch."""


def parse_model_name(model_name: str) -> ModelRef:
    """Validate a model name and map it to its cache directory.

    The mapping is one to one:

    - `name` -> `name/`
    - `owner/name` -> `_hf/owner/name/`
    - `owner/name@revision` -> `_hf/owner/name@revision/`

    Every path component starts with a letter or digit, so none is `.` or
    `..`, and none contains a path separator. `@` cannot occur in a repository
    name or a revision, so `name@revision` splits only one way.
    """
    name = model_name.strip()

    if PLAIN_NAME_RE.fullmatch(name) and ".." not in name:
        return ModelRef(name=name, directory=PurePosixPath(name))

    match = REPOSITORY_NAME_RE.fullmatch(name)
    if match is None:
        raise InvalidModelNameError(f"Invalid model name '{model_name}'.")

    owner, repo, revision = match.group("owner", "repo", "revision")
    leaf = f"{repo}@{revision}" if revision else repo
    return ModelRef(
        name=name,
        directory=PurePosixPath(REPOSITORY_FOLDER, owner, leaf),
        repo_id=f"{owner}/{repo}",
        revision=revision,
    )
