# `name` sets the option path (services.<name>) and the unit
# (<name>.service), so one host can run several instances; see README.md.
{
  self,
  name ? "alloy-server",
}:

{
  config,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.services.${name};
  ml = cfg.machineLearning;
  mlUnit = "${name}-ml";

  packagesForSystem =
    self.packages.${pkgs.stdenv.hostPlatform.system}
      or (throw "alloy only packages x86_64-linux for now");
  systemdDirectoryName =
    root: path:
    let
      pathString = toString path;
      prefix = "${root}/";
    in
    if lib.hasPrefix prefix pathString then
      lib.removePrefix prefix pathString
    else
      null;
  managedStateDirectory = systemdDirectoryName "/var/lib" cfg.stateDir;
  pathIsUnder =
    parent: child:
    let
      parentString = toString parent;
      childString = toString child;
    in
    childString == parentString || lib.hasPrefix "${parentString}/" childString;
  fsStoragePaths = [
    cfg.storage.fs.clipsPath
    cfg.storage.fs.thumbnailsPath
    cfg.storage.fs.assetsPath
  ];
  serverExternalWritePaths = lib.unique (
    lib.optionals (managedStateDirectory == null) [ cfg.stateDir ]
    ++ lib.filter (path: !(pathIsUnder cfg.stateDir path)) fsStoragePaths
  );
  isDatabaseUnixSocket = lib.hasPrefix "/" cfg.database.host;
  databaseConnectHost =
    if lib.hasPrefix "[" cfg.database.host then
      cfg.database.host
    else if lib.hasInfix ":" cfg.database.host then
      "[${cfg.database.host}]"
    else
      cfg.database.host;
  databaseUrl =
    if isDatabaseUnixSocket then
      "postgresql://${cfg.database.user}@localhost/${cfg.database.name}?host=${cfg.database.host}"
    else
      "postgresql://${cfg.database.user}@${databaseConnectHost}:${toString cfg.database.port}/${cfg.database.name}";
  hasEnv = name: builtins.hasAttr name cfg.environment;
  effectivePublicServerUrl =
    if hasEnv "PUBLIC_SERVER_URL" then
      cfg.environment.PUBLIC_SERVER_URL
    else
      cfg.publicServerUrl;
  hasHttpsPublicServerUrl =
    effectivePublicServerUrl != null
    && lib.hasPrefix "https://" (lib.toLower effectivePublicServerUrl);
  publicServerUrlForService =
    if effectivePublicServerUrl == null then "" else effectivePublicServerUrl;
  # Set at exec, after systemd applies environment and environmentFile, so
  # neither can lower production mode or replace the asserted HTTPS origin.
  # ALLOY_ENV decides the mode; the server reads NODE_ENV only without it.
  serverStart = pkgs.writeShellScript "${name}-start" ''
    exec ${pkgs.coreutils}/bin/env \
      ALLOY_ENV=production \
      PUBLIC_SERVER_URL=${lib.escapeShellArg publicServerUrlForService} \
      ${lib.getExe cfg.package}
  '';
  # A wildcard listen address is not one to connect to, and an IPv6 literal
  # needs brackets in a URL.
  mlConnectHost =
    if ml.host == "0.0.0.0" then
      "127.0.0.1"
    else if ml.host == "::" then
      "[::1]"
    else if lib.hasInfix ":" ml.host then
      "[${ml.host}]"
    else
      ml.host;
  mlListensOnLoopback = lib.hasPrefix "127." ml.host || ml.host == "::1" || ml.host == "localhost";
  # Keep explicit preload and custom bind settings on the standalone path.
  mlOnDemand =
    builtins.elem ml.host [ "127.0.0.1" "::1" ]
    && !(ml.environment ? MACHINE_LEARNING_PRELOAD_MODEL)
    && !(ml.environment ? MACHINE_LEARNING_HOST)
    && !(ml.environment ? MACHINE_LEARNING_PORT);
  mlDependency = if mlOnDemand then "${mlUnit}.socket" else "${mlUnit}.service";
  mlCacheDir = "/var/cache/${mlUnit}";
  hasAccelerationDevices = cfg.accelerationDevices != [ ];
  # Sandboxing the server runs under. Everything here also holds for the
  # ffmpeg children, which inherit it; nix/module-test.nix transcodes an
  # upload under it.
  sandbox = {
    # Port 2552 needs no capability and the service never changes users.
    CapabilityBoundingSet = "";
    AmbientCapabilities = "";
    # TCP to clients, Postgres and outbound HTTPS; the Postgres socket.
    RestrictAddressFamilies = [
      "AF_INET"
      "AF_INET6"
      "AF_UNIX"
    ];
    RestrictNamespaces = true;
    ProtectKernelTunables = true;
    ProtectKernelModules = true;
    ProtectKernelLogs = true;
    # Read-only: the Go runtime reads its cgroup's CPU limit for GOMAXPROCS.
    ProtectControlGroups = true;
    ProtectClock = true;
    ProtectHostname = true;
    ProtectProc = "invisible";
    LockPersonality = true;
    RestrictRealtime = true;
    RestrictSUIDSGID = true;
    SystemCallArchitectures = "native";
    # @system-service includes @resources, which the media pipeline needs to
    # lower ffmpeg's priority (setpriority). Neither the server nor ffmpeg
    # changes owners, users or roots, so @privileged goes.
    SystemCallFilter = [
      "@system-service"
      "~@privileged"
    ];
    RemoveIPC = true;
  }
  # GPU drivers are the exception: the NVIDIA stack reads /proc/driver and
  # JIT-compiles kernels into writable executable memory, and the module
  # test cannot exercise any of them. With acceleration devices both stay
  # off. The server needs neither; the packaged software ffmpeg transcodes
  # under both in the module test.
  // lib.optionalAttrs (!hasAccelerationDevices) {
    ProcSubset = "pid";
    MemoryDenyWriteExecute = true;
  };
in
{
  imports = [
    (lib.mkRemovedOptionModule [ "services" name "implementation" ] ''
      The Go server with the SolidJS web app is the only implementation, so
      there is nothing left to choose. The "node" implementation (the
      TypeScript server and the React web app) was removed; the Go server
      continues from its database and storage.
    '')
  ];

  options.services.${name} = {
    enable = lib.mkEnableOption "Alloy";

    package = lib.mkOption {
      type = lib.types.package;
      default = packagesForSystem.alloy.override { ffmpegPackage = cfg.ffmpegPackage; };
      defaultText = lib.literalExpression ''inputs.alloy.packages.''${pkgs.stdenv.hostPlatform.system}.alloy.override { ffmpegPackage = config.services.${name}.ffmpegPackage; }'';
      description = "Alloy package to run.";
    };

    ffmpegPackage = lib.mkOption {
      type = lib.types.package;
      default = pkgs.ffmpeg-headless;
      defaultText = lib.literalExpression "pkgs.ffmpeg-headless";
      example = lib.literalExpression "pkgs.jellyfin-ffmpeg";
      description = ''
        ffmpeg package placed on Alloy's PATH. Use pkgs.jellyfin-ffmpeg for
        hardware acceleration support (NVENC, Intel Quick Sync, VA-API); the
        default ffmpeg-headless only carries software encoders. Hardware
        encoding additionally requires services.${name}.accelerationDevices
        and the matching host drivers (see that option's description).
      '';
    };

    accelerationDevices = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "/dev/dri/renderD128" ];
      description = ''
        Device nodes the transcoder may use for hardware-accelerated encoding,
        e.g. the DRI render node for VA-API and Intel Quick Sync. When
        non-empty, the service loses PrivateDevices isolation, is restricted
        to exactly these devices via DeviceAllow, and joins the video/render
        groups.

        For Intel Quick Sync (QSV) the host also needs the runtime drivers:

          hardware.graphics = {
            enable = true;
            extraPackages = with pkgs; [
              intel-media-driver # iHD VA-API driver
              vpl-gpu-rt # oneVPL runtime for QSV (12th gen+)
            ];
          };

        Combine with services.${name}.ffmpegPackage =
        pkgs.jellyfin-ffmpeg, which is built with QSV (libvpl) and VA-API
        support.
      '';
    };

    user = lib.mkOption {
      type = lib.types.str;
      default = "alloy";
      description = "User account the Alloy service runs as.";
    };

    group = lib.mkOption {
      type = lib.types.str;
      default = "alloy";
      description = "Group account the Alloy service runs as.";
    };

    extraGroups = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Extra groups for the Alloy service user.";
    };

    port = lib.mkOption {
      type = lib.types.port;
      default = 2552;
      description = "TCP port Alloy listens on.";
    };

    publicServerUrl = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "https://alloy.example.com";
      description = "Externally reachable HTTPS Alloy origin. Required in production.";
    };

    trustedOrigins = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "https://alloy.example.com" ];
      description = "Additional trusted browser origins for Alloy requests.";
    };

    trustedProxies = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [
        "127.0.0.1"
        "::1"
      ];
      example = [ "10.0.0.0/8" ];
      description = ''
        IP addresses or CIDR ranges of reverse proxies allowed to report the
        client address through X-Forwarded-For. Rate limits and session IPs
        use the right-most address not listed here; requests from other peers
        are keyed on their socket address. The default trusts a TLS-terminating
        proxy on the same host. Add the proxy's address when it runs elsewhere,
        or set this to [ ] when clients connect to Alloy directly.
      '';
    };

    tasksMax = lib.mkOption {
      type = lib.types.nullOr (lib.types.either lib.types.ints.positive lib.types.str);
      default = null;
      example = 512;
      description = ''
        systemd TasksMax for the service: the most threads and processes it
        may have at once, ffmpeg children included. Unset keeps systemd's
        default (DefaultTasksMax, 15% of the kernel's limit). Each transcode
        is one ffmpeg process with up to ALLOY_TRANSCODE_THREADS threads
        (0 means one per CPU), times ALLOY_TRANSCODE_CONCURRENCY, so leave
        room for those on top of the server's own threads.
      '';
    };

    memoryHigh = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "2G";
      description = ''
        systemd MemoryHigh for the service: above it the kernel throttles
        the service and reclaims its memory aggressively, so a burst of
        transcodes slows Alloy down instead of pushing the rest of the host
        into swap. Unset means no limit. The right value depends on the
        transcoding load: each concurrent ffmpeg transcode can take several
        hundred MB at high resolutions, on top of the server itself.
      '';
    };

    memoryMax = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "3G";
      description = ''
        systemd MemoryMax for the service: a hard limit at which the kernel
        OOM-kills inside the service (usually the largest ffmpeg) instead of
        elsewhere on the host. Unset means no limit. Set it above memoryHigh
        so throttling starts before anything is killed.
      '';
    };

    openFirewall = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = "Open the Alloy port in the NixOS firewall.";
    };

    stateDir = lib.mkOption {
      type = lib.types.path;
      default = "/var/lib/alloy";
      description = ''
        Mutable Alloy state directory. Paths below /var/lib are managed with
        systemd StateDirectory. Other paths must be created by the operator.
      '';
    };

    environment = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      example = {
        ALLOY_DEFAULT_STORAGE_QUOTA_BYTES = "107374182400";
      };
      description = ''
        Additional environment variables for Alloy; see `.env.example` for
        the full list. Values here override the ones this module sets. The
        `ALLOY_*` admin settings (sign-in, limits, transcoding, appearance)
        are defaults: an admin can change each one in the admin UI, and a
        value saved there wins until the admin resets it.
      '';
    };

    environmentFile = lib.mkOption {
      type = lib.types.nullOr lib.types.path;
      default = null;
      example = "/run/secrets/alloy.env";
      description = ''
        Optional systemd environment file containing secret Alloy environment
        variables such as ALLOY_STEAMGRIDDB_API_KEY, DATABASE_URL,
        PGPASSWORD, ALLOY_OIDC_CLIENT_SECRET, and ALLOY_SETUP_TOKEN. The file is read by systemd
        at service start and is not copied into the Nix store.
      '';
    };

    storage = {
      fs = {
        clipsPath = lib.mkOption {
          type = lib.types.path;
          default = "${cfg.stateDir}/storage/clips";
          defaultText = lib.literalExpression ''"''${config.services.${name}.stateDir}/storage/clips"'';
          description = "Filesystem root for clip sources and derived clip media.";
        };

        thumbnailsPath = lib.mkOption {
          type = lib.types.path;
          default = "${cfg.stateDir}/storage/thumbnails";
          defaultText = lib.literalExpression ''"''${config.services.${name}.stateDir}/storage/thumbnails"'';
          description = "Filesystem root for clip thumbnails.";
        };

        assetsPath = lib.mkOption {
          type = lib.types.path;
          default = "${cfg.stateDir}/storage/assets";
          defaultText = lib.literalExpression ''"''${config.services.${name}.stateDir}/storage/assets"'';
          description = "Filesystem root for misc assets: user avatars/banners and admin-authored game assets.";
        };
      };

    };

    machineLearning = {
      enable = lib.mkEnableOption ''
        a local alloy-ml classifier (${mlUnit}.service) for upload-time game
        suggestions. It downloads the model it is asked for from Hugging
        Face, about 190 MiB for the default one, into /var/cache/${mlUnit};
        see offline to forbid that
      '';

      package = lib.mkOption {
        type = lib.types.package;
        default = packagesForSystem.alloy-ml;
        defaultText = lib.literalExpression "inputs.alloy.packages.\${pkgs.stdenv.hostPlatform.system}.alloy-ml";
        description = "alloy-ml package the local classifier runs.";
      };

      host = lib.mkOption {
        type = lib.types.str;
        default = "127.0.0.1";
        description = ''
          Address the local classifier listens on. It has no authentication,
          so keep it on loopback unless an Alloy server on another host uses
          it.
        '';
      };

      port = lib.mkOption {
        type = lib.types.port;
        default = 3003;
        description = "TCP port the local classifier listens on.";
      };

      model = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "zekurio/alloy-game-classifier-v1@main";
        description = ''
          Model Alloy asks the classifier for (ALLOY_ML_MODEL): a Hugging
          Face repository as owner/name or owner/name@revision, which the
          classifier downloads, or the plain name of a bundle placed by hand
          (see offline). Null leaves the server's built-in default,
          zekurio/alloy-game-classifier-v1. This is a default like url: an
          admin can choose another model under Settings → Administration,
          and the saved value wins.
        '';
      };

      offline = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = ''
          Forbid the local classifier to download models (HF_HUB_OFFLINE).
          The unit then gets its cache directory read-only and, listening
          on a loopback address, is denied all traffic but loopback. It
          classifies with what is already in the directory: a model
          downloaded earlier, or a bundle placed by hand as model.onnx,
          model_config.json and labels.json in
          /var/cache/${mlUnit}/models/game-classification/<name>, with
          model set to <name>. A request for a model that is not there is
          answered with an error, so suggestions fail while everything else
          works.
        '';
      };

      environment = lib.mkOption {
        type = lib.types.attrsOf lib.types.str;
        default = { };
        example = {
          MACHINE_LEARNING_MODEL_TTL = "0";
        };
        description = ''
          Additional environment variables for the local classifier; see
          `machine-learning/README.md`. Values here override the ones
          this module sets.
        '';
      };

      url = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = if ml.enable then "http://${mlConnectHost}:${toString ml.port}" else null;
        defaultText = lib.literalExpression ''if config.services.${name}.machineLearning.enable then "http://''${host}:''${toString port}" else null'';
        example = "http://ml.internal:3003";
        description = ''
          Base URL of the alloy-ml classifier Alloy asks for game suggestions
          (ALLOY_ML_URL). Null sets no URL, which leaves the feature off
          until an admin enters one under Settings → Administration. Set
          only this, without enable, to use a classifier that runs
          elsewhere. Set ALLOY_ML_TIMEOUT_MS through environment.
        '';
      };
    };

    database = {
      enable = lib.mkEnableOption "a local PostgreSQL server for Alloy" // {
        default = true;
      };

      createDB = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = "Whether to automatically create the Alloy PostgreSQL database and role.";
      };

      name = lib.mkOption {
        type = lib.types.str;
        default = "alloy";
        description = "PostgreSQL database name.";
      };

      user = lib.mkOption {
        type = lib.types.str;
        default = "alloy";
        description = "PostgreSQL role name.";
      };

      host = lib.mkOption {
        type = lib.types.str;
        default = "/run/postgresql";
        example = "127.0.0.1";
        description = ''
          Hostname or address of the PostgreSQL server. If this is an absolute
          path, it is treated as a Unix socket directory.
          Set database.enable = false when using a remote or independently
          managed PostgreSQL server.
        '';
      };

      port = lib.mkOption {
        type = lib.types.port;
        default = 5432;
        description = "Port of the PostgreSQL server.";
      };
    };
  };

  config = lib.mkIf cfg.enable {
    warnings = lib.optional (hasEnv "ALLOY_MIGRATIONS_DIR") ''
      services.${name}.environment.ALLOY_MIGRATIONS_DIR is no longer read:
      the migrations are embedded in the server. Remove it.
    '';

    assertions = [
      {
        assertion = pkgs.stdenv.hostPlatform.system == "x86_64-linux";
        message = "services.${name} currently supports x86_64-linux only.";
      }
      {
        assertion = effectivePublicServerUrl != null;
        message = "Set services.${name}.publicServerUrl or services.${name}.environment.PUBLIC_SERVER_URL for production deployments.";
      }
      {
        assertion = hasHttpsPublicServerUrl;
        message = "The effective services.${name} PUBLIC_SERVER_URL must use https:// in production.";
      }
      {
        assertion = !hasEnv "NODE_ENV" || cfg.environment.NODE_ENV == "production";
        message = "services.${name}.environment.NODE_ENV must be production.";
      }
      {
        assertion = !hasEnv "ALLOY_ENV" || cfg.environment.ALLOY_ENV == "production";
        message = "services.${name}.environment.ALLOY_ENV must be production.";
      }
      {
        assertion =
          cfg.environmentFile != null
          || hasEnv "ALLOY_STEAMGRIDDB_API_KEY";
        message = "Set ALLOY_STEAMGRIDDB_API_KEY through services.${name}.environmentFile or services.${name}.environment.";
      }
      {
        assertion =
          !(cfg.database.enable && cfg.database.createDB && isDatabaseUnixSocket)
          || cfg.user == cfg.database.user;
        message = "services.${name}.user must match services.${name}.database.user when creating a peer-authenticated local PostgreSQL database.";
      }
    ];

    users.groups.${cfg.group} = { };
    users.users.${cfg.user} = {
      isSystemUser = true;
      group = cfg.group;
      extraGroups = cfg.extraGroups;
      home = cfg.stateDir;
    };

    services.postgresql = lib.mkIf cfg.database.enable {
      enable = true;
      settings = lib.mkIf isDatabaseUnixSocket {
        unix_socket_directories = cfg.database.host;
      };
      ensureDatabases = lib.mkIf cfg.database.createDB [ cfg.database.name ];
      ensureUsers = lib.mkIf cfg.database.createDB [
        {
          name = cfg.database.user;
          ensureDBOwnership = true;
          ensureClauses.login = true;
        }
      ];
    };

    networking.firewall.allowedTCPPorts = lib.mkIf cfg.openFirewall [ cfg.port ];

    systemd.tmpfiles.rules = map (path: "e ${path} 0750 ${cfg.user} ${cfg.group} - -") (
      lib.filter (path: !(pathIsUnder cfg.stateDir path)) fsStoragePaths
    );

    systemd.services.${name} = {
      description = if name == "alloy-server" then "Alloy server" else "Alloy server (${name})";
      wantedBy = [ "multi-user.target" ];
      requires = lib.optional cfg.database.enable "postgresql.target";
      # Game suggestions are optional, so the classifier is wanted, never
      # required: the server starts and keeps running without it.
      wants =
        [ "network-online.target" ]
        ++ lib.optional cfg.database.enable "postgresql.target"
        ++ lib.optional ml.enable mlDependency;
      after =
        [ "network-online.target" ]
        ++ lib.optional cfg.database.enable "postgresql.target"
        ++ lib.optional ml.enable mlDependency;

      environment =
        {
          DATABASE_URL = databaseUrl;
          PORT = toString cfg.port;
          TRUSTED_ORIGINS = lib.concatStringsSep "," ([ publicServerUrlForService ] ++ cfg.trustedOrigins);
          ALLOY_TRUSTED_PROXIES = lib.concatStringsSep "," cfg.trustedProxies;
          ALLOY_STORAGE_FS_CLIPS_PATH = toString cfg.storage.fs.clipsPath;
          ALLOY_STORAGE_FS_THUMBNAILS_PATH = toString cfg.storage.fs.thumbnailsPath;
          ALLOY_STORAGE_FS_ASSETS_PATH = toString cfg.storage.fs.assetsPath;
          PGHOST = cfg.database.host;
          PGUSER = cfg.database.user;
          PGDATABASE = cfg.database.name;
        }
        // lib.optionalAttrs (!isDatabaseUnixSocket) {
          PGPORT = toString cfg.database.port;
        }
        // lib.optionalAttrs (ml.url != null) {
          ALLOY_ML_URL = ml.url;
        }
        // lib.optionalAttrs (ml.model != null) {
          ALLOY_ML_MODEL = ml.model;
        }
        // cfg.environment;

      serviceConfig =
        {
          ExecStart = serverStart;
          User = cfg.user;
          Group = cfg.group;
          WorkingDirectory = cfg.stateDir;
          Restart = "on-failure";
          RestartSec = 5;
          UMask = "0077";

          NoNewPrivileges = true;
          # Hardware transcoding needs the real /dev for the allowed render
          # nodes; without acceleration devices, keep /dev fully private.
          PrivateDevices = !hasAccelerationDevices;
          PrivateTmp = true;
          ProtectSystem = "strict";
          ProtectHome = true;
          StateDirectory = lib.mkIf (managedStateDirectory != null) managedStateDirectory;
          ReadWritePaths = serverExternalWritePaths;
        }
        // sandbox
        // lib.optionalAttrs (cfg.tasksMax != null) {
          TasksMax = cfg.tasksMax;
        }
        // lib.optionalAttrs (cfg.memoryHigh != null) {
          MemoryHigh = cfg.memoryHigh;
        }
        // lib.optionalAttrs (cfg.memoryMax != null) {
          MemoryMax = cfg.memoryMax;
        }
        // lib.optionalAttrs hasAccelerationDevices {
          DevicePolicy = "closed";
          DeviceAllow = map (device: "${device} rw") cfg.accelerationDevices;
          SupplementaryGroups = [
            "video"
            "render"
          ];
        }
        // lib.optionalAttrs (cfg.environmentFile != null) {
          EnvironmentFile = cfg.environmentFile;
        }
        // lib.optionalAttrs (managedStateDirectory != null) {
          StateDirectoryMode = "0750";
        };
    };

    systemd.sockets.${mlUnit} = lib.mkIf (ml.enable && mlOnDemand) {
      wantedBy = [ "sockets.target" ];
      listenStreams = [ "${mlConnectHost}:${toString ml.port}" ];
    };

    systemd.services.${mlUnit} = lib.mkIf ml.enable {
      description =
        if name == "alloy-server" then "Alloy game classifier" else "Alloy game classifier (${name})";
      wantedBy = lib.optional (!mlOnDemand) "multi-user.target";
      requires = lib.optional mlOnDemand "${mlUnit}.socket";

      environment = {
        MACHINE_LEARNING_HOST = ml.host;
        MACHINE_LEARNING_PORT = toString ml.port;
        MACHINE_LEARNING_CACHE_FOLDER = "${mlCacheDir}/models";
        # huggingface-hub's own files, such as its Xet staging area and
        # logs. Its default is ~/.cache/huggingface, and the dynamic user
        # has no HOME.
        HF_HOME = "${mlCacheDir}/huggingface";
      }
      // lib.optionalAttrs (ml.model != null) {
        MACHINE_LEARNING_DEFAULT_MODEL = ml.model;
      }
      // lib.optionalAttrs ml.offline {
        HF_HUB_OFFLINE = "true";
      }
      // ml.environment;

      serviceConfig = {
        ExecStart = lib.getExe ml.package;
        DynamicUser = true;
        # Where models are downloaded to and bundles are placed by hand. A
        # cache directory, not a state directory: everything the unit
        # writes there can be fetched again, so it belongs with what
        # backups skip and `systemctl clean --what=cache` empties. Nothing
        # clears /var/cache by itself, so a model (about 190 MiB) is
        # downloaded once, not at every start. Under DynamicUser the
        # directory lies in /var/cache/private, which only root can enter,
        # and is mapped to the unit's user. Offline the unit writes nothing
        # and gets it read-only.
        CacheDirectory = if ml.offline then "${mlUnit}::ro" else mlUnit;
        CacheDirectoryMode = "0750";
        Restart = "on-failure";
        RestartSec = 5;
        UMask = "0077";

        # The server's sandbox (sandbox above), with three differences.
        # MemoryDenyWriteExecute is off: nixpkgs' ONNX Runtime has the
        # OpenVINO provider, which alloy-ml prefers and which JIT-compiles
        # its kernels; under it the first /predict fails ("can't protect").
        # ProcSubset=pid is off: ONNX Runtime reads the CPU's features from
        # /proc/cpuinfo and warns of slower inference without it. AF_UNIX
        # is left out, also for downloads: without the nscd socket glibc
        # resolves names itself from /etc/hosts and the servers in
        # /etc/resolv.conf, and the CA certificates are files in the Nix
        # store and /etc, all readable under ProtectSystem. Lost are the
        # lookups only nscd can make (mDNS names, the name of the unit's own
        # user), and the classifier makes neither.
        NoNewPrivileges = true;
        PrivateDevices = true;
        PrivateTmp = true;
        ProtectSystem = "strict";
        ProtectHome = true;
        CapabilityBoundingSet = "";
        AmbientCapabilities = "";
        RestrictAddressFamilies = [
          "AF_INET"
          "AF_INET6"
        ];
        RestrictNamespaces = true;
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectKernelLogs = true;
        ProtectControlGroups = true;
        ProtectClock = true;
        ProtectHostname = true;
        ProtectProc = "invisible";
        LockPersonality = true;
        RestrictRealtime = true;
        RestrictSUIDSGID = true;
        SystemCallArchitectures = "native";
        # @resources stays in: the inference threads set their CPU affinity.
        SystemCallFilter = [
          "@system-service"
          "~@privileged"
        ];
        RemoveIPC = true;
      }
      # Offline the classifier makes no connections of its own, so it may
      # only talk to loopback. IPAddressDeny also filters by the peer's
      # address on the way in, so it only fits while every client is local.
      # A unit that downloads gets no filter: Hugging Face serves from CDN
      # addresses that no list can name, and systemd cannot filter outgoing
      # traffic by port.
      // lib.optionalAttrs (ml.offline && mlListensOnLoopback) {
        IPAddressDeny = "any";
        IPAddressAllow = "localhost";
      };
    };
  };
}
