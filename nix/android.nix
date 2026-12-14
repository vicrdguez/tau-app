{
  nixpkgs,
  pkgs,
  go,
  release,
  root,
}:
let
  androidPkgs = import nixpkgs {
    inherit (pkgs.stdenv.hostPlatform) system;
    config = {
      android_sdk.accept_license = true;
      allowUnfree = true;
    };
  };
  sdk = androidPkgs.androidenv.composeAndroidPackages {
    platformVersions = [ "36" ];
    buildToolsVersions = [ "35.0.0" ];
    includeNDK = true;
    ndkVersion = "28.2.13676358";
    toolsVersion = null;
    includeCmake = false;
    includeEmulator = false;
    includeSystemImages = false;
  };
  androidHome = "${sdk.androidsdk}/libexec/android-sdk";
  packages = [
    go
    pkgs.git
    pkgs.jdk21
    sdk.androidsdk
  ];
  env = {
    ANDROID_HOME = androidHome;
    ANDROID_NDK_HOME = "${androidHome}/ndk/${sdk.ndk-bundle.version}";
    JAVA_HOME = pkgs.jdk21.home;
  };
in
{
  shell = pkgs.mkShell (env // { inherit packages; });
  apk =
    pkgs.runCommand "tau-phone.apk"
      (
        env
        // {
          nativeBuildInputs = packages;
          src = pkgs.lib.fileset.toSource {
            inherit root;
            fileset = pkgs.lib.fileset.unions [
              release.sourceFiles
              (pkgs.lib.fileset.difference (root + /mobile) (root + /mobile/README.md))
              (root + /brand/png/tau-icon-coral-512.png)
            ];
          };
          GOFLAGS = "-mod=vendor";
          GOPROXY = "off";
        }
      )
      ''
        export HOME="$TMPDIR/home"
        mkdir -p "$HOME"
        export JAVA_TOOL_OPTIONS="-Duser.home=$HOME -Dorg.gradle.daemon=false"
        cp -R "$src" source
        chmod u+w source source/mobile
        ln -s ${release.package.goModules} source/vendor
        cd source/mobile
        go tool mygo build -platform android
        cp dist/android/*.apk "$out"
      '';
}
