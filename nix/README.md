# Nix

Run these commands from the checkout:

| Command | Result |
| --- | --- |
| `nix run .` | Launch the packaged `tau` client. |
| `nix run .#demo` | Launch the packaged client with the offline demo fixture. |
| `nix run .#dev` | Launch the client from the current Go sources. |
| `nix run .#test` | Check Go formatting, run `go vet`, and run the untagged tests. |
| `nix run .#e2e` | Run the desktop tests against the pinned local tau server. Use a desktop session. |
| `nix build .` | Build `result/bin/tau`. |
| `nix build .#app` | Build `result/Applications/tau.app`. Available on macOS. |
| `nix build .#assets` | Install the pinned Iosevka fonts and Carbon icons in `result`. |
| `nix flake check` | Check the package, Nix formatting, and the Go suite. The Go check uses vendored dependencies with module downloads disabled. |
| `nix fmt flake.nix nix/*.nix` | Format the Nix files. |
| `nix develop` | Open a shell with the pinned Go toolchain, gopls, Git, and nixfmt. |
| `nix develop .#android` | Open the Android APK build shell on Apple Silicon Macs. |

The packaged binary uses the Nix asset path unless you set `TAU_ASSETS`.
The client reads and writes its settings at `~/.config/tau/settings.toml`.
The desktop tests run outside `nix flake check` because they need a desktop session and a local server.

On a Mac with a desktop session, run `bash nix/verify-package.sh` to check the release and bundle, including an offline demo launch outside the checkout.

## Android APK build shell

The Android shell provides the pinned Go toolchain, JDK 21, Android API 36, Build Tools 35.0.0, and NDK 28.2.13676358.
The SDK puts `adb` and `sdkmanager` on `PATH`.
The shell sets `ANDROID_HOME`, `ANDROID_NDK_HOME`, and `JAVA_HOME`.
Nix fetches the toolchain on first use. You do not need Homebrew, Android Studio, or a separate SDK setup step.

Only the Android SDK package set permits unfree packages and accepts the [Android SDK license](https://developer.android.com/studio/terms).
