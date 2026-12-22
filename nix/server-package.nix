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
  pname = "funkbild-server";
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
  subPackages = [ "cmd/funkbild" ];

  env.CGO_ENABLED = "0";
  # The source has no .git, and the version comes from ldflags instead.
  # (buildGoModule's GOFLAGS argument collides with its own env.GOFLAGS.)
  preBuild = ''
    export GOFLAGS="$GOFLAGS -buildvcs=false"
  '';
  ldflags = [
    "-s"
    "-w"
    "-X github.com/elster-works/funkbild/server/internal/server.Version=${finalAttrs.version}"
  ];

  nativeBuildInputs = [ makeBinaryWrapper ];

  # Most tests need Postgres; the funkbild-server-tests check runs them.
  doCheck = false;

  # The migrations are embedded in the binary (server/migrations/embed.go),
  # so nothing else has to ship next to it.
  # ffmpeg and ffprobe are on PATH for the media pipeline; FUNKBILD_FFMPEG_PATH
  # and FUNKBILD_FFPROBE_PATH override them. Production mode is forced so an
  # inherited environment cannot lower the server's transport checks, which
  # also stops it from reading a .env file.
  postInstall = ''
    wrapProgram "$out/bin/funkbild" \
      --prefix PATH : "${lib.makeBinPath [ ffmpegPackage ]}" \
      --set FUNKBILD_ENV production \
      ${lib.optionalString (webDist != null) ''--set-default WEB_DIST_DIR "${webDist}"''}
    install -Dm644 ${../LICENSE} "$out/share/doc/funkbild-server/LICENSE"
  '';

  passthru = {
    inherit ffmpegPackage machine-learning;
  };

  meta = {
    description = "Open-source and self-hostable alternative to Medal.tv";
    homepage = "https://github.com/elster-works/funkbild";
    license = lib.licenses.mit;
    mainProgram = "funkbild";
    platforms = [ "x86_64-linux" ];
  };
})
