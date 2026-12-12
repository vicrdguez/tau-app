#!/usr/bin/env bash
# Run from the full candidate checkout on a Mac with a desktop session.
# BASELINE_FLAKE can be a local path or git+file:///repo?rev=<sha>.
set -euo pipefail
base_ref=${1:?usage: bash nix/verify-go-package.sh BASELINE_FLAKE}
for system in aarch64-darwin x86_64-linux aarch64-linux; do
  for unchanged in default assets; do
    output="packages.$system.$unchanged.drvPath"
    test "$(nix eval --raw ".#$output")" = "$(nix eval --raw "$base_ref#$output")"
    printf '%s unchanged\n' "$output"
  done
  nix eval --raw ".#packages.$system.app-go.drvPath"
  nix eval --raw ".#checks.$system.go.drvPath"
  for app in go-demo go-dev go-test go-e2e build-report; do
    nix eval --raw ".#apps.$system.$app.program"
  done
  nix eval --raw ".#devShells.$system.default.drvPath"
  printf '\n'
done
# Rust's bundle derivation interpolates the whole flake root to get its icon.
# It is expected to change when Go files change; the Rust executable above isn't.

system=$(nix eval --impure --raw --expr builtins.currentSystem)
nix build --no-link .#app-go .#bundle-go ".#checks.$system.go"
nix run .#build-report -- --lines
release=$(nix path-info .#app-go)/bin/tau-go
app="$(nix path-info .#bundle-go)/Applications/tau Go.app/Contents"
exe="$app/MacOS/tau-go"
test -x "$release"
test -x "$exe"
cmp "$release" "$exe"
printf 'Bundle executable matches %s byte for byte\n' "$release"
plutil -lint "$app/Info.plist"
plist() { plutil -extract "$1" raw -o - "$app/Info.plist"; }
test "$(plist CFBundleIdentifier)" = dev.tau.app.go
test "$(plist CFBundleExecutable)" = tau-go
test "$(plist CFBundlePackageType)" = APPL
icon="$app/Resources/$(plist CFBundleIconFile)"
file "$icon" | grep 'PNG image'
cmp brand/png/tau-icon-coral-1024.png "$icon"
file "$exe" | grep 'Mach-O.*executable arm64'

info=$(nix develop --command go version -m "$exe")
printf '%s\n' "$info"
grep -F 'go1.27.3' <<< "$info"
grep -Fx $'\tpath\ttau/go/cmd/tau-go' <<< "$info"
grep -F 'github.com/egoist/mygo' <<< "$info"
grep -Fx $'\tbuild\tCGO_ENABLED=0' <<< "$info"
grep -Fx $'\tbuild\t-tags=mygo_noinspector' <<< "$info"
grep -Fx $'\tbuild\t-trimpath=true' <<< "$info"
if LC_ALL=C grep -aqF 'github.com/egoist/mygo/plugins/automation' "$exe"; then
  printf 'E2E automation linked into release: %s\n' "$exe" >&2
  exit 1
fi
assets=$(nix path-info .#assets)
# Go omits the linker flags from the binary's build info under -trimpath.
ldflags=$(nix eval --raw .#app-go.ldflags --apply 'builtins.concatStringsSep "\n"')
for flag in -s -w -X=github.com/egoist/mygo.production=1 "-X=main.assetsDir=$assets"; do
  grep -Fx -- "$flag" <<< "$ldflags"
done
for font in IosevkaEtoile-{Regular,Italic,SemiBold,SemiBoldItalic,Bold,BoldItalic} Iosevka-{Regular,Italic,Medium,SemiBold,Bold}; do
  test -s "$assets/fonts/$font.ttf"
done
test -s "$assets/icons/home.svg"
nix-store --query --references "$(dirname "$(dirname "$release")")" | grep -Fx "$assets"

# Exercise the real bundle outside the worktree, without TAU_ASSETS or the
# user's profile, token directory or Keychain. Demo must not write even here.
state=$(mktemp -d /tmp/tau-go-package.XXXXXX)
cleanup() {
  if [ -n "${pid:-}" ]; then kill "$pid" 2>/dev/null || :; wait "$pid" 2>/dev/null || :; fi
  rm -rf "$state"
}
trap cleanup EXIT
cd "$state"
mkdir home
unset TAU_ASSETS
export HOME="$state/home" TAU_CLIENT_DIR="$state/client" TAU_TOKEN_DIR="$state/tokens"
"$exe" --demo >demo.log 2>&1 &
pid=$!
sleep 3
if ! kill -0 "$pid"; then
  cat demo.log >&2
  exit 1
fi
kill "$pid"
wait "$pid" 2>/dev/null || :
pid=
test ! -e "$TAU_CLIENT_DIR"
test ! -e "$TAU_TOKEN_DIR"
test ! -e "$HOME/.config/tau-go"
printf 'Bundled --demo stayed running outside the checkout and left no profile or token files\n'
