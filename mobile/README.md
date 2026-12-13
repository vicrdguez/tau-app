# Tau for Android

## Desktop preview

From the repository root (in the repo's Nix development shell):

```sh
nix develop -c go run ./mobile
```

This opens a phone-sized, native **offline Demo** window. It never uses your desktop profile, keyring, environment token files or server. Use it for layout and touch-oriented navigation, not to pair. iOS is not supported.

## Android development and build

Run the pinned mygo tool from `mobile/` so it reads `mobile/mygo.json` and builds the phone entry, not the desktop app:

```sh
cd mobile
nix develop -c go tool mygo doctor
nix develop -c go tool mygo devices
nix develop -c go tool mygo dev -platform android -device <adb-serial-or-emulator-name>
nix develop -c go tool mygo build -platform android
```

- The build needs Go from `go.mod`, Android SDK Platform 36 and build tools, an Android NDK with Clang (API 26 target, a recent NDK such as r28), and JDK 17 or later for the host's Gradle wrapper. Set `ANDROID_HOME`, `ANDROID_NDK_HOME` and `JAVA_HOME` if mygo doesn't find them. A first Gradle build also needs access to the wrapper and Android dependencies. Tau adds no Rust, frontend toolchain, native modules or plugins.
- To run on a device, install SDK Platform-Tools and enable USB debugging; or boot a supported emulator. The pinned host's minimum is Android 8.0 (API 26). `mygo dev` installs and launches `dev.tau.phone.dev`; use the `adb` serial if there is more than one target. The dev and release apps have different IDs, profiles and secret stores.
- `build` produces `dist/android/tau-phone-0.1.0.apk` and `.aab` under `mobile/`. With the checked-in config the host signs with the debug key, suitable for a local smoke test (`adb install -r dist/android/tau-phone-0.1.0.apk`), not distribution. Production signing and store setup are out of scope.

On the development Mac, `go tool mygo doctor` found Go 1.27.3 (darwin/arm64) and reported **no Android SDK**. APK packaging, Android Keystore persistence, actual IME behavior and native lifecycle/Back have not been verified on a device.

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
