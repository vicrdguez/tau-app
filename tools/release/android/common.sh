# Shared input checks for the release builder and standalone APK verifier.
export LC_ALL=C

die() {
    printf 'Android release: %s\n' "$*" >&2
    exit 1
}

check_version() {
    local number='(0|[1-9][0-9]*)'
    local pre='(0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)'
    local meta='[0-9a-zA-Z-]+'
    local semver="^${number}\\.${number}\\.${number}(-${pre}(\\.${pre})*)?(\\+${meta}(\\.${meta})*)?$"
    [[ $1 =~ $semver ]] || die 'invalid VERSION (expected SemVer without a v prefix)'
    [[ $2 =~ ^[1-9][0-9]{2,9}$ ]] && (( $2 >= 101 && $2 <= 2100000000 )) ||
        die 'invalid VERSION_CODE (expected 100 + run_number, within 101..2100000000)'
}

read_signer() {
    local cert=${ANDROID_CERT_SHA256:-}
    [[ -n $cert ]] || die 'missing ANDROID_CERT_SHA256'
    [[ $cert =~ ^[[:xdigit:]]{64}$ || $cert =~ ^[[:xdigit:]]{2}(:[[:xdigit:]]{2}){31}$ ]] ||
        die 'invalid ANDROID_CERT_SHA256 (expected a SHA-256 certificate fingerprint)'
    expected_cert=$(printf '%s' "${cert//:/}" | tr 'A-F' 'a-f')
}

android_tools() {
    [[ -n ${ANDROID_HOME:-} && -n ${JAVA_HOME:-} ]] || die 'enter nix develop .#android first'
    build_tools="$ANDROID_HOME/build-tools/35.0.0"
    local tool
    for tool in aapt apksigner zipalign; do
        [[ -x $build_tools/$tool ]] || die "missing $build_tools/$tool"
    done
}
