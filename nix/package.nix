{
  pkgs,
  go,
  assets,
  root,
}:
let
  inherit (pkgs) lib;
  version = "0.1.0";
  rootTests = lib.mapAttrsToList (name: _: root + "/${name}") (
    lib.filterAttrs (name: type: type == "regular" && lib.hasSuffix "_test.go" name) (
      builtins.readDir root
    )
  );
  sourceFiles = lib.fileset.unions (
    [
      (root + /go.mod)
      (root + /go.sum)
      (root + /cmd/tau)
      (root + /internal)
      (root + /e2e)
      (root + /design/embed.go)
      (root + /design/keymap.toml)
      (root + /design/tokens.json)
      (root + /design/fixture.json)
      (root + /design/brand)
    ]
    ++ rootTests
  );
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
    pname = "tau";
    inherit version;
    src = lib.fileset.toSource {
      inherit root;
      fileset = sourceFiles;
    };
    vendorHash = "sha256-LPaa/X6Q9QHkY4SGFOgkW1qG+YEOV2gYLJh6P4qFIS8=";
    subPackages = [ "cmd/tau" ];
    env.CGO_ENABLED = "0";
    tags = [ "mygo_noinspector" ];
    # buildGoModule adds -trimpath.
    ldflags = [
      "-s"
      "-w"
      "-X=github.com/egoist/mygo.production=1"
      "-X=main.assetsDir=${assets}"
      "-X=tau/internal/app.nixVersion=${version}"
    ];
    doCheck = false; # The untagged suite runs in checks.test.
    nativeBuildInputs = lib.optionals pkgs.stdenv.isLinux [ pkgs.makeWrapper ];
    postFixup = lib.optionalString pkgs.stdenv.isLinux ''
      wrapProgram "$out/bin/tau" --prefix LD_LIBRARY_PATH : ${lib.makeLibraryPath runtimeLibraries}
    '';
    meta.mainProgram = "tau";
  };
  bundle = pkgs.runCommand "tau-app" { } ''
    app="$out/Applications/tau.app/Contents"
    mkdir -p "$app/MacOS" "$app/Resources"
    cp ${package}/bin/tau "$app/MacOS/tau"
    cp ${root + /brand/png/tau-icon-coral-1024.png} "$app/Resources/tau.png"
    cp ${./Info.plist} "$app/Info.plist"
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
