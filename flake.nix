{
  description = "Open-source and self-hostable alternative to Medal.tv";

  nixConfig = {
    extra-substituters = [ "https://cache.zekurio.me/zekurio" ];
    extra-trusted-public-keys = [
      "zekurio:G+JTWo2guoIkJkulhc/yIuW5iP2HSihgqxYWofoTISg="
    ];
  };

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs =
    {
      self,
      nixpkgs,
      ...
    }:
    let
      system = "x86_64-linux";
      pkgs = import nixpkgs { inherit system; };
      # The SolidJS web app (web/), which speaks the server's /api/v1.
      funkbild-web = pkgs.callPackage ./nix/web-package.nix { };
      # The Go server (server/) serving the web app.
      # `.override { webDist = null; }` serves the API only.
      funkbild-server = pkgs.callPackage ./nix/server-package.nix {
        webDist = funkbild-web;
        machine-learning = funkbild-ml;
      };
      # The game classifier service (machine-learning) the server
      # calls once it has a classifier URL (FUNKBILD_ML_URL or the admin setting).
      funkbild-ml = pkgs.callPackage ./nix/ml-package.nix { };
      # The commit an image is built from; a tree with uncommitted changes has
      # none.
      imageLabels = {
        "org.opencontainers.image.source" = "https://github.com/elster-works/funkbild";
        "org.opencontainers.image.licenses" = "MIT";
      }
      // pkgs.lib.optionalAttrs (self ? rev) {
        "org.opencontainers.image.revision" = self.rev;
      };
      dockerImage = pkgs.dockerTools.buildLayeredImage {
        name = "funkbild";
        tag = funkbild-server.version;
        # Go reads the system CA store for outbound HTTPS (SteamGridDB, OIDC,
        # webhooks).
        contents = [
          pkgs.cacert
        ];
        # os.TempDir() is /tmp, which the image would otherwise lack.
        extraCommands = "mkdir -m 1777 tmp";
        config = {
          Cmd = [ "${pkgs.lib.getExe funkbild-server}" ];
          ExposedPorts."2552/tcp" = { };
          # Uploads live under /data, a volume, so that they outlive the
          # container. Without these the server writes below its working
          # directory, the image's root.
          Env = [
            "FUNKBILD_STORAGE_FS_CLIPS_PATH=/data/clips"
            "FUNKBILD_STORAGE_FS_THUMBNAILS_PATH=/data/thumbnails"
            "FUNKBILD_STORAGE_FS_ASSETS_PATH=/data/assets"
          ];
          Volumes."/data" = { };
          Labels = imageLabels;
        };
      };
      mlDockerImage = pkgs.dockerTools.buildLayeredImage {
        name = "funkbild-ml";
        # Follow the server release version so both container images share
        # matching X.Y.Z release tags.
        tag = funkbild-server.version;
        contents = [
          # Outbound HTTPS to Hugging Face (httpx and Xet's rustls store).
          pkgs.cacert
          # glibc DNS resolution (/etc/nsswitch.conf) and UID 10001 user
          # lookup for Python and runtime libraries.
          (pkgs.dockerTools.fakeNss.override {
            extraPasswdLines = [
              "funkbild:x:10001:10001:funkbild:/cache:/sbin/nologin"
            ];
            extraGroupLines = [
              "funkbild:x:10001:"
            ];
          })
        ];
        fakeRootCommands = ''
          mkdir -m 1777 ./tmp
          mkdir -m 0755 ./cache
          chown 10001:10001 ./cache
        '';
        config = {
          Cmd = [ "${pkgs.lib.getExe funkbild-ml}" ];
          User = "10001:10001";
          WorkingDir = "/cache";
          ExposedPorts."3003/tcp" = { };
          Env = [
            "PYTHONUNBUFFERED=1"
            "HOME=/cache"
            "SSL_CERT_FILE=/etc/ssl/certs/ca-bundle.crt"
            "MACHINE_LEARNING_HOST=0.0.0.0"
            "MACHINE_LEARNING_PORT=3003"
            "MACHINE_LEARNING_CACHE_FOLDER=/cache"
            "HF_HOME=/cache/huggingface"
          ];
          Volumes."/cache" = { };
          Labels = imageLabels;
          Healthcheck = {
            Test = [
              "CMD"
              "${pkgs.python3.interpreter}"
              "-c"
              "import os, urllib.request; port = os.environ.get('MACHINE_LEARNING_PORT', '3003'); urllib.request.urlopen(f'http://127.0.0.1:{port}/ping', timeout=3)"
            ];
            Interval = 30000000000;
            Timeout = 5000000000;
            StartPeriod = 10000000000;
            Retries = 3;
          };
        };
      };
      moduleTests = import ./nix/module-test.nix {
        inherit
          nixpkgs
          pkgs
          self
          system
          ;
      };
    in
    {
      packages.${system} = {
        default = funkbild-server;
        funkbild = funkbild-server;
        inherit
          funkbild-ml
          funkbild-web
          dockerImage
          mlDockerImage
          ;
      };

      checks.${system} = {
        inherit funkbild-ml funkbild-server funkbild-web;
        funkbild-server-tests = pkgs.callPackage ./nix/server-tests.nix { inherit funkbild-server; };
        nixos-module-eval = moduleTests.eval;
        nixos-module-vm = moduleTests.vm;
      };

      # Packages and the module are Linux-only; development also works on Apple
      # silicon. nixpkgs no longer supports x86_64-darwin.
      devShells =
        nixpkgs.lib.genAttrs
          [
            system
            "aarch64-darwin"
          ]
          (devSystem: {
            default = nixpkgs.legacyPackages.${devSystem}.callPackage ./nix/dev-shell.nix { };
          });

      nixosModules.default = import ./nix/module.nix { inherit self; };

      # The module under another name, for a second instance on one host:
      # options at services.<name>, the unit <name>.service.
      lib.nixosModule = { name }: import ./nix/module.nix { inherit self name; };
    };
}
