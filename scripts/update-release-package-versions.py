#!/usr/bin/env python3
"""Set the package version used by the server, web app, and Nix builds."""

from __future__ import annotations

import argparse
import re
import sys
from pathlib import Path

VERSION_RE = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+(?:-rc\.[1-9][0-9]*)?")
PACKAGE_VERSION_RE = re.compile(rb'^(  "version": )"[^"]*"', re.MULTILINE)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version", metavar="X.Y.Z[-rc.N]")
    args = parser.parse_args(argv)
    if not VERSION_RE.fullmatch(args.version):
        parser.error(f"invalid release version: {args.version!r}")

    # Replace only the version field to preserve the formatting checked by pnpm.
    package = Path("package.json")
    text = package.read_bytes()
    replacement = rf'\g<1>"{args.version}"'.encode("ascii")
    updated, count = PACKAGE_VERSION_RE.subn(replacement, text, count=1)
    if not count:
        print(f"error: {package} has no top-level version line", file=sys.stderr)
        return 1
    package.write_bytes(updated)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
