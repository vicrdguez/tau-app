# Native Go / Rust visual review · #15

**[Review 8 visual receipt](review8.md#joined-verification), not parity sign-off.** The joined verification reproduced all 88 checked-in Go PNGs byte-for-byte. These are the [original Review 8 captures](review8.md#combined-review-8-capture-and-baseline) with two #214 readback replacements. The join did not change any PNGs.

## Final acceptance · Review 8

**App acceptance source:** `172675cf0662c8a2430c0547a54bf5be37b3e6a0` (tree `0233f57b8bfdfc82d5d4edf18bea5264bf3bfde1`). All nonwaived gates passed: Keel Rust lint/test; exact-SHA ordinary and `TAU_FINAL=1` Go checks (standalone and independently verified for #120); 88 byte-exact Go goldens, nine cache controls, 54 pinned Rust rerenders and the restored negative controls. All 16 nonwaived end-to-end journeys passed, covering native Demo and authenticated real-server paths (including #214 attachment history). An independently paired device verified 1,851,162 PNG bytes. The arm64 Go release and bundled executables matched byte-for-byte; isolated Demo and the offline Nix checker passed. Linux was evaluated, not run.

**Waived, not passed:** six of the 22 listed journeys needed the unlocked foreground: Home groups, grouped Conversations, Timeline/Fault Peek, paired Conversations, paired Chart and the Project Metrics gap. The optional `folder_review` subcase was skipped under the same desktop waiver. No physical trials are claimed; see [the trial limits](trials.md).

**Measurement source:** `df330c03f7024fdb28fcda937d82abf066aabb48` changes only the report tool (#228); the Rust executable, Go executable and bundle, and shared assets have the same Nix derivations as the accepted products. The [final build report](../build/df330c03f7024fdb28fcda937d82abf066aabb48-Victors-MBP/report.md) has all 60 eligible samples from this Mac. Go's clean release median was 12.93 s versus Rust's 130.76 s; Rust's one-line edit was slightly faster, and packaging ranges overlapped. Go's bundle was smaller, but its app and test line counts were higher. These results describe the measured builds on this machine, not the languages in general.

## Reproduce the current sheet from a clean checkout

On macOS with Nix and Python 3, run from the repository root. Choose a new output directory. The recipe uses the checked-in Go PNGs and the pinned Rust ancestor. `--go-source` labels the joined commit that reproduced those PNGs. No historical Go commits, worker checkouts, or Go build are needed.

```sh
out="$PWD/.parity-review"
bash go/testdata/parity_rust.sh "$out/rust"
python3 go/testdata/parity_sheet.py \
  --rust "$out/rust" --go go/internal/app/testdata/golden \
  --go-source b9703cffb7d94e5f2d1d6ae301962ad95e1924d6 \
  --out "$out/sheet" --require-ordinary-fence
open "$out/sheet/index.html"
```

The Rust helper exports the exact `c9a943f4e0b81565980fb7ef8071a59e611b3d7f` source and runs its own `.#snap`. `1280x800`, `999x800` and `720x800` are the actual render sizes. Each emitted `target/snaps/<scene>.png` is copied unchanged to `<size>/<scene>.png`; no resize, rename of the scene stem, or placeholder. See [the 54 expected byte hashes](rust-references.sha256). The HTML and `index.json` are self-contained, with relative PNG links, dimensions, hashes and both source IDs. The [matrix](scenes.json) distinguishes direct scene matches, nearest matches (including Soft, alternate cursor or float), and unpaired Go captures. It gives 87 Go scenes plus the unpaired 720-DIP ordinary-fence probe, 54 **unique** Rust frames and 10 Go rows with no suitable Rust frame. Nearest rows reuse a real reference. Tester captures are not live windows or human trials.

### Reproduce the archived sheet from a clean checkout

The previous 87 PNGs live at `984c563`. Use the same `rust/` output, then export those PNGs without checking out old product code:

```sh
mkdir -p "$out/archive"
git archive 984c563 go/internal/app/testdata/golden | tar -xf - -C "$out/archive"
python3 go/testdata/parity_sheet.py \
  --rust "$out/rust" --go "$out/archive/go/internal/app/testdata/golden" \
  --go-source 237edc223b4b08c7d5fcb8b86e6f86c0afbe727c \
  --out "$out/archived-sheet"
open "$out/archived-sheet/index.html"
```

## Verify a new integrated Go source

To reproduce the receipt, use a clean checkout of the [joined verification commit](review8.md#joined-verification). To verify a release candidate, run the same commands from its clean checkout. Use Go 1.27.3 and a new output directory. Record the commit and tree, and keep the strict log even if it fails.

```sh
export TAU_ASSETS="$(nix build --no-link --print-out-paths .#assets)"
nix hash path "$TAU_ASSETS"
# sha256-ca++eh0asox7dKE6lAG1cmnBBwkS6gaNa37BimeuTQA=
export CGO_ENABLED=0 GOTOOLCHAIN=local GOENV=off GOWORK=off
out="$PWD/.parity-review"
git show -s --format='%H %T'
go test -mod=readonly ./go/internal/app \
  -run '^TestNativeScenes$|^TestNativeHomeCache$|^TestNativeOrdinaryFence$' -count=1 -v \
  -args -visual -visual-out "$out/raw"
python3 go/testdata/parity_sheet.py \
  --rust "$out/rust" --go "$out/raw" \
  --go-source "$(git rev-parse HEAD)" --out "$out/sheet" --require-ordinary-fence
nix run .#go-test
TAU_FINAL=1 nix run .#go-test
```

Use the `parity_rust.sh` command above to populate `rust/` if needed. This run also captures six cold/warm Home controls and three cold Conversations controls; those are not goldens. The packaged test exercises scene assertions without rastering. The explicit non-update `-visual` checks native pixels; `-visual-out` collects diagnostic captures and places failed scene assertions in `rejected/`. A screenshot can differ from its old golden even when its scene assertions pass. `--allow-incomplete` only builds a diagnostic sheet; that sheet is not a pass, and neither is a low cross-renderer pixel difference. `-update` is opt-in, after review, and cannot bless a failed scene assertion. For the wrong/missing golden probes, use a disposable checkout on a source that passes strict comparison: replace `go/internal/app/testdata/golden/1280x800/start.png` with the same-size `project.png`, then remove `start.png`. In each case run `go test -mod=readonly ./go/internal/app -run '^TestNativeScenes$/^start$/^1280x800$' -count=1 -args -visual` and require failure for the precise reason (`native golden changed`, then `read golden`). Restore Start before running the suite again.

Go captures use actual `MountRoot` → `workspaceMount` → `client.Demo`, packaged fonts/assets, Tester at 1×/UTC with Reduce Motion on, and no AppKit titlebar. The native wall clock starts 2026-12-12 12:00 UTC; the Demo clock is separately anchored to the recording (#122). A test advances the real fixture and drives real native keys, not a mocked screen. Approving the sheet does not resolve the key inventory, catalogue, or native E2E gates.

## Reviews 6–8 · approved renderer differences

| What to compare | Approved rule or limit |
|---|---|
| Ordinary Markdown | Native mygo Markdown on `629c255`, **no fork and no `Block` hook**, across replies, records, inputs, Peek and Decision. Known inline tags (`<b>`, `<mark>`) format; an unknown tag (`<design>`) stays literal. Hidden characters stay visible, single paragraph line breaks stay breaks and the text is bounded at 2,000 lines. The replaced app-owned projection and inline runs are gone. Parser-marked soft breaks still survive in lists and quotes; fence closure at the 2,000-line cut needs verification on the final #191 provider. |
| Decision notes | The original **whole top-level block(s)** are the UTF-16 note payload. A Visual selection can touch multiple blocks. The tint covers the noted block; its note and leader align to the block top, not to a selected substring. Separate native views share selection but do not resolve reference links or footnotes defined in another Decision block. |
| Tables | Native look and sideways **wheel** scrolling; no `zh`/`zl` panning and no clipped-edge fade. This settles the rendering expectation behind #168/#171, not an approval to advertise keys that do nothing. Catalogue/key audit remains independent. |
| Ordinary code fences (#109/#191) | Review 8 chooses the native header on labeled and unlabeled fences, muted left language label where present, right Copy, thin rounded frame inside the column, and 13/20 code with mapped syntax colors. Lines wrap at spaces; the 300-letter unbroken token also emergency-wraps inside the frame on the pinned renderer (#217). Copy returns the entire body. This intentionally differs from Rust's gold left keyline/right label, square corners and bleed. The [720 probe](review8.md#191-approved-appearance-and-observed-difference) passed on the actual fence provider; the earlier square/gold capture stayed rejected. |
| Conversation keyboard selection (#198) | Vim movement and Visual selection walk whole blocks in Conversation. Explicit word/sentence yank objects (`yiw`, `yaw`, `yis`, `yas`) copy those objects without moving the cursor; they are not character movement. Native mouse selection still supports precise partial Copy and can also select a whole block. Editors (including Project options) and Decision keep their own contracts. See the [focused source receipt](review8.md#resumed-checkpoint). |
| Mermaid | Keep native `mermaid` header and source Copy. A supported closed fence displays an image; an open fence stays code and an unsupported fence shows code plus a one-line reason. No external image loads. Do not infer Copy or fallback behavior from an image alone. |

The `5c75a9a` / `9c6089e` renderer controls and their first-append/table failures are historical. The actual #152 guard and FS6 heading paint passed on the real native rewrite; see the [measurements](review8.md#what-the-earlier-review-shows). The focused reader receipt is separate from those earlier renderer checks and from final visual acceptance.

## Compare actual scenes

| Frames | What to inspect |
|---|---|
| Home / Light / Soft | Canonical Go Home stays at the first inbox frame and does not guess unseen models. The Rust Home reference is warmed. Expand separate Go `home-cold` and `home-warm` controls at each size when generated; compare warm to warm, not an already-populated Go baseline in place of cold. By the end of six visits the real Demo inbox has advanced: Go cold selects Review the design #2, warmed wide Peek shows Resolve forecast #1. Compare the Running/Failed work rows, not identical inbox text. |
| Home warm (#177/#183) | `95aced3` restores work facts at the 536-DIP docked width and removes the redundant root model. `dba33c5` keeps work-row label prefixes readable at 1280 (58 DIP ordinary, 42 member), keeps `w1`/`w2`, known model/reason/time values and blanks for unknowns, and preserves the full whole-change title/count/ID. At 720/999 the #183 before/after work-row captures agree. Inspect Sonnet on #4, Opus on member #7 (not head #3), `task faulted`/`run failed`, `14:10`, `Nov 12 08:03`, IDs and indentation together. The dependency `after w1:6:design#1` remains in the full row description; Rust's overlapping suffix isn't copied. See the [original Go cold/warm frames and before/after receipt](home/README.md). |
| Conversations / change waiting | The canonical Go comparison opens the same six streams as Rust `home.rs:642–669`: notes-cli #4/#5 and render-core #3/#5/#8/#7, via search and real Peek (docked at 1280, `K`/Esc below 1280). Verify project/ref/model at each visit, restore #7 and do not open the conversation on stage. The cold control has no guessed Sonnet; wide #7 can already have its settled Opus fact. Head count replaces its individual model. The nearest `change-waiting` is a different idle-member scene and requires exact `waits on you` (#72), not a suffixed alias. |
| Start / Sidebar / Peek | Actual #179 provider puts unfilled attach controls at bottom left, 22 DIP with 6 DIP gap on the Send centerline; at 1280 the first starts at x=459 rather than 755.5. #180 Sidebar uses native pill marks and an accessible `New` button, not `+ New`; confirm hidden-footer badge and overlay at 999/720, docked geometry at 1280. Peek docks wide and floats with `K` at narrow widths; narrow Rust Home is only the nearest match. #210: Go blanks while a valid replacement target settles for 300 ms; Rust retains the previous preview during that interval. Actions stay pinned to the actual drawn target, not the pending row. The stills show settled content only. Native window buttons are not in Tester. Sidebar row rhythm, icon art and label packing are app-controlled and need actual review, not a font waiver. |
| Conversation streaming / owned / records / hostile / finished | Sample live tool output ops, separate failed tool, queued steer, owner link, record ancestry and workflow override, and hostile escapes with no Answer action. #23's finished summary belongs below the last response and is not a stop; the live scene has no finished summary for that turn. Soft finished-turn uses Ember as nearest. Follow is exercised by separate tests, not inferred from stills. |
| Decision long / Insert / Light / diagrams | Check the editor within the reading column, a third actual draft counted on typing, Answer inert during Insert, passage/leader in the right block and supported/unsupported Mermaid. The native migration keeps the 12 DIP readback clearance at all widths. #205 (`29215a1`) restored the two rejected 720-DIP Ember/Light frames: the entire y747–763 exit hint paints above the footer at y774. The 999 and 1280 before/after pairs stayed exact. The diagrams comparison is to the shared Rust basis, not a Rust diagram capture. |
| Readback / unknown-outcome / unsent-stack | Stage-child float leaves the acted-on passage visible. Early `y` is inert; `Earlier: #1 revise · 2 notes` is history, not a receipt. Unsent stack captures a real stale stream and two unknown writes; the Soft scene omits the Outbox float. Copy/button styling and packing not tied to native Markdown still need comparison. |
| Which-key / palette / Project / Settings / Attach Review | Real delay, filter focus and stage-local floats; native routes and hidden secret values. Project, Settings and Attach Review have no canonical Rust PNG. The attach scene starts at a real folder result and scans 24 files under a hidden ancestor; the system chooser is not in the PNG. |
| Offline / revoked / Metrics | Real cut and deadline retain Home; real revoke disables Answer. Time and reserved banner placement differ from the Rust headless captures. Histogram compares the same 297 observations, non-finite samples and gaps, with Go's latest bucket and labels fitting rather than copying Rust clipping; Soft `metrics-gap` is a genuine empty bucket, not the counted null sample or the same cursor as Rust. Compare plot/control wording and spacing separately. |

Earlier authorized Go-only changes are separate from both Review 6 and app defects: conversation names and owner-chain changes, Mermaid, full-height/bulk attach with hidden ancestors, native follow plus pause, stage-child floats, longer hints and full advertised Vim coverage. See [Connect](connect.md) for the #164/#188 fixes and deliberate credential redactions (no Rust scene), and [trials](trials.md) for unfinished native and human verification.

### Home title count and badge placement (#197 / #108)

[The Home title rule](../../design/spec.md#L313) calls for a filled `Needs you ◆ 3` title tag, but [the count-tag rule](../../design/spec.md#L182) and [FM9](../../design/failure-catalogue.md#L82) require exactly one filled badge for a positive count: on the Sidebar's Home row when drawn, otherwise at the right end of the bottom bar. #108 found two filled badges in Go with the Sidebar hidden. Go keeps the count in the title as plain coral text (`Needs you 3`) at every width and reserves the fill for the single Sidebar or bottom-bar badge. A known zero and a count not yet received still get no badge.

The checked-in cold Go frames below were compared with `<size>/home.png` from the [pinned Rust `c9a943f` rerender](#reproduce-the-archived-sheet-from-a-clean-checkout); all three Rust Home hashes matched. Rust's title has a filled badge at all three widths, in addition to the badge indicated below.

| Width | Cold Go Home: only filled `◆ 3` | Rust Home: second filled `◆ 3` |
|---|---|---|
| [1280](home/after/1280x800/home-cold.png) | Sidebar Home row; none in the bottom bar | Sidebar Home row |
| [999](home/after/999x800/home-cold.png), [720](home/after/720x800/home-cold.png) | Bottom bar, right end; Sidebar hidden | Bottom bar, right end |

These Home controls predate the final fence styling; they are not captures from the badge merge itself. The verifier checked the mounted behavior on `33a3213222b8c2cf63ab7add6a6171aa20537d92`, which merges Sidebar `c004484`. On that source, `TestWorkspaceStatusFollowsSidebarThroughFloatFocus` (`go/internal/app/sidebar_keys_test.go`) checks the plain Home heading count and exactly one filled count in the correct region, including when the Sidebar opens as an overlay. `TestFM1FM9FC15WorkspaceCountsAndStatusOnce` (`go/internal/app/workspace_state_test.go`) checks that the badge stays singular across resize and Sidebar hide/show. This difference is limited to the Home title's badge styling; the separate missing Keel `go` check receipt is a duplicate of #120, not a visual difference.

## Checkpoint receipts

- Reran the repository Rust command: 54/54 pinned byte hashes matched. Generated the archived sheet from the checked-in Go PNGs and verified all relative links and hashes: 87 Go, 54 unique Rust at the three sizes. The archived cumulative source passed the full uncached strict non-update run (`-visual`), 87/87. Same-size Project substitution for Start and independent removal both failed for the expected reasons; restored Start. The sheet separately rejects partial cache controls and does not let an accepted PNG hide a rejected control at the same path.
- Pre-Review-6 diagnostic source `57273acc9c3fd96a4b1af0ae209bbd707b094513` (tree `0bb85f4198f24d51cd0bc810d4ceab9d9be11f6f`) is the verified `ca4dfc2` lineage with actual follow `89fc9b2`, Sidebar `c004484`, Connect `08d2f9f`, Attach UI `c4f9dbb`, Peek `7bade86`, workspace `b76bf8b`, Project `85d7b1b`, Chart `f689ee8`, Start `9e5f33d`, reconciled move-only Hints `bc2574e`, Home `95aced3` + `dba33c5`, catalogue `ce535cd`, provisional audit `3de6b18` and this item's scene changes. This was a disposable assembly, not item ancestry or the final parity source.
- On that tree, the exact Sidebar `New` access check, all 87 scene assertions, and all cold/warm controls passed. The full non-update `-visual` comparison was **red** against the old baseline: 29 exact matches and 58 differing frames (none missing or rejected). `nix run .#go-test` was **red** on `TestFS6HostileTitleAndHeadingPaintDifferentRoles/#_Needs_you` (#123): coral page title painted, no rose H1 pixels. This is also red on the catalogue-ready pre-Review-6 source. The rewritten renderer was not in this run, so neither #152 nor #194 is certified by it.
- The [Review 8 receipt](review8.md) separates the original captures, the blocked merge, and the joined verification. The archived PNGs remain reproducible via their Git revision.
