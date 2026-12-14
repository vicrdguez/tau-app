# Sourced by package.sh after assembling the seven publishable files.
verify_binary() {
    local exe=$1 target=$2 info
    test -x "$exe"
    info=$(go version -m "$exe")
    grep -Fxq $'\tpath\ttau/cmd/tau' <<< "$info"
    grep -Fxq $'\tbuild\tCGO_ENABLED=0' <<< "$info"
    grep -Fxq $'\tbuild\tGOOS='"${target%-*}" <<< "$info"
    grep -Fxq $'\tbuild\tGOARCH='"${target#*-}" <<< "$info"
    LC_ALL=C grep -aqF -- "$version" "$exe"
    LC_ALL=C grep -aqF -- "https://github.com/vicrdguez/tau-app/releases/latest/download/update-$target.json" "$exe"
    LC_ALL=C grep -aqF -- "$(printf '%s' "$MYGO_UPDATER_PUBLIC_KEY" | tr -d '[:space:]')" "$exe"
}

verify_resources() {
    local res=$1
    test -s "$res/fonts/LICENSE.md"
    test -s "$res/icons/LICENSE"
    diff -qr "$assets/fonts" "$res/fonts"
    diff -qr "$assets/icons" "$res/icons"
}

verify_apple_signature() {
    local signed=$1 details requirement
    shift
    /usr/bin/codesign --verify --strict "$@" "$signed"
    details=$(/usr/bin/codesign -dvv "$signed" 2>&1)
    if [[ $mode == release ]]; then
        requirement="anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = \"$APPLE_TEAM_ID\""
        /usr/bin/codesign --verify -R="$requirement" "$signed"
        grep -Fxq "Authority=$MACOS_SIGNING_IDENTITY" <<< "$details"
        /usr/bin/xcrun stapler validate "$signed"
    else
        grep -Fxq 'Signature=adhoc' <<< "$details"
    fi
}

verify_bundle() {
    local app=$1 plist=$1/Contents/Info.plist short=${version%%[-+]*}
    /usr/bin/plutil -lint "$plist"
    local key expected
    while read -r key expected; do
        test "$(/usr/bin/plutil -extract "$key" raw -o - "$plist")" = "$expected" || die "Unexpected $key in $plist"
    done <<EOF
CFBundleIdentifier dev.tau.app
CFBundleName tau
CFBundleDisplayName tau
CFBundleExecutable tau
CFBundlePackageType APPL
CFBundleIconFile AppIcon.icns
CFBundleShortVersionString $short
CFBundleVersion $code
EOF
    test -s "$app/Contents/Resources/AppIcon.icns"
    verify_resources "$app/Contents/Resources"
    verify_apple_signature "$app" --deep
    if [[ $mode == release ]]; then
        /usr/sbin/spctl --assess --type execute --verbose=2 "$app"
    fi
}

smoke_demo() {
    local exe=$1 state=$scratch/demo
    mkdir -p "$state/home" "$state/tmp"
    (
        cd "$state"
        exec /usr/bin/env -i PATH=/usr/bin:/bin HOME="$state/home" TMPDIR="$state/tmp" \
            TAU_CLIENT_DIR="$state/client" TAU_TOKEN_DIR="$state/tokens" "$exe" --demo
    ) >"$state/log" 2>&1 &
    demo_pid=$!
    sleep 3
    if ! kill -0 "$demo_pid" 2>/dev/null; then
        cat "$state/log" >&2
        die 'Packaged Mac Demo quit early outside nix develop'
    fi
    kill "$demo_pid"
    wait "$demo_pid" 2>/dev/null || :
    demo_pid=
    test ! -e "$state/client" && test ! -e "$state/tokens" && test ! -e "$state/home/.config/tau" ||
        die 'Packaged Demo wrote a live profile or tokens'
    printf 'Packaged Mac Demo ran outside Nix without writing live state\n'
}

verify_desktop() {
    local target archive unpacked exe app name
    for target in darwin-arm64 linux-amd64 linux-arm64; do
        "$scratch/update" verify "$version" "$target" "$publish"
        archive=$publish/tau-app-$version-$target.tar.gz
        unpacked=$scratch/unpacked/$target
        mkdir -p "$unpacked"
        /usr/bin/tar -xzf "$archive" -C "$unpacked"
        if [[ $target == darwin-arm64 ]]; then
            test "$(ls -A "$unpacked")" = tau.app
            app=$unpacked/tau.app
            exe=$app/Contents/MacOS/tau
            verify_bundle "$app"
            /usr/bin/file "$exe" | grep -Eq 'Mach-O.*executable arm64'
            cmp "$built/$target/tau.app/Contents/MacOS/tau" "$exe"
        else
            exe=$unpacked/tau-app
            test "$(LC_ALL=C ls -A "$unpacked")" = $'.mygo-files\nfonts\nicons\ntau-app\ntau-app.desktop\ntau-app.png'
            diff -u <(printf '%s\n' fonts icons tau-app tau-app.desktop tau-app.png) "$unpacked/.mygo-files"
            verify_resources "$unpacked"
            cmp "$brand" "$unpacked/tau-app.png"
            case $target in
                linux-amd64) /usr/bin/file "$exe" | grep -Eq 'ELF 64-bit.*x86-64' ;;
                linux-arm64) /usr/bin/file "$exe" | grep -Eq 'ELF 64-bit.*ARM aarch64' ;;
            esac
            for name in tau-app tau-app.desktop; do cmp "$built/$target/$name" "$unpacked/$name"; done
        fi
        verify_binary "$exe" "$target"
        printf 'Verified %s update and exact %s executable\n' "$target" "${exe#"$unpacked/"}"
    done

    /usr/bin/hdiutil verify "$publish/$dmg"
    if [[ $mode == release ]]; then
        verify_apple_signature "$publish/$dmg"
        /usr/sbin/spctl --assess --type open --context context:primary-signature --verbose=2 "$publish/$dmg"
    fi
    mkdir "$scratch/mount"
    /usr/bin/hdiutil attach -readonly -nobrowse -noautoopen -mountpoint "$scratch/mount" "$publish/$dmg"
    mounted=$scratch/mount
    test "$(readlink "$mounted/Applications")" = /Applications
    verify_bundle "$mounted/tau.app"
    diff -qr "$app" "$mounted/tau.app"
    /usr/bin/hdiutil detach "$mounted"
    mounted=
    smoke_demo "$app/Contents/MacOS/tau"
}
