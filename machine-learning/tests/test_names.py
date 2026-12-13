"""Model names: which are accepted, and where each one lives in the cache folder."""

from __future__ import annotations

import json
from pathlib import Path

import pytest
from fastapi.testclient import TestClient

from alloy_ml.errors import InvalidModelNameError
from alloy_ml.main import create_app
from alloy_ml.names import parse_model_name
from tests.helpers import make_image_bytes, make_settings

VALID_NAMES = {
    "alloy-game-v1": "alloy-game-v1",
    "  alloy-game-v1\n": "alloy-game-v1",
    "A.b_c-d": "A.b_c-d",
    "x" * 128: "x" * 128,
    "zekurio/alloy-game-classifier-v1": "_hf/zekurio/alloy-game-classifier-v1",
    "zekurio/alloy-game-classifier-v1@main": "_hf/zekurio/alloy-game-classifier-v1@main",
    "zekurio/alloy-game-classifier-v1@v1.0": "_hf/zekurio/alloy-game-classifier-v1@v1.0",
    "a/b@0123456789abcdef0123456789abcdef01234567": (
        "_hf/a/b@0123456789abcdef0123456789abcdef01234567"
    ),
    "A.b_c-d/E.f_g-h@v1.0-rc_1": "_hf/A.b_c-d/E.f_g-h@v1.0-rc_1",
    "a..b/c": "_hf/a..b/c",
    "o" * 96 + "/" + "n" * 96 + "@" + "r" * 64: (
        "_hf/" + "o" * 96 + "/" + "n" * 96 + "@" + "r" * 64
    ),
}

INVALID_NAMES = [
    "",
    "   ",
    ".",
    "..",
    "../escape",
    "../../etc/passwd",
    "..\\escape",
    "/etc/passwd",
    "a..b",
    "a/..",
    "a/../b",
    "../a/b",
    "a/b/../../c",
    "a/b@..",
    "a/b@../../x",
    "a/b@.hidden",
    "a/b@",
    "a/b@c@d",
    "a/b@c/d",
    "a@b",
    "a/",
    "/a",
    "a//b",
    "a/b/c",
    ".a/b",
    "a/.b",
    "-a/b",
    "_hf/a",
    "_hf",
    "a\\b",
    "a b",
    "a/b c",
    "a\n/b",
    "a/b\x00",
    "a\x00",
    "%2e%2e/x",
    "~/x",
    "a/b:main",
    "https://huggingface.co/a/b",
    "x" * 129,
    "o" * 97 + "/n",
    "o/" + "n" * 97,
    "o/n@" + "r" * 65,
]


@pytest.mark.parametrize(("name", "directory"), VALID_NAMES.items())
def test_valid_name_maps_to_its_directory(name: str, directory: str) -> None:
    ref = parse_model_name(name)
    assert ref.name == name.strip()
    assert ref.directory.as_posix() == directory


@pytest.mark.parametrize("name", INVALID_NAMES)
def test_invalid_name_is_rejected(name: str) -> None:
    with pytest.raises(InvalidModelNameError):
        parse_model_name(name)


def test_repository_id_and_revision_are_split() -> None:
    plain = parse_model_name("alloy-game-v1")
    assert (plain.repo_id, plain.revision) == (None, None)

    default_branch = parse_model_name("zekurio/alloy-game-classifier-v1")
    assert default_branch.repo_id == "zekurio/alloy-game-classifier-v1"
    assert default_branch.revision is None

    pinned = parse_model_name("zekurio/alloy-game-classifier-v1@v1.0")
    assert pinned.repo_id == "zekurio/alloy-game-classifier-v1"
    assert pinned.revision == "v1.0"


def test_directories_stay_inside_the_cache_folder_and_do_not_collide(
    tmp_path: Path,
) -> None:
    root = (tmp_path / "game-classification").resolve()
    names = [
        *(name.strip() for name in VALID_NAMES),
        # Pairs that a careless separator would map to one directory.
        "a",
        "b",
        "a/b",
        "a/b@c",
        "a/b@main",
        "a-b/c",
        "a/b-c",
        "a.b/c",
        "a/b.c",
        "a_b/c",
        "a/b_c",
        "hf",
        "hf/a",
        "model.onnx",
        "a/model.onnx",
        "a/labels.json",
    ]
    directories = set()
    for name in set(names):
        directory = parse_model_name(name).directory
        assert not directory.is_absolute()
        assert all(part[0].isalnum() or part == "_hf" for part in directory.parts)
        resolved = (root / directory).resolve()
        assert resolved != root and resolved.is_relative_to(root)
        directories.add(resolved)
    assert len(directories) == len(set(names))

    # No bundle directory lies inside another one, so a file of one bundle
    # cannot be a directory of another.
    for one in directories:
        for other in directories:
            assert one == other or not one.is_relative_to(other)


@pytest.mark.parametrize(
    "name",
    ["../escape", "a/../../escape", "/etc/passwd", "a/b/c", "a/b@../x", "a\\..\\b"],
)
def test_http_endpoints_answer_400_for_an_invalid_name(
    cache_root: Path, name: str
) -> None:
    app = create_app(make_settings(cache_root))
    png = make_image_bytes((255, 0, 0))
    entries = {"game-classification": {"detection": {"modelName": name}}}

    with TestClient(app) as client:
        predict = client.post(
            "/predict",
            data={"entries": json.dumps(entries)},
            files={"images": ("f.png", png, "image/png")},
        )
        assert predict.status_code == 400
        assert "Invalid model name" in predict.json()["detail"]

        prepare = client.post("/models/prepare", json={"modelName": name})
        assert prepare.status_code == 400
        assert "Invalid model name" in prepare.json()["detail"]

    assert not cache_root.exists()
    assert not (cache_root.parent / "escape").exists()
