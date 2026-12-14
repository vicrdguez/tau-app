{
  description = "tau: the native desktop client of a tau server";

  inputs = {
    nixpkgs.url = "https://flakehub.com/f/NixOS/nixpkgs/0";
    # The server used by the end-to-end tests.
    tau.url = "github:vicrdguez/tau/trunk";
  };

  outputs =
    { nixpkgs, tau, ... }:
    let
      inherit (nixpkgs) lib;
      root = ./.;
      supportedSystems = [
        "aarch64-darwin"
        "x86_64-linux"
        "aarch64-linux"
      ];
      perSystem = lib.genAttrs supportedSystems (
        system:
        let
          pkgs = import nixpkgs { inherit system; };
          assets = import ./nix/assets.nix { inherit pkgs root; };
          go = import ./nix/go-toolchain.nix { inherit pkgs; };
          release = import ./nix/package.nix {
            inherit
              pkgs
              go
              assets
              root
              ;
          };
          commands = import ./nix/commands.nix {
            inherit
              pkgs
              go
              assets
              release
              ;
            tau = tau.packages.${system};
          };
        in
        {
          android = import ./nix/android.nix {
            inherit
              nixpkgs
              pkgs
              go
              release
              root
              ;
          };
          inherit
            pkgs
            go
            assets
            release
            commands
            ;
        }
      );
      app = program: {
        type = "app";
        inherit program;
      };
    in
    {
      apps = lib.mapAttrs (
        _: s:
        lib.mapAttrs (name: command: app "${command}/bin/${name}") s.commands.apps
        // {
          default = app "${s.release.package}/bin/tau";
        }
      ) perSystem;
      devShells = lib.mapAttrs (
        system: s:
        {
          default = s.commands.shell;
        }
        // lib.optionalAttrs (system == "aarch64-darwin") {
          android = s.android.shell;
        }
      ) perSystem;
      packages = lib.mapAttrs (
        _: s:
        {
          inherit (s) assets;
          default = s.release.package;
        }
        // lib.optionalAttrs s.pkgs.stdenv.isDarwin {
          app = s.release.bundle;
          inherit (s.android) apk;
        }
      ) perSystem;
      checks = lib.mapAttrs (
        _: s:
        import ./nix/checks.nix {
          inherit (s)
            pkgs
            go
            assets
            release
            ;
          inherit root;
        }
      ) perSystem;
      formatter = lib.mapAttrs (_: s: s.pkgs.nixfmt) perSystem;
    };
}
