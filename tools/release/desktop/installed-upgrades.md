# Rehearse installed Mac upgrades offline

Use an unlocked Apple Silicon Mac desktop session with the Apple command line
tools, Python 3.9+, and the pinned Nix inputs and Go modules already cached.
From the repository root, check out the commit to rehearse, then run:

```sh
nix develop --offline -c /usr/bin/env -u DEVELOPER_DIR -u SDKROOT \
  /usr/bin/python3 -B tools/release/desktop/rehearse-upgrades.py
```

The runner packages **committed `HEAD`** in a private temporary directory using
pinned MyGo. It adds a disk-only updater HTTP transport and private MyGo
window automation to that copy. Its ad-hoc signed bundles have a unique bundle
identifier, and the profile/token paths are baked in so Launch Services can
relaunch them without inheriting shell environment variables. It copies the
initial app from the mounted DMG into the temporary install directory, not
`/Applications`. Tau stays unpaired; there is no Tau server, GitHub connection,
keychain access, or release credential. Only the fixture's window receives
input via a private Unix socket. macOS may bring that window to the foreground;
run on an idle desktop.

A pass requires:

1. Before the first stable release, **Stable → Check now** requests the missing
   Latest manifest (404) and shows a check failure, not “Up to date” (#270).
2. Opting into Beta offers `0.1.0-beta.2` via the release list. The app does not
   download the archive before **Install update**. An archive with a modified
   gzip header and unchanged length fails installation under the original
   Ed25519 signature; the installed bundle stays unchanged and no **Relaunch**
   is offered.
3. The original signed archive installs via **Install update → Relaunch**.
   Repeat for `0.1.0` while still on Beta. Each new process reports the expected
   running version, and its installed bundle matches the signed archive and
   passes `codesign --verify`. The UI reads back Beta, automatic checks Off,
   automatic installation Off, and the fixture theme. The unpaired profile
   canary must remain byte-identical after both relaunches.

The runner prints the source SHA, versions and before/after process IDs; on
failure it prints the offline request log and available fixture UI snapshot.
It removes the disposable key before starting the app and removes the app,
profile and other temporary files on exit. This is not a test of a paired
workspace or draft editing, live GitHub redirects, Developer ID/notarization,
Gatekeeper, or Linux runtime updates. Never publish rehearsal artifacts.
