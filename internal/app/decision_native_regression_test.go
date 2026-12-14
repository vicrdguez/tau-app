package app

import (
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
)

const (
	decisionLimitQuery = "A line is at most 1 MiB"
	decisionLimitRow   = "A line is at most 1 MiB, the protocol's body limit. A longer event is written whole; the limit is reported, not enforced."
)

func mountNativeDecisionRoot(t *testing.T, fixture []byte, width int, variant Variant, motion bool, setup ...func(PairedSession, *ShellOptions)) (*ui.Tester, *App) {
	t.Helper()
	return mountNativeDecisionRootMotion(t, fixture, width, variant, motion, !motion, setup...)
}

func mountNativeDecisionRootMotion(t *testing.T, fixture []byte, width int, variant Variant, motion, platformReduce bool, setup ...func(PairedSession, *ShellOptions)) (*ui.Tester, *App) {
	t.Helper()
	if os.Getenv("TAU_ASSETS") == "" {
		t.Skip("Decision geometry requires the packaged fonts (provided by .#test)")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	profile, _, epoch, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"theme"}, string(variant)); err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"motion"}, motion); err != nil {
		t.Fatal(err)
	}
	var app *App
	tt := ui.NewTesterWith(func() {
		MountRoot(RootOptions{
			Profile: profile, Variant: variant, ReduceMotion: !motion, demoEpoch: epoch.UTC(),
			Paired: func(s PairedSession) ShellOptions {
				o := workspaceMount(s)
				for _, f := range setup {
					f(s, &o)
				}
				bottom := o.BottomRight
				o.BottomRight = func(a *App) { app = a; bottom(a) }
				return o
			},
			Dial: func(env client.Env) *client.Client { return client.Demo(fixture, env) },
		})
	}, float32(width), 800, ui.TesterOptions{Now: time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC), Dark: variant.dark(), ReduceMotion: platformReduce})
	t.Cleanup(tt.Close)
	tt.Advance(140 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Ctrl, ui.KeyH)
	decisionKeys(tt, "gg3j\n") // sidebar: Tau Assistant, New, Find, then Home
	tt.Advance(80 * time.Millisecond)
	decisionKeys(tt, " n")
	tt.Advance(80 * time.Millisecond)
	decisionText(t, tt, "Review the design")
	if app == nil || app.Route().Decision != decisionDemoRef || app.Focus() != StageRegion {
		t.Fatal("did not enter the fixture decision through Home")
	}
	return tt, app
}

func nativeDecisionSearch(tt *ui.Tester, query string) {
	tt.Key(0, ui.KeySlash)
	tt.Type(query)
	tt.Key(0, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
}

func decisionNativeBounds(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("missing %q with native bounds: %q", label, tt.Texts())
	}
	return r
}

// Optional receipts use the very same surface and input sequence as the tests.
func decisionNativeCapture(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("TAU_DECISION_RECEIPTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestDecisionNativeFK5(t *testing.T) {
	for _, width := range []int{720, 999, 1280} {
		for _, motion := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/motion=%t", width, motion), func(t *testing.T) {
				tt, a := mountNativeDecisionRoot(t, design.Fixture, width, Ember, motion)
				nativeDecisionSearch(tt, decisionLimitQuery)
				if motion {
					tt.Advance(220 * time.Millisecond) // settle the search float's departure
				}
				route, target := a.Route(), a.Target(StageRegion)
				stage := decisionNativeBounds(t, tt, "Stage")
				row := decisionNativeBounds(t, tt, decisionLimitRow)
				if row.Y < stage.Y || row.Y+row.H > stage.Y+stage.H {
					t.Fatalf("search did not leave the passage visible: row=%+v stage=%+v", row, stage)
				}
				decisionKeys(tt, " ad2y")
				check := func(sample string, log bool) float32 {
					t.Helper()
					stage = decisionNativeBounds(t, tt, "Stage")
					row := decisionNativeBounds(t, tt, decisionLimitRow)
					// 12 DIP title padding, then the 20 DIP badge centered in
					// a 24 DIP row. The coral panel rule is at the resulting edge.
					title := decisionNativeBounds(t, tt, "◆ ANSWER")
					edge := title.Y - 14
					if row.Y < stage.Y || row.Y+row.H+12 > edge+0.001 {
						t.Errorf("%s: passage not above the panel: row=%+v stageTop=%.2f panelTop=%.2f", sample, row, stage.Y, edge)
					}
					if a.Route() != route || a.Target(StageRegion) != target || a.Focus() != FloatRegion {
						t.Errorf("%s: reveal changed route, target or focus", sample)
					}
					if log {
						t.Logf("%s: row=[%.2f, %.2f] stageTop=%.2f panelTop=%.2f gap=%.2f", sample, row.Y, row.Y+row.H, stage.Y, edge, edge-row.Y-row.H)
						decisionNativeCapture(t, tt, fmt.Sprintf("fk5-%d-motion=%t-%s", width, motion, sample))
					}
					return edge
				}
				if motion {
					var first float32
					for i := range 9 {
						tt.Frame()
						if i == 3 {
							tt.Resize(float32(width+37), 740)
						}
						edge := check(fmt.Sprintf("spring-%d", i), i == 2 || i == 3)
						if i == 0 {
							first = edge
						} else if i == 8 && first == edge {
							t.Error("did not observe a changing panel edge")
						}
					}
					tt.Advance(400 * time.Millisecond)
				} else {
					tt.Advance(100 * time.Millisecond)
				}
				check("settled", true)
				parked := decisionNativeBounds(t, tt, decisionLimitRow)
				tt.Advance(48 * time.Millisecond)
				if row := decisionNativeBounds(t, tt, decisionLimitRow); row != parked {
					t.Errorf("settled geometry drifted: before=%+v after=%+v", parked, row)
				}
				if tt.HasText("Recorded") {
					t.Error("early counted y recorded an answer")
				}
				tt.Key(0, ui.KeyEscape)
				tt.Advance(260 * time.Millisecond)
				if a.Focus() != StageRegion || a.Route() != route || a.Target(StageRegion) != target {
					t.Error("closing readback did not return to the acted-on Decision")
				}
			})
		}
	}
}

func decisionFixtureWithTwoDrafts(t *testing.T) []byte {
	t.Helper()
	// Same two saved drafts as the review scene; the third is typed in the editor.
	var fixture map[string]json.RawMessage
	if err := json.Unmarshal(design.Fixture, &fixture); err != nil {
		t.Fatal(err)
	}
	var local map[string]json.RawMessage
	if err := json.Unmarshal(fixture["local"], &local); err != nil {
		t.Fatal(err)
	}
	var drafts map[string][]json.RawMessage
	if err := json.Unmarshal(local["noteDrafts"], &drafts); err != nil {
		t.Fatal(err)
	}
	prior := drafts[decisionDemoPath]
	drafts[decisionDemoPath] = []json.RawMessage{prior[0], prior[2]}
	local["noteDrafts"], _ = json.Marshal(drafts)
	fixture["local"], _ = json.Marshal(local)
	raw, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

const (
	decisionNoteQuery = "two exports of the same store are byte-equal."
	decisionNoteDraft = "Byte-equal only while history keeps its key order across core versions. Say whether it does."
)

func TestDecisionNativeFoldedDraftCountAndAnchor(t *testing.T) {
	tt, a := mountNativeDecisionRoot(t, decisionFixtureWithTwoDrafts(t), 999, EmberLight, false)
	const body = decisionNoteDraft
	nativeDecisionSearch(tt, decisionNoteQuery)
	decisionKeys(tt, "v44l mn")
	decisionText(t, tt, "note on the whole paragraph")
	decisionText(t, tt, "Your notes · 2 · not sent") // the empty new editor is not a draft
	tt.Type(body)
	decisionNativeCapture(t, tt, "decision-light-999")
	note, ok := tt.AccessByRole(ui.RoleTextField, "Note")
	title := decisionNativeBounds(t, tt, "Review the design")
	anchor := decisionNativeBounds(t, tt, "Keys keep the order that history gives them, so "+decisionNoteQuery)
	t.Logf("light draft: field=%+v columnX=%.2f paragraph=%+v", note.Bounds, title.X, anchor)
	// The field is inset by the editor padding, not the list's indent.
	// The dock starts after the entire top-level list, not its second item.
	last := decisionNativeBounds(t, tt, "A line is at most 1 MiB, the protocol's body limit. A longer event is written whole; the limit is reported, not enforced.")
	if !ok || note.Value != body || note.Offscreen || note.Bounds.Y < last.Y+last.H ||
		note.Bounds.X < title.X+14 || note.Bounds.X > title.X+23 {
		t.Errorf("note did not align to its column below the passage: %+v", note)
	}
	if !tt.HasText("Your notes · 3 · not sent") {
		t.Error("typed unsent note did not count while editing")
	}
	tt.Key(0, ui.KeyLeft) // compose just before the final period, not at the end
	tt.Compose("に", 1)
	tt.Resize(1512, 800)
	if active, noIME := tt.TextInputActive(); !active || noIME || !tt.Focused("Note") {
		t.Fatal("width threshold lost native Insert")
	}
	tt.Type("日本")
	tt.Resize(999, 800)
	tt.Type("!")
	want := strings.TrimSuffix(body, ".") + "日本!."
	value := func(want string) {
		t.Helper()
		if n, ok := tt.AccessByRole(ui.RoleTextField, "Note"); !ok || n.Value != want {
			t.Errorf("want editor value %q, got %q", want, n.Value)
		}
	}
	value(want)
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Cmd, ui.KeyZ) // the same Insert transaction is undoable after both moves
	value("")
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	value(want)
	tt.Key(0, ui.KeyEscape)
	decisionText(t, tt, want)
	if a.Focus() != StageRegion {
		t.Fatal("closing the note did not return focus to the Decision")
	}
	// Reopening a saved note replaces its contribution; it does not add one.
	decisionKeys(tt, "i")
	value(want)
	tt.Type("edit: ")
	decisionText(t, tt, "Your notes · 3 · not sent")
}

func TestDecisionNativeNoteEditorReveal(t *testing.T) {
	fixture := decisionFixtureWithTwoDrafts(t)
	for _, variant := range []Variant{Ember, EmberLight} {
		for _, width := range []int{720, 999, 1280} {
			t.Run(fmt.Sprintf("%s/%d", variant, width), func(t *testing.T) {
				tt, a := mountNativeDecisionRoot(t, fixture, width, variant, false)
				nativeDecisionSearch(tt, decisionNoteQuery)
				route := a.Route()
				decisionKeys(tt, "v44l mn")
				tt.Advance(80 * time.Millisecond)
				decisionText(t, tt, "Your notes · 2 · not sent")

				const hint = "Esc  jk  leave Insert"
				stage := decisionNativeBounds(t, tt, "Stage")
				before := decisionNativeBounds(t, tt, hint)
				listBefore := decisionNativeBounds(t, tt, decisionLimitRow)
				tt.Type(decisionNoteDraft)
				tt.Advance(100 * time.Millisecond)
				note, ok := tt.AccessByRole(ui.RoleTextField, "Note")
				active, noIME := tt.TextInputActive()
				if !ok || note.Offscreen || note.Value != decisionNoteDraft || !tt.Focused("Note") ||
					!active || noIME || a.Route() != route || a.Focus() != StageRegion {
					t.Fatalf("focused Insert editor did not retain the typed draft: %+v", note)
				}
				decisionText(t, tt, "Your notes · 3 · not sent")
				if answer, ok := tt.AccessByRole(ui.RoleButton, "Answer"); !ok || !answer.Disabled {
					t.Errorf("Answer was not inert during Note Insert: %+v", answer)
				}
				exit := decisionNativeBounds(t, tt, hint)
				caption := decisionNativeBounds(t, tt, "✎  note on the whole paragraph · not sent")
				last := decisionNativeBounds(t, tt, decisionLimitRow)
				prior := decisionNativeBounds(t, tt, "Reported where? Say what the command prints.")
				column := decisionNativeBounds(t, tt, "NDJSON export of the event log")
				box := note.Bounds
				t.Logf("stage=%+v field=%+v hint before=%+v after=%+v list bottom=%.2f", stage, box, before, exit, last.Y+last.H)
				decisionNativeCapture(t, tt, fmt.Sprintf("note-reveal-%s-%d", variant, width))
				if caption.Y < stage.Y || exit.Y+exit.H > stage.Y+stage.H || box.Y+box.H > exit.Y || exit.H != before.H {
					t.Errorf("the focused note editor does not fit: caption=%+v field=%+v hint=%+v stage=%+v", caption, box, exit, stage)
				}
				if last.Y+last.H > prior.Y || prior.Y+prior.H > caption.Y || caption.Y+caption.H > box.Y ||
					box.X-column.X != 15 {
					t.Errorf("editor is not docked beneath the whole list and its prior note with the 15 DIP inset: list=%+v prior=%+v caption=%+v field=%+v column=%+v", last, prior, caption, box, column)
				}
				if width != 720 && (exit != before || last != listBefore) {
					t.Errorf("typing in the already-fitting note moved the document: hint before=%+v after=%+v; list before=%+v after=%+v", before, exit, listBefore, last)
				}
				if width == 999 && variant == Ember {
					// Single-line edits while scrolled away must not fight the wheel.
					tt.Scroll(stage.Center(), 0, -200)
					parked := decisionNativeBounds(t, tt, decisionLimitRow)
					if parked.Y <= last.Y {
						t.Fatal("wheel did not scroll away from the note")
					}
					tt.Type("!")
					tt.Advance(100 * time.Millisecond)
					if row := decisionNativeBounds(t, tt, decisionLimitRow); row != parked || !tt.Focused("Note") {
						t.Errorf("single-line edit took over manual scroll or focus: parked=%+v now=%+v", parked, row)
					}
				}
			})
		}
	}
}

func TestDecisionNativeSearchModalAndMountDiagnostics(t *testing.T) {
	tt, a := mountNativeDecisionRoot(t, design.Fixture, 999, Ember, false)
	for _, entry := range append(tt.Untracked(), tt.OwnedWrites()...) {
		if strings.Contains(entry, "/notes.go:") {
			t.Errorf("Decision route mount diagnostic: %s", entry)
		}
	}
	route, target := a.Route(), a.Target(StageRegion)
	decisionKeys(tt, " ad")
	decisionText(t, tt, "◆ ANSWER")
	tt.Key(0, ui.KeyEscape)
	for _, mods := range []ui.Modifiers{0, ui.Shift} {
		tt.Key(mods, ui.KeySlash)
		label := "Find in basis"
		if mods != 0 {
			label = "Find backward in basis"
		}
		if a.Focus() != FloatRegion || !tt.Focused(label) {
			t.Fatalf("%s did not focus its native prompt", label)
		}
		tt.Type(decisionLimitQuery)
		tt.Key(ui.Ctrl, ui.KeyJ)
		tt.Key(0, ui.KeyTab)
		if !tt.Focused(label) {
			t.Error("picker navigation or Tab moved native search focus")
		}
		tt.Key(ui.Ctrl, ui.KeyC)
		if a.Focus() != StageRegion || a.Route() != route || a.Target(StageRegion) != target {
			t.Fatal("declared picker cancel did not restore its stage owner")
		}
	}
	tt.Key(0, ui.KeySlash)
	tt.Type(decisionLimitQuery)
	clickShell(t, tt, "Find "+decisionLimitQuery) // choose a real row in the native picker
	decisionKeys(tt, "vc")
	decisionText(t, tt, "note on the whole paragraph")
	if !tt.Focused("Note") || a.Route() != route {
		t.Fatal("submitting the prompt did not land in the Decision reader")
	}
}
