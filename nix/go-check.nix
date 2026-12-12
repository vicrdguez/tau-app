{
  pkgs,
  go,
  root,
  assets,
  goRelease,
}:
pkgs.runCommand "tau-go-check"
  {
    nativeBuildInputs = [ go ];
    src = pkgs.lib.fileset.toSource {
      inherit root;
      fileset = pkgs.lib.fileset.unions [
        goRelease.sourceFiles
        (root + /design/failure-catalogue.md)
        (root + /design/tools/keymap-mutants.toml)
        (root + /tools/build-report)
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
    ln -s ${goRelease.package.goModules} vendor
    go vet ./...
    go test ./...
    touch "$out"
  ''
