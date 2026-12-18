# Desktop acceptance journeys

Run on a desktop session from the cumulative checkout:

```sh
TMPDIR=/tmp nix run .#e2e -- -v -count=1
```

The launcher supplies the flake-pinned `TAU_BIN`, built `TAU_EXTENSIONS`, and `TAU_ASSETS`. For a direct run, set those variables to the same paths and use `go test -tags e2e ./e2e -count=1 -v`. A missing server, binary, extension needed by a journey, or usable native window is a failure, not a skip. Untagged tests and release builds do not start these processes.

- `TestLiveClientReconnect` drives the actual `client.Pair`, `Dial`, `Send`, `Show` and `Reconnect`. A loopback relay keeps only the reader cut while a second device advances the restarted server. With ascending history held, both reconnects must use the same contiguous `after` without `initialEntryLimit`, even after seeing newer entries. The client backfills the exact gap and retains the newest reply. Resume and gap reads keep `entryView: "compact"` on the pinned host and omit it on the legacy host. The relay never manufactures a Tau frame or receipt.
- `TestLiveClientCompactWindow` checks for a cold `open` with `initialEntryLimit: 6`, `entryView: "compact"` and no `after`. On the pinned host, the first frame shows an inline answer and a deferred position without a history read. Explicit `Older` requests compact history at the first frame's `before` and keeps an oversized older entry deferred. The older v1 host refuses the compact open, so the reader retries with `initialEntryLimit: 0` and no `entryView`, loads six positions from the live-only frame's `before`, and follows the cursor at the same bound on `Older`. On both hosts a new reply arrives while history is blocked, and reopening resumes from the latest held entry without rereading history.
- `TestLiveClientSummaries` declares Home model demand on a fresh reader without opening Stage or Peek. Its first complete poll reports the peer's aborted run as stopped and the running conversation's assigned model, with one observed list request and no metadata opens.
- `TestNativeWorkflowReadback` uses the actual tagged app and mygo automation. A real W2 decision reaches Home and Decision; an unrelated inbox update leaves focus in the open readback. Enter sends nothing; fresh `y` sends one answer for the depicted basis and pick. A separate client's `Watch` verifies the recorded answer and device.
- `TestNativeStartEditorFocus` checks committed text, a multibyte caret, physical `jk`, undo groups, Alt+p focus/caret restoration, and blur/shutdown with an open editor session. `TestNativeStartCreateOpensConversation` yanks and pastes through the native clipboard, then submits the stock prompt. Confirmed #9 shows the submitted text in Conversation; the Sidebar button named `New` opens a focused, empty Start. The plus is an icon, not part of the accessibility name. The real paired Composer journey also holds the host's create reply to check that Start stays pending and a second submit cannot issue a second create.
- `TestNativeConnectPairsWithoutExposingCode` types through native Connect, checks invalid-address feedback and masked code, pairs with the actual pinned host, and reads authenticated Home. It checks that the stored credential is absent from `client.toml` and native accessibility without printing either credential.
- `TestNativeAssistant` opens Tau Assistant from a real paired, zero-project Home. It explicitly selects `faux/echo`, sends with Cmd-Enter, sees the real provider reply, and verifies that Back and reopening keep the transcript and an unsent draft. The relay checks that the window sends only one input and makes no project or attachment writes. On an older host it still pairs, then checks the update explanation and return to Home instead of skipping.
- `TestNativeReadbackClosedBasisVeto` checks committed multibyte note input, hint movement with the Note editor still focused, and an unsent draft on return. A separate window tries a pick/`y` burst, Enter and a click against the real basis. Another paired device closes it; the window reports that its choice was not sent, a fresh `y` cannot send it, and closing readback restores Decision focus.
- `TestNativePairedProjectsHints`, `TestNativePairedComposerHints`, the live Decision hint cases and `TestNativeChartFactHints` compare before/after paint on real window rows. Physical labels move the cursor, not the route; Escape cancels and editor input stays intact. Projects, Decision and Composer exercise return jumps. An explicit Enter opens a Project or Chart picker; an explicit send writes exactly once to Tau. Set `TAU_E2E_CAPTURES` to an existing private directory to retain the non-Connect PNGs.
- `TestNativeConversationFillsResumeGap` restarts the server, advances the real conversation on a separate device, then sees the gap marker, the missing reply and the retained newest reply through the native reader. `TestNativeConversationFollowStopAndOutbox` checks follow pause, `G`, server-observed abort and an offline send shown as unsent.
- `TestNativeConversationRenameAndFold` checks the stream rename and tool folds. `TestNativeSidebarPeekDoesNotOpenStage` checks empty Start Peek and a read-only sidebar float; paired Projects checks the wide rail. `TestNativeTimelineAndFaultPeek` requires the real Faults page and its error preview. `TestNativeDemoDecisionAndSidebar` and `TestNativeProjectAndCommands` cover the since-line, earlier notes, sidebar authority, Bind controls, palette, which-key and Settings.
- `TestNativeHomeGroups` and `TestNativeGroupedConversations` require populated fixture pages. `TestNativePairedConversationsPoll` requires both the live initial list and a later peer-created row without stealing focus. `TestNativePairedChartPoll` checks that the actual host has measurements and that the live app paints them. `TestNativeProjectMetricsChartGap` separately requires a populated stock plot with unknown and missing buckets. None of these assertions substitutes UI automation focus for platform window focus.

## Focused live-client checks

Run the same three journeys against the pinned compact host and the older v1 host without changing the lock:

```sh
TMPDIR=/tmp nix run .#e2e -- -run '^TestLiveClient' -v
TMPDIR=/tmp nix run .#e2e --no-write-lock-file \
  --override-input tau github:vicrdguez/tau/8071964fc7c06f2a4c9922c4b68c67c3e64be40c \
  -- -run '^TestLiveClient' -v
```

The pinned run reports one cold-open attempt and six first-frame positions. The override reports two attempts and zero first-frame positions after fallback. Neither command opens a native window.

## Running just Tau Assistant

Run on an unlocked desktop against all three server builds without changing the lock:

```sh
TMPDIR=/tmp nix run .#e2e -- -run '^TestNativeAssistant$' -v
TMPDIR=/tmp nix run .#e2e --no-write-lock-file \
  --override-input tau github:vicrdguez/tau/1ef1f652cd380602151d0b53d82cac574219c159 \
  -- -run '^TestNativeAssistant$' -v
TMPDIR=/tmp nix run .#e2e --no-write-lock-file \
  --override-input tau github:vicrdguez/tau/8071964fc7c06f2a4c9922c4b68c67c3e64be40c \
  -- -run '^TestNativeAssistant$' -v
```

Pinned `4943ca60` opens the chat in compact mode and resumes it in that mode. `1ef1f65` supports the same chat but rejects `entryView`, so the first open retries in ordinary mode and re-entry stays in that mode. `8071964f` has no `serverChat` and must show the update-required state without attempting a lookup or open. The test uses authenticated discovery and reports the observed wire mode; a pass with an older host does not verify compact mode.

## Live Keel passage history (macOS)

Run these serially on an unlocked macOS desktop. The launcher builds Keel alongside W1 and W2. Only model tool calls are scripted. The desktop is normally paired, and the relay delays or drops real replies without changing the server's data. The pinned run requires publication evidence; only the explicit legacy run expects it to be absent.

```sh
receipts=$(mktemp -d /tmp/keel-212266-options-refresh.XXXXXX)
mkdir "$receipts/pinned" "$receipts/legacy"
TAU_E2E_LEGACY_PUBLICATIONS= TMPDIR=/tmp \
  TAU_E2E_CAPTURES="$receipts/pinned" TAU_ATTACHMENT_RECEIPTS="$receipts/pinned" \
  nix run .#e2e -- -run '^TestNativeKeelPassageHistory$' -v
TAU_E2E_LEGACY_PUBLICATIONS=1 TMPDIR=/tmp TAU_E2E_CAPTURES="$receipts/legacy" \
  nix run .#e2e --no-write-lock-file \
  --override-input tau github:vicrdguez/tau/6041b45f85fbce2c4864a5a004d2be8c5c7f93a7 \
  -- -run '^TestNativeKeelPassageHistory$' -v
```

The verifier's first pinned run at `d9666eb7bea3a3ff81de3a132066e2afab1a1643` failed with `Send client.Start: workflow options need attention`; the next four passed (`/tmp/keel-verify-215915.LenhbU/pinned.log` and `pinned2.log`–`pinned5.log`). The journey now reads the initial Keel options after the bound project row arrives, then waits after `SetOptions` for the refreshed options to show all five `faux/echo` values and no validation errors before starting.

Three consecutive pinned runs and one legacy run passed with desktop integration `d7ba44ddb01e10ae3ec3bb0ba4b878c363ff3621` and acceptance source `b4a938d8a6111b959398de7f20ec290eb990e1e2`. The repeated pinned commands differed only in capture and receipt directories (`pinned`, `pinned2`, `pinned3`). The [`passage_history_darwin_test.go`](passage_history_darwin_test.go) blob was `8711a082c77ad90c6fdd61c6c1611be1bd826c2c`. The [`observer_test.go`](observer_test.go) blob was `d122e5105650ed2df38542bac72c2a86e3d23ebd`.

- **Pinned Tau `4943ca607879ca9c58b7a607acd342df7675d8f2`.** Four real publications in `keel:14:design` linked bases 76, 63, 50, and 37. The desktop showed context and unchanged folds. A genuine delayed review-2 reply left the read-only preview on review 3 with identical row position and pixels. Review 2's recorded note showed that the desktop had applied the reply. One more explicit step reached review 1, skipping review 2's identical wording. The current and earlier PNGs painted magenta and blue, respectively, after the source file was removed. The original draft survived the return to the current review.
- **Pinned readback and recovery.** The inspected frame showed `entry 76 · 477 characters · unchanged text folded`, the original draft `Keep this label visible — café.` on `Keep a green switch.`, the selected `decline`, and device `passage-reader`. Enter sent nothing. One fresh `y` sent exactly one answer request for `keel:14:design#4` at basis 76. The relay cut the successful reply; the desktop reported the recorded answer without resending. A separate paired device read the answer directly from Tau and verified the unchanged full source, basis, choice, device, exact annotation text, and whole-source UTF-16 range `[284,304)`. The UTF-8 start in the same source is 287.
- **Pinned supersession.** After the sidebar decline, the same window opened a separate toolbar review on the same bound project. The paired owner sent normal input to the designer (conversation 85, submission 126) while `keel:85:design#2` at basis 121 was open. Keel ran `propose` and published `keel:85:design#3` at basis 132, linked to #2. The desktop left the #1 preview and showed #2's wording with the original draft, `Keep the tool labels visible.`, marked not sent. The Answer shortcut reported `this request is no longer open`, opened no readback, and sent nothing.
- **Pinned stale detail.** A second paired client had sent its only detail request for #2 while #2 was open. The relay held the successful reply until that client saw #2 marked superseded by #3 in its live inbox projection, with no detail text yet. On release, the exact #2 text and basis arrived without changing that status or restoring answer authority.
- **Legacy Tau `6041b45f85fbce2c4864a5a004d2be8c5c7f93a7`.** Revised review `keel:14:design#2` showed ordinary text without comparison controls. The inspected Answer frame showed `entry 50 · 464 characters` and no fold warning. The test does not pin reading progress, and the legacy run sends no desktop answer.

The reruns saved logs (`pinned.log`, `pinned2.log`, `pinned3.log`, `legacy.log`) and private non-Connect captures under `/tmp/keel-212266-options-refresh.vOuJLQ/`. Compare `pinned/keel-before-supersession.png` and `pinned/keel-after-supersession.png`, or inspect `pinned/keel-readback-notes.png`, `pinned/keel-readback-decline.png`, `pinned/keel-answer-recovered.png`, and `legacy/keel-legacy-readback.png`. Readback checks use access text and the selection's painted change, not the float's unreliable automation `offscreen` bit (#319).

The desktop blocks a new answer on the superseded review; the test does not send a stale write to Tau or hold a native mouse press across replacement. The delayed open detail goes to the second paired client, not the native window. `TestDecisionHistoryNativeLateAndStale` covers release of an already-pressed control after replacement. The focused app and client tests also cover inbox projection, invalid chain evidence, write fences, and other answer recovery paths. These eight tests passed on the integration source before this e2e-only change:

```sh
TMPDIR=/tmp go test -count=1 ./internal/app ./internal/client \
  -run '^(TestDecisionHistoryNative(LateAndStale|InvalidatedChain)|TestInboxFixtureSupersedesWatchedDecision|TestDecisionPublication(RefreshAndStaleDetail|EarlierReadCannotLiftWriteFence|RecoveryUsesRealDetail)|TestDecisionDraftReceiptsAfterLostReply|TestWriteRuntimeUnknownAnswerUsesReadsNotAnotherAnswer)$' -v
```

## Adding a journey in this package

- `newServer(t)` starts independent state; `s.URL`, `s.Home`, `s.PairingCode(t, device)` and `s.Script(t, steps...)` are the setup API. `s.Crash(t)` / `s.Restart(t)` preserve the home and loopback address. A device that successfully paired before restart must reuse that profile or pick a fresh name, not pair again under the same name.
- `dial(t, s, address, device)` pairs through the actual client and returns a single-threaded client pump. `a.until(description, predicate)` observes its model; `a.write(write)` waits for a done receipt. Use `a.Client.Send` directly when testing other dispositions.
- `launchWindow(t, "--demo")` launches the tagged app in a fresh profile; omit `--demo` for Connect. `launchPairedWindow(t, s, address, device, edits...)` pairs a separate disposable profile before launching. Use `w.Run` for CLI commands, `w.Key` for keypresses, `w.Wait` / `w.Visible` for native observations, and `w.Element` to get a ref from a labeled snapshot row. Native profile seeding uses `t.Setenv` and must stay serial.
- Use `-count=1` to run against fresh state rather than reuse a cached success. Do not log pairing codes, tokens, raw provisioning output, or arbitrary Connect snapshots.

The separate live client attachment test is not duplicated here. Run it explicitly with the pinned server: `TAU_ATTACHMENT_E2E=1 go test -count=1 -tags attachment_e2e ./internal/client -run '^TestAttachmentE2E$'`. The native attachment journey is in `.#e2e`. Its folder-dialog subtest uses Conversation's `Attach folder` control, not Start's `Attach folder…`. The subtest requires `TAU_NATIVE_PICKER=1` and macOS System Events accessibility permission. Without that trial a green attachment test is not proof of the native picker.

Run on an unlocked desktop: OS window focus gates actual polling. The automation protocol sends key and committed-text events, not OS key-repeat flags, IME preedit/candidate events or native window resize. The sidebar Peek float is not a resize test of the narrow stage; the latter and the OS input paths still need a desktop trial. The focused readback timer tests, not OS timing, cover 399/400 ms. These journeys do not replace the three-width/variant golden matrix or manual usability trials.
