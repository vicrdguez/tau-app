#!/usr/bin/env bash
# Internal entry point shared by build.sh and rehearse.sh.
set +x
set -euo pipefail
export -n MYGO_UPDATER_PRIVATE_KEY MACOS_CERTIFICATE MACOS_CERTIFICATE_PASSWORD APPLE_ID APPLE_APP_PASSWORD
# The Nix SDK is sufficient for Go but has no Apple notarization tools.
unset DEVELOPER_DIR SDKROOT

die() { printf 'desktop: %s\n' "$*" >&2; exit 1; }
[[ $# == 4 ]] || die 'usage: build.sh VERSION VERSION_CODE OUT'
mode=$1 version=$2 code=$3 out=$4
[[ $mode == release || $mode == rehearsal ]] || die 'Invalid signing mode'
root=$PWD scripts=$PWD/tools/release/desktop
[[ -f go.mod && -f $scripts/package.sh ]] || die 'Run at the repository root'
[[ $(uname -s)/$(uname -m) == Darwin/arm64 ]] || die 'Build all desktop targets on Apple Silicon macOS'
# SemVer 2.0.0: numeric prerelease identifiers cannot have leading zeroes.
number='(0|[1-9][0-9]*)'
core="$number\.$number\.$number"
prerelease="($number|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
metadata='[0-9A-Za-z-]+'
semver="^$core(-$prerelease(\\.$prerelease)*)?(\\+$metadata(\\.$metadata)*)?$"
[[ $version =~ $semver ]] || die 'Invalid VERSION (expected full SemVer without v)'
[[ $code =~ ^[1-9][0-9]{2,}$ ]] || die 'Invalid VERSION_CODE (expected 100 + run_number)'
[[ -n $out ]] || die 'OUT is empty'
[[ $out == /* ]] || out=$root/$out
if [[ -L $out || -e $out && ( ! -d $out || -n $(ls -A "$out") ) ]]; then
    die 'OUT must not exist or must be an empty directory'
fi
for name in MYGO_UPDATER_PUBLIC_KEY MYGO_UPDATER_PRIVATE_KEY; do
    [[ -n ${!name:-} ]] || die "Missing $name"
done
if [[ $mode == release ]]; then
    for name in MACOS_CERTIFICATE MACOS_CERTIFICATE_PASSWORD MACOS_SIGNING_IDENTITY APPLE_TEAM_ID APPLE_ID APPLE_APP_PASSWORD; do
        [[ -n ${!name:-} ]] || die "Missing $name"
    done
    [[ $APPLE_TEAM_ID =~ ^[A-Z0-9]{10}$ && $MACOS_SIGNING_IDENTITY == "Developer ID Application: "*" ($APPLE_TEAM_ID)" ]] ||
        die 'MACOS_SIGNING_IDENTITY must be a Developer ID Application identity for APPLE_TEAM_ID'
fi
[[ -n ${TAU_ASSETS:-} && -d $TAU_ASSETS ]] || die 'Run in nix develop with TAU_ASSETS'
assets=$(cd "$TAU_ASSETS" && pwd -P)

umask 077
scratch=$(mktemp -d /tmp/tau-desktop.XXXXXX)
keychain= mounted= demo_pid=
cleanup() {
    if [[ -n $demo_pid ]]; then
        kill "$demo_pid" 2>/dev/null || :
        wait "$demo_pid" 2>/dev/null || :
    fi
    if [[ -n $mounted ]]; then
        /usr/bin/hdiutil detach -force "$mounted" >/dev/null 2>&1 || :
    fi
    if [[ -n $keychain ]]; then
        /usr/bin/security delete-keychain "$keychain" >/dev/null 2>&1 || :
    fi
    rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir "$scratch/tmp" "$scratch/project" "$scratch/bin"
ln -s /usr/bin/xcrun "$scratch/bin/xcrun"
export TMPDIR="$scratch/tmp" PATH="$scratch/bin:$PATH"
printf '%s\n' "$MYGO_UPDATER_PRIVATE_KEY" >"$scratch/update.key"
unset MYGO_UPDATER_PRIVATE_KEY

export MYGO_UPDATER_PUBLIC_KEY GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly CGO_ENABLED=0
export MYGO_LDFLAGS="-X tau/internal/app.releaseVersion=$version"
unset MYGO_INSPECTOR
go build -o "$scratch/update" ./tools/release/desktop
"$scratch/update" check-key "$scratch/update.key"

identity=-
if [[ $mode == release ]]; then
    if ! printf '%s' "$MACOS_CERTIFICATE" | python3 -c '
import base64, sys
sys.stdout.buffer.write(base64.b64decode(b"".join(sys.stdin.buffer.read().split()), validate=True))
' >"$scratch/signing.p12" 2>/dev/null; then
        die 'MACOS_CERTIFICATE is not valid base64'
    fi
    unset MACOS_CERTIFICATE
    keychain=$scratch/signing.keychain-db
    password=$(/usr/bin/openssl rand -hex 32)
    /usr/bin/security create-keychain -p "$password" "$keychain" >/dev/null 2>&1 &&
        /usr/bin/security set-keychain-settings -lut 3600 "$keychain" >/dev/null 2>&1 &&
        /usr/bin/security unlock-keychain -p "$password" "$keychain" >/dev/null 2>&1 ||
        die 'Could not create and unlock the temporary keychain'
    /usr/bin/security import "$scratch/signing.p12" -k "$keychain" -f pkcs12 \
        -P "$MACOS_CERTIFICATE_PASSWORD" -T /usr/bin/codesign >/dev/null 2>&1 ||
        die 'Could not import MACOS_CERTIFICATE with MACOS_CERTIFICATE_PASSWORD'
    rm "$scratch/signing.p12"
    unset MACOS_CERTIFICATE_PASSWORD
    /usr/bin/security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$password" \
        "$keychain" >/dev/null 2>&1 || die 'Could not authorize codesign in the temporary keychain'
    unset password
    identity=$(/usr/bin/security find-identity -v -p codesigning "$keychain" |
        awk -v wanted="$MACOS_SIGNING_IDENTITY" 'index($0, "\"" wanted "\"") { print $2 }')
    [[ $identity =~ ^[0-9A-Fa-f]{40}$ ]] ||
        die 'MACOS_CERTIFICATE does not contain the configured valid Developer ID signing identity and private key'
    /usr/bin/xcrun notarytool store-credentials tau-desktop --keychain "$keychain" \
        --apple-id "$APPLE_ID" --team-id "$APPLE_TEAM_ID" --password "$APPLE_APP_PASSWORD" \
        >/dev/null 2>&1 || die 'Apple rejected the notarization credentials'
    unset APPLE_ID APPLE_APP_PASSWORD

    # MyGo invokes codesign for both the bundle and the image. Bind signing to
    # this keychain without touching login, default or keychain search lists.
    export TAU_SIGNING_KEYCHAIN=$keychain
    printf '%s\n' '#!/bin/bash' 'for arg; do' '    if [[ $arg == --sign ]]; then' \
        '        exec /usr/bin/codesign --keychain "$TAU_SIGNING_KEYCHAIN" "$@"' \
        '    fi' 'done' 'exec /usr/bin/codesign "$@"' >"$scratch/bin/codesign"
    chmod +x "$scratch/bin/codesign"
fi

# MyGo wants a config at the project root. Stage a module pointing at this
# checkout; don't generate files into the source tree.
project=$scratch/project
for name in go.mod go.sum cmd internal design; do ln -s "$root/$name" "$project/$name"; done
brand=$root/brand/png/tau-icon-coral-1024.png
python3 - "$project/mygo.json" "$version" "$code" "$identity" "$keychain" "$assets" "$brand" <<'PY'
import json, os, sys
from pathlib import Path

out, version, code, identity, keychain, assets, brand = sys.argv[1:]
mac = {
    "signingIdentity": identity,
    "infoPlist": {
        "CFBundleShortVersionString": version.split("-")[0].split("+")[0],
        "CFBundleVersion": code,
    },
}
if keychain:
    mac["notarize"] = {"keychain": keychain, "keychainProfile": "tau-desktop"}
Path(out).write_text(json.dumps({
    "name": "tau",
    "slug": "tau-app",
    "identifier": "dev.tau.app",
    "main": "./cmd/tau",
    "version": version,
    "icon": brand,
    "resources": [assets + "/fonts", assets + "/icons"],
    "linux": {"formats": [], "webview": False},
    "macos": mac,
    "updates": {
        "publicKey": os.environ["MYGO_UPDATER_PUBLIC_KEY"].strip(),
        "privateKey": str(Path(out).parent.parent / "update.key"),
        "github": "vicrdguez/tau-app",
        "deltas": 0,
    },
}))
PY

umask 022
built=$scratch/built
go tool mygo build -platform darwin/arm64,linux/amd64,linux/arm64 -o "$built" "$project"
rm "$scratch/update.key"

# Verify just the allowlist that will be handed to the workflow, not MyGo's
# ancillary output (unpacked apps, install scripts and checksums).
publish=$scratch/verified
mkdir "$publish"
dmg=tau-app-$version-arm64.dmg
cp "$built/darwin-arm64/$dmg" "$publish/"
for target in darwin-arm64 linux-amd64 linux-arm64; do
    cp "$built/$target/tau-app-$version-$target.tar.gz" "$built/$target/update-$target.json" "$publish/"
done
source "$scripts/verify.sh"
verify_desktop
mkdir -p "$out"
cp "$publish/"* "$out/"
printf 'Verified desktop artifacts: %s\n' "$out"
