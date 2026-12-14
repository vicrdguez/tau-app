#!/usr/bin/env bash
set +x
set -euo pipefail
# Only apksigner needs the passwords; no Go/Gradle subprocess gets any secret.
export -n ANDROID_KEYSTORE ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD
umask 077

scripts=$(dirname "${BASH_SOURCE[0]}")
source "$scripts/common.sh"

[[ $# -eq 3 && -n $3 ]] || die 'usage: build.sh VERSION VERSION_CODE OUT'
[[ -f flake.nix && -f go.mod && -f mobile/mygo.json ]] || die 'run from the repository root'
version=$1 code=$2 out=$3
[[ $out = /* ]] || out="$PWD/$out"
check_version "$version" "$code"
for var in ANDROID_KEYSTORE ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD ANDROID_KEY_ALIAS; do
    [[ -n ${!var:-} ]] || die "missing $var"
done
read_signer
android_tools

# Allow absent and empty output directories, but never reuse stale artifacts.
if [[ -e $out ]]; then
    [[ -d $out ]] || die 'OUT must be a directory'
    shopt -s dotglob nullglob
    entries=("$out"/*)
    shopt -u dotglob nullglob
    [[ ${#entries[@]} -eq 0 ]] || die 'output directory must be empty'
fi

# Independent of TMPDIR: neither the checkout nor any runner cache gets the key.
work=$(mktemp -d /tmp/tau-android-release.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
keystore="$work/keystore"
if ! printf '%s' "$ANDROID_KEYSTORE" | base64 -d >"$keystore" 2>/dev/null || [[ ! -s $keystore ]]; then
    die 'invalid ANDROID_KEYSTORE (expected a base64-encoded keystore)'
fi
unset ANDROID_KEYSTORE

# MyGo writes .mygo and dist next to its config. Build tracked working-tree
# files in scratch so the checked-in config, local builds and Nix APK stay intact.
mkdir "$work/source"
git ls-files -z | tar -cf - --null -T - | tar -xf - -C "$work/source"
(
    cd "$work/source/mobile"
    plutil -replace version -string "$version" mygo.json
    plutil -replace android.versionCode -integer "$code" mygo.json
    printf 'Building the intermediate APK with MyGo; its debug signature is not distributed.\n'
    GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly \
        MYGO_LDFLAGS="-X main.releaseVersion=$version -X main.releaseCode=$code" \
        go tool mygo build -platform android -o dist
)

apk="$work/tau-phone-$version-$code.apk"
if ! ANDROID_KEYSTORE_PASSWORD="$ANDROID_KEYSTORE_PASSWORD" ANDROID_KEY_PASSWORD="$ANDROID_KEY_PASSWORD" \
    "$build_tools/apksigner" sign --ks "$keystore" --ks-key-alias "$ANDROID_KEY_ALIAS" \
        --ks-pass env:ANDROID_KEYSTORE_PASSWORD --key-pass env:ANDROID_KEY_PASSWORD \
        --v4-signing-enabled false --out "$apk" \
        "$work/source/mobile/dist/android/tau-phone-$version.apk" >/dev/null 2>&1; then
    die 'APK signing failed; check the keystore, alias and both passwords'
fi
rm -f "$keystore"
unset ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD

bash "$scripts/verify.sh" "$version" "$code" "$apk"
mkdir -p "$out"
mv "$apk" "$out/"
printf 'Built %s/%s\n' "$out" "${apk##*/}"
