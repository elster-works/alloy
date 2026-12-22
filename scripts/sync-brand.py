#!/usr/bin/env python3
"""Sync and verify local brand files against elster-works/alloy-brand without cloning it."""

from __future__ import annotations

import argparse
import hashlib
import io
import json
import os
import re
import sys
import tarfile
import tempfile
import urllib.error
import urllib.request
from pathlib import Path, PurePosixPath

REPO_RE = re.compile(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")
SHA_RE = re.compile(r"^[0-9a-f]{40}$")
HEX64_RE = re.compile(r"^[0-9a-f]{64}$")
USER_AGENT = "funkbild-brand-sync/1"


class SyncError(RuntimeError):
    pass


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def validate_rel_posix(raw: str, label: str) -> str:
    if not isinstance(raw, str) or not raw:
        raise SyncError(f"Invalid {label}: must be a non-empty string")
    if "\\" in raw or raw.startswith("/"):
        raise SyncError(f"Invalid {label} {raw!r}: must be a relative POSIX path")
    parts = PurePosixPath(raw).parts
    if not parts or any(part in ("", ".", "..") for part in parts):
        raise SyncError(f"Invalid {label} {raw!r}: path traversal is not allowed")
    return "/".join(parts)


def resolve_local_path(repo_root: Path, rel_posix: str) -> Path:
    root_resolved = repo_root.resolve()
    target = (root_resolved / Path(*rel_posix.split("/"))).resolve()
    try:
        target.relative_to(root_resolved)
    except ValueError as exc:
        raise SyncError(f"Local path {rel_posix!r} escapes repository root") from exc
    return target


def load_config(config_path: Path) -> dict:
    try:
        data = json.loads(config_path.read_text(encoding="utf-8"))
    except FileNotFoundError as exc:
        raise SyncError(f"Brand config not found: {config_path}") from exc
    except json.JSONDecodeError as exc:
        raise SyncError(f"Invalid JSON in {config_path}: {exc}") from exc

    if not isinstance(data, dict):
        raise SyncError(f"{config_path} must be a JSON object")

    repo = data.get("repo")
    if not isinstance(repo, str) or not REPO_RE.match(repo):
        raise SyncError(f"Invalid repo in {config_path}: {repo!r}")

    ref = data.get("ref")
    if not isinstance(ref, str) or not SHA_RE.match(ref):
        raise SyncError(f"Invalid ref in {config_path}: expected 40-char lowercase commit SHA, got {ref!r}")

    raw_files = data.get("files")
    if not isinstance(raw_files, dict) or not raw_files:
        raise SyncError(f"Invalid files mapping in {config_path}: must be a non-empty object")

    files: dict[str, dict[str, str]] = {}
    for raw_dst, entry in raw_files.items():
        dst = validate_rel_posix(raw_dst, "destination path")
        if not isinstance(entry, dict):
            raise SyncError(f"Entry for {dst!r} must be an object with 'source' and 'sha256'")
        src = validate_rel_posix(entry.get("source", ""), f"source path for {dst!r}")
        digest = entry.get("sha256")
        if not isinstance(digest, str) or not HEX64_RE.match(digest):
            raise SyncError(f"Invalid sha256 for {dst!r}: {digest!r}")
        files[dst] = {"source": src, "sha256": digest}

    return {"repo": repo, "ref": ref, "files": files}


def save_config(config_path: Path, config: dict) -> None:
    payload = {
        "repo": config["repo"],
        "ref": config["ref"],
        "files": {
            dst: {"source": entry["source"], "sha256": entry["sha256"]}
            for dst, entry in config["files"].items()
        },
    }
    atomic_write(config_path, (json.dumps(payload, indent=2) + "\n").encode("utf-8"))


def atomic_write(path: Path, data: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", dir=path.parent)
    tmp_path = Path(tmp_name)
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(data)
        os.replace(tmp_path, path)
    except Exception:
        tmp_path.unlink(missing_ok=True)
        raise


def http_get(url: str, accept: str | None = None) -> bytes:
    headers = {"User-Agent": USER_AGENT}
    if accept:
        headers["Accept"] = accept
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    if token and url.startswith("https://api.github.com/"):
        headers["Authorization"] = f"Bearer {token}"
    req = urllib.request.Request(url, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            return resp.read()
    except urllib.error.HTTPError as exc:
        raise SyncError(f"HTTP {exc.code} fetching {url}: {exc.reason}") from exc
    except urllib.error.URLError as exc:
        raise SyncError(f"Network error fetching {url}: {exc.reason}") from exc


def resolve_commit_sha(repo: str, ref: str) -> str:
    if SHA_RE.match(ref):
        return ref
    url = f"https://api.github.com/repos/{repo}/commits/{ref}"
    raw = http_get(url, accept="application/vnd.github+json")
    try:
        data = json.loads(raw.decode("utf-8"))
    except json.JSONDecodeError as exc:
        raise SyncError(f"Invalid GitHub API response for {repo}@{ref}") from exc
    sha = data.get("sha")
    if not isinstance(sha, str) or not SHA_RE.match(sha):
        raise SyncError(f"Could not resolve {repo}@{ref} to a commit SHA")
    return sha


def load_source_from_dir(source_dir: Path, needed: set[str]) -> dict[str, bytes]:
    manifest_path = source_dir / "manifest.json"
    if not manifest_path.is_file():
        raise SyncError(f"Brand source directory missing manifest.json: {source_dir}")
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    return verify_and_collect(manifest, needed, lambda rel: (source_dir / Path(*rel.split("/"))).read_bytes())


def load_source_from_tarball(repo: str, sha: str, needed: set[str]) -> dict[str, bytes]:
    url = f"https://codeload.github.com/{repo}/tar.gz/{sha}"
    archive_bytes = http_get(url)
    files_by_rel: dict[str, bytes] = {}
    want = needed | {"manifest.json"}

    try:
        with tarfile.open(fileobj=io.BytesIO(archive_bytes), mode="r:gz") as tar:
            for member in tar.getmembers():
                if not member.isfile():
                    continue
                parts = PurePosixPath(member.name).parts
                if len(parts) < 2:
                    continue
                rel = "/".join(parts[1:])
                if rel not in want:
                    continue
                extracted = tar.extractfile(member)
                if extracted is None:
                    continue
                files_by_rel[rel] = extracted.read()
    except tarfile.TarError as exc:
        raise SyncError(f"Invalid tar archive from {url}: {exc}") from exc

    if "manifest.json" not in files_by_rel:
        raise SyncError(f"Archive for {repo}@{sha} is missing manifest.json")
    manifest = json.loads(files_by_rel["manifest.json"].decode("utf-8"))

    def reader(rel: str) -> bytes:
        if rel not in files_by_rel:
            raise FileNotFoundError(rel)
        return files_by_rel[rel]

    return verify_and_collect(manifest, needed, reader)


def verify_and_collect(manifest: dict, needed: set[str], reader) -> dict[str, bytes]:
    manifest_files = manifest.get("files") if isinstance(manifest, dict) else None
    if not isinstance(manifest_files, dict):
        raise SyncError("Invalid brand manifest.json: missing 'files' table")

    collected: dict[str, bytes] = {}
    for rel in sorted(needed):
        meta = manifest_files.get(rel)
        if not isinstance(meta, dict):
            raise SyncError(f"Asset {rel!r} not found in brand manifest.json")
        expected_sha = meta.get("sha256")
        expected_bytes = meta.get("bytes")
        try:
            data = reader(rel)
        except FileNotFoundError as exc:
            raise SyncError(f"Asset {rel!r} listed in manifest.json but missing from brand source") from exc
        actual_sha = sha256_bytes(data)
        if actual_sha != expected_sha or len(data) != expected_bytes:
            raise SyncError(
                f"Brand manifest integrity check failed for {rel!r}: "
                f"expected {expected_sha} ({expected_bytes} B), got {actual_sha} ({len(data)} B)"
            )
        collected[rel] = data
    return collected


def resolve_brand_files(
    config: dict,
    ref: str,
    source_dir: Path | None,
    action_dir: Path | None,
    action_ref: str | None,
) -> tuple[dict[str, bytes], str]:
    needed = {entry["source"] for entry in config["files"].values()}
    if source_dir is not None:
        return load_source_from_dir(source_dir.resolve(), needed), f"dir:{source_dir}"
    if (
        action_dir is not None
        and action_ref is not None
        and SHA_RE.match(action_ref)
        and action_ref == ref
        and config["repo"] == "elster-works/alloy-brand"
    ):
        return load_source_from_dir(action_dir.resolve(), needed), f"action:{action_ref[:12]}"
    return load_source_from_tarball(config["repo"], ref, needed), f"{config['repo']}@{ref[:12]}"


def cmd_check(
    repo_root: Path,
    config: dict,
    offline: bool,
    source_dir: Path | None,
    action_dir: Path | None,
    action_ref: str | None,
) -> int:
    problems: list[str] = []
    remote_files: dict[str, bytes] | None = None
    origin = "offline"

    if not offline:
        remote_files, origin = resolve_brand_files(
            config, config["ref"], source_dir, action_dir, action_ref
        )

    for dst, entry in config["files"].items():
        local_path = resolve_local_path(repo_root, dst)
        recorded_sha = entry["sha256"]
        source_rel = entry["source"]

        if remote_files is not None:
            expected_bytes = remote_files[source_rel]
            expected_sha = sha256_bytes(expected_bytes)
            if recorded_sha != expected_sha:
                problems.append(
                    f"{dst}: brand.json sha256 ({recorded_sha[:12]}) != {source_rel} ({expected_sha[:12]})"
                )
        else:
            expected_sha = recorded_sha

        if not local_path.is_file():
            problems.append(f"{dst}: file missing")
            continue

        actual_sha = sha256_bytes(local_path.read_bytes())
        if actual_sha != expected_sha:
            problems.append(
                f"{dst}: local sha256 ({actual_sha[:12]}) != expected ({expected_sha[:12]})"
            )

    if problems:
        print(f"Brand check failed ({origin}):", file=sys.stderr)
        for item in problems:
            print(f"  - {item}", file=sys.stderr)
        print("Run `python3 scripts/sync-brand.py --sync` to restore pinned brand assets.", file=sys.stderr)
        return 1

    print(f"OK: {len(config['files'])} brand files match {config['repo']}@{config['ref'][:12]} ({origin}).")
    return 0


def cmd_sync(
    repo_root: Path,
    config_path: Path,
    config: dict,
    target_ref: str | None,
    source_dir: Path | None,
) -> int:
    old_ref = config["ref"]
    if target_ref is not None:
        new_ref = resolve_commit_sha(config["repo"], target_ref)
    else:
        new_ref = old_ref

    remote_files, origin = resolve_brand_files(config, new_ref, source_dir, None, None)

    changed: list[str] = []
    for dst, entry in config["files"].items():
        local_path = resolve_local_path(repo_root, dst)
        data = remote_files[entry["source"]]
        digest = sha256_bytes(data)

        needs_write = not local_path.is_file() or local_path.read_bytes() != data
        if needs_write:
            atomic_write(local_path, data)
            changed.append(dst)
        entry["sha256"] = digest

    config["ref"] = new_ref
    save_config(config_path, config)

    if new_ref != old_ref:
        print(f"Updated {config['repo']}: {old_ref[:12]} -> {new_ref[:12]} ({len(changed)} files updated).")
    elif changed:
        print(f"Synced {len(changed)} files from {origin}: {', '.join(changed)}")
    else:
        print(f"Already up to date with {origin}.")
    return 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Sync or verify local brand assets against a pinned GitHub brand repository."
    )
    parser.add_argument(
        "--config",
        type=Path,
        default=Path("brand.json"),
        help="Path to brand.json (default: brand.json).",
    )
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument(
        "--check",
        action="store_true",
        help="Verify local files match brand.json and the pinned brand revision (default).",
    )
    mode.add_argument(
        "--sync",
        action="store_true",
        help="Download and write local files for the ref currently pinned in brand.json.",
    )
    mode.add_argument(
        "--update",
        nargs="?",
        const="main",
        metavar="REF",
        help="Update brand.json and local files to REF (branch, tag, or commit SHA; default: main).",
    )
    parser.add_argument(
        "--offline",
        action="store_true",
        help="With --check, verify local files against brand.json hashes only without network access.",
    )
    parser.add_argument(
        "--source-dir",
        type=Path,
        default=None,
        help="Read brand assets from a local directory instead of fetching a tarball (for testing).",
    )
    parser.add_argument(
        "--action-dir",
        type=Path,
        default=None,
        help=argparse.SUPPRESS,
    )
    parser.add_argument(
        "--action-ref",
        default=None,
        help=argparse.SUPPRESS,
    )
    args = parser.parse_args(argv)

    if args.offline and (args.sync or args.update is not None):
        print("error: --offline can only be used with --check", file=sys.stderr)
        return 2

    config_path = args.config.resolve()
    repo_root = config_path.parent

    try:
        config = load_config(config_path)
        if args.update is not None:
            return cmd_sync(repo_root, config_path, config, args.update, args.source_dir)
        if args.sync:
            return cmd_sync(repo_root, config_path, config, None, args.source_dir)
        return cmd_check(
            repo_root,
            config,
            args.offline,
            args.source_dir,
            args.action_dir,
            args.action_ref,
        )
    except SyncError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
