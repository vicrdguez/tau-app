# Review 8 visual checkpoint · not sign-off

Use the [clean-checkout recipe](README.md#reproduce-the-current-sheet-from-a-clean-checkout) for the current sheet. The historical Go commits below record provenance and are not needed locally.

## Joined verification

Clean joined commit `b9703cffb7d94e5f2d1d6ae301962ad95e1924d6`, tree `541bf2ca814a8d96757886e5d880878717225681`, includes the reviewed visual item and #214 (`d880378`). `nix run .#go-test` passed both normally and with `TAU_FINAL=1`. Strict non-update reproduced all 88 checked-in Go PNGs byte-for-byte and passed nine cache controls. The strict sheet includes all 54 pinned Rust frames with matching hashes.

The blocked intermediate `e2337452154f6e2c4f54094e55c72761763e9a39` lacked #214. Its only strict failures were `readback-answer/999x800` and `readback-answer/1280x800`, which showed `36 % shown` instead of the reviewed `35 % shown`. Both pass on the joined commit without re-recording.

[Rerun the matrix and Go gates](README.md#verify-a-new-integrated-go-source) on the release candidate. This receipt does not sign off packaging, desktop trials, or benchmarks. Unavailable desktop trials remain waived, not passed.

## Combined Review 8 capture and baseline

Clean capture source `00d87745e12da4b502c5cba15a32e14f5af59442`, tree `72d8bc70eed72ff5e5ed70d2dbe9ada7eb23838b`, includes #205 `29215a1`, nested-table #209 `812e071`, the actual whole-block reader `d215e305`, the actual fence/clip-at-line-limit implementation `907d6f1a` and audit `a5f95b9`. `2ca6181` is the earlier red-first fence test, not the provider. The capture is not live E2E.

- **Before update:** strict non-update was red against the old archive: 14 exact, 73 changed, one deliberately new (missing 720 fence golden), zero rejected. All 88 behavior and paint guards passed. The strict sheet had all 88 Go rows, 54 distinct pinned Rust images and nine control frames; the fence capture had no Rust pair. The six Home cold/warm controls used six real Peek visits and kept no guessed cold models. In the wide cold control the fence change is confined to the docked Peek; the wide warm control and both narrow pairs stayed byte-identical to the previous checkpoint.
- **Review and update:** compared changed frames against the archive, previous native checkpoint and pinned Rust pairs. Against the immediately previous checkpoint the 30 changed canonical frames changed inside existing fences or Mermaid fallback chrome; surrounding prose, focus, footer, notes and readback positions stayed fixed. Compared the new bare-prose frame separately, including both real Copy buttons and the full unbroken token. The 720 Ember and Light note drafts and hints are fully visible with the new fence above them. The other visible changes from the older archive are documented in the [scene comparisons](README.md#compare-actual-scenes). Explicit `-update` regenerated exactly the 88 reviewed PNGs byte-for-byte: 73 replacements, one addition, 14 unchanged (`7f6c45a`). These are regression baselines, not acceptance of the whole app.
- **Independent non-update:** on clean `72a1538210cda19396430408b6e44621ca393167`, tree `5d0086123e9ce63040eb8d79a8019754175c3794` (adds reader `f11990c`, audit `aea7acb` and the PNG commit), all 88 goldens and nine controls passed. On that source 999-DIP Project passed unmodified; same-size Start as Project failed `native golden changed`; deleting 720-DIP ordinary fence independently failed `read golden`. Both files were restored in the disposable negative-control clone.
- **Independent ordinary gate and E2E are separate:** ordinary `nix run .#go-test` on the first combined source was red on `yap` trailing blanks, the stale Conversation table-key/default-yank audit, and source-inspector clicks before the float settled. The subsequent `f11990c`/`aea7acb` join fixed the default-yank and table audit and verified the long-input source click; at that point the standalone table and committed-fence source clicks and `yap` remained red. The first combined source passed 13/13 selected remotely runnable journeys. The attachment-history journey was not rerun there because #214 was assigned a dedicated provider and replay.

Historical assembly record (only if the provider revisions are locally available): starting from the [resumed sources](#reproduce-the-resumed-sources) through the focused reader merge, the combined capture was built as follows:

```sh
for ref in e799852 907d6f1a a5f95b9; do git merge --no-edit "$ref" || exit 1; done
test "$(git rev-parse HEAD^{tree})" = 72d8bc70eed72ff5e5ed70d2dbe9ada7eb23838b || exit 1
test -z "$(git status --porcelain)" || exit 1
# Here the reviewed matrix command is red only for old/missing goldens.
# Advance to the independent comparison with the checked-in reviewed PNGs:
for ref in f11990c aea7acb 7f6c45a; do git merge --no-edit "$ref" || exit 1; done
test "$(git rev-parse HEAD^{tree})" = 5d0086123e9ce63040eb8d79a8019754175c3794 || exit 1
test -z "$(git status --porcelain)" || exit 1
```

Then run the [native matrix and Go gates](README.md#verify-a-new-integrated-go-source) without `-update` and keep the exit codes. Use a separate output directory for each source.

### History and source-inspector follow-up

The historical capture source for the two #214 replacement PNGs was `b0ad2080340a9ff81dc32ee54c962b6dfe7ffeee`, tree `c462bab3bec7c1fabe8eac6b2eccf2eeda1c85ba`. It joined the actual `1fb4f8b` reader, the `7db6763` fence-test follow-up, and the #214 fix `b4c668b`. Remote authenticated attachment history passed with the #214 provider. `yap` and the long-input and committed clipped-fence `Copy source` checks pass. The independent ordinary Go gate on this source was still red on the two standalone-table `Copy source` clicks before settle; closing-pipe and no-closing-pipe `yy`/`V y` copied the exact bytes before the click. #218 covers this remaining failure. The fix is outside this item.

This source's full non-update capture rejected no scene assertions. Only the 999/1280 readback frames changed: the basis still says `not shown to the end`, now `35 % shown` rather than `36 % shown` after the recorded-note anchoring change. The passage still clears the float by 12 DIP at all sizes; the chosen `revise` and inert early `y` are unchanged. The 720 readback, 720 Note and Light, fence probe and all nine controls were byte-identical. Reviewed both changed frames before an explicit targeted `-update` (`648fbc9`); the update reproduced those exact two PNGs.

Historical non-update verification source `1cb60cdd41d92e1bd6df9bc9091f69d6681453d5`, tree `115ec6af671141da38ea00cbf582abaa67ecddf2`, adds only the two reviewed PNG changes. Explicit non-update passed **88/88**, plus all nine cache controls. On a separate clone of that exact source, both wrong-Project and missing-fence negative controls failed for their expected reasons; both files were restored. The self-contained sheet has 88 Go frames (each equal to its checked-in PNG), 54 distinct pinned Rust images, and nine controls; no missing or rejected row. Ordinary `nix run .#go-test` independently exited 1 on `TestConversationTableYanksOriginalSource` only. The 13 selected remote journeys passed again; #214 passed separately as described above. This is a verified visual baseline, not a green ordinary gate or parity sign-off.

Historical worker assembly steps after the independent comparison source above:

```sh
for ref in 1fb4f8b 7db6763 b4c668b; do git merge --no-edit "$ref" || exit 1; done
test "$(git rev-parse HEAD^{tree})" = c462bab3bec7c1fabe8eac6b2eccf2eeda1c85ba || exit 1
# Optional #214 real-server rerun; System Events folder review remains skipped.
TMPDIR=/tmp nix run .#go-e2e -- -count=1 -v -run '^TestNativeAttachmentJourney$'
git merge --no-edit 648fbc9 || exit 1
test "$(git rev-parse HEAD^{tree})" = 115ec6af671141da38ea00cbf582abaa67ecddf2 || exit 1
test -z "$(git status --porcelain)" || exit 1
```

## Resumed checkpoint

The earlier render matrix below includes the #205 editor fix but predates both the Review 8 reader and fence. No goldens changed in these earlier runs.

| Clean source and check | Result |
|---|---|
| `1fd70c41f46d75513545f429a92e57fd2ddad392`, tree `1b4dd002d67e40637c88764dbd525e974a2ef02f`. Complete non-update `-visual`. | **Red against the archive:** 14 exact, 73 changed, zero missing; all **87** scene assertions passed. The additional ordinary-fence probe rejected on the then-expected clipping behavior. #217 supersedes that expectation; it does not change this run's status. Six cold/warm Home and three cold Conversations control frames passed. The sheet's 88 rows retain the rejected probe; the 73 diffs are not permission to rebless. |
| #205 after source vs its first parent `2346414a8bc47733705e3b50de14734898985034` (tree `a92fada5af07bbfe81a3a783fee423ad6422ef25`). | Both previously rejected 720 frames now fully paint, Ember and Light. Focused note reveal reports field y699–741, full `Esc jk leave Insert` hint y747–763 above the footer at y774, unchanged 15-DIP reading inset. The tinted list and preceding local note still sit above the live editor; its third draft is counted and Answer is inert. Both 999 and both 1280 frames were byte-identical before/after. Before: y768–784 hint clipped in both rejected 720 frames. |
| Same after source, ordinary `nix run .#go-test`, real-server journeys and negative controls. | **Go gate red** on the old `TestConversationWrappedMotionAndMultibyteVisual` contract only. **E2E red** on reopened attachment history (#214); 13/14 remotely runnable journeys passed (see [trials](trials.md)). 999-DIP Project matched independently; substituting Start gave `native golden changed`; independent removal gave `read golden`; restored it. 54/54 pinned Rust reference hashes checked from the previous complete rerender. |
| `80a48df4744e20295a026738a9756aa2a9c8913c`, tree `fa4d7b1d70e9cad2258af7f960f232a91cf59847`. Adds actual `812e071` (#209) and `d215e305` (R8 reader) to the source above. Focused fixtures, no second full capture. | **Focused run red** (#218): long-input and standalone-table `K` source inspectors render `Copy source`, but the fixture cannot click its middle. Reproduced in isolation. Exact standalone `V y` and `yy` passed before the click, and both terminal nested-table yanks passed. Whole-block movement, whole-block Visual tint and source yank across resize, retired character keys, explicit yank objects, native mouse selection, #152 first append, and Project reader and modal editor controls passed. No final key-audit or full gate result on this tree. |

R8 reader evidence keeps the two input paths separate. Vim `v`/`V` tint and yank the full source block(s), not visual lines or glyphs. `yiw`/`yaw` and `yis`/`yas` are explicit word/sentence yank objects and can copy less without moving the stop. Mouse drag painted and copied only `é🙂` out of the multibyte fixture; native Shift+End extended that selection to the full text, with no reader-stop movement. That does not bring back Vim character navigation. Project option editing retains its existing grammar. The approved block-only behavior is not a waiver for the source inspector.

#210 is a transition difference, not a mismatched steady-state frame. With a new valid target pending, Go blanks Peek for the 300 ms settle, while Rust keeps its previous shown target. In the mounted Go narrow-float check `j` immediately discards the previous decision body; Enter before paint does not navigate. After settle, Enter opens exactly the shown decision. The action is pinned to what was drawn, not the pending row. The Peek sheet row calls this out; it does not use a settled PNG to claim a timing pass.

### Reproduce the resumed sources

Use an isolated clone as below, not a merge onto an item or integration branch. Commits listed here must be in the source repository's object database. Merge metadata can change the join commit; verify the tree and clean checkout. Run the [native matrix and ordinary gate](README.md#verify-a-new-integrated-go-source) on the after source, with the archived pinned Rust output. The diagnostic sheet uses `--allow-incomplete --require-ordinary-fence`; strict sheet generation exits 1 for the rejected probe.

```sh
out="$PWD/.parity-r8-resumed"  # choose a new directory
mkdir "$out"
git clone --shared --no-checkout "$(git rev-parse --git-common-dir)" "$out/source"
cd "$out/source"
git switch --detach aae546d68d9a8de330397ade42b3e9f744c380a4
for ref in 85d7b1b f689ee8 9e5f33d a39483d 3905307 6828d74 ce535cd 13c50e3 825f0f0; do
  git merge --no-edit "$ref" || exit 1
done
# Before #205: these two scenes reject at 720 only (use a separate output directory).
export TAU_ASSETS="$(nix build --no-link --print-out-paths .#assets)"
export CGO_ENABLED=0 GOTOOLCHAIN=local GOENV=off GOWORK=off
go test -mod=readonly ./go/internal/app \
  -run '^TestNativeScenes$/^(decision-note-insert|decision-light)$' -count=1 -v \
  -args -visual-out "$out/before205"
git merge --no-edit 29215a1 || exit 1
test "$(git rev-parse HEAD^{tree})" = 1b4dd002d67e40637c88764dbd525e974a2ef02f || exit 1
test -z "$(git status --porcelain)" || exit 1
# Now run the matrix and ordinary gate before adding the reader.
# Separate focused reader run (same toolchain and assets):
for ref in 812e071 d215e305; do git merge --no-edit "$ref" || exit 1; done
test "$(git rev-parse HEAD^{tree})" = fa4d7b1d70e9cad2258af7f960f232a91cf59847 || exit 1
test -z "$(git status --porcelain)" || exit 1
go test -mod=readonly ./go/internal/app ./go/internal/keys \
  -run '^(TestConversation|TestFM11Conversation|TestProjectReader|TestModalEditor|TestMarkdownFirstStreamAppend|TestDecisionFA7VisualBytes)' \
  -count=1 -v
```

The combined-capture steps above continue from this reader source. #214, #218 and the #215/#216 audit integration are tracked in their own items. The desktop waiver is limited to unavailable trials.

## Earlier renderer checkpoints

These receipts mount the real native renderer, first delivered in `6542c9a41b516da5810ccc2ce4c082de9ed3dbd7`, plus the guarded-link repair `825f0f07056dfdd7ddd4308be0ace7f63debbdb5`. They predate the #205 fix and both Review 8 providers. Their failures stay attached to those sources.

### What ran

| Clean joined source and check | Result |
|---|---|
| First native renderer + catalogue `ce535cd` + archived scene guards (`10a96750084e0090e047c5938feba8afe34f2c0a`, tree `97185d43124e984dd3f75427e442a72608a7d63f`). Non-update first. | 14 exact, 67 changed, six rejected (Insert and Light at all widths). The old substring wording and nested-row anchor were not valid for a whole-list note. Six real cold/warm Home controls passed. |
| Renderer with guarded clicks, actual #199 hint test and this item's updated guards (`1a292ca78a593634a784de13de8721cd02f8acaa`, tree `e229f043e2afa528c06fb0b6d97536d72574c1e6`). Explicit non-update. | **Red:** 14 exact + 71 changed = 85/87 scenes accepted by behavior and paint guards, two rejected (#205 at 720 in both variants), no missing scene. Six Home and three cold Conversations controls passed. The extra 720 #191 probe was rejected separately. Strict sheet: 88 rows, 3 rejected; `--allow-incomplete` shows them, not a pass. |
| Same source, full `nix run .#go-test` | **Red:** historical `TestConversationWrappedMotionAndMultibyteVisual` and the two #205 narrow subtests. The explicit #191 raster probe is separate from the non-rastering packaged gate. |
| Separate key-audit join `454de8abcddc3a491257905548890ffa7635c37f`, tree `f8a5f0bd1fc3c86cf739dd398d6346e26f39610c`, actual `3967756` through `617cd7a` | **Red** in ordinary and `TAU_FINAL=1 nix run .#go-test`: the same wrapped-motion and #205 failures, the old linewise `V y` contract, and #207 (both `yy` and `Vy` drop the final ` |` from a standalone Conversation table). #198's old line contract is superseded by an owner decision; the failures are historical evidence, not a test of the new implementation. #207's exact-source failure is independent. The earlier `3967756` audit also had a stale Conversation keyboard-pan assertion and a Decision `<C-f>` probe failure; neither occurred at its successor `2d1c48f`. |
| Rust `c9a943f4e0b81565980fb7ef8071a59e611b3d7f` rerender and negative controls | **54/54** Rust byte hashes matched. On the native source, 999-DIP Project matched its checked-in PNG; substituting the same-size Start PNG failed `native golden changed`; deleting Project independently failed `read golden`. Restored Project. |

### What the earlier review shows

- **Decision.** Same recorded top-level list and two prior drafts. Native paint tints the entire list (not the old substring), and docks the new editor after the final list row and its existing draft. Field X is exactly 15 DIP inside the reading column. Draft count stays 2 until typing, then 3; the full value and native Insert focus stay, Answer is disabled. At 1280/999 the exit hint ends at y763 inside the stage. **#205:** at 720 it runs y768–784 with a stage ending at y774; the input itself fits at y720–762, but the footer hides 10 DIP of the hint. Both PNGs remain rejected. FK5 readback clearance is 12 DIP at 1280/999/720; the spring/resize probe also kept it, preserved the target/focus, and did not send on early `y`.
- **Notes and source.** `TestFA7MarkdownPassageGeometryAnchorsAtBlockTopAcrossResize` checks tint from the whole block start, and `TestFA7MarkdownDisplacedNoteDrawsLeader` checks the actual leader pixels. `TestMarkdownBasisMouseCopiesOnlySelectedTextAndNotesWholeBlocks` and `TestDecisionFA7VisualBytesSourceAndWholeFence` distinguish partial native Copy from the whole original block(s) for notes, including source-visible and original Mermaid fence spans. The separate authenticated receipt in [trials](trials.md) confirms original UTF-16 offsets across a non-BMP character. Cross-block reference links and footnotes still do not resolve in Decision.
- **Selection, links and hostile input.** First append and three subsequent states had the same 1,560 highlighted heading pixels; plain Copy `Heading`, Markdown Copy `# Heading` each time (#152). FS6 painted 719 coral page-title pixels and 730 rose H1 pixels; zero coral or muted H1 pixels. Prepared display keeps single breaks in prose, lists and quotes, formats known inline tags, keeps unknown tags literal and exposes bidi/zero-width controls including decoded entities; the old app-authored inline runs/projection are gone. `TestFS4MarkdownEscapesAndOriginalCopy` checks Copy from hostile code gives the visible escapes plus the final newline. The source remains original. All four positive prose/table link clicks (Decision/Conversation) opened the guarded float; Enter did not launch, fresh `y` launched exactly the shown URL. Mermaid probes kept open fences as code; real closed supported SVG and real broken fence/reason stayed distinct, with exact source Copy for both closed cases and no remote image/link activity.
- **Tables.** The physical wheel probe in Decision moved header X 225.4→150.4 DIP and painted ink 238→163 px at constant Y=238; Conversation moved 265.4→190.4 DIP and ink 278→203 px. Additional ±20 and reverse wheel restored position. `zh`, `zl` and counted forms did not pan; neighboring table, prose, focus and authority did not move. Decision `y` copied the exact original fixture table, `V` across prose and table copied the exact combined source, and native Cmd-C on a panned cell copied only the selected cell text, not the entire table. Conversation exact standalone source Copy is separately red (#207); a wheel pass does not cover it.
- **Home / Start / variants.** Compared all three widths against pinned Rust and the archived Go scenes. Home's `Needs you 3` remains plain; the only filled count is in the docked Sidebar or hidden-Sidebar footer (#197). The genuine six visits populate Sonnet on #4 and Opus on #7, not the change head; work rows retain IDs, known reasons/times and don't guess unknowns. Both narrow cold/warm pairs are byte-identical to the previous Home receipts; the 1280 left 840 DIP is identical, while the docked Markdown Peek changes. Start has the actual accessible `New` path and unfilled controls at bottom left; Light and Soft were inspected as well as Ember. The suite checks grouped `waits on you` exactly, real stream/Outbox behavior, measured histogram gaps, and attach review. Connect's mounted failure and redaction tests passed; no new Keychain or OS-picker claim.

## #191: approved appearance and observed difference

Review 8 chooses the native header on both fences, with muted language at left when present, Copy at right, rounded hairline inside the reading column, 13/20 code and mapped syntax colors. Rust has a left gold rule, right gold label, square corners, no Copy and bleed. **#217 correction:** the pinned native renderer wraps at spaces and also emergency-wraps a sufficiently long unbroken token. Keep that observed behavior; don't add `BreakAll`, a custom renderer or a pin change to force the earlier clipping assumption. Copy must give the entire body. Mermaid is separate. The 2,000-line pre-pass must close a fence left open by truncation so its Copy works; verify on the final provider.

`TestNativeOrdinaryFence` mounts production Markdown between two plain paragraphs at **720×800**, uses locale `en-US` for native `Copy code`, and pins the reading column to 688 DIP. This is an unpaired Go probe. Rust's real Decision JSON fence is still available in the separate Decision-long row; there is no Rust capture of the probe input.

The old red probe used a 247-letter token and an incorrect clip expectation. The revised guard (`e799852`) uses 300 unbroken letters and keeps header geometry, exact clipboard and frame checks. On clean `b3687cc9959ea233b254dbc52d0f72856e71bc82` (tree `de426686e2ab8331c85f96310fb08f0dbfda0785`, the focused reader source above plus `e799852`), the token occupies three 20-DIP lines, an increase of 40 DIP over the short token. The spaced line adds another 20 DIP. Changing just the token suffix changes 141 pixels **inside** the frame and zero outside; both Copy buttons return their complete bodies (48 and 445 bytes). Both frame edges still painted gold there, so that PNG stayed rejected. With actual `907d6f1a`, both rounded hairlines pass, and the same dimensions, suffix containment and full Copy values still hold. The new baseline contains that actual frame. The fence provider also checks the cut-end bridge for a committed clipped fence and distinguishes a still-open stream, where Copy must remain disabled until it closes. To reproduce either single probe, use the corresponding clean source above:

```sh
go test -mod=readonly ./go/internal/app -run '^TestNativeOrdinaryFence$' -count=1 -v \
  -args -visual -visual-out "$out/fence-guard"
```

### Reproduce the earlier renderer checkpoint

On macOS with Nix, Python 3, Go 1.27.3, and the listed commits in a clean repository's Git object database, from its root. This creates an isolated clone under a new repo-relative output directory. The reconstructed merge IDs can differ because of Git metadata; compare the trees. No local worker paths or uncommitted product sources are inputs.

```sh
out="$PWD/.parity-r8-checkpoint"  # choose a new directory
mkdir "$out"
git clone --shared --no-checkout "$(git rev-parse --git-common-dir)" "$out/source"
cd "$out/source"
git switch --detach ef35fef9bdeeb416a9851e5e9bf6612bc7c86073
for ref in dba33c5 89fc9b2 c4f9dbb 7bade86 b76bf8b 85d7b1b f689ee8 9e5f33d bc2574e 3905307 6828d74; do
  git merge --no-edit "$ref" || exit 1
done
test "$(git rev-parse HEAD^{tree})" = d98fe1d75d7557bf8c017a994ca843d9b8368671 || exit 1  # queue 7743f95
for ref in 6542c9a ce535cd 13c50e3f20a31c59d8dd1e7af1819a215a178944 a39483d 825f0f0; do
  git merge --no-edit "$ref" || exit 1
done
test "$(git rev-parse HEAD^{tree})" = e229f043e2afa528c06fb0b6d97536d72574c1e6 || exit 1
test -z "$(git status --porcelain)" || exit 1
git show -s --format='%H %T' > "$out/source.txt"
export TAU_ASSETS="$(nix build --no-link --print-out-paths .#assets)"
export CGO_ENABLED=0 GOTOOLCHAIN=local GOENV=off GOWORK=off
bash go/testdata/parity_rust.sh "$out/rust"
go test -mod=readonly ./go/internal/app \
  -run '^TestNativeScenes$|^TestNativeHomeCache$|^TestNativeOrdinaryFence$' -count=1 -v \
  -args -visual -visual-out "$out/raw" > "$out/visual.log" 2>&1
nix run .#go-test > "$out/go-test.log" 2>&1
```

The last two commands exit 1 on this checkpoint. Keep those logs. To review the exact captures without approving them:

```sh
python3 go/testdata/parity_sheet.py --rust "$out/rust" --go "$out/raw" \
  --go-source "$(git rev-parse HEAD)" --out "$out/sheet" \
  --require-ordinary-fence --allow-incomplete
open "$out/sheet/index.html"
```

The 88-row `index.json`/`index.html` and all PNG links are relative. Omit `--allow-incomplete` to enforce the sheet's missing/rejected checks. Use the [archived recipe](README.md#reproduce-the-archived-sheet-from-a-clean-checkout) separately for the 87 before frames. To reproduce the separate key gate in the disposable clone, merge `617cd7a6ad8e4ce92bae5d530ef18d45e51e5ae0`, confirm tree `f8a5f0bd1fc3c86cf739dd398d6346e26f39610c`, then run `nix run .#go-test` and `TAU_FINAL=1 nix run .#go-test`.

This recipe intentionally reconstructs the old red source. Use the resumed-source recipe above for #205 and the clean whole-block reader.
