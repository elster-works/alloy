# The workspace's pnpm store, fetched from pnpm-lock.yaml for the web app
# build (web-package.nix).
{
  lib,
  fetchPnpmDeps,
  pnpm_11,
  version ? (builtins.fromJSON (builtins.readFile ../package.json)).version,
  source ? import ./source.nix {
    inherit lib;
    root = ../.;
  },
  hash ? "sha256-tnpiR6EmOHtvl/aMOCcIHl6Yqh1NjBOwYTUHLmz7x9Q=",
}:

fetchPnpmDeps {
  pname = "funkbild";
  inherit version hash;
  src = source;
  pnpm = import ./pnpm.nix { inherit pnpm_11; };
  fetcherVersion = 4;
}
