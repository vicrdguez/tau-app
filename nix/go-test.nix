{
  pkgs,
  go,
  assets,
}:
pkgs.writeShellApplication {
  name = "go-test";
  runtimeInputs = [
    go
    pkgs.git
    pkgs.findutils
  ];
  text = ''
    cd "$(git rev-parse --show-toplevel)"
    export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly CGO_ENABLED=0
    export TAU_ASSETS="''${TAU_ASSETS:-${assets}}"

    unformatted=$(git ls-files --cached --others --exclude-standard -z -- '*.go' | xargs -0 -r gofmt -l)
    if [ -n "$unformatted" ]; then
      printf 'Run gofmt on:\n%s\n' "$unformatted" >&2
      exit 1
    fi

    go vet ./...
    exec go test ./...
  '';
}
