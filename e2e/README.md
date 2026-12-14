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

Pinned `6041b45f` opens the chat in compact mode and resumes it in that mode. `1ef1f65` supports the same chat but rejects `entryView`, so the first open retries in ordinary mode and re-entry stays in that mode. `8071964f` has no `serverChat` and must show the update-required state without attempting a lookup or open. The test uses authenticated discovery and reports the observed wire mode; a pass with an older host does not verify compact mode.

## Adding a journey in this package

- `newServer(t)` starts independent state; `s.URL`, `s.Home`, `s.PairingCode(t, device)` and `s.Script(t, steps...)` are the setup API. `s.Crash(t)` / `s.Restart(t)` preserve the home and loopback address. A device that successfully paired before restart must reuse that profile or pick a fresh name, not pair again under the same name.
- `dial(t, s, address, device)` pairs through the actual client and returns a single-threaded client pump. `a.until(description, predicate)` observes its model; `a.write(write)` waits for a done receipt. Use `a.Client.Send` directly when testing other dispositions.
- `launchWindow(t, "--demo")` launches the tagged app in a fresh profile; omit `--demo` for Connect. `launchPairedWindow(t, s, address, device, edits...)` pairs a separate disposable profile before launching. Use `w.Run` for CLI commands, `w.Key` for keypresses, `w.Wait` / `w.Visible` for native observations, and `w.Element` to get a ref from a labeled snapshot row. Native profile seeding uses `t.Setenv` and must stay serial.
- Use `-count=1` to run against fresh state rather than reuse a cached success. Do not log pairing codes, tokens, raw provisioning output, or arbitrary Connect snapshots.

The separate live client attachment test is not duplicated here. Run it explicitly with the pinned server: `TAU_ATTACHMENT_E2E=1 go test -count=1 -tags attachment_e2e ./internal/client -run '^TestAttachmentE2E$'`. The native attachment journey is in `.#e2e`. Its folder-dialog subtest uses Conversation's `Attach folder` control, not Start's `Attach folder…`. The subtest requires `TAU_NATIVE_PICKER=1` and macOS System Events accessibility permission. Without that trial a green attachment test is not proof of the native picker.

Run on an unlocked desktop: OS window focus gates actual polling. The automation protocol sends key and committed-text events, not OS key-repeat flags, IME preedit/candidate events or native window resize. The sidebar Peek float is not a resize test of the narrow stage; the latter and the OS input paths still need a desktop trial. The focused readback timer tests, not OS timing, cover 399/400 ms. These journeys do not replace the three-width/variant golden matrix or manual usability trials.
