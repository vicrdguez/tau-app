{
  pkgs,
  go,
  toolchain,
  assets,
  goRelease,
  tau,
}:
let
  inherit (pkgs) lib;
  desktopEnv = ''
    export TAU_ASSETS="''${TAU_ASSETS:-${assets}}"
    ${lib.optionalString pkgs.stdenv.isLinux ''
      export LD_LIBRARY_PATH="${lib.makeLibraryPath goRelease.runtimeLibraries}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
    ''}
  '';
  enterRoot = ''
    while [ ! -f flake.nix ] || [ ! -f go.mod ]; do
      if [ "$PWD" = / ]; then
        printf '%s\n' 'Run this command inside the tau-app repository.' >&2
        exit 1
      fi
      cd ..
    done
  '';
  mkCommand =
    name: extraInputs: text:
    pkgs.writeShellApplication {
      inherit name;
      runtimeInputs = [ go ] ++ extraInputs;
      text = ''
        ${enterRoot}
        export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly CGO_ENABLED=0
        ${text}
      '';
    };
in
{
  go-demo = pkgs.writeShellScriptBin "go-demo" ''
    exec ${goRelease.package}/bin/tau-go --demo "$@"
  '';
  go-dev = mkCommand "go-dev" [ ] ''
    ${desktopEnv}
    exec go run ./go/cmd/tau-go "$@"
  '';
  go-e2e =
    mkCommand "go-e2e"
      [
        pkgs.bash
        pkgs.coreutils
        pkgs.curl
        pkgs.gnugrep
        pkgs.gnused
      ]
      ''
        ${desktopEnv}
        # TestMain invokes tools/e2e/run-server.sh (and its sibling tau-faux.mjs)
        # from the checkout and owns the temp server and window.
        export TAU_BIN=${tau.tau}/bin/tau
        export TAU_FAUX=1
        export TAU_EXTENSIONS="w1=${tau.extension-w1} w2=${tau.extension-w2}"
        exec go test -count=1 -tags e2e ./go/e2e "$@"
      '';
  build-report =
    mkCommand "build-report"
      [
        toolchain
        pkgs.git
        pkgs.nix
        pkgs.stdenv.cc
      ]
      ''
        ${lib.optionalString pkgs.stdenv.isDarwin ''
          export SDKROOT=${pkgs.apple-sdk.sdkroot}
          export DEVELOPER_DIR=${pkgs.apple-sdk}
          export LIBRARY_PATH="${pkgs.libiconv}/lib''${LIBRARY_PATH:+:$LIBRARY_PATH}"
        ''}
        exec go run ./tools/build-report "$@"
      '';
}
