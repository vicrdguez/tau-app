{
  pkgs,
  go,
  assets,
  release,
  tau,
}:
let
  inherit (pkgs) lib;
  libraryPath = lib.makeLibraryPath release.runtimeLibraries;
  desktopEnv = ''
    export TAU_ASSETS="''${TAU_ASSETS:-${assets}}"
    ${lib.optionalString pkgs.stdenv.isLinux ''
      export LD_LIBRARY_PATH="${libraryPath}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
    ''}
  '';
  mkCommand =
    name: extraInputs: text:
    pkgs.writeShellApplication {
      inherit name;
      runtimeInputs = [ go ] ++ extraInputs;
      text = ''
        while [ ! -f flake.nix ] || [ ! -f go.mod ]; do
          if [ "$PWD" = / ]; then
            printf '%s\n' 'Run this command inside the tau checkout.' >&2
            exit 1
          fi
          cd ..
        done
        export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly CGO_ENABLED=0
        ${desktopEnv}
        ${text}
      '';
    };
in
{
  shell = pkgs.mkShell (
    {
      packages = [
        go
        pkgs.gopls
        pkgs.git
        pkgs.nixfmt
      ];
      TAU_ASSETS = assets;
    }
    // lib.optionalAttrs pkgs.stdenv.isLinux {
      LD_LIBRARY_PATH = libraryPath;
    }
  );

  apps = {
    demo = pkgs.writeShellScriptBin "demo" ''
      exec ${release.package}/bin/tau --demo "$@"
    '';
    dev = mkCommand "dev" [ ] ''
      exec go run ./cmd/tau "$@"
    '';
    test = mkCommand "test" [ ] ''
      unformatted=$(gofmt -l ./*.go cmd internal mobile e2e design/embed.go)
      if [ -n "$unformatted" ]; then
        printf 'Run gofmt on:\n%s\n' "$unformatted" >&2
        exit 1
      fi
      go vet ./...
      exec go test ./... "$@"
    '';
    e2e =
      mkCommand "e2e"
        [
          pkgs.bash
          pkgs.coreutils
          pkgs.curl
          pkgs.gnugrep
          pkgs.gnused
        ]
        ''
          export TAU_BIN=${tau.tau}/bin/tau
          export TAU_FAUX=1
          export TAU_EXTENSIONS="w1=${tau.extension-w1} w2=${tau.extension-w2} keel=${tau.extension-keel}"
          exec go test -count=1 -tags e2e ./e2e "$@"
        '';
  };
}
