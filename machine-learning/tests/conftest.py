"""Fixtures every alloy-ml test gets: no test may reach Hugging Face."""

from __future__ import annotations

from collections.abc import Iterator
from pathlib import Path

import huggingface_hub
import pytest

from tests.helpers import REPO_MODEL, FakeHub, write_bundle


@pytest.fixture(autouse=True)
def hub(
    monkeypatch: pytest.MonkeyPatch,
    tmp_path_factory: pytest.TempPathFactory,
) -> Iterator[FakeHub]:
    """Replace `huggingface_hub.hf_hub_download` with a fake that holds one repository."""
    fake = FakeHub()
    fake.repos[REPO_MODEL] = write_bundle(tmp_path_factory.mktemp("hub") / "main")
    monkeypatch.setattr(huggingface_hub, "hf_hub_download", fake.hf_hub_download)
    yield fake
    # Let a download thread that a test left blocked run to its end.
    fake.gate.set()


@pytest.fixture
def cache_root(tmp_path: Path) -> Path:
    return tmp_path / "cache"
