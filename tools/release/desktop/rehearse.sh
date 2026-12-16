#!/usr/bin/env bash
# Nonpublishing rehearsal; never consumes release credentials or retains artifacts.
set +x
set -euo pipefail
unset MYGO_UPDATER_PUBLIC_KEY MYGO_UPDATER_PRIVATE_KEY MACOS_CERTIFICATE \
    MACOS_CERTIFICATE_PASSWORD MACOS_SIGNING_IDENTITY APPLE_TEAM_ID APPLE_ID APPLE_APP_PASSWORD
unset DEVELOPER_DIR SDKROOT
[[ $# == 2 ]] || { echo 'usage: rehearse.sh VERSION VERSION_CODE' >&2; exit 1; }
version=$1 code=$2 scripts=$PWD/tools/release/desktop
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=-mod=readonly
umask 077
rehearsal=$(mktemp -d /tmp/tau-desktop-rehearsal.XXXXXX)
trap 'rm -rf "$rehearsal"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

for dir in keys wrong; do
    go tool mygo keygen -o "$rehearsal/$dir" >"$rehearsal/keygen.log" 2>&1 || {
        cat "$rehearsal/keygen.log" >&2
        exit 1
    }
done
export MYGO_UPDATER_PUBLIC_KEY
MYGO_UPDATER_PUBLIC_KEY=$(<"$rehearsal/keys/mygo-update.pub")
wrong_public_key=$(<"$rehearsal/wrong/mygo-update.pub")
go build -o "$rehearsal/update" ./tools/release/desktop

source "$scripts/probes.sh"
probe_inputs
MYGO_UPDATER_PRIVATE_KEY=$(<"$rehearsal/keys/mygo-update.key") \
    bash "$scripts/package.sh" rehearsal "$version" "$code" "$rehearsal/out"
probe_updates
printf 'Desktop rehearsal passed; disposable keys and artifacts will be removed\n'
