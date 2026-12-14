{
  nixpkgs,
  pkgs,
  go,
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
in
pkgs.mkShell {
  packages = [
    go
    pkgs.git
    pkgs.jdk21
    sdk.androidsdk
  ];
  ANDROID_HOME = androidHome;
  ANDROID_NDK_HOME = "${androidHome}/ndk/${sdk.ndk-bundle.version}";
  JAVA_HOME = pkgs.jdk21.home;
}
