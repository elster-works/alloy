# `name` sets the option path (services.<name>) and the unit
# (<name>.service), so one host can run several instances; see README.md.
{
  self,
  name ? "funkbild-server",
}:

{
  config,
  lib,
  options,
  pkgs,
  ...
}:

let
  cfg = config.services.${name};
  ml = cfg.machineLearning;
  mlUnit = "${name}-ml";

  packagesForSystem =
    self.packages.${pkgs.stdenv.hostPlatform.system}
      or (throw "funkbild only packages x86_64-linux for now");
  systemdDirectoryName =
    root: path:
    let
      pathString = toString path;
      prefix = "${root}/";
    in
    if lib.hasPrefix prefix pathString then lib.removePrefix prefix pathString else null;
  managedStateDirectory = systemdDirectoryName "/var/lib" cfg.stateDir;
  pathIsUnder =
    parent: child:
    let
      parentString = toString parent;
      childString = toString child;
    in
    childString == parentString || lib.hasPrefix "${parentString}/" childString;
  fsStoragePaths = map toString [
    cfg.storage.fs.clipsPath
    cfg.storage.fs.thumbnailsPath
    cfg.storage.fs.assetsPath
  ];
  # Storage the server cannot create itself: the state directory is the only
  # other place it may write to.
  externalStoragePaths = lib.unique (
    lib.filter (path: !(pathIsUnder cfg.stateDir path)) fsStoragePaths
  );
  # "-" because systemd sets the write paths up for createStorage too, which
  # may have yet to make them. It fails if one is still missing afterwards.
  serverExternalWritePaths =
    lib.optionals (managedStateDirectory == null) [ cfg.stateDir ]
    ++ map (path: "-${path}") externalStoragePaths;
  # Runs as root before each start, when the mounts the paths are on are up;
  # systemd-tmpfiles at boot would come before network mounts. An existing
  # directory is left alone, whatever it holds. systemd-tmpfiles creates
  # missing parents as root and refuses a path that an unprivileged owner of a
  # directory on the way could redirect.
  createStorage = pkgs.writeShellScript "${name}-create-storage" ''
    for path in ${lib.escapeShellArgs externalStoragePaths}; do
      if [ -d "$path" ]; then
        continue
      fi
      echo "d $path 0750 ${cfg.user} ${cfg.group} - -" \
        | ${config.systemd.package}/bin/systemd-tmpfiles --create -
      if [ ! -d "$path" ]; then
        echo "The storage directory $path does not exist and could not be created." >&2
        echo "Create it as a directory that ${cfg.user}:${cfg.group} can write to." >&2
        exit 1
      fi
    done
  '';
  storagePathNote = "A path outside stateDir is created with mode 0750 for the service user when it is missing. Declare the mount it is on in fileSystems, so that the service waits for it.";
  isDatabaseUnixSocket = lib.hasPrefix "/" cfg.database.host;
  # The database is the PostgreSQL that NixOS runs on this host, managed by
  # this module or not. Another server may use any port.
  isDatabaseLocalService =
    cfg.database.enable
    || (
      config.services.postgresql.enable
      && builtins.elem cfg.database.host (
        map lib.trim (
          lib.splitString "," (
            config.services.postgresql.settings.unix_socket_directories or "/run/postgresql"
          )
        )
      )
    );
  isDatabasePortSet =
    options.services.${name}.database.port.highestPrio < (lib.mkOptionDefault null).priority;
  # What the local PostgreSQL ends up with, even if the host overrides it.
  databasePort = toString (
    if cfg.database.enable then config.services.postgresql.settings.port else cfg.database.port
  );
  databaseConnectHost =
    if lib.hasPrefix "[" cfg.database.host then
      cfg.database.host
    else if lib.hasInfix ":" cfg.database.host then
      "[${cfg.database.host}]"
    else
      cfg.database.host;
  databaseUrl =
    if isDatabaseUnixSocket then
      "postgresql://${cfg.database.user}@localhost:${databasePort}/${cfg.database.name}?host=${cfg.database.host}"
    else
      "postgresql://${cfg.database.user}@${databaseConnectHost}:${databasePort}/${cfg.database.name}";
  hasEnv = name: builtins.hasAttr name cfg.environment;
  effectivePublicServerUrl =
    if hasEnv "PUBLIC_SERVER_URL" then cfg.environment.PUBLIC_SERVER_URL else cfg.publicServerUrl;
  hasHttpsPublicServerUrl =
    effectivePublicServerUrl != null
    && builtins.match "https://[^/?#@[:space:]]+/?" (lib.toLower effectivePublicServerUrl) != null;
  publicServerUrlForService =
    if effectivePublicServerUrl == null then "" else effectivePublicServerUrl;
  # Set at exec, after systemd applies environment and environmentFile, so
  # neither can lower production mode or replace the asserted HTTPS origin.
  serverStart = pkgs.writeShellScript "${name}-start" ''
    exec ${pkgs.coreutils}/bin/env \
      FUNKBILD_ENV=production \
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
  mlCacheDir = "/var/cache/${mlUnit}";
  mlServiceConfig = config.systemd.services.${mlUnit}.serviceConfig;
  mlDynamicUser = ml.enable && (mlServiceConfig.DynamicUser or false);
  mlEffectiveUser = mlServiceConfig.User or null;
  mlEffectiveGroup = mlServiceConfig.Group or null;
  mlAccountIsStatic =
    account:
    builtins.isString account
    && (config.users.users ? ${account} || config.users.groups ? ${account});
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
  options.services.${name} = {
    enable = lib.mkEnableOption "Funkbild";

    package = lib.mkOption {
      type = lib.types.package;
      default = packagesForSystem.funkbild.override { ffmpegPackage = cfg.ffmpegPackage; };
      defaultText = lib.literalExpression "inputs.funkbild.packages.\${pkgs.stdenv.hostPlatform.system}.funkbild.override { ffmpegPackage = config.services.${name}.ffmpegPackage; }";
      description = "Funkbild package to run.";
    };

    ffmpegPackage = lib.mkOption {
      type = lib.types.package;
      default = pkgs.ffmpeg-headless;
      defaultText = lib.literalExpression "pkgs.ffmpeg-headless";
      example = lib.literalExpression "pkgs.jellyfin-ffmpeg";
      description = ''
        ffmpeg package placed on Funkbild's PATH. Use pkgs.jellyfin-ffmpeg for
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
      default = "funkbild";
      description = "User account the Funkbild service runs as.";
    };

    group = lib.mkOption {
      type = lib.types.str;
      default = "funkbild";
      description = "Group account the Funkbild service runs as.";
    };

    extraGroups = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = "Extra groups for the Funkbild service user.";
    };

    port = lib.mkOption {
      type = lib.types.port;
      default = 2552;
      description = "TCP port Funkbild listens on.";
    };

    publicServerUrl = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "https://funkbild.example.com";
      description = "Externally reachable HTTPS Funkbild origin. Required in production.";
    };

    trustedOrigins = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "https://funkbild.example.com" ];
      description = ''
        Additional origins whose pages may call the API from the browser. They
        may change data only on the same site as `publicServerUrl`.
      '';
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
        or set this to [ ] when clients connect to Funkbild directly.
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
        is one ffmpeg process with up to FUNKBILD_TRANSCODE_THREADS threads
        (0 means one per CPU), times FUNKBILD_TRANSCODE_CONCURRENCY, so leave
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
        transcodes slows Funkbild down instead of pushing the rest of the host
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
      description = "Open the Funkbild port in the NixOS firewall.";
    };

    stateDir = lib.mkOption {
      type = lib.types.path;
      default = "/var/lib/funkbild";
      description = ''
        Mutable Funkbild state directory. Paths below /var/lib are managed with
        systemd StateDirectory. Other paths must be created by the operator.
      '';
    };

    environment = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      example = {
        FUNKBILD_DEFAULT_STORAGE_QUOTA_BYTES = "107374182400";
      };
      description = ''
        Additional environment variables for Funkbild; see `.env.example` for
        the full list. Values here override the ones this module sets. The
        `FUNKBILD_*` admin settings (sign-in, limits, transcoding, appearance)
        are defaults: an admin can change each one in the admin UI, and a
        value saved there wins until the admin resets it.
      '';
    };

    environmentFile = lib.mkOption {
      type = lib.types.nullOr lib.types.path;
      default = null;
      example = "/run/secrets/funkbild.env";
      description = ''
        Optional systemd environment file containing secret Funkbild environment
        variables such as FUNKBILD_STEAMGRIDDB_API_KEY, DATABASE_URL,
        PGPASSWORD, FUNKBILD_OIDC_CLIENT_SECRET, and FUNKBILD_SETUP_TOKEN. The file is read by systemd
        at service start and is not copied into the Nix store.
      '';
    };

    storage = {
      fs = {
        clipsPath = lib.mkOption {
          type = lib.types.path;
          default = "${cfg.stateDir}/storage/clips";
          defaultText = lib.literalExpression ''"''${config.services.${name}.stateDir}/storage/clips"'';
          description = "Filesystem root for clip sources and derived clip media. ${storagePathNote}";
        };

        thumbnailsPath = lib.mkOption {
          type = lib.types.path;
          default = "${cfg.stateDir}/storage/thumbnails";
          defaultText = lib.literalExpression ''"''${config.services.${name}.stateDir}/storage/thumbnails"'';
          description = "Filesystem root for clip thumbnails. ${storagePathNote}";
        };

        assetsPath = lib.mkOption {
          type = lib.types.path;
          default = "${cfg.stateDir}/storage/assets";
          defaultText = lib.literalExpression ''"''${config.services.${name}.stateDir}/storage/assets"'';
          description = "Filesystem root for misc assets: user avatars/banners and admin-authored game assets. ${storagePathNote}";
        };
      };

    };

    machineLearning = {
      enable = lib.mkEnableOption ''
        a local funkbild-ml classifier (${mlUnit}.service) for upload-time game
        suggestions. It downloads the model it is asked for from Hugging
        Face, about 190 MiB for the default one, into /var/cache/${mlUnit};
        see offline to forbid that
      '';

      package = lib.mkOption {
        type = lib.types.package;
        default = cfg.package.machine-learning;
        defaultText = lib.literalExpression "config.services.${name}.package.machine-learning";
        description = "Classifier paired with the server package. Override to run a custom build.";
      };

      host = lib.mkOption {
        type = lib.types.str;
        default = "127.0.0.1";
        description = ''
          Address the local classifier listens on. It has no authentication,
          so keep it on loopback unless a Funkbild server on another host uses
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
        example = "elster-works/funkbild-game-classifier-v1@main";
        description = ''
          Model Funkbild asks the classifier for (FUNKBILD_ML_MODEL): a Hugging
          Face repository as owner/name or owner/name@revision, which the
          classifier downloads, or the plain name of a bundle placed by hand
          (see offline). Null leaves the server's built-in default,
          elster-works/funkbild-game-classifier-v1. This is a default like url: an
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
          Base URL of the funkbild-ml classifier Funkbild asks for game suggestions
          (FUNKBILD_ML_URL). Null sets no URL, which leaves the feature off
          until an admin enters one under Settings → Administration. Set
          only this, without enable, to use a classifier that runs
          elsewhere. Set FUNKBILD_ML_TIMEOUT_MS through environment.
        '';
      };
    };

    database = {
      enable = lib.mkEnableOption "a local PostgreSQL server for Funkbild" // {
        default = true;
      };

      createDB = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = "Whether to automatically create the Funkbild PostgreSQL database and role.";
      };

      name = lib.mkOption {
        type = lib.types.str;
        default = "funkbild";
        description = "PostgreSQL database name.";
      };

      user = lib.mkOption {
        type = lib.types.str;
        default = "funkbild";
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
        default = if isDatabaseLocalService then config.services.postgresql.settings.port else 5432;
        defaultText = lib.literalExpression "config.services.postgresql.settings.port for the local PostgreSQL, else 5432";
        description = ''
          Port of the PostgreSQL server. With a Unix socket directory as host it
          selects the socket, whose file name holds the port. With
          database.enable, a port set here is also the one the local PostgreSQL
          server uses. Several instances share that server, so set it in one
          place, here or in services.postgresql.settings.port.
        '';
      };
    };
  };

  config = lib.mkIf cfg.enable {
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
        message = "The effective services.${name} PUBLIC_SERVER_URL must be an HTTPS origin in production.";
      }
      {
        assertion = !hasEnv "FUNKBILD_ENV" || cfg.environment.FUNKBILD_ENV == "production";
        message = "services.${name}.environment.FUNKBILD_ENV must be production.";
      }
      {
        assertion =
          !(cfg.database.enable && cfg.database.createDB && isDatabaseUnixSocket)
          || cfg.user == cfg.database.user;
        message = "services.${name}.user must match services.${name}.database.user when creating a peer-authenticated local PostgreSQL database.";
      }
      {
        assertion =
          !mlDynamicUser
          || (!(mlAccountIsStatic mlEffectiveUser) && !(mlAccountIsStatic mlEffectiveGroup));
        message = "services.${name}.machineLearning runs ${mlUnit}.service with DynamicUser=true and an explicit User/Group that collides with a static users.users or users.groups entry.";
      }
      {
        assertion =
          !(
            mlDynamicUser
            && name == "funkbild-server"
            && (mlEffectiveUser == "funkbild-ml" || mlEffectiveGroup == "funkbild-ml")
          )
          || !(config.systemd.services ? funkbild-ml);
        message = "services.${name}.machineLearning runs ${mlUnit}.service as the dynamic funkbild-ml account, which collides with systemd.services.funkbild-ml.";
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
      settings = lib.mkMerge [
        (lib.mkIf isDatabaseUnixSocket { unix_socket_directories = cfg.database.host; })
        (lib.mkIf isDatabasePortSet { port = cfg.database.port; })
      ];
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

    # Existing directories only, and not what is in them. createStorage makes
    # the missing ones.
    systemd.tmpfiles.rules = map (
      path: "e ${path} 0750 ${cfg.user} ${cfg.group} - -"
    ) externalStoragePaths;

    systemd.services.${name} = {
      description = if name == "funkbild-server" then "Funkbild server" else "Funkbild server (${name})";
      wantedBy = [ "multi-user.target" ];
      requires = lib.optional cfg.database.enable "postgresql.target";
      # Game suggestions are optional, so the classifier is wanted, never
      # required: the server starts and keeps running without it.
      wants = [
        "network-online.target"
      ]
      ++ lib.optional cfg.database.enable "postgresql.target"
      ++ lib.optional ml.enable "${mlUnit}.service";
      after = [
        "network-online.target"
      ]
      ++ lib.optional cfg.database.enable "postgresql.target"
      ++ lib.optional ml.enable "${mlUnit}.service";
      # Never start on the empty mount point of a file system that is not up.
      unitConfig.RequiresMountsFor = lib.unique ([ cfg.stateDir ] ++ fsStoragePaths);

      environment = {
        DATABASE_URL = databaseUrl;
        PORT = toString cfg.port;
        TRUSTED_ORIGINS = lib.concatStringsSep "," ([ publicServerUrlForService ] ++ cfg.trustedOrigins);
        FUNKBILD_TRUSTED_PROXIES = lib.concatStringsSep "," cfg.trustedProxies;
        FUNKBILD_STORAGE_FS_CLIPS_PATH = toString cfg.storage.fs.clipsPath;
        FUNKBILD_STORAGE_FS_THUMBNAILS_PATH = toString cfg.storage.fs.thumbnailsPath;
        FUNKBILD_STORAGE_FS_ASSETS_PATH = toString cfg.storage.fs.assetsPath;
        PGHOST = cfg.database.host;
        PGPORT = databasePort;
        PGUSER = cfg.database.user;
        PGDATABASE = cfg.database.name;
      }
      // lib.optionalAttrs (ml.url != null) {
        FUNKBILD_ML_URL = ml.url;
      }
      // lib.optionalAttrs (ml.model != null) {
        FUNKBILD_ML_MODEL = ml.model;
      }
      // cfg.environment;

      serviceConfig = {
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
      // lib.optionalAttrs (externalStoragePaths != [ ]) {
        ExecStartPre = [ "+${createStorage}" ];
      }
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

    systemd.services.${mlUnit} = lib.mkIf ml.enable {
      description =
        if name == "funkbild-server" then "Funkbild game classifier" else "Funkbild game classifier (${name})";
      wantedBy = [ "multi-user.target" ];
      after = [ "network.target" ];

      environment = {
        MACHINE_LEARNING_WORKERS = "1";
        MACHINE_LEARNING_WORKER_TIMEOUT = "120";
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
        # OpenVINO provider, which funkbild-ml prefers and which JIT-compiles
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
      # The default instance's server runs as `funkbild` rather than `funkbild-server`,
      # so pair it with a dynamic `funkbild-ml` account instead of `funkbild-server-ml`.
      # Named instances (lib.nixosModule) omit User/Group so systemd keeps
      # deriving distinct dynamic accounts from `<name>-ml` and hashing names
      # longer than 31 characters.
      // lib.optionalAttrs (name == "funkbild-server") {
        User = "funkbild-ml";
        Group = "funkbild-ml";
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
