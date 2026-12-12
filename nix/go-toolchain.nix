{ pkgs }:
pkgs.go_1_27.overrideAttrs (
  final: _: {
    version = "1.27.3";
    src = pkgs.fetchurl {
      url = "https://go.dev/dl/go${final.version}.src.tar.gz";
      hash = "sha256-bndJA1zzYPBrJXXRYup535/ajvZxiJ5cN1+OUHd/Jrs=";
    };
  }
)
