# The Go server (server/), a static binary wrapped with ffmpeg on its PATH.
{
  lib,
  buildGoModule,
  makeBinaryWrapper,
  ffmpeg-headless,
  ffmpegPackage ? ffmpeg-headless,
  # A built web app to serve by default (WEB_DIST_DIR), such as
  # web-package.nix; the flake passes it. Null serves the API only.
  webDist ? null,
  machine-learning,
  version ? (builtins.fromJSON (builtins.readFile ../package.json)).version,
  vendorHash ? "sha256-WuzyOd6EzzOuPM57RxolEXryI91jAJ6g46qafQmIp5w=",
}:

buildGoModule (finalAttrs: {
  pname = "alloy-server";
  inherit version vendorHash;

  # The tests find api/openapi.yaml by walking up from their package
  # directory, so the spec ships in the source next to the module.
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../api
      ../server
    ];
  };
  modRoot = "server";
  subPackages = [ "cmd/alloy" ];

  env.CGO_ENABLED = "0";
  # The source has no .git, and the version comes from ldflags instead.
  # (buildGoModule's GOFLAGS argument collides with its own env.GOFLAGS.)
  preBuild = ''
    export GOFLAGS="$GOFLAGS -buildvcs=false"
  '';
  ldflags = [
    "-s"
    "-w"
    "-X github.com/elster-works/alloy/server/internal/server.Version=${finalAttrs.version}"
  ];

  nativeBuildInputs = [ makeBinaryWrapper ];

  # Most tests need Postgres; the alloy-server-tests check runs them.
  doCheck = false;

  # The migrations are embedded in the binary (server/migrations/embed.go),
  # so nothing else has to ship next to it.
  # ffmpeg and ffprobe are on PATH for the media pipeline; ALLOY_FFMPEG_PATH
  # and ALLOY_FFPROBE_PATH override them. Production mode is forced so an
  # inherited environment cannot lower the server's transport checks, which
  # also stops it from reading a .env file.
  postInstall = ''
    wrapProgram "$out/bin/alloy" \
      --prefix PATH : "${lib.makeBinPath [ ffmpegPackage ]}" \
      --set ALLOY_ENV production \
      ${lib.optionalString (webDist != null) ''--set-default WEB_DIST_DIR "${webDist}"''}
    install -Dm644 ${../LICENSE} "$out/share/doc/alloy-server/LICENSE"
  '';

  passthru = {
    inherit ffmpegPackage machine-learning;
  };

  meta = {
    description = "Open-source and self-hostable alternative to Medal.tv";
    homepage = "https://github.com/elster-works/alloy";
    license = lib.licenses.mit;
    mainProgram = "alloy";
    platforms = [ "x86_64-linux" ];
  };
})
