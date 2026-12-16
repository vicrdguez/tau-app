#!/usr/bin/env bash
# Nonpublishing acceptance probes against the real Android toolchain and APK.
set +x
set -euo pipefail
umask 077
unset ANDROID_KEYSTORE ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD ANDROID_KEY_ALIAS ANDROID_CERT_SHA256

scripts=tools/release/android
work=$(mktemp -d /tmp/tau-android-rehearsal.XXXXXXXX)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
build_tools="${ANDROID_HOME:?enter nix develop .#android}/build-tools/35.0.0"
keytool="${JAVA_HOME:?enter nix develop .#android}/bin/keytool"

version=0.1.0-beta.42+rehearsal.1
code=2098765432
out="$work/output with spaces"
export ANDROID_KEY_ALIAS=tau-rehearsal
ANDROID_KEYSTORE_PASSWORD=$(openssl rand -hex 18)
ANDROID_KEY_PASSWORD=$(openssl rand -hex 18)
export ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD

make_key() {
    "$keytool" -genkeypair -storetype JKS -keystore "$1" -dname "$2" \
        -keyalg RSA -keysize 2048 -validity 2 -alias "$ANDROID_KEY_ALIAS" \
        -storepass:env ANDROID_KEYSTORE_PASSWORD -keypass:env ANDROID_KEY_PASSWORD \
        >"$work/keytool.log" 2>&1 || { printf 'Could not generate disposable JKS\n' >&2; exit 1; }
}
fingerprint() {
    "$keytool" -exportcert -keystore "$1" -alias "$ANDROID_KEY_ALIAS" \
        -storepass:env ANDROID_KEYSTORE_PASSWORD 2>"$work/keytool.log" \
        | openssl x509 -inform DER -noout -fingerprint -sha256 | cut -d= -f2
}
reject() {
    local reason=$1
    shift
    if "$@" >"$work/rejected.log" 2>&1 || ! grep -Fq -- "$reason" "$work/rejected.log"; then
        printf 'FAIL: expected rejection for %s\n' "$reason" >&2
        # Do not dump failed commands' logs: some probes carry disposable secrets.
        exit 1
    fi
    printf 'Rejected: %s\n' "$reason"
}
missing() (
    unset "$1"
    bash "$scripts/build.sh" "$version" "$code" "$out"
)

make_key "$work/release.jks" 'CN=Tau Disposable Rehearsal'
ANDROID_KEYSTORE=$(base64 <"$work/release.jks")
ANDROID_CERT_SHA256=$(fingerprint "$work/release.jks")
export ANDROID_KEYSTORE ANDROID_CERT_SHA256

for var in ANDROID_KEYSTORE ANDROID_KEYSTORE_PASSWORD ANDROID_KEY_PASSWORD ANDROID_KEY_ALIAS ANDROID_CERT_SHA256; do
    reject "missing $var" missing "$var"
done
reject 'invalid VERSION' bash "$scripts/build.sh" 1.0.0-01 "$code" "$out"
reject 'invalid VERSION_CODE' bash "$scripts/build.sh" "$version" 100 "$out"
reject 'invalid VERSION_CODE' bash "$scripts/build.sh" "$version" 2100000001 "$out"
ANDROID_KEYSTORE='!invalid-base64!' reject 'invalid ANDROID_KEYSTORE' bash "$scripts/build.sh" "$version" "$code" "$out"
ANDROID_CERT_SHA256='abc' reject 'invalid ANDROID_CERT_SHA256' bash "$scripts/build.sh" "$version" "$code" "$out"
ANDROID_KEY_PASSWORD='not-the-key-password' reject 'APK signing failed' bash "$scripts/build.sh" "$version" "$code" "$out"
[[ ! -e "$out" ]]

bash "$scripts/build.sh" "$version" "$code" "$out"
apk="$out/tau-phone-$version-$code.apk"
[[ $(ls -A "$out") == "${apk##*/}" && -s "$apk" ]]
bash "$scripts/verify.sh" "$version" "$code" "$apk"
shasum -a 256 "$apk"

# The -trimpath Go build omits ldflags from build info. Inspect the actual
# NUL-terminated linker values in every embedded Go library, not the manifest.
libraries=$(unzip -Z1 "$apk" 'lib/*/libmygoapp.so')
grep -qx 'lib/arm64-v8a/libmygoapp.so' <<<"$libraries"
while IFS= read -r lib; do
    unzip -p "$apk" "$lib" | perl -e '
        local $/;
        my $data = <STDIN>;
        for (@ARGV) {
            die "missing embedded Go release string $_\n" if index($data, "$_\0") < 0;
        }
    ' "$version" "$code"
    printf 'Found release strings in %s\n' "$lib"
done <<<"$libraries"

reject 'output directory must be empty' bash "$scripts/build.sh" "$version" "$code" "$out"
reject 'APK identity mismatch' bash "$scripts/verify.sh" 0.1.1 "$code" "$apk"
reject 'APK identity mismatch' bash "$scripts/verify.sh" "$version" 101 "$apk"

cp "$apk" "$work/tampered.apk"
printf '%s\n' 'Changed after signing' | zip -q -z "$work/tampered.apk"
reject 'APK signature verification failed' bash "$scripts/verify.sh" "$version" "$code" "$work/tampered.apk"

make_key "$work/debug.jks" 'CN=Android Debug,O=Android,C=US'
debug_cert=$(fingerprint "$work/debug.jks")
ANDROID_CERT_SHA256="$debug_cert" reject 'APK signer fingerprint mismatch' bash "$scripts/verify.sh" "$version" "$code" "$apk"
"$build_tools/apksigner" sign --ks "$work/debug.jks" --ks-key-alias "$ANDROID_KEY_ALIAS" \
    --ks-pass env:ANDROID_KEYSTORE_PASSWORD --key-pass env:ANDROID_KEY_PASSWORD \
    --v4-signing-enabled false --out "$work/debug.apk" "$apk"
ANDROID_CERT_SHA256="$debug_cert" reject 'Android Debug certificate' bash "$scripts/verify.sh" "$version" "$code" "$work/debug.apk"

# A valid release signature does not make a debuggable manifest distributable.
printf '%s\n' "<manifest xmlns:android='http://schemas.android.com/apk/res/android' package='dev.tau.phone' android:versionCode='$code' android:versionName='$version'>
    <uses-sdk android:minSdkVersion='26' android:targetSdkVersion='36'/>
    <application android:debuggable='true'/>
</manifest>" >"$work/AndroidManifest.xml"
"$build_tools/aapt" package -M "$work/AndroidManifest.xml" \
    -I "$ANDROID_HOME/platforms/android-36/android.jar" -F "$work/debuggable-unsigned.apk"
"$build_tools/apksigner" sign --ks "$work/release.jks" --ks-key-alias "$ANDROID_KEY_ALIAS" \
    --ks-pass env:ANDROID_KEYSTORE_PASSWORD --key-pass env:ANDROID_KEY_PASSWORD \
    --v4-signing-enabled false --out "$work/debuggable.apk" "$work/debuggable-unsigned.apk"
reject 'APK is debuggable' bash "$scripts/verify.sh" "$version" "$code" "$work/debuggable.apk"

printf 'Disposable rehearsal passed; no publication.\n'
