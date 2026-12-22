# The NixOS module's two checks.
#
# `eval` evaluates configurations without building anything: production mode
# and the HTTPS origin cannot be lowered, the sandbox and limits reach the
# unit, and `machineLearning` adds what it should to the server and as a unit.
#
# `vm` boots services.funkbild-server in a VM and uploads and transcodes a clip
# through the API, so the sandbox in module.nix is exercised by the server,
# Postgres over its socket, and the ffmpeg children that inherit it. It also
# gates the unit's systemd-analyze exposure score. A second instance from
# the flake's named module (lib.nixosModule) runs on the same host with its
# own user, group, port, state, storage and database, to check that two
# instances merge and stay apart. Both run a game classifier unit: the
# second in the default mode, which downloads, and the first with `offline`.
# The VM has no internet, so a tiny bundle from the classifier's own test
# helper stands in for the model: placed by hand for the offline unit, and
# served by nginx as a Hugging Face repository for the other. Each unit must
# turn a request down while it has no model, without hanging or restarting,
# and classify once it has one. The server that is pointed at a classifier
# must report game identification as configured.
#
# PostgreSQL listens on a port of its own, which both instances reach through
# the socket. The first instance keeps its storage outside the state directory:
# the clips in a missing directory of a file system that is mounted late, the
# thumbnails in a missing directory on the root disk, and the assets in a mount
# that already holds a file. The second keeps the default layout.
{
  nixpkgs,
  pkgs,
  self,
  system,
}:

let
  inherit (pkgs) lib;
  funkbildModule = self.nixosModules.default;
  funkbildNextModule = self.lib.nixosModule { name = "funkbild-next"; };

  # A host with one instance of the module at services.<name>. Evaluated
  # only; the package's attributes are read, never built.
  evaluate =
    module: name: settings:
    (nixpkgs.lib.nixosSystem {
      inherit system;
      modules = [
        module
        {
          system.stateVersion = "26.05";
          services.${name} = {
            enable = true;
            database.enable = false;
            environmentFile = "/run/secrets/funkbild.env";
            publicServerUrl = "https://funkbild.example";
          }
          // settings;
        }
      ];
    }).config;
  # Stands in for the server and checks what the start wrapper hands it.
  stubPackage = pkgs.writeShellScriptBin "funkbild-test" ''
    test "$FUNKBILD_ENV" = production
    test "$PUBLIC_SERVER_URL" = https://funkbild.example
  '';
  server = settings: evaluate funkbildModule "funkbild-server" ({ package = stubPackage; } // settings);
  holds =
    message: config:
    (lib.findFirst (
      item: item.message == message
    ) (throw "Funkbild assertion not found: ${message}") config.assertions).assertion;
  requiresPublicUrl = "Set services.funkbild-server.publicServerUrl or services.funkbild-server.environment.PUBLIC_SERVER_URL for production deployments.";
  requiresHttps = "The effective services.funkbild-server PUBLIC_SERVER_URL must be an HTTPS origin in production.";
  mlStaticAccountCollision = "services.funkbild-server.machineLearning runs funkbild-server-ml.service with DynamicUser=true and an explicit User/Group that collides with a static users.users or users.groups entry.";
  mlUnitAccountCollision = "services.funkbild-server.machineLearning runs funkbild-server-ml.service as the dynamic funkbild-ml account, which collides with systemd.services.funkbild-ml.";
  evaluateModules =
    modules:
    (nixpkgs.lib.nixosSystem {
      inherit system;
      modules = [
        { system.stateVersion = "26.05"; }
      ]
      ++ modules;
    }).config;
  environmentUrl = server {
    publicServerUrl = null;
    environment = {
      PUBLIC_SERVER_URL = "https://funkbild.example";
      FUNKBILD_UPLOAD_TTL_SEC = "123";
    };
  };

  defaultPackage =
    (evaluate funkbildModule "funkbild-server" { ffmpegPackage = pkgs.ffmpeg; })
    .services.funkbild-server.package;
  unit = (server { }).systemd.services.funkbild-server.serviceConfig;
  limited =
    (server {
      tasksMax = 256;
      memoryHigh = "1G";
      memoryMax = "2G";
    }).systemd.services.funkbild-server.serviceConfig;
  accelerated =
    (server { accelerationDevices = [ "/dev/dri/renderD128" ]; })
    .systemd.services.funkbild-server.serviceConfig;

  # The port as the service, its client tools and the local PostgreSQL see it.
  databasePort =
    config:
    let
      environment = config.systemd.services.funkbild-server.environment;
    in
    {
      url = environment.DATABASE_URL;
      client = environment.PGPORT;
      postgres = config.services.postgresql.settings.port;
    };
  # An instance with a database, next to a PostgreSQL configured on the host.
  databaseHost =
    database: postgresql:
    evaluateModules [
      funkbildModule
      {
        services = {
          inherit postgresql;
          funkbild-server = {
            enable = true;
            package = stubPackage;
            publicServerUrl = "https://funkbild.example";
            inherit database;
          };
        };
      }
    ];
  onSocket = port: {
    url = "postgresql://funkbild@localhost:${toString port}/funkbild?host=/run/postgresql";
    client = toString port;
    postgres = port;
  };
  twoInstances = evaluateModules [
    funkbildModule
    funkbildNextModule
    {
      services.funkbild-server = {
        enable = true;
        publicServerUrl = "https://funkbild.example";
        database.port = 5433;
      };
      services.funkbild-next = {
        enable = true;
        user = "funkbild-next";
        group = "funkbild-next";
        port = 2553;
        stateDir = "/var/lib/funkbild-next";
        publicServerUrl = "https://next.funkbild.example";
        database.name = "funkbild-next";
        database.user = "funkbild-next";
      };
    }
  ];

  externalStorage =
    (server {
      storage.fs = {
        clipsPath = "/srv/clips";
        thumbnailsPath = "/srv/thumbnails";
      };
    }).systemd;
  externalStorageUnit = externalStorage.services.funkbild-server;

  # Game identification is off unless asked for. A URL alone points the
  # server at a classifier that runs elsewhere; enable adds the local unit,
  # which the server wants but does not require. The unit may download
  # models unless offline is set.
  mlOff = (server { }).systemd.services;
  mlRemote = (server { machineLearning.url = "http://ml.example:3003"; }).systemd.services;
  mlLocalConfig = evaluate funkbildModule "funkbild-server" { machineLearning.enable = true; };
  mlLocal = mlLocalConfig.systemd.services;
  mlLocalUnit = mlLocal.funkbild-server-ml;
  mlOffline =
    (evaluate funkbildModule "funkbild-server" {
      machineLearning = {
        enable = true;
        offline = true;
        model = "hand-placed";
      };
    }).systemd.services;
  mlOfflineUnit = mlOffline.funkbild-server-ml;
  # The named module, with the classifier on every interface.
  mlNamed =
    (evaluate funkbildNextModule "funkbild-next" {
      machineLearning = {
        enable = true;
        offline = true;
        host = "0.0.0.0";
        port = 3004;
        model = "other/model@v2";
      };
    }).systemd.services;
  mlNamedUnit = mlNamed.funkbild-next-ml;

  checks = {
    httpsAccepted = holds requiresHttps (server { });
    httpRejected =
      !holds requiresHttps (server {
        publicServerUrl = "http://funkbild.example";
      });
    overrideRejected =
      !holds requiresHttps (server {
        environment.PUBLIC_SERVER_URL = "http://override.example";
      });
    environmentUrlAccepted =
      holds requiresPublicUrl environmentUrl && holds requiresHttps environmentUrl;
    environmentOverridesApplied =
      environmentUrl.systemd.services.funkbild-server.environment.FUNKBILD_UPLOAD_TTL_SEC == "123";
    trustedOriginFollowsOverride =
      (server {
        publicServerUrl = "https://old.example";
        environment.PUBLIC_SERVER_URL = "https://funkbild.example";
      }).systemd.services.funkbild-server.environment.TRUSTED_ORIGINS == "https://funkbild.example";
    developmentModeRejected =
      !holds "services.funkbild-server.environment.FUNKBILD_ENV must be production." (server {
        environment.FUNKBILD_ENV = "development";
      });
    publicPathRejected =
      !holds requiresHttps (server {
        publicServerUrl = "https://funkbild.example/subpath";
      });

    defaultPackageIsTheServer =
      defaultPackage.pname == "funkbild-server" && defaultPackage.ffmpegPackage == pkgs.ffmpeg;
    sandboxApplied =
      unit.SystemCallFilter == [
        "@system-service"
        "~@privileged"
      ]
      && unit.CapabilityBoundingSet == ""
      && unit.MemoryDenyWriteExecute
      && unit.ProcSubset == "pid"
      && unit.ProtectProc == "invisible"
      && unit.PrivateDevices;
    # The options GPU drivers cannot run under stay off with acceleration
    # devices.
    acceleratedKeepsDriverAccess =
      accelerated ? SystemCallFilter
      && !(accelerated ? MemoryDenyWriteExecute)
      && !(accelerated ? ProcSubset)
      && !accelerated.PrivateDevices
      && accelerated.DeviceAllow == [ "/dev/dri/renderD128 rw" ];
    limitsApplied =
      !(unit ? TasksMax)
      && !(unit ? MemoryHigh)
      && limited.TasksMax == 256
      && limited.MemoryHigh == "1G"
      && limited.MemoryMax == "2G";

    databasePortDefault = databasePort (databaseHost { } { }) == onSocket 5432;
    databasePortReachesPostgres = databasePort (databaseHost { port = 5433; } { }) == onSocket 5433;
    databasePortFollowsPostgres =
      databasePort (databaseHost { } { settings.port = 5434; }) == onSocket 5434;
    databasePortFollowsForcedPostgresPort =
      databasePort (databaseHost { port = 5433; } { settings.port = lib.mkForce 5434; }) == onSocket 5434;
    databasePortOverTcp =
      databasePort (
        databaseHost {
          host = "127.0.0.1";
          port = 5433;
        } { }
      ) == {
        url = "postgresql://funkbild@127.0.0.1:5433/funkbild";
        client = "5433";
        postgres = 5433;
      };
    databasePortConflictRejected =
      !(builtins.tryEval
        (databaseHost { port = 5433; } { settings.port = 5434; }).services.postgresql.settings.port
      ).success;
    # Independently managed, by the NixOS module on this host or elsewhere.
    databasePortFollowsUnmanagedPostgres =
      databasePort (
        databaseHost { enable = false; } {
          enable = true;
          settings.port = 5435;
        }
      ) == onSocket 5435;
    databasePortOfAnotherServer =
      databasePort (
        databaseHost {
          enable = false;
          host = "/run/other-postgres";
          port = 5436;
        } { enable = true; }
      ) == {
        url = "postgresql://funkbild@localhost:5436/funkbild?host=/run/other-postgres";
        client = "5436";
        postgres = 5432;
      };
    databasePortOfRemoteServerIgnoresLocalOne =
      (databasePort (
        databaseHost
          {
            enable = false;
            host = "db.example";
          }
          {
            enable = true;
            settings.port = 5435;
          }
      )).url == "postgresql://funkbild@db.example:5432/funkbild";
    databasePortSharedByInstances =
      twoInstances.services.postgresql.settings.port == 5433
      && twoInstances.systemd.services.funkbild-next.environment.PGPORT == "5433"
      &&
        twoInstances.systemd.services.funkbild-next.environment.DATABASE_URL
        == "postgresql://funkbild-next@localhost:5433/funkbild-next?host=/run/postgresql";

    # The state directory is systemd's to create. Everything else gets a
    # creation step and a dependency on its mount.
    storageUnderStateNeedsNoCreation =
      !(unit ? ExecStartPre)
      && unit.ReadWritePaths == [ ]
      &&
        (server { }).systemd.services.funkbild-server.unitConfig.RequiresMountsFor == [
          "/var/lib/funkbild"
          "/var/lib/funkbild/storage/clips"
          "/var/lib/funkbild/storage/thumbnails"
          "/var/lib/funkbild/storage/assets"
        ];
    externalStorageIsCreated =
      lib.length externalStorageUnit.serviceConfig.ExecStartPre == 1
      && lib.hasPrefix "+" (lib.head externalStorageUnit.serviceConfig.ExecStartPre)
      &&
        externalStorageUnit.serviceConfig.ReadWritePaths == [
          "-/srv/clips"
          "-/srv/thumbnails"
        ]
      && builtins.elem "/srv/clips" externalStorageUnit.unitConfig.RequiresMountsFor
      && builtins.elem "/srv/thumbnails" externalStorageUnit.unitConfig.RequiresMountsFor;

    mlOffByDefault =
      !(mlOff.funkbild-server.environment ? FUNKBILD_ML_URL)
      && !(mlOff.funkbild-server.environment ? FUNKBILD_ML_MODEL)
      && !(mlOff ? funkbild-server-ml);
    # Without model, the server and the classifier each keep their built-in
    # default.
    mlUrlAloneSetsEnvironment =
      mlRemote.funkbild-server.environment.FUNKBILD_ML_URL == "http://ml.example:3003"
      && !(mlRemote.funkbild-server.environment ? FUNKBILD_ML_MODEL)
      && !(mlRemote ? funkbild-server-ml)
      && !(builtins.elem "funkbild-server-ml.service" mlRemote.funkbild-server.wants);
    mlEnableAddsLocalUnit =
      mlLocal.funkbild-server.environment.FUNKBILD_ML_URL == "http://127.0.0.1:3003"
      && !(mlLocal.funkbild-server.environment ? FUNKBILD_ML_MODEL)
      && builtins.elem "funkbild-server-ml.service" mlLocal.funkbild-server.wants
      && builtins.elem "funkbild-server-ml.service" mlLocal.funkbild-server.after
      && !(builtins.elem "funkbild-server-ml.service" mlLocal.funkbild-server.requires)
      && !(mlLocalConfig.systemd.sockets ? funkbild-server-ml)
      && builtins.elem "multi-user.target" mlLocalUnit.wantedBy
      && mlLocalUnit.environment.MACHINE_LEARNING_WORKERS == "1"
      && mlLocalUnit.environment.MACHINE_LEARNING_WORKER_TIMEOUT == "120"
      && mlLocalConfig.services.funkbild-server.machineLearning.package == defaultPackage.machine-learning
      && mlLocalUnit.environment.MACHINE_LEARNING_HOST == "127.0.0.1"
      && mlLocalUnit.environment.MACHINE_LEARNING_PORT == "3003"
      && mlLocalUnit.environment.MACHINE_LEARNING_CACHE_FOLDER == "/var/cache/funkbild-server-ml/models"
      && mlLocalUnit.environment.HF_HOME == "/var/cache/funkbild-server-ml/huggingface"
      && !(mlLocalUnit.environment ? MACHINE_LEARNING_DEFAULT_MODEL)
      && !(mlLocalUnit.environment ? MACHINE_LEARNING_PRELOAD_MODEL);
    mlUnitSandboxed =
      mlLocalUnit.serviceConfig.DynamicUser
      && mlLocalUnit.serviceConfig.User == "funkbild-ml"
      && mlLocalUnit.serviceConfig.Group == "funkbild-ml"
      && holds mlStaticAccountCollision mlLocalConfig
      && holds mlUnitAccountCollision mlLocalConfig
      && mlLocalUnit.serviceConfig.Restart == "on-failure"
      && mlLocalUnit.serviceConfig.CapabilityBoundingSet == ""
      && mlLocalUnit.serviceConfig.PrivateDevices
      && mlLocalUnit.serviceConfig.ProtectSystem == "strict"
      && mlLocalUnit.serviceConfig.SystemCallFilter == unit.SystemCallFilter
      && !(builtins.elem "AF_UNIX" mlLocalUnit.serviceConfig.RestrictAddressFamilies);
    # A writable cache directory, no state directory, and nothing that keeps
    # the unit from Hugging Face.
    mlDownloadsByDefault =
      mlLocalUnit.serviceConfig.CacheDirectory == "funkbild-server-ml"
      && !(mlLocalUnit.serviceConfig ? StateDirectory)
      && !(mlLocalUnit.environment ? HF_HUB_OFFLINE)
      && !(mlLocalUnit.serviceConfig ? IPAddressDeny)
      && !(mlLocalUnit.serviceConfig ? IPAddressAllow);
    mlOfflineShutsTheUnitIn =
      mlOfflineUnit.environment.HF_HUB_OFFLINE == "true"
      && mlOfflineUnit.serviceConfig.CacheDirectory == "funkbild-server-ml::ro"
      && mlOfflineUnit.serviceConfig.IPAddressDeny == "any"
      && mlOfflineUnit.serviceConfig.IPAddressAllow == "localhost"
      && mlOfflineUnit.environment.MACHINE_LEARNING_CACHE_FOLDER == "/var/cache/funkbild-server-ml/models"
      && mlOfflineUnit.environment.MACHINE_LEARNING_DEFAULT_MODEL == "hand-placed"
      && mlOffline.funkbild-server.environment.FUNKBILD_ML_MODEL == "hand-placed";
    mlFollowsInstanceName =
      mlNamed.funkbild-next.environment.FUNKBILD_ML_URL == "http://127.0.0.1:3004"
      && mlNamed.funkbild-next.environment.FUNKBILD_ML_MODEL == "other/model@v2"
      && builtins.elem "funkbild-next-ml.service" mlNamed.funkbild-next.wants
      && mlNamedUnit.serviceConfig.DynamicUser
      && !(mlNamedUnit.serviceConfig ? User)
      && !(mlNamedUnit.serviceConfig ? Group)
      && mlNamedUnit.environment.MACHINE_LEARNING_CACHE_FOLDER == "/var/cache/funkbild-next-ml/models"
      && mlNamedUnit.environment.MACHINE_LEARNING_DEFAULT_MODEL == "other/model@v2"
      && mlNamedUnit.environment.HF_HUB_OFFLINE == "true"
      && mlNamedUnit.serviceConfig.CacheDirectory == "funkbild-next-ml::ro"
      # The loopback-only filter would drop remote clients, offline or not.
      && !(mlNamedUnit.serviceConfig ? IPAddressDeny);
    mlStaticUserCollisionRejected =
      !holds mlStaticAccountCollision (
        evaluate funkbildModule "funkbild-server" {
          user = "funkbild-ml";
          machineLearning.enable = true;
        }
      );
    mlStaticGroupCollisionRejected =
      !holds mlStaticAccountCollision (
        evaluateModules [
          funkbildModule
          {
            users.groups.funkbild-ml = { };
            services.funkbild-server = {
              enable = true;
              database.enable = false;
              publicServerUrl = "https://funkbild.example";
              machineLearning.enable = true;
            };
          }
        ]
      );
    mlNamedFunkbildCollisionRejected =
      !holds mlUnitAccountCollision (
        evaluateModules [
          funkbildModule
          (self.lib.nixosModule { name = "funkbild"; })
          {
            services.funkbild-server = {
              enable = true;
              database.enable = false;
              publicServerUrl = "https://funkbild.example";
              machineLearning.enable = true;
            };
            services.funkbild = {
              enable = true;
              user = "funkbild-alt";
              group = "funkbild-alt";
              port = 2553;
              stateDir = "/var/lib/funkbild-alt";
              database.enable = false;
              publicServerUrl = "https://alt.funkbild.example";
              machineLearning = {
                enable = true;
                port = 3004;
              };
            };
          }
        ]
      );
    mlOverrideEscapesStaticCollision =
      let
        overridden = evaluateModules [
          funkbildModule
          {
            users.groups.funkbild-ml = { };
            users.users.funkbild-ml = {
              isSystemUser = true;
              group = "funkbild-ml";
            };
            services.funkbild-server = {
              enable = true;
              database.enable = false;
              publicServerUrl = "https://funkbild.example";
              machineLearning.enable = true;
            };
            systemd.services.funkbild-server-ml.serviceConfig = {
              User = lib.mkForce "funkbild-classifier";
              Group = lib.mkForce "funkbild-classifier";
            };
          }
        ];
      in
      holds mlStaticAccountCollision overridden && holds mlUnitAccountCollision overridden;
  };
  failed = lib.attrNames (lib.filterAttrs (_: passed: !passed) checks);

  publicServerUrl = "https://funkbild.test";
  nextStateDir = "/var/lib/funkbild-next";

  # The classifier's default model as its repository on the Hub: the files at
  # <repository>/resolve/<commit>. The bundle is the three-class one the
  # classifier's tests use. The branch holds only the file its commit is looked
  # up through, so a download that keeps following the branch fails.
  mlPackage = self.packages.${system}.funkbild.machine-learning;
  mlDefaultModel = "elster-works/funkbild-game-classifier-v1";
  mlCommit = "0123456789abcdef0123456789abcdef01234567";
  mlBundle = "${mlHub}/${mlDefaultModel}/resolve/${mlCommit}";
  mlHub =
    pkgs.runCommand "funkbild-ml-test-hub"
      {
        nativeBuildInputs = [
          (pkgs.python3.withPackages (ps: [
            (ps.toPythonModule mlPackage)
            ps.onnx
          ]))
        ];
      }
      ''
        cd ${mlPackage.src}
        python -c 'import sys; from pathlib import Path; from tests.helpers import write_bundle; write_bundle(Path(sys.argv[1]), sys.argv[2])' \
          "$out/${mlDefaultModel}/resolve/${mlCommit}" ${mlDefaultModel}
        install -Dm644 -t "$out/${mlDefaultModel}/resolve/main" \
          "$out/${mlDefaultModel}/resolve/${mlCommit}/model_config.json"
      '';
  mlHubPort = 8080;
  databaseTestPort = 5433;
  clipsPath = "/mnt/nas/funkbild/clips";
  thumbnailsPath = "/srv/funkbild/media/thumbnails";
  assetsPath = "/mnt/assets";
  # The highest exposure the server and classifier units may report, in the
  # tenths --threshold takes (systemd-analyze shows 0.0 for fully sandboxed
  # to 10.0 for not at all). Lower it when the sandbox tightens.
  exposureThreshold = 15;
in
{
  # The start wrappers run with a hostile environment: the stub fails unless
  # production mode and the asserted origin still reach it.
  eval =
    assert lib.assertMsg (failed == [ ]) "module checks failed: ${toString failed}";
    pkgs.runCommand "funkbild-nixos-module-eval-test" { } ''
      FUNKBILD_ENV=development PUBLIC_SERVER_URL=http://override.example \
        ${(server { }).systemd.services.funkbild-server.serviceConfig.ExecStart}
      FUNKBILD_ENV=development PUBLIC_SERVER_URL=http://override.example \
        ${environmentUrl.systemd.services.funkbild-server.serviceConfig.ExecStart}
      touch "$out"
    '';

  vm = pkgs.testers.runNixOSTest {
    name = "funkbild-module";

    nodes.machine = {
      imports = [
        funkbildModule
        funkbildNextModule
      ];

      virtualisation = {
        memorySize = 3072;
        cores = 2;
        fileSystems = {
          # Mounted with the network file systems, after systemd-tmpfiles ran.
          "/mnt/nas" = {
            device = "nas";
            fsType = "tmpfs";
            options = [ "_netdev" ];
          };
          ${assetsPath} = {
            device = "assets";
            fsType = "tmpfs";
            options = [ "mode=0755" ];
          };
        };
      };
      # An existing operator-owned storage mount and a file it already held.
      systemd.tmpfiles.rules = [
        "d ${assetsPath} 0750 funkbild funkbild - -"
        "f ${assetsPath}/kept 0600 root root - before"
      ];

      services.funkbild-server = {
        enable = true;
        inherit publicServerUrl;
        tasksMax = 512;
        memoryHigh = "1G";
        memoryMax = "1536M";
        database.port = databaseTestPort;
        storage.fs = { inherit clipsPath thumbnailsPath assetsPath; };
        # A classifier in offline mode, for a bundle the test places by
        # hand. `url = null` keeps this instance from using it.
        machineLearning = {
          enable = true;
          offline = true;
          url = null;
          model = "by-hand";
          environment = {
            MACHINE_LEARNING_MODEL_TTL = "2";
            MACHINE_LEARNING_MODEL_TTL_POLL_S = "1";
          };
        };
      };

      services.funkbild-next = {
        enable = true;
        user = "funkbild-next";
        group = "funkbild-next";
        port = 2553;
        stateDir = nextStateDir;
        database = {
          name = "funkbild-next";
          user = "funkbild-next";
        };
        publicServerUrl = "https://next.funkbild.test";
        machineLearning = {
          enable = true;
          port = 3004;
          environment.HF_ENDPOINT = "http://127.0.0.1:${toString mlHubPort}";
        };
      };

      # Stands in for the Hub, and is down until the test starts it. Beside
      # the files, huggingface-hub wants the commit a file belongs to and,
      # for a file the repository lacks (the optional model.onnx.data), the
      # Hub's error code. ETag and Content-Length nginx sends itself.
      services.nginx = {
        enable = true;
        virtualHosts.hub = {
          listen = [
            {
              addr = "127.0.0.1";
              port = mlHubPort;
            }
          ];
          root = mlHub;
          extraConfig = ''
            add_header X-Repo-Commit ${mlCommit} always;
            add_header X-Error-Code EntryNotFound always;
          '';
        };
      };
      systemd.services.nginx.wantedBy = lib.mkForce [ ];

      environment.systemPackages = [
        pkgs.curl
        pkgs.jq
        # The same ffmpeg the service runs, to make the test clip.
        pkgs.ffmpeg-headless
      ];
    };

    testScript = ''
      import base64
      import hashlib
      import json
      import shlex

      machine.wait_for_unit("funkbild-server.service")
      machine.wait_for_unit("funkbild-next.service")
      machine.wait_until_succeeds("curl --fail --silent http://127.0.0.1:2552/health", timeout=120)
      machine.wait_until_succeeds("curl --fail --silent http://127.0.0.1:2553/health", timeout=120)

      with subtest("two instances"):
          for unit, port, user in [("funkbild-server", 2552, "funkbild"), ("funkbild-next", 2553, "funkbild-next")]:
              pid = machine.succeed(f"systemctl show --value -p MainPID {unit}.service").strip()
              owner = machine.succeed(f"ps -o user= -p {pid}").strip()
              assert owner == user, f"{unit} runs as {owner}, not {user}"
              machine.succeed(f"curl --fail --silent http://127.0.0.1:{port}/api/v1/setup")
              # The packaged web app, not an API-only 404.
              shell = machine.succeed(f"curl --fail --silent --location http://127.0.0.1:{port}/")
              assert 'id="boot-splash"' in shell and "/assets/" in shell, shell
          # Each instance migrated its own database and writes its own state.
          machine.succeed("runuser -u postgres -- psql -p ${toString databaseTestPort} -v ON_ERROR_STOP=1 -d funkbild-next -c 'select 1 from \"user\" limit 1'")
          machine.succeed("test \"$(stat -c %U ${nextStateDir})\" = funkbild-next")
          machine.succeed("test \"$(stat -c %U /var/lib/funkbild)\" = funkbild")
          for directory in ["clips", "thumbnails", "assets"]:
              machine.succeed(f"test -d ${nextStateDir}/storage/{directory}")

      with subtest("database port"):
          machine.succeed("test -S /run/postgresql/.s.PGSQL.${toString databaseTestPort}")
          machine.fail("test -e /run/postgresql/.s.PGSQL.5432")

      with subtest("storage outside the state directory"):
          # Both missing directories were created, one of them on the file
          # system that was mounted after the boot's tmpfiles run.
          for path in ["${clipsPath}", "${thumbnailsPath}", "${assetsPath}"]:
              owner = machine.succeed(f"stat -c '%U:%G %a' {path}").strip()
              assert owner == "funkbild:funkbild 750", f"{path} is {owner}"
          machine.succeed("test \"$(stat -f -c %T ${clipsPath})\" = tmpfs")
          for parent in ["/mnt/nas/funkbild", "/srv/funkbild", "/srv/funkbild/media"]:
              owner = machine.succeed(f"stat -c '%U:%G %a' {parent}").strip()
              assert owner == "root:root 755", f"{parent} is {owner}"
          # The existing mount keeps its content as it was.
          kept = machine.succeed("stat -c '%U:%G %a' ${assetsPath}/kept").strip()
          assert kept == "root:root 600", kept
          machine.succeed("test \"$(cat ${assetsPath}/kept)\" = before")

      # The first instance's classifier is offline, the second's downloads
      # from the stand-in Hub.
      classifiers = [
          ("funkbild-server-ml", 3003, "funkbild-ml"),
          ("funkbild-next-ml", 3004, "funkbild-next-ml"),
      ]

      def classify(port):
          status = machine.succeed(
              "curl --silent --show-error --max-time 30 --output /tmp/predict.json --write-out '%{http_code}' "
              f"--form images=@/tmp/frame.png http://127.0.0.1:{port}/predict"
          ).strip()
          return status, machine.succeed("cat /tmp/predict.json")

      def classifies(port):
          status, body = classify(port)
          return status == "200" and bool(json.loads(body)["game-classification"]["predictions"])

      with subtest("game identification"):
          # Only funkbild-next is pointed at its classifier.
          for port, enabled in [(2552, False), (2553, True)]:
              instance = json.loads(machine.succeed(f"curl --fail --silent http://127.0.0.1:{port}/api/v1/instance"))
              assert instance["gameIdentificationEnabled"] is enabled, f"port {port}: {instance}"
          machine.succeed(
              "ffmpeg -hide_banner -loglevel error -y -f lavfi -i testsrc=size=320x180 -frames:v 1 /tmp/frame.png"
          )
          # Neither unit has its model: one may not download it and the
          # other's Hub is down. Both say so at once (503); no request waits
          # for a download.
          ml_uids = set()
          ml_gids = set()
          server_uids = {
              int(machine.succeed(f"id -u {user}").strip())
              for user in ("funkbild", "funkbild-next")
          }
          for unit, port, expected_account in classifiers:
              machine.wait_for_unit(f"{unit}.service")
              machine.wait_until_succeeds(
                  f"test \"$(curl --fail --silent http://127.0.0.1:{port}/ping)\" = pong", timeout=120
              )
              pid = machine.succeed(f"systemctl show --value -p MainPID {unit}.service").strip()
              owner, uid_str, gid_str = machine.succeed(f"stat -c '%U:%G %u %g' /proc/{pid}").strip().split()
              uid, gid = int(uid_str), int(gid_str)
              assert owner == f"{expected_account}:{expected_account}", f"{unit} runs as {owner}, not {expected_account}:{expected_account}"
              assert 61184 <= uid <= 65519 and 61184 <= gid <= 65519, f"{unit} UID/GID {uid}:{gid} outside dynamic range"
              ml_uids.add(uid)
              ml_gids.add(gid)
              status, body = classify(port)
              assert status == "503", f"{unit}: {status} {body}"
          assert len(ml_uids) == len(classifiers), f"classifiers share dynamic UID: {ml_uids}"
          assert len(ml_gids) == len(classifiers), f"classifiers share dynamic GID: {ml_gids}"
          assert ml_uids.isdisjoint(server_uids), f"classifier UID collides with server: {ml_uids} vs {server_uids}"
          # A cache directory each, closed to everyone but root and the unit.
          machine.succeed("test \"$(stat -c %a /var/cache/private)\" = 700")
          machine.succeed("test -d /var/cache/private/funkbild-server-ml -a -d /var/cache/private/funkbild-next-ml")
          machine.fail("runuser -u funkbild -- ls /var/cache/funkbild-next-ml/")

          # Offline, a bundle root places is used without a restart.
          machine.succeed(
              "install -Dm644 -t /var/cache/funkbild-server-ml/models/game-classification/by-hand ${mlBundle}/*"
          )
          assert classifies(3003), machine.succeed("cat /tmp/predict.json")

          # The model expires without stopping the Gunicorn service.
          machine.wait_until_succeeds(
              "curl -fsS http://127.0.0.1:3003/info | grep -F '\"loadedModels\":[]'", timeout=30
          )
          machine.succeed("systemctl is-active funkbild-server-ml.service")
          assert classifies(3003), machine.succeed("cat /tmp/predict.json")

          # The Hub comes up. The download is retried later, once the hold
          # after the failed one is over.
          machine.succeed("systemctl start nginx.service")
          machine.wait_for_open_port(${toString mlHubPort})

      with subtest("exposure score"):
          for unit in ["funkbild-server", "funkbild-server-ml", "funkbild-next-ml"]:
              print(machine.succeed(f"systemd-analyze security --no-pager {unit}.service"))
              machine.succeed(
                  f"systemd-analyze security --no-pager --threshold=${toString exposureThreshold} {unit}.service"
              )

      with subtest("limits applied"):
          props = machine.succeed("systemctl show funkbild-server.service -p TasksMax -p MemoryHigh -p MemoryMax -p MemoryDenyWriteExecute")
          print(props)
          assert "TasksMax=512" in props, props
          assert "MemoryHigh=1073741824" in props, props
          assert "MemoryMax=1610612736" in props, props
          assert "MemoryDenyWriteExecute=yes" in props, props

      # A user and a live session, the way the server stores them: the cookie
      # holds the token, the table its unpadded base64url SHA-256.
      token = "funkbild-vm-test-session-token-0123456789"
      token_hash = base64.urlsafe_b64encode(hashlib.sha256(token.encode()).digest()).decode().rstrip("=")
      seed = f"""
        with u as (
          insert into "user" (username, display_name, status)
          values ('vmtest', 'VM test', 'active') returning id
        ), g as (
          insert into user_group (user_id, group_id)
          select u.id, pg.id from u, permission_group pg where pg.slug = 'member'
        )
        insert into auth_session (token_hash, user_id, expires_at, last_seen_at)
        select '{token_hash}', id, now() + interval '1 day', now() from u;
      """
      machine.succeed(f"echo {shlex.quote(seed)} | runuser -u postgres -- psql -p ${toString databaseTestPort} -v ON_ERROR_STOP=1 funkbild")

      headers = (
          f"--header 'Cookie: funkbild_session={token}' "
          "--header 'Sec-Fetch-Site: same-origin' "
          "--header 'Origin: ${publicServerUrl}'"
      )
      api = "http://127.0.0.1:2552/api/v1"

      def call(method, path, *args):
          return machine.succeed(
              f"curl --fail-with-body --silent --show-error --request {method} {headers} {' '.join(args)} {api}{path}"
          )

      with subtest("upload and transcode"):
          machine.succeed(
              "ffmpeg -hide_banner -loglevel error -y "
              "-f lavfi -i testsrc=size=1280x720:rate=30:duration=4 "
              "-f lavfi -i sine=frequency=440:duration=4 "
              "-c:v libx264 -pix_fmt yuv420p -c:a aac -shortest -movflags +faststart /tmp/clip.mp4"
          )
          size = int(machine.succeed("stat -c %s /tmp/clip.mp4"))
          created = json.loads(call(
              "POST", "/clips", "--header 'Content-Type: application/json'",
              "--data " + shlex.quote(json.dumps({"contentType": "video/mp4", "sizeBytes": size, "title": "VM test"})),
          ))
          clip_id = created["clipId"]
          call("PUT", f"/clips/{clip_id}/upload/parts/1",
               "--header 'Content-Type: application/octet-stream'", "--data-binary @/tmp/clip.mp4")
          call("POST", f"/clips/{clip_id}/upload/complete")
          call("POST", f"/clips/{clip_id}/finalize")

          # The clip turns ready once probed, with a poster, waveform and
          # BlurHash (all ffmpeg runs); the renditions encode after that.
          def encoded(_):
              clip = json.loads(call("GET", f"/clips/{clip_id}"))
              if clip["status"] == "failed" or clip["failureReason"] is not None:
                  print(machine.succeed("journalctl -u funkbild-server.service --no-pager | tail -n 50"))
                  raise Exception(f"transcode failed: {clip}")
              return clip["status"] == "ready" and not clip["encodeActive"]

          with machine.nested("waiting for the renditions"):
              retry(encoded, timeout_seconds=600)
          clip = json.loads(call("GET", f"/clips/{clip_id}"))
          print(json.dumps(clip, indent=2))
          assert clip["renditions"], f"no renditions: {clip}"
          for path in ["${clipsPath}", "${thumbnailsPath}"]:
              machine.succeed(f"find {path} -type f -size +0 | grep -q .")

      with subtest("storage directory lost or out of reach"):
          # A later start replaces a directory that went missing, and leaves
          # one that is there as it is.
          machine.succeed("systemctl stop funkbild-server.service")
          machine.succeed("rm -r ${thumbnailsPath} && chmod 0770 ${clipsPath}")
          machine.succeed("systemctl start funkbild-server.service")
          machine.wait_until_succeeds("curl --fail --silent http://127.0.0.1:2552/health", timeout=120)
          machine.succeed("test \"$(stat -c '%U:%G %a' ${thumbnailsPath})\" = 'funkbild:funkbild 750'")
          machine.succeed("test \"$(stat -c %a ${clipsPath})\" = 770")

          # Another user now owns a directory on the way and could point the
          # path anywhere. The unit asks for the directory instead.
          machine.succeed("systemctl stop funkbild-server.service")
          machine.succeed("rm -r ${thumbnailsPath} && chown nobody /srv/funkbild")
          machine.fail("systemctl start funkbild-server.service")
          machine.succeed("systemctl stop funkbild-server.service")
          machine.succeed(
              "journalctl -u funkbild-server.service --no-pager "
              "| grep -F 'The storage directory ${thumbnailsPath} does not exist and could not be created.'"
          )
          machine.fail("test -e ${thumbnailsPath}")
          machine.succeed("chown root /srv/funkbild")
          machine.succeed("systemctl start funkbild-server.service")
          machine.wait_until_succeeds("curl --fail --silent http://127.0.0.1:2552/health", timeout=120)

      with subtest("model download"):
          with machine.nested("waiting for the download"):
              retry(lambda _: classifies(3004), timeout_seconds=300)
          machine.succeed("find /var/cache/funkbild-next-ml/models/ -name model.onnx -size +0 | grep -q .")
          machine.succeed("grep -r --include=download.json -F ${mlCommit} /var/cache/funkbild-next-ml/models/")
          # The model is kept: after a restart the unit needs no Hub.
          machine.succeed("systemctl stop nginx.service")
          machine.succeed("systemctl restart funkbild-next-ml.service")
          machine.wait_until_succeeds("curl --fail --silent http://127.0.0.1:3004/ping", timeout=120)
          assert classifies(3004), machine.succeed("cat /tmp/predict.json")
          # Neither classifier crashed on the way. NRestarts counts only the
          # restarts systemd makes itself.
          for unit, _, _ in classifiers:
              restarts = machine.succeed(f"systemctl show --value -p NRestarts {unit}.service").strip()
              assert restarts == "0", f"{unit} restarted {restarts} times"

      # A system call outside the filter kills the caller with SIGSYS; make
      # sure no ffmpeg child died that way while the clip still succeeded,
      # and no classifier.
      machine.fail("journalctl --no-pager -k | grep -i 'audit.*type=1326'")
      machine.fail("journalctl -u funkbild-server.service --no-pager | grep -i 'bad system call\\|SIGSYS'")
    '';
  };
}
