# The SolidJS web app (web/) as a static build: the output is web/dist, with
# index.html at its root, for the server's WEB_DIST_DIR.
{
  lib,
  stdenvNoCC,
  callPackage,
  nodejs_24,
  pnpm_11,
  pnpmConfigHook,
  version ? (builtins.fromJSON (builtins.readFile ../package.json)).version,
  pnpmDeps ? callPackage ./pnpm-deps.nix { inherit version; },
}:

let
  pnpmPackage = import ./pnpm.nix { inherit pnpm_11; };
  root = ../.;
  cleaned = lib.fileset.fromSource (import ./source.nix { inherit lib root; });
in
stdenvNoCC.mkDerivation {
  pname = "funkbild-web";
  inherit version pnpmDeps;

  # api/ is not needed: web/src/api/schema.gen.ts is generated from
  # api/openapi.yaml and committed.
  src = lib.fileset.toSource {
    inherit root;
    fileset = lib.fileset.intersection cleaned (
      lib.fileset.unions [
        ../package.json
        ../pnpm-lock.yaml
        ../pnpm-workspace.yaml
        ../tsconfig.base.json
        ../public
        ../web
      ]
    );
  };

  # Only the web app, not the root's lint and format tools.
  pnpmWorkspaces = [ "@funkbild/web" ];

  nativeBuildInputs = [
    nodejs_24
    pnpmPackage
    pnpmConfigHook
  ];

  buildPhase = ''
    runHook preBuild

    export HOME="$TMPDIR/home"
    export DO_NOT_TRACK=1
    mkdir -p "$HOME"

    pnpm --filter @funkbild/web build

    runHook postBuild
  '';

  installPhase = ''
    runHook preInstall

    test -f web/dist/index.html
    cp -R web/dist "$out"

    runHook postInstall
  '';

  meta = {
    description = "Open-source and self-hostable alternative to Medal.tv (web app)";
    homepage = "https://github.com/elster-works/funkbild";
    license = lib.licenses.mit;
    platforms = lib.platforms.all;
  };
}
