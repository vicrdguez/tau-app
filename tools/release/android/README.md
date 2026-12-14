# Android release APK

From the repository root on Apple Silicon macOS (CI: `macos-15`), with the
release signing environment already set:

```sh
nix develop .#android -c bash tools/release/android/build.sh "$VERSION" "$VERSION_CODE" "$OUT"
```

- `VERSION`: SemVer without `v`, e.g. `0.1.0-beta.42`.
- `VERSION_CODE`: the release planner's `100 + run_number` (e.g. `142`).
- `OUT`: an absent or empty directory. Success leaves only
  `tau-phone-VERSION-VERSION_CODE.apk` in it. Nothing is uploaded.
- **Secrets:** `ANDROID_KEYSTORE` (base64-encoded keystore),
  `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_PASSWORD`.
- **Variables:** `ANDROID_KEY_ALIAS` and `ANDROID_CERT_SHA256` (the signing
  certificate's SHA-256 fingerprint, with or without colon separators).
  Use the same signer for stable and beta builds.

The script copies tracked working-tree files to scratch and runs the repo-pinned
MyGo there. It sets the manifest version name and code and injects both strings
into the Go app. MyGo's intermediate APK uses a debug key but is not debuggable.
`apksigner` replaces the signature; only it receives the release passwords. The
decoded keystore lives in a private temporary directory, not in the checkout,
Nix store, Gradle cache or output. The developer APK commands are unchanged.

To recheck the exact APK (signature, signer, alignment, package, versions and
non-debuggable launcher), set only `ANDROID_CERT_SHA256` and run:

```sh
nix develop .#android -c bash tools/release/android/verify.sh \
  "$VERSION" "$VERSION_CODE" "$OUT/tau-phone-$VERSION-$VERSION_CODE.apk"
```

## Disposable rehearsal

```sh
nix develop .#android -c bash tools/release/android/rehearse.sh
```

This creates short-lived disposable keys, builds and verifies a real APK, prints
its SHA-256, checks the metadata in its embedded Go libraries, and exercises
rejection of bad inputs, a wrong password or certificate, an Android Debug
certificate, a debuggable manifest and signed bytes changed after signing. It
cleans up the keys and APKs, and requires no production credentials, device or
publication.
