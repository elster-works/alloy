# The NixOS module's two checks.
#
# `eval` evaluates configurations without building anything: production mode
# and the HTTPS origin cannot be lowered, the sandbox and limits reach the
# unit, and `machineLearning` adds what it should to the server and as a unit.
#
# `vm` boots services.alloy-server in a VM and uploads and transcodes a clip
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
{
  nixpkgs,
  pkgs,
  self,
  system,
}:

let
  inherit (pkgs) lib;
  alloyModule = self.nixosModules.default;
  alloyNextModule = self.lib.nixosModule { name = "alloy-next"; };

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
            environmentFile = "/run/secrets/alloy.env";
            publicServerUrl = "https://alloy.example";
          }
          // settings;
        }
      ];
    }).config;
  # Stands in for the server and checks what the start wrapper hands it.
  stubPackage = pkgs.writeShellScriptBin "alloy-test" ''
    test "$ALLOY_ENV" = production
    test "$PUBLIC_SERVER_URL" = https://alloy.example
  '';
  server = settings: evaluate alloyModule "alloy-server" ({ package = stubPackage; } // settings);
  holds =
    message: config:
    (lib.findFirst (
      item: item.message == message
    ) (throw "Alloy assertion not found: ${message}") config.assertions).assertion;
  requiresPublicUrl = "Set services.alloy-server.publicServerUrl or services.alloy-server.environment.PUBLIC_SERVER_URL for production deployments.";
  requiresHttps = "The effective services.alloy-server PUBLIC_SERVER_URL must be an HTTPS origin in production.";
  mlStaticAccountCollision = "services.alloy-server.machineLearning runs alloy-server-ml.service with DynamicUser=true and an explicit User/Group that collides with a static users.users or users.groups entry.";
  mlUnitAccountCollision = "services.alloy-server.machineLearning runs alloy-server-ml.service as the dynamic alloy-ml account, which collides with systemd.services.alloy-ml.";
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
      PUBLIC_SERVER_URL = "https://alloy.example";
      ALLOY_UPLOAD_TTL_SEC = "123";
    };
  };

  defaultPackage =
    (evaluate alloyModule "alloy-server" { ffmpegPackage = pkgs.ffmpeg; })
    .services.alloy-server.package;
  unit = (server { }).systemd.services.alloy-server.serviceConfig;
  limited =
    (server {
      tasksMax = 256;
      memoryHigh = "1G";
      memoryMax = "2G";
    }).systemd.services.alloy-server.serviceConfig;
  accelerated =
    (server { accelerationDevices = [ "/dev/dri/renderD128" ]; })
    .systemd.services.alloy-server.serviceConfig;

  # Game identification is off unless asked for. A URL alone points the
  # server at a classifier that runs elsewhere; enable adds the local unit,
  # which the server wants but does not require. The unit may download
  # models unless offline is set.
  mlOff = (server { }).systemd.services;
  mlRemote = (server { machineLearning.url = "http://ml.example:3003"; }).systemd.services;
  mlLocalConfig = evaluate alloyModule "alloy-server" { machineLearning.enable = true; };
  mlLocal = mlLocalConfig.systemd.services;
  mlLocalUnit = mlLocal.alloy-server-ml;
  mlOffline =
    (evaluate alloyModule "alloy-server" {
      machineLearning = {
        enable = true;
        offline = true;
        model = "hand-placed";
      };
    }).systemd.services;
  mlOfflineUnit = mlOffline.alloy-server-ml;
  # The named module, with the classifier on every interface.
  mlNamed =
    (evaluate alloyNextModule "alloy-next" {
      machineLearning = {
        enable = true;
        offline = true;
        host = "0.0.0.0";
        port = 3004;
        model = "other/model@v2";
      };
    }).systemd.services;
  mlNamedUnit = mlNamed.alloy-next-ml;

  checks = {
    httpsAccepted = holds requiresHttps (server { });
    httpRejected =
      !holds requiresHttps (server {
        publicServerUrl = "http://alloy.example";
      });
    overrideRejected =
      !holds requiresHttps (server {
        environment.PUBLIC_SERVER_URL = "http://override.example";
      });
    environmentUrlAccepted =
      holds requiresPublicUrl environmentUrl && holds requiresHttps environmentUrl;
    environmentOverridesApplied =
      environmentUrl.systemd.services.alloy-server.environment.ALLOY_UPLOAD_TTL_SEC == "123";
    trustedOriginFollowsOverride =
      (server {
        publicServerUrl = "https://old.example";
        environment.PUBLIC_SERVER_URL = "https://alloy.example";
      }).systemd.services.alloy-server.environment.TRUSTED_ORIGINS == "https://alloy.example";
    developmentModeRejected =
      !holds "services.alloy-server.environment.ALLOY_ENV must be production." (server {
        environment.ALLOY_ENV = "development";
      });
    publicPathRejected =
      !holds requiresHttps (server {
        publicServerUrl = "https://alloy.example/subpath";
      });

    defaultPackageIsTheServer =
      defaultPackage.pname == "alloy-server" && defaultPackage.ffmpegPackage == pkgs.ffmpeg;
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

    mlOffByDefault =
      !(mlOff.alloy-server.environment ? ALLOY_ML_URL)
      && !(mlOff.alloy-server.environment ? ALLOY_ML_MODEL)
      && !(mlOff ? alloy-server-ml);
    # Without model, the server and the classifier each keep their built-in
    # default.
    mlUrlAloneSetsEnvironment =
      mlRemote.alloy-server.environment.ALLOY_ML_URL == "http://ml.example:3003"
      && !(mlRemote.alloy-server.environment ? ALLOY_ML_MODEL)
      && !(mlRemote ? alloy-server-ml)
      && !(builtins.elem "alloy-server-ml.service" mlRemote.alloy-server.wants);
    mlEnableAddsLocalUnit =
      mlLocal.alloy-server.environment.ALLOY_ML_URL == "http://127.0.0.1:3003"
      && !(mlLocal.alloy-server.environment ? ALLOY_ML_MODEL)
      && builtins.elem "alloy-server-ml.service" mlLocal.alloy-server.wants
      && builtins.elem "alloy-server-ml.service" mlLocal.alloy-server.after
      && !(builtins.elem "alloy-server-ml.service" mlLocal.alloy-server.requires)
      && !(mlLocalConfig.systemd.sockets ? alloy-server-ml)
      && builtins.elem "multi-user.target" mlLocalUnit.wantedBy
      && mlLocalUnit.environment.MACHINE_LEARNING_WORKERS == "1"
      && mlLocalUnit.environment.MACHINE_LEARNING_WORKER_TIMEOUT == "120"
      && mlLocalConfig.services.alloy-server.machineLearning.package == defaultPackage.machine-learning
      && mlLocalUnit.environment.MACHINE_LEARNING_HOST == "127.0.0.1"
      && mlLocalUnit.environment.MACHINE_LEARNING_PORT == "3003"
      && mlLocalUnit.environment.MACHINE_LEARNING_CACHE_FOLDER == "/var/cache/alloy-server-ml/models"
      && mlLocalUnit.environment.HF_HOME == "/var/cache/alloy-server-ml/huggingface"
      && !(mlLocalUnit.environment ? MACHINE_LEARNING_DEFAULT_MODEL)
      && !(mlLocalUnit.environment ? MACHINE_LEARNING_PRELOAD_MODEL);
    mlUnitSandboxed =
      mlLocalUnit.serviceConfig.DynamicUser
      && mlLocalUnit.serviceConfig.User == "alloy-ml"
      && mlLocalUnit.serviceConfig.Group == "alloy-ml"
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
      mlLocalUnit.serviceConfig.CacheDirectory == "alloy-server-ml"
      && !(mlLocalUnit.serviceConfig ? StateDirectory)
      && !(mlLocalUnit.environment ? HF_HUB_OFFLINE)
      && !(mlLocalUnit.serviceConfig ? IPAddressDeny)
      && !(mlLocalUnit.serviceConfig ? IPAddressAllow);
    mlOfflineShutsTheUnitIn =
      mlOfflineUnit.environment.HF_HUB_OFFLINE == "true"
      && mlOfflineUnit.serviceConfig.CacheDirectory == "alloy-server-ml::ro"
      && mlOfflineUnit.serviceConfig.IPAddressDeny == "any"
      && mlOfflineUnit.serviceConfig.IPAddressAllow == "localhost"
      && mlOfflineUnit.environment.MACHINE_LEARNING_CACHE_FOLDER == "/var/cache/alloy-server-ml/models"
      && mlOfflineUnit.environment.MACHINE_LEARNING_DEFAULT_MODEL == "hand-placed"
      && mlOffline.alloy-server.environment.ALLOY_ML_MODEL == "hand-placed";
    mlFollowsInstanceName =
      mlNamed.alloy-next.environment.ALLOY_ML_URL == "http://127.0.0.1:3004"
      && mlNamed.alloy-next.environment.ALLOY_ML_MODEL == "other/model@v2"
      && builtins.elem "alloy-next-ml.service" mlNamed.alloy-next.wants
      && mlNamedUnit.serviceConfig.DynamicUser
      && !(mlNamedUnit.serviceConfig ? User)
      && !(mlNamedUnit.serviceConfig ? Group)
      && mlNamedUnit.environment.MACHINE_LEARNING_CACHE_FOLDER == "/var/cache/alloy-next-ml/models"
      && mlNamedUnit.environment.MACHINE_LEARNING_DEFAULT_MODEL == "other/model@v2"
      && mlNamedUnit.environment.HF_HUB_OFFLINE == "true"
      && mlNamedUnit.serviceConfig.CacheDirectory == "alloy-next-ml::ro"
      # The loopback-only filter would drop remote clients, offline or not.
      && !(mlNamedUnit.serviceConfig ? IPAddressDeny);
    mlStaticUserCollisionRejected =
      !holds mlStaticAccountCollision (
        evaluate alloyModule "alloy-server" {
          user = "alloy-ml";
          machineLearning.enable = true;
        }
      );
    mlStaticGroupCollisionRejected =
      !holds mlStaticAccountCollision (
        evaluateModules [
          alloyModule
          {
            users.groups.alloy-ml = { };
            services.alloy-server = {
              enable = true;
              database.enable = false;
              publicServerUrl = "https://alloy.example";
              machineLearning.enable = true;
            };
          }
        ]
      );
    mlNamedAlloyCollisionRejected =
      !holds mlUnitAccountCollision (
        evaluateModules [
          alloyModule
          (self.lib.nixosModule { name = "alloy"; })
          {
            disabledModules = [ "services/monitoring/alloy.nix" ];
            services.alloy-server = {
              enable = true;
              database.enable = false;
              publicServerUrl = "https://alloy.example";
              machineLearning.enable = true;
            };
            services.alloy = {
              enable = true;
              user = "alloy-alt";
              group = "alloy-alt";
              port = 2553;
              stateDir = "/var/lib/alloy-alt";
              database.enable = false;
              publicServerUrl = "https://alt.alloy.example";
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
          alloyModule
          {
            users.groups.alloy-ml = { };
            users.users.alloy-ml = {
              isSystemUser = true;
              group = "alloy-ml";
            };
            services.alloy-server = {
              enable = true;
              database.enable = false;
              publicServerUrl = "https://alloy.example";
              machineLearning.enable = true;
            };
            systemd.services.alloy-server-ml.serviceConfig = {
              User = lib.mkForce "alloy-classifier";
              Group = lib.mkForce "alloy-classifier";
            };
          }
        ];
      in
      holds mlStaticAccountCollision overridden && holds mlUnitAccountCollision overridden;
  };
  failed = lib.attrNames (lib.filterAttrs (_: passed: !passed) checks);

  publicServerUrl = "https://alloy.test";
  nextStateDir = "/var/lib/alloy-next";

  # The classifier's default model as its repository on the Hub: the files at
  # <repository>/resolve/main. The bundle is the three-class one the
  # classifier's tests use.
  mlPackage = self.packages.${system}.alloy.machine-learning;
  mlDefaultModel = "zekurio/alloy-game-classifier-v1";
  mlBundle = "${mlHub}/${mlDefaultModel}/resolve/main";
  mlHub =
    pkgs.runCommand "alloy-ml-test-hub"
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
          "$out/${mlDefaultModel}/resolve/main" ${mlDefaultModel}
      '';
  mlHubPort = 8080;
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
    pkgs.runCommand "alloy-nixos-module-eval-test" { } ''
      ALLOY_ENV=development PUBLIC_SERVER_URL=http://override.example \
        ${(server { }).systemd.services.alloy-server.serviceConfig.ExecStart}
      ALLOY_ENV=development PUBLIC_SERVER_URL=http://override.example \
        ${environmentUrl.systemd.services.alloy-server.serviceConfig.ExecStart}
      touch "$out"
    '';

  vm = pkgs.testers.runNixOSTest {
    name = "alloy-module";

    nodes.machine = {
      imports = [
        alloyModule
        alloyNextModule
      ];

      virtualisation = {
        memorySize = 3072;
        cores = 2;
      };

      services.alloy-server = {
        enable = true;
        inherit publicServerUrl;
        tasksMax = 512;
        memoryHigh = "1G";
        memoryMax = "1536M";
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

      services.alloy-next = {
        enable = true;
        user = "alloy-next";
        group = "alloy-next";
        port = 2553;
        stateDir = nextStateDir;
        storage.fs = {
          clipsPath = "${nextStateDir}/media/clips";
          thumbnailsPath = "${nextStateDir}/media/thumbnails";
          assetsPath = "${nextStateDir}/media/assets";
        };
        database = {
          name = "alloy-next";
          user = "alloy-next";
        };
        publicServerUrl = "https://next.alloy.test";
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
            add_header X-Repo-Commit 0123456789abcdef0123456789abcdef01234567 always;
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

      machine.wait_for_unit("alloy-server.service")
      machine.wait_for_unit("alloy-next.service")
      machine.wait_until_succeeds("curl --fail --silent http://127.0.0.1:2552/health", timeout=120)
      machine.wait_until_succeeds("curl --fail --silent http://127.0.0.1:2553/health", timeout=120)

      with subtest("two instances"):
          for unit, port, user in [("alloy-server", 2552, "alloy"), ("alloy-next", 2553, "alloy-next")]:
              pid = machine.succeed(f"systemctl show --value -p MainPID {unit}.service").strip()
              owner = machine.succeed(f"ps -o user= -p {pid}").strip()
              assert owner == user, f"{unit} runs as {owner}, not {user}"
              machine.succeed(f"curl --fail --silent http://127.0.0.1:{port}/api/v1/setup")
              # The packaged web app, not an API-only 404.
              shell = machine.succeed(f"curl --fail --silent --location http://127.0.0.1:{port}/")
              assert 'id="boot-splash"' in shell and "/assets/" in shell, shell
          # Each instance migrated its own database and writes its own state.
          machine.succeed("runuser -u postgres -- psql -v ON_ERROR_STOP=1 -d alloy-next -c 'select 1 from \"user\" limit 1'")
          machine.succeed("test \"$(stat -c %U ${nextStateDir})\" = alloy-next")
          machine.succeed("test \"$(stat -c %U /var/lib/alloy)\" = alloy")

      # The first instance's classifier is offline, the second's downloads
      # from the stand-in Hub.
      classifiers = [
          ("alloy-server-ml", 3003, "alloy-ml"),
          ("alloy-next-ml", 3004, "alloy-next-ml"),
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
          # Only alloy-next is pointed at its classifier.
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
              for user in ("alloy", "alloy-next")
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
          machine.succeed("test -d /var/cache/private/alloy-server-ml -a -d /var/cache/private/alloy-next-ml")
          machine.fail("runuser -u alloy -- ls /var/cache/alloy-next-ml/")

          # Offline, a bundle root places is used without a restart.
          machine.succeed(
              "install -Dm644 -t /var/cache/alloy-server-ml/models/game-classification/by-hand ${mlBundle}/*"
          )
          assert classifies(3003), machine.succeed("cat /tmp/predict.json")

          # The model expires without stopping the Gunicorn service.
          machine.wait_until_succeeds(
              "curl -fsS http://127.0.0.1:3003/info | grep -F '\"loadedModels\":[]'", timeout=30
          )
          machine.succeed("systemctl is-active alloy-server-ml.service")
          assert classifies(3003), machine.succeed("cat /tmp/predict.json")

          # The Hub comes up. The download is retried later, once the hold
          # after the failed one is over.
          machine.succeed("systemctl start nginx.service")
          machine.wait_for_open_port(${toString mlHubPort})

      with subtest("exposure score"):
          for unit in ["alloy-server", "alloy-server-ml", "alloy-next-ml"]:
              print(machine.succeed(f"systemd-analyze security --no-pager {unit}.service"))
              machine.succeed(
                  f"systemd-analyze security --no-pager --threshold=${toString exposureThreshold} {unit}.service"
              )

      with subtest("limits applied"):
          props = machine.succeed("systemctl show alloy-server.service -p TasksMax -p MemoryHigh -p MemoryMax -p MemoryDenyWriteExecute")
          print(props)
          assert "TasksMax=512" in props, props
          assert "MemoryHigh=1073741824" in props, props
          assert "MemoryMax=1610612736" in props, props
          assert "MemoryDenyWriteExecute=yes" in props, props

      # A user and a live session, the way the server stores them: the cookie
      # holds the token, the table its unpadded base64url SHA-256.
      token = "alloy-vm-test-session-token-0123456789"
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
      machine.succeed(f"echo {shlex.quote(seed)} | runuser -u postgres -- psql -v ON_ERROR_STOP=1 alloy")

      headers = (
          f"--header 'Cookie: alloy_session={token}' "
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
                  print(machine.succeed("journalctl -u alloy-server.service --no-pager | tail -n 50"))
                  raise Exception(f"transcode failed: {clip}")
              return clip["status"] == "ready" and not clip["encodeActive"]

          with machine.nested("waiting for the renditions"):
              retry(encoded, timeout_seconds=600)
          clip = json.loads(call("GET", f"/clips/{clip_id}"))
          print(json.dumps(clip, indent=2))
          assert clip["renditions"], f"no renditions: {clip}"

      with subtest("model download"):
          with machine.nested("waiting for the download"):
              retry(lambda _: classifies(3004), timeout_seconds=300)
          machine.succeed("find /var/cache/alloy-next-ml/models/ -name model.onnx -size +0 | grep -q .")
          # The model is kept: after a restart the unit needs no Hub.
          machine.succeed("systemctl stop nginx.service")
          machine.succeed("systemctl restart alloy-next-ml.service")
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
      machine.fail("journalctl -u alloy-server.service --no-pager | grep -i 'bad system call\\|SIGSYS'")
    '';
  };
}
