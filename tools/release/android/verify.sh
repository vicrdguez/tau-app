#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

[[ $# -eq 3 ]] || die 'usage: verify.sh VERSION VERSION_CODE APK'
version=$1 code=$2 apk=$3
[[ $apk = /* ]] || apk="$PWD/$apk"
check_version "$version" "$code"
read_signer
android_tools
[[ -f $apk ]] || die 'APK file not found'

signatures=$("$build_tools/apksigner" verify --verbose --print-certs -Werr "$apk") ||
    die 'APK signature verification failed'
[[ $signatures != *'CN=Android Debug'* ]] || die 'APK uses an Android Debug certificate'
digest=$(awk -F ': ' '/^Signer #[0-9]+ certificate SHA-256 digest: / {print $2}' <<<"$signatures")
# Exact match also rejects additional signers.
[[ $digest == "$expected_cert" ]] || die 'APK signer fingerprint mismatch'
"$build_tools/zipalign" -c -P 16 4 "$apk" || die 'APK alignment check failed'

badging=$("$build_tools/aapt" dump badging "$apk") || die 'cannot read APK manifest'
[[ $badging == "package: name='dev.tau.phone' versionCode='$code' versionName='$version'"\ * ]] ||
    die 'APK identity mismatch (expected dev.tau.phone and the requested version name and code)'
! grep -qx 'application-debuggable' <<<"$badging" || die 'APK is debuggable'
grep -q '^launchable-activity: ' <<<"$badging" || die 'APK has no launchable activity'
printf 'Verified dev.tau.phone versionName=%s versionCode=%s; aligned; signer SHA-256=%s\n' \
    "$version" "$code" "$digest"
