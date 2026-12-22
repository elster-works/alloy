# gofmt, go vet and the whole Go test suite, against a throwaway Postgres in
# the build sandbox. It reuses the server package's vendored modules.
{
  lib,
  funkbild-server,
  postgresql_17,
}:

funkbild-server.overrideAttrs (previous: {
  pname = "funkbild-server-tests";
  # Renaming would otherwise refetch the same modules under a new name.
  inherit (funkbild-server) goModules;

  # The server package's source and the documentation the config tests compare
  # with the parser.
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../api
      ../docs/environment.md
      ../server
    ];
  };

  nativeCheckInputs = (previous.nativeCheckInputs or [ ]) ++ [
    postgresql_17
    # The media tests run ffmpeg and ffprobe; they skip when neither is on
    # PATH, which would hide a broken pipeline.
    funkbild-server.ffmpegPackage
  ];

  doCheck = true;

  # Like nix/dev-postgres.sh: socket only, trust auth. testutil clones a
  # migrated template database per test from DATABASE_URL. Durability is
  # pointless here; fsync off makes the many CREATE DATABASE calls cheap.
  preCheck = ''
    export PGDATA="$TMPDIR/pgdata" PGHOST="$TMPDIR/pgsock"
    mkdir -p "$PGHOST"
    initdb -D "$PGDATA" -U postgres --auth=trust --no-locale --encoding=UTF8 >/dev/null
    pg_ctl -D "$PGDATA" -l "$TMPDIR/postgres.log" -w -t 60 start -o \
      "-c listen_addresses= -c unix_socket_directories=$PGHOST -c max_connections=200 -c fsync=off -c synchronous_commit=off -c full_page_writes=off"
    export DATABASE_URL="postgres://postgres@localhost/postgres?host=$PGHOST"
  '';

  # The tests resolve paths through runtime.Caller, so no -trimpath here.
  checkPhase = ''
    runHook preCheck
    export GOFLAGS="''${GOFLAGS//-trimpath/}"

    unformatted="$(go list -f '{{.Dir}}' ./... | xargs gofmt -l)"
    if [ -n "$unformatted" ]; then
      echo "gofmt -l lists files that need formatting:" >&2
      echo "$unformatted" >&2
      exit 1
    fi
    go vet ./...
    if ! go test -count=1 -p "$NIX_BUILD_CORES" ./...; then
      tail -n 50 "$TMPDIR/postgres.log" >&2
      exit 1
    fi

    runHook postCheck
  '';

  postCheck = ''
    pg_ctl -D "$PGDATA" -w stop -m fast >/dev/null
  '';

  installPhase = ''
    touch "$out"
  '';
  dontFixup = true;

  meta = previous.meta // {
    description = "Go server formatting, vet and tests";
  };
})
