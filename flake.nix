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
      alloy-web = pkgs.callPackage ./nix/web-package.nix { };
      # The Go server (server/) serving the web app.
      # `.override { webDist = null; }` serves the API only.
      alloy-server = pkgs.callPackage ./nix/server-package.nix { webDist = alloy-web; };
      # The game classifier service (machine-learning) the server
      # calls once it has a classifier URL (ALLOY_ML_URL or the admin setting).
      alloy-ml = pkgs.callPackage ./nix/ml-package.nix { };
      dockerImage = pkgs.dockerTools.buildLayeredImage {
        name = "alloy";
        tag = alloy-server.version;
        # Go reads the system CA store for outbound HTTPS (SteamGridDB, OIDC,
        # webhooks).
        contents = [
          alloy-server
          pkgs.cacert
        ];
        # os.TempDir() is /tmp, which the image would otherwise lack.
        extraCommands = "mkdir -m 1777 tmp";
        config = {
          Cmd = [ "${pkgs.lib.getExe alloy-server}" ];
          ExposedPorts."2552/tcp" = { };
          # Uploads live under /data, a volume, so that they outlive the
          # container. Without these the server writes below its working
          # directory, the image's root.
          Env = [
            "ALLOY_STORAGE_FS_CLIPS_PATH=/data/clips"
            "ALLOY_STORAGE_FS_THUMBNAILS_PATH=/data/thumbnails"
            "ALLOY_STORAGE_FS_ASSETS_PATH=/data/assets"
          ];
          Volumes."/data" = { };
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
      # `alloy` and `alloy-server` are one package: existing configurations
      # use either name.
      packages.${system} = {
        default = alloy-server;
        alloy = alloy-server;
        inherit
          alloy-ml
          alloy-server
          alloy-web
          dockerImage
          ;
      };

      checks.${system} = {
        inherit alloy-ml alloy-server alloy-web;
        alloy-server-tests = pkgs.callPackage ./nix/server-tests.nix { inherit alloy-server; };
        nixos-module-eval = moduleTests.eval;
        nixos-module-vm = moduleTests.vm;
      };

      devShells.${system}.default = pkgs.callPackage ./nix/dev-shell.nix { };

      nixosModules.default = import ./nix/module.nix { inherit self; };

      # The module under another name, for a second instance on one host:
      # options at services.<name>, the unit <name>.service.
      lib.nixosModule = { name }: import ./nix/module.nix { inherit self name; };
    };
}
