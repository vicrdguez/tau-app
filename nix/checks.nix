{
  pkgs,
  go,
  assets,
  release,
  root,
}:
{
  package = release.package;
  test =
    pkgs.runCommand "tau-test"
      {
        nativeBuildInputs = [ go ];
        src = pkgs.lib.fileset.toSource {
          inherit root;
          fileset = pkgs.lib.fileset.unions [
            release.sourceFiles
            (root + /mobile)
            (root + /design/failure-catalogue.md)
            (root + /design/tools/keymap-mutants.toml)
          ];
        };
        TAU_ASSETS = assets;
        GOENV = "off";
        GOWORK = "off";
        GOTOOLCHAIN = "local";
        GOFLAGS = "-mod=vendor";
        GOPROXY = "off";
        GOSUMDB = "off";
        CGO_ENABLED = "0";
      }
      ''
        export GOCACHE="$TMPDIR/go-cache" GOPATH="$TMPDIR/go"
        cp -R "$src" source
        chmod u+w source
        cd source
        ln -s ${release.package.goModules} vendor
        go vet ./...
        go test ./...
        touch "$out"
      '';
  nixfmt =
    pkgs.runCommand "tau-nixfmt"
      {
        nativeBuildInputs = [ pkgs.nixfmt ];
        src = pkgs.lib.fileset.toSource {
          inherit root;
          fileset = pkgs.lib.fileset.unions [
            (root + /flake.nix)
            (root + /nix)
          ];
        };
      }
      ''
        cd "$src"
        nixfmt --check flake.nix nix/*.nix
        touch "$out"
      '';
}
// pkgs.lib.optionalAttrs pkgs.stdenv.isDarwin {
  app = release.bundle;
}
