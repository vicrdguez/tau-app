#!/usr/bin/env bash
# Launch the verified archive outside Nix and require a mapped native window.
set -euo pipefail
[[ $# == 2 ]] || { echo 'usage: smoke-linux.sh ARCH ARCHIVE' >&2; exit 1; }
[[ $1 == "$(dpkg --print-architecture)" ]] || { echo "Not a native $1 runner" >&2; exit 1; }
dpkg --compare-versions "$(dpkg-query -W -f='${Version}' libgtk-4-1)" ge 4.14 || {
    echo 'The release runtime requires GTK 4.14+' >&2
    exit 1
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/app" "$work/home"
mkdir -m 700 "$work/runtime"
tar -xzf "$2" -C "$work/app"
cd "$work/app"
# A fresh X server and an otherwise empty environment: no user profile,
# Tau assets override, Nix library paths, or existing session/window.
env -i PATH=/usr/bin:/bin HOME="$work/home" XDG_RUNTIME_DIR="$work/runtime" GDK_BACKEND=x11 \
    xvfb-run -a -s '-screen 0 1280x1024x24' dbus-run-session -- bash -euo pipefail -s <<'SMOKE'
./tau-app --demo >"$HOME/tau.log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || :; wait "$pid" 2>/dev/null || :' EXIT
for ((attempt = 0; attempt < 30; attempt++)); do
    kill -0 "$pid" 2>/dev/null || break
    if timeout 1s xwininfo -name tau 2>/dev/null | grep -F 'Map State: IsViewable' &&
        kill -0 "$pid" 2>/dev/null; then
        echo 'Packaged Tau Demo opened a viewable X11 window'
        exit 0
    fi
    sleep 1
done
printf 'Demo did not open a viewable Tau window\n' >&2
cat "$HOME/tau.log" >&2
exit 1
SMOKE
