{
  pkgs,
  go,
  assets,
  root,
}:
let
  inherit (pkgs) lib;
  sourceFiles = lib.fileset.unions [
    (root + /go.mod)
    (root + /go.sum)
    (root + /go)
    (root + /design/embed.go)
    (root + /design/keymap.toml)
    (root + /design/tokens.json)
    (root + /design/fixture.json)
    (root + /design/brand)
  ];
  # mygo's Linux desktop backend opens these libraries by SONAME via purego.
  runtimeLibraries = lib.optionals pkgs.stdenv.isLinux [
    pkgs.glib
    pkgs.gtk4
    pkgs.cairo
    pkgs.gdk-pixbuf
    pkgs.pango
    pkgs.libx11
    pkgs.libsecret
    pkgs.vulkan-loader
  ];
  package = (pkgs.buildGoModule.override { inherit go; }) {
    pname = "tau-go";
    version = "0.1.0";
    src = lib.fileset.toSource {
      inherit root;
      fileset = sourceFiles;
    };
    vendorHash = "sha256-LPaa/X6Q9QHkY4SGFOgkW1qG+YEOV2gYLJh6P4qFIS8=";
    subPackages = [ "go/cmd/tau-go" ];
    env.CGO_ENABLED = "0";
    tags = [ "mygo_noinspector" ];
    # buildGoModule adds -trimpath.
    ldflags = [
      "-s"
      "-w"
      "-X=github.com/egoist/mygo.production=1"
      "-X=main.assetsDir=${assets}"
    ];
    doCheck = false; # The untagged module-wide suite runs in checks.go.
    nativeBuildInputs = lib.optionals pkgs.stdenv.isLinux [ pkgs.makeWrapper ];
    postFixup = lib.optionalString pkgs.stdenv.isLinux ''
      wrapProgram "$out/bin/tau-go" --prefix LD_LIBRARY_PATH : ${lib.makeLibraryPath runtimeLibraries}
    '';
    meta.mainProgram = "tau-go";
  };
  bundle = pkgs.runCommand "tau-go-bundle" { } ''
    app="$out/Applications/tau Go.app/Contents"
    mkdir -p "$app/MacOS" "$app/Resources"
    cp ${package}/bin/tau-go "$app/MacOS/tau-go"
    cp ${root + /brand/png/tau-icon-coral-1024.png} "$app/Resources/tau.png"
    cp ${./GoInfo.plist} "$app/Info.plist"
  '';
in
{
  inherit
    bundle
    package
    runtimeLibraries
    sourceFiles
    ;
}
