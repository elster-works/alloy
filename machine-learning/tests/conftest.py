"""Fixtures every funkbild-ml test gets: no test may reach Hugging Face."""

from __future__ import annotations

from collections.abc import Iterator
from pathlib import Path

import huggingface_hub
import pytest

from tests.helpers import REPO_MODEL, FakeHub, write_bundle


@pytest.fixture(autouse=True)
def offline_hub(monkeypatch: pytest.MonkeyPatch) -> Iterator[FakeHub]:
    fake = FakeHub()
    monkeypatch.setattr(huggingface_hub, "hf_hub_download", fake.hf_hub_download)
    yield fake
    # Let a download thread that a test left blocked run to its end.
    fake.gate.set()


@pytest.fixture
def hub(offline_hub: FakeHub, tmp_path: Path) -> FakeHub:
    offline_hub.repos[REPO_MODEL] = write_bundle(tmp_path / "hub")
    return offline_hub


@pytest.fixture
def cache_root(tmp_path: Path) -> Path:
    return tmp_path / "cache"
