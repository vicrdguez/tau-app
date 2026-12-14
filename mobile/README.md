# Tau for Android

## Install and update

1. On an Android 8.0 or newer device, open [Tau's GitHub Releases](https://github.com/vicrdguez/tau-app/releases) in your browser. Pick **Latest** for Stable or deliberately choose a **Pre-release** for Beta.
2. Download and open `tau-phone-VERSION-VERSION_CODE.apk`. Approve the installation in Android and, if asked, allow installs from your browser. This is a direct APK install, not a Google Play install.
3. Open Tau. During pairing or from **Home**, tap **Updates** to see the installed version, choose a channel, or tap **Check now**. When Tau offers a newer version, tap **Download APK in browser**, then open the downloaded APK and approve the update in Android. Tau does not install it for you.

**Already using a debug APK?** Android can't install the release APK over a debug-signed copy of `dev.tau.phone`. Uninstall the debug copy first only if you're ready to lose its local data, including pairing and drafts. Stable and Beta use the same package and release signer, so normal signed updates install over the existing app and preserve its data.

[Channel and automatic check settings](../README.md#choose-a-release-channel) work the same way on Android. Before the first stable release, a working beta-only feed offers no update on Stable. To receive beta updates, opt in on this device.

## Desktop preview

From the repository root (in the repo's Nix development shell):

```sh
nix develop -c go run ./mobile
```

This opens a phone-sized, native **offline Demo** window. It never uses your desktop profile, keyring, environment token files or server. Use it for layout and touch-oriented navigation, not to pair. iOS is not supported.

## Build just the APK

On an Apple Silicon Mac, run this from the repository root without entering a shell:

```sh
nix build .#apk -o result.apk
```

`result.apk` links directly to the installable APK, not a directory. Omit `-o result.apk` to use Nix's default link name, `result`. Each uncached build needs network access for Gradle and its dependencies, so this target requires a Nix builder that permits network access during builds.

**For sideloading only.** Each fresh Nix build generates a new debug signing key. Android won't install it over an app signed with a different key. Uninstalling clears the phone's local data, including pairing and drafts. For repeat installs with a stable local debug key, or to get the AAB too, use the shell build below.

## Android development and build

On an Apple Silicon Mac, enter the opt-in Android shell from the repository root:

```sh
nix develop .#android
```

Then `cd mobile`. If you're already in `mobile/`, enter with `nix develop ..#android` instead. The shell provides the pinned Go toolchain, Git for Go's VCS stamping, JDK 21, Android SDK Platform 36, Build Tools 35.0.0, NDK 28.2.13676358 and `adb`. It sets `ANDROID_HOME`, `ANDROID_NDK_HOME` and `JAVA_HOME`. The first Gradle build needs network access for the wrapper and Android dependencies.

Run the repo-pinned mygo tool from `mobile/` so it uses `mobile/mygo.json` and builds the phone app, not the desktop app:

```sh
go tool mygo build -platform android
```

This writes `dist/android/tau-phone-0.1.0.apk` and `dist/android/tau-phone-0.1.0.aab` under `mobile/`. The APK is installable; the AAB is an app bundle and cannot be installed with `adb`. The checked-in config uses a local debug key for sideloading, not Play distribution.

In the same shell and directory, verify the APK before installing:

```sh
apk=dist/android/tau-phone-0.1.0.apk
build_tools="$ANDROID_HOME/build-tools/35.0.0"
"$build_tools/apksigner" verify --verbose --print-certs "$apk"
"$build_tools/zipalign" -c -P 16 4 "$apk"
"$build_tools/aapt" dump badging "$apk"
```

Expect signature verification to succeed with an Android Debug certificate, alignment to pass, and `aapt` to report package `dev.tau.phone`, version `0.1.0` and minimum SDK 26 (Android 8.0).

For a device smoke test, enable USB debugging on an Android phone or boot a separately provisioned emulator. The shell does not include an emulator or system images. Still in `mobile/` in the Android shell, replace `SERIAL` with the target listed by `adb devices`:

```sh
adb devices
adb -s SERIAL install -r dist/android/tau-phone-0.1.0.apk
```

For live development instead, `go tool mygo dev -platform android -device SERIAL` installs and launches `dev.tau.phone.dev`. It has a separate profile and secret store from `dev.tau.phone`.

## Device smoke test

1. Join the phone and server to the same Tailscale tailnet. Tau normally listens on `127.0.0.1:6283` **on the server**, not the phone. Use a private Tailscale Serve HTTPS URL to that port, not Funnel or the phone's `localhost`. Start the tau server with `tau --allow-host <name>.ts.net` for the hostname in that URL. Make sure the phone can reach it and the HTTPS certificate is trusted.
2. On the server run `tau device pair <new-name>` (e.g. `tau device pair pixel`). On the phone, enter the server's `https://…` URL and one-time code, then tap **Pair phone**. Expect **Connected** and the server's real projects and requests. With a non-loopback `http://…` endpoint, expect a separate **Pair over HTTP** confirmation; Back must leave the code unspent. Prefer HTTPS. Confirm HTTP only on a trusted network.
3. Try a wrong code and an unreachable URL. Expect different messages and no automatic re-send. If **No reply** appears, the code might have been accepted. Check the server, pair with a new device name and revoke the old name if it was registered (`tau device revoke <old-name>`). Do not reuse an uncertain code. For a server refusal check the URL/allowed host and device access; if a name has been revoked it cannot be reused.
4. Force-stop then normally reopen a successfully paired app. It should reconnect without a code. The selection is under the host's private `PathUserData/phone-profile`; the token uses mygo's Android Keystore-backed credential store, not a TOML file, Android log or `TAU_TOKEN_DIR`. On Home the connection status opens **Forget this connection?**; cancel via Back, then confirm once. Verify there are no old server rows after re-pairing. Forgetting clears local data for that server, including drafts, but does not revoke its device remotely.
5. At a small and a typical display size, focus the URL and code inputs, type/paste, and rotate or change IME if applicable. The code must be masked and the fixed action must stay above the keyboard and system bars. Press Back with the IME open, then test Back with it closed from HTTP consent, a picker, and a page reached from Home. None should send. At the root, Back is left to Android. The pinned host advertises Back availability from the existing `KeyBack`/`Escape` shortcuts and supports predictive gestures on eligible devices; check gesture cancel/commit on the real host.
6. Background Tau, interrupt the phone's connection, then return. Actions must stay disabled while reconnecting; before they enable, Tau must receive a fresh inbox frame. Also lock/wake the screen, then pull down and dismiss the notification shade or another system overlay. Check whether controls pause and reconnect. The pinned host bridges Activity pause/resume/stop and mygo's logical front-window focus; an overlay that does neither may not be visible to Tau. Mounted tests don't simulate that Android-specific interruption. Revoke a paired device while connected, check for **Access revoked**, then pair with a different name.

## Mounted checks

From the repository root:

```sh
renders=$(mktemp -d)
TAU_PHONE_RENDERS="$renders" nix develop -c go test ./mobile -count=1
printf '%s\n' "$renders"
```

The tests send `ui.Tester` finger taps through the real pairing and Home views, use an HTTP loopback peer and private disk profile with an in-memory token adapter, and simulate safe-area and IME insets. For mounted lifecycle tests, pass a `phoneActivity` to `mountPhoneSession` and call `setFocused(false)`, `setForeground(false)` or `setSuspended(true)` on the test's UI thread, then advance a frame. Invert those changes to resume. `Tester.SetFocused` alone changes the test engine's input focus, not the native app lifecycle. Write screens should check `a.active` in enablement and again at action time, along with their own fresh readback; isolated Demo/test mounts start active and can set that signal to false directly.
