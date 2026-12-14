#!/usr/bin/env bash
# Control probe on Ubuntu 24.04 with the workflow's apt packages (plus x11-utils, which supplies xmessage).
set -euo pipefail
smoke=$(cd "$(dirname "$0")" && pwd)/smoke-linux.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/stage"
arch=$(dpkg --print-architecture)
archive="$work/tau-app-0.1.0-linux-$arch.tar.gz"

package() {
    { printf '#!/bin/bash\n'; cat; } > "$work/stage/tau-app"
    chmod +x "$work/stage/tau-app"
    tar -czf "$archive" -C "$work/stage" ./tau-app
}

package <<'APP'
[[ $1 == --demo && $HOME != /root && $HOME != /no-live-profile && ! -v TAU_ASSETS ]] || exit 1
exec xmessage -title tau 'Smoke control window'
APP
TAU_ASSETS=/bad-override HOME=/no-live-profile bash "$smoke" "$arch" "$archive"

package <<<'exit 0'
if bash "$smoke" "$arch" "$archive" >"$work/exit.log" 2>&1; then
    echo 'An immediate successful exit is not a window' >&2
    exit 1
fi
grep -q 'Demo did not open a viewable Tau window' "$work/exit.log"

package <<<'exec xmessage -title wrong "Not a Tau window"'
if bash "$smoke" "$arch" "$archive" >"$work/wrong.log" 2>&1; then
    echo 'An unrelated window is not a Tau window' >&2
    exit 1
fi
grep -q 'Demo did not open a viewable Tau window' "$work/wrong.log"
printf 'Linux smoke controls passed\n'
