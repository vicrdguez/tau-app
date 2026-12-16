# Desktop release packages

Run once per release, at the checkout root, in one Apple Silicon `macos-15`
job with Nix, Python 3 and Xcode's Apple tools available:

```sh
nix develop -c bash tools/release/desktop/build.sh VERSION VERSION_CODE OUT
```

- `VERSION` is full SemVer without a leading `v` (for example `0.2.1-beta.42`).
  The app and update manifests use that exact version. macOS uses the numeric
  `X.Y.Z` in `CFBundleShortVersionString` and `VERSION_CODE` (decimal
  `100 + run_number`) in `CFBundleVersion`.
- Set `MYGO_UPDATER_PUBLIC_KEY` to the contents of `mygo-update.pub` from
  `go tool mygo keygen`, and `MYGO_UPDATER_PRIVATE_KEY` to the matching secret
  contents. The same public key must stay in use for installed copies to update.
- Set `MACOS_SIGNING_IDENTITY` to the full `Developer ID Application: … (TEAMID)`
  certificate name and `APPLE_TEAM_ID` to that team ID. Provide secrets
  `MACOS_CERTIFICATE` (base64-encoded `.p12` including the private key),
  `MACOS_CERTIFICATE_PASSWORD`, `APPLE_ID` and `APPLE_APP_PASSWORD` (Apple
  app-specific password). The script uses a temporary keychain, not the login
  keychain. Let notarization finish; neither signing nor notarization is optional.
- `nix develop` supplies the pinned Go/MyGo tool and `TAU_ASSETS`. Nothing in
  this command uploads to GitHub. `OUT` must be absent or empty. It receives
  just these files after the checks pass:

  ```text
  tau-app-VERSION-arm64.dmg
  tau-app-VERSION-darwin-arm64.tar.gz
  tau-app-VERSION-linux-amd64.tar.gz
  tau-app-VERSION-linux-arm64.tar.gz
  update-darwin-arm64.json
  update-linux-amd64.json
  update-linux-arm64.json
  ```

Both Linux archives extract their executable to `./tau-app`, with `fonts/`
and `icons/` alongside it. Run `./tau-app --demo` on the matching Linux
architecture with GTK 4.14+ and a desktop session. The macOS job verifies the
Linux artifacts, not their runtime behavior.

## Local rehearsal (never publish)

```sh
nix develop -c bash tools/release/desktop/rehearse.sh 0.2.1-beta.42+disposable.3 142
```

This uses disposable update keys and ad-hoc Mac app signing only, verifies the
same three archives and DMG layout, starts the packaged Mac app in Demo with a
clean environment, and exercises missing credentials and artifact tampering.
It deletes the outputs and keys. It cannot prove Developer ID notarization or
Gatekeeper acceptance, and is never a fallback for a release build.
