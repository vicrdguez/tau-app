# Sourced by rehearse.sh. No real credentials or publication.
reject() {
    local why=$1
    shift
    if "$@" >"$rehearsal/probe.log" 2>&1; then
        printf 'Unexpected success: %s\n' "$why" >&2
        exit 1
    fi
    if ! grep -Fq "$why" "$rehearsal/probe.log"; then
        printf 'Expected failure: %s\n' "$why" >&2
        cat "$rehearsal/probe.log" >&2
        exit 1
    fi
}

probe_inputs() (
    export MYGO_UPDATER_PUBLIC_KEY MYGO_UPDATER_PRIVATE_KEY
    MYGO_UPDATER_PRIVATE_KEY=$(<"$rehearsal/keys/mygo-update.key")
    export MACOS_CERTIFICATE=not-base64 MACOS_CERTIFICATE_PASSWORD=unused
    export MACOS_SIGNING_IDENTITY='Developer ID Application: Disposable (ABCDE12345)'
    export APPLE_TEAM_ID=ABCDE12345 APPLE_ID=unused APPLE_APP_PASSWORD=unused
    local name
    for name in MYGO_UPDATER_PUBLIC_KEY MYGO_UPDATER_PRIVATE_KEY MACOS_CERTIFICATE \
        MACOS_CERTIFICATE_PASSWORD MACOS_SIGNING_IDENTITY APPLE_TEAM_ID APPLE_ID APPLE_APP_PASSWORD; do
        reject "Missing $name" env -u "$name" bash "$scripts/build.sh" "$version" "$code" "$rehearsal/rejected"
    done
    reject 'Invalid VERSION' bash "$scripts/build.sh" '1.2.3-beta.01' "$code" "$rehearsal/rejected"
    reject 'Invalid VERSION_CODE' bash "$scripts/build.sh" "$version" 99 "$rehearsal/rejected"
    reject 'does not match MYGO_UPDATER_PUBLIC_KEY' env \
        MYGO_UPDATER_PUBLIC_KEY="$wrong_public_key" \
        bash "$scripts/build.sh" "$version" "$code" "$rehearsal/rejected"
    reject 'MACOS_CERTIFICATE is not valid base64' bash "$scripts/build.sh" "$version" "$code" "$rehearsal/rejected"
    test ! -e "$rehearsal/rejected"
    printf 'Release input failure probes passed\n'
)

probe_updates() {
    local out=$rehearsal/out target=linux-amd64 verifier=$rehearsal/update
    local archive=$out/tau-app-$version-$target.tar.gz manifest=$out/update-$target.json
    local check=("$verifier" verify "$version" "$target" "$out")
    "${check[@]}"
    reject 'archive signature' env MYGO_UPDATER_PUBLIC_KEY="$wrong_public_key" "${check[@]}"
    cp "$manifest" "$rehearsal/manifest"
    local field
    for field in version url size; do
        python3 - "$manifest" "$field" <<'PY'
import json, sys
from pathlib import Path
manifest = Path(sys.argv[1])
data = json.loads(manifest.read_text())
data[sys.argv[2]] = {"version": "0.0.0-changed", "url": "https://example.invalid", "size": 1}[sys.argv[2]]
manifest.write_text(json.dumps(data))
PY
        reject "manifest $field" "${check[@]}"
        cp "$rehearsal/manifest" "$manifest"
    done
    # Flip one byte without changing the length, so only the signature detects it.
    cp "$archive" "$rehearsal/archive"
    python3 - "$archive" <<'PY'
import sys
with open(sys.argv[1], "r+b") as archive:
    archive.seek(-1, 2)
    last = archive.read(1)
    archive.seek(-1, 2)
    archive.write(bytes([last[0] ^ 1]))
PY
    reject 'archive signature' "${check[@]}"
    mv "$rehearsal/archive" "$archive"
    "${check[@]}"
    printf 'Update key, manifest and archive tamper probes passed\n'
}
