# Tau release runbook

For installs and updates, see [desktop](../../README.md#install-tau) and [Android](../../mobile/README.md#install-and-update). For package commands and signing input formats, see [desktop packaging](desktop/README.md) and [Android packaging](android/README.md).

## Know what a push can publish

[Tau release](../../.github/workflows/release.yml) runs only on pushes to `trunk` or stable-shaped `vX.Y.Z` tags in `vicrdguez/tau-app`. `TAU_RELEASES` must be the repository Actions variable `true`. The ref must be protected, and force pushes and deletions are ineligible. There is no PR or manual dispatch trigger.

| Push | Result after verification |
| --- | --- |
| Accepted push to `trunk` | Public prerelease `v0.1.0-beta.N` before the first stable. After stable `vX.Y.Z`, use the next patch, `vX.Y.(Z+1)-beta.N`. `N` is the workflow run number. The publisher uses the exact pushed commit and never sets a beta as Latest. |
| Human pushes a canonical `vX.Y.Z` tag | Public stable and GitHub Latest. Only a human promotes to `main`, then pushes the tag on a commit already in `main` history. Promotion alone publishes nothing. Push one stable tag at a time. |

No version bump commit is needed. The workflow stamps the version without `v` and sets the Android `versionCode` to `100 + run_number` (maximum `2100000000`). Pick a stable version strictly newer in SemVer than all public releases, not just the last stable. For example, `v0.1.0` follows the bootstrap betas. A stable promotion can trail `trunk` and omit recent beta changes. Check the promoted commit before tagging.

All runs share the `tau-release` lock from planning through publishing. GitHub's [`queue: max`](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/control-workflow-concurrency) holds one running and up to 100 pending runs. Overflow is canceled. Queue order is order of waiting, not push or publication order. Do not assume every eligible push ships.

1. [`decide.py`](decide.py) runs after the offline release tests. It checks out the push SHA, checks live ancestry on `trunk` or the live stable tag and `main`, and compares `.github/workflows` with live `main`. It reads paginated release history and emits a provisional identity. Its read-only token may not see drafts (decision #265).
2. `desktop` and `android` sign and verify in separate protected jobs on `macos-15`, on the first attempt only. They hash their final files and pass both the SHA-256 maps and the immutable upload IDs as job outputs. The two Ubuntu 24.04 `linux_smoke` jobs check the original desktop digests and open the packaged Demo, outside Nix, on native `amd64` and `arm64` runners.
3. After both producers and both Linux smokes pass, [`publish.py`](publish.py) rechecks the same identity with draft visibility. It trusts the producer outputs, not checksums from the download. It verifies the file inventory and bytes, generates `SHA256SUMS`, and creates or resumes a draft. It checks remote size, digest, and upload state, then rechecks source, history, and draft identity before publishing. It confirms the public release and checks the live beta tag or stable Latest. A matching public release is never overwritten.

[`handoff.py`](handoff.py) and `publish.py` share [local artifact inspection](artifacts.py). Producers don't load the publisher or take expected digests as input. Only consumers compare downloaded bytes with the original job outputs.

Keep published releases and tags intact. Leave exactly one `<!-- tau-release: … -->` line with the original `sha`, `run_id`, and `run_number` in each release body. Public history must advance in run number, SemVer, and nondecreasing publication time; public entries need the expected APK and the correct prerelease flag. A new beta must descend from and advance past the last published beta commit. The publisher rejects stale runs, conflicting or unmarked public history, and a changed identity. Don't prune history, invent markers, or reset the workflow run sequence to get past a rejection.

GitHub serves release metadata and downloads. MyGo verifies desktop update archives with the embedded public key. Android validates the signed APK and enforces the signer on updates; Tau opens the browser rather than installing. `SHA256SUMS` helps verify transfer integrity. It is not a signing key or an independent trust root.

## Prepare production with releases off

1. Leave `TAU_RELEASES` unset or not `true` until all gates below pass. Protect `trunk`, `main`, and stable release tags against unauthorized pushes, force updates, and deletion. Limit stable tag creation to designated humans. Preserve GitHub's ability to create the workflow's beta tags on the exact source SHA; test the rules in the disposable repository. Do not grant a broad bot bypass to stable tag rules.
2. Have a human promote the reviewed workflow tree from `trunk` to `main`, the default branch. Confirm `git diff --exit-code origin/main origin/trunk -- .github/workflows` is empty using current refs. Check the same tree against the actual push or tag commit, not just the tips. Repeat after any workflow change. GitHub's [release API](https://docs.github.com/en/rest/releases/releases#create-a-release) can reject a target with workflow differences because `GITHUB_TOKEN` cannot get Workflows write permission (decision #266). If rejected, keep releases off, promote the correct workflow tree, and start a fresh eligible push or newer stable tag. Never change the release target to the default branch as a workaround.
3. Pre-create the three [protected environments](https://docs.github.com/en/actions/reference/workflows-and-actions/deployments-and-environments). In each, require a trusted reviewer, prevent self-review and admin bypass, and restrict deployment to the protected `trunk` branch and the protected stable tag pattern. Use separate branch and tag restrictions. Review the exact SHA, tag, workflow, and job before approval. At `tau-publish`, also check that both original signed uploads and both native smokes passed. Don't approve an unexpected retry or ref.
4. Put the inputs below in their own environments, not in repository-wide secrets. Back up the signing material and recovery credentials before activation. Complete Android registration and the offline and hosted checks below.

| Environment | Variables | Secrets |
| --- | --- | --- |
| `tau-desktop` | `MYGO_UPDATER_PUBLIC_KEY`, `MACOS_SIGNING_IDENTITY`, `APPLE_TEAM_ID` | `MYGO_UPDATER_PRIVATE_KEY`, `MACOS_CERTIFICATE`, `MACOS_CERTIFICATE_PASSWORD`, `APPLE_ID`, `APPLE_APP_PASSWORD` |
| `tau-android` | `ANDROID_KEY_ALIAS`, `ANDROID_CERT_SHA256` | `ANDROID_KEYSTORE`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_PASSWORD` |
| `tau-publish` | None | None |

Use a matching MyGo keypair, a valid Developer ID Application certificate with its private key, and working Apple notarization credentials. Use one Android release keystore and certificate for both channels. Keep encrypted, access-controlled offline backups of both signing keys, the Developer ID export, alias, passwords, and certificate fingerprints. Test that the backups can be restored. Keep keys out of source, outputs, caches, and logs.

Keep repository defaults read-only. The workflow starts with `permissions: {}`. `decide` gets `contents: read` and `actions: read` for release history and original run metadata; producers and Linux smoke get only `contents: read`; only `publish` gets `contents: write`. `GH_TOKEN` is the job's built-in `GITHUB_TOKEN`. Do not add a PAT, GitHub App token, or Workflows-write secret. The publisher needs no signing credentials, and missing production signing inputs must fail, never fall back to debug or ad-hoc signing.

### Register the public Android APK

Before enabling public sideloading, use the [Android Developer Console guide](https://developer.android.com/developer-verification/guides/android-developer-console) for distribution outside Google Play. Choose [full distribution](https://developer.android.com/developer-verification/guides/full-distribution), complete identity and contact verification, and register `dev.tau.phone` with the SHA-256 fingerprint of the production signing certificate (`ANDROID_CERT_SHA256`). For an existing package, follow Google's proof-of-ownership prompt if required: upload the challenge APK signed by that key. Do not upload the private key or ship the challenge APK. Resolve any package claim or eligibility conflict and confirm **Registered** for the package and release certificate before proceeding.

Google's [rollout update](https://developer.android.com/blog/posts/android-developer-verification-2027) describes enforcement first at participating stores in Brazil, Indonesia, Singapore, and Thailand from September 30, 2026. Global rollout starts in January 2027 and progressively covers all install sources on [certified Android 8.0+ devices](https://developer.android.com/developer-verification/guides/faq#versions). Recheck the current rollout before launch. Google's [open-source distribution guide](https://developer.android.com/developer-verification/guides/open-source-app-registration) distinguishes the normal install flow for registered apps from the advanced flow for unverified apps. A successful `adb` install does not prove that a public browser install works. Don't rely on ADB, the advanced flow, or a limited-distribution account for public users. Registration is not Play Store publication.

## Verify without publishing

From the repository root, run the offline logic tests and workflow probe. The Nix command needs the pinned toolchain and dependencies in the local cache to run without a download.

```sh
python3 -B -m unittest discover -s tools/release -p 'test_*.py'
ruby tools/release/probe_workflow.rb
nix develop -c go test ./internal/updates ./internal/app ./mobile -count=1 -run 'Test.*(Update|Preferences)'
```

The Python fixtures exercise decisions, handoff, and draft retries against fake GitHub state. The Ruby probe checks workflow wiring, not GitHub's scheduler, permissions, or artifacts. The Go checks exercise preferences, the release feed, and mounted consent paths with fake backends. Android's `TestPhoneReleaseUpdateStableLatestFailures` distinguishes a missing Latest on a working feed from an unavailable repository.

For a real desktop install path, run the [offline Mac installed-upgrade rehearsal](desktop/installed-upgrades.md). It checks the missing Latest error without changing channels, rejects a tampered archive, and uses **Install update** and **Relaunch** to advance from beta to beta to stable while preserving preferences. It uses a disposable update key, not Developer ID, a live feed, or a paired profile.

Run the disposable [Mac packaging and tamper rehearsal](desktop/README.md#local-rehearsal-never-publish) and [APK signing rehearsal](android/README.md#disposable-rehearsal) on Apple Silicon. These use local disposable credentials, may need to fetch toolchain or build dependencies, and do not test production signing, notarization, or browser install approval. For a device check, use the [Android verification command](android/README.md#android-release-apk) and the [device smoke instructions](../../mobile/README.md#device-smoke-test). Install successive disposable APKs with the same key on a test device and verify data survives an upgrade. Do not use a production profile or mix disposable and production signers.

On each matching Ubuntu 24.04 architecture, run the Linux controls and then the real archive smoke. Pass the path to a verified Linux archive, not the checkout or a Nix build. Install the OS dependencies first; only that setup needs the package network.

```sh
sudo apt-get update
sudo apt-get install -y --no-install-recommends \
  libgtk-4-1 libsecret-1-0 libvulkan1 libgl1-mesa-dri xvfb xauth x11-utils dbus-x11
bash tools/release/probe_smoke_linux.sh
# Replace ARCHIVE with the absolute path to the matching verified .tar.gz.
bash tools/release/smoke-linux.sh "$(dpkg --print-architecture)" ARCHIVE
```

The controls reject an immediate exit and a wrong window title. The archive smoke requires a viewable Tau Demo window with a clean profile, not server access or an in-app upgrade. Emulation is useful locally but does not replace the two native hosted jobs.

## Rehearse on disposable GitHub before enabling

The owner must complete both hosted tests below before setting production `TAU_RELEASES=true`. Use an isolated disposable repository, protected environments, test refs, and disposable files and signing keys. The production repository guard and release URLs are hard-coded. Adapt the test copy to the disposable repository only; never relax production guards or use production assets, credentials, or refs for this rehearsal. Match the production token permissions, workflow tree parity, protection rules, queue, and artifact actions.

1. **Draft visibility.** Create a test draft under the protected `contents: write` job using only its `GITHUB_TOKEN`. With the run's job tokens, exercise the same paginated `GET /repos/{owner}/{repo}/releases` used by the workflow. Record what `contents: read` sees, but treat planning as provisional even if it sees the draft. The publisher must see the same ID and marker as a draft before and after an upload; a reader without push access must not see it. Finish the draft via the publisher and confirm the reader can now see the release, with the expected SHA, remote asset digests, and flags. Rehearse beta tag creation at the non-default-branch SHA and verify it does not change Latest. Check that a stable tag on the promoted commit can set Latest. If draft visibility or any other check fails, leave production off. Do not substitute a privileged token.
2. **Targeted retry.** After both producers succeed, induce a failed Linux smoke and retry just that job. Then interrupt a publisher after it creates the draft and uploads at least one asset. Retry only `publish`. Record the original run ID, producer artifact IDs, and file digests. Confirm GitHub exposes the original successful job outputs on the retry, the re-downloaded bytes match, and no producer runs. Verify the same draft ID is reused, matching uploads stay in place, only missing assets upload, and no duplicate release is created. Also verify that an unpublished full rerun or producer rerun cannot sign again. Missing original artifacts or outputs must block the retry.

Save the run URLs and results for the activation review, without logging credentials. Local tests and successful package builds do not satisfy either hosted gate.

## Enable and check the rollout

1. After the rehearsals, Android registration, secrets, protections, reviewer access, and workflow-tree check pass, set repository **Settings → Secrets and variables → Actions → Variables → `TAU_RELEASES`** to `true`. Make a fresh protected `trunk` push. Do not rerun a push that was skipped while disabled. Approve the signing and publishing jobs only after checking their expected inputs. If there is no stable release yet, verify that the first public release is `v0.1.0-beta.N`, a prerelease with no Latest stable.
2. Before a stable tag, install the beta from GitHub on clean test systems. Compare the public tag and marker to the intended SHA and workflow run. Verify the DMG, three archives, three update manifests, APK, and `SHA256SUMS` are present and their digests match the producer outputs. Check Developer ID, notarization and normal Gatekeeper launch on a clean Mac. Check both native Linux smokes and approve the APK through a browser on a certified Android test device, not just `adb`. Compare the APK certificate to the registered fingerprint. Check that a fresh profile starts on Stable. On desktop, expect the missing Latest error until the first stable release. Use another eligible `trunk` push to verify a same-signer beta update keeps pairing and drafts.
3. When the selected commit is ready, have a human promote it and push the newer stable tag. Verify that GitHub marks it Latest, all intended downloads work, and Stable and eligible Beta installs both see it. Check the desktop **Install update** then **Relaunch** path and Android's explicit approval. Verify the installed versions, retained local data, and that changing channels never offers a downgrade. Watch the next beta to confirm it leaves Latest on the stable tag.

## Recover or stop

- **Stop new releases.** Unset `TAU_RELEASES` or set it to `false`. Reject pending environment approvals and cancel queued or in-flight release runs. A variable change alone is not an emergency brake for a running job. Inspect GitHub for a draft or publication already written. This switch does not remove existing downloads or stop clients from checking them.
- **Plan, signing, upload, or original artifact failure.** Fix the cause. Start a fresh eligible `trunk` push or push a strictly newer stable tag on a reviewed commit in `main`. Use this path for missing or expired original artifacts, stale plans, canceled queue entries, or workflow-tree mismatches after promotion. Never move a stable tag, re-sign for an old run, or rerun all jobs to force a release (decision #268).
- **Failed Linux smoke or publisher.** Use GitHub Actions' [retry for the specific failed job](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs#re-running-a-specific-job-in-a-workflow), only while the same decision and both original verified artifact IDs and digests are available. Check which dependent jobs will run. Do not retry `decide` or either producer. GitHub allows reruns for up to 30 days and at most 50 reruns; artifact retention may be shorter. A superseded identity requires a fresh eligible push or newer stable tag.
- **Interrupted draft.** Inspect the draft ID, tag, target SHA, marker, and asset inventory. With the same original files, retry only `publish`. It reuses matching uploads and uploads missing assets. If a visibly failed upload left a `starter` asset, a release maintainer can remove just that failed asset after inspection. If the draft conflicts, leave it unpublished and investigate; don't relabel it, overwrite good bytes, or click Publish manually. If the release is already public, verify it instead of editing it. If users have a bad release, ship a fix with a higher version and code, not replacement bytes or a downgrade.
- **Lost or exposed key.** Stop publication first. Restore a lost key from the checked backup. For exposure, don't resume with the exposed key; assess affected downloads and notify users. A new MyGo key cannot update clients that trust only the old one. Plan a verified manual desktop reinstall. With the current Android pipeline, a different signing key cannot update the existing app in place. Plan package and signer registration and a user migration before publishing; an uninstall/reinstall clears pairing and drafts. If Apple credentials expire or are revoked, restore or replace the Developer ID and notarization credentials and reverify Gatekeeper. An Apple credential change does not replace the MyGo update key or Android signer.
