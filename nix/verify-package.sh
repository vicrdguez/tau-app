#!/usr/bin/env bash
# Run from the full candidate checkout on a Mac with a desktop session.
set -euo pipefail
for system in aarch64-darwin x86_64-linux aarch64-linux; do
  out=$(nix eval --raw ".#packages.$system.default.outPath")
  test "$(nix eval --raw ".#apps.$system.default.program")" = "$out/bin/tau"
  for output in "packages.$system.assets.drvPath" "checks.$system.test.drvPath" \
    "devShells.$system.default.drvPath" "formatter.$system.drvPath"; do
    value=$(nix eval --raw ".#$output")
    printf '%s: %s\n' "$output" "$value"
  done
  for app in demo dev test e2e; do
    program=$(nix eval --raw ".#apps.$system.$app.program")
    printf '%s: %s\n' "$app" "$program"
  done
done

system=$(nix eval --impure --raw --expr builtins.currentSystem)
nix build --no-link . .#app ".#checks.$system.test"
release=$(nix path-info .)/bin/tau
app="$(nix path-info .#app)/Applications/tau.app/Contents"
exe="$app/MacOS/tau"
test -x "$release"
test -x "$exe"
cmp "$release" "$exe"
printf 'Bundle executable matches %s byte for byte\n' "$release"
plutil -lint "$app/Info.plist"
plist() { plutil -extract "$1" raw -o - "$app/Info.plist"; }
test "$(plist CFBundleIdentifier)" = dev.tau.app
test "$(plist CFBundleName)" = tau
test "$(plist CFBundleDisplayName)" = tau
test "$(plist CFBundleExecutable)" = tau
test "$(plist CFBundlePackageType)" = APPL
icon="$app/Resources/$(plist CFBundleIconFile)"
file "$icon" | grep 'PNG image'
cmp brand/png/tau-icon-coral-1024.png "$icon"
/usr/bin/file "$exe" | grep 'Mach-O.*executable arm64'

info=$(nix develop --command go version -m "$exe")
printf '%s\n' "$info"
grep -F 'go1.27.3' <<< "$info"
grep -Fx $'\tpath\ttau/cmd/tau' <<< "$info"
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
ldflags=$(nix eval --raw ".#packages.$system.default.ldflags" --apply 'builtins.concatStringsSep "\n"')
for flag in -s -w -X=github.com/egoist/mygo.production=1 "-X=main.assetsDir=$assets"; do
  grep -Fx -- "$flag" <<< "$ldflags"
done
for font in IosevkaAile-{Light,Regular,Italic,SemiBold,SemiBoldItalic,Bold,BoldItalic} Iosevka-{Regular,Italic,Medium,SemiBold,Bold}; do
  test -s "$assets/fonts/$font.ttf"
done
test -s "$assets/icons/home.svg"
nix-store --query --references "$(dirname "$(dirname "$release")")" | grep -Fx "$assets"

# Exercise the real bundle outside the worktree, without TAU_ASSETS or the
# user's profile, token directory or Keychain. Demo must not write even here.
state=$(mktemp -d /tmp/tau-package.XXXXXX)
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
test ! -e "$HOME/.config/tau"
printf 'Bundled --demo stayed running outside the checkout and left no profile or token files\n'
