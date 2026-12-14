package app

import (
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

var decisionDemoRef = client.DecisionRef{Project: "render-core", ID: "w1:3:design#2"}

const decisionDemoPath = "render-core/w1:3:design#2"

// Borrow the wire recording, not the Model. An artificial basis makes the
// expected byte offsets independent of either renderer and of wire decoding.
func decisionTestFixture(t *testing.T, source string) []byte {
	t.Helper()
	var f map[string]any
	if err := json.Unmarshal(design.Fixture, &f); err != nil {
		t.Fatal(err)
	}
	obj := func(o map[string]any, k string) map[string]any { return o[k].(map[string]any) }
	record := obj(obj(obj(f, "calls"), "decision"), decisionDemoPath)
	obj(record, "result")["text"] = source
	delete(obj(obj(f, "local"), "noteDrafts"), decisionDemoPath)
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func mountDecisionTest(t *testing.T, fixture []byte, ref client.DecisionRef, width float32, setup func(*DecisionOptions), shellSetup ...func(*ShellOptions)) (*ui.Tester, *App, Route) {
	t.Helper()
	_, server, epoch, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	km, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatal(err)
	}
	route := Route{Kind: RouteDecision, Decision: ref}
	var a *App
	var c *client.Client
	tt := ui.NewTester(func() {
		ctx := ui.Current()
		start := ctx.Now()
		store := ui.NewStore(client.Model{})
		now := func() time.Time { return epoch.Add(ctx.Now().Sub(start)) }
		c = client.Demo(fixture, client.Env{Local: server, Now: now, Post: ctx.Post, After: ctx.After, Commit: store.Update})
		ui.OnCleanup(c.Close)
		recovery := NewRecovery(c, server.Device())
		o := DecisionOptions{Client: c, Model: store, Notes: server.NotesFile(), Device: server.Device(), Recovery: recovery, Now: now}
		if setup != nil {
			setup(&o)
		}
		shell := ShellOptions{Model: store, Keys: km, Initial: route, ReduceMotion: true,
			Pages:   Pages{Decision: DecisionScreen(o), Home: Screen{Ctx: keys.List, View: func(*App, Route) { ui.Text("Home") }}},
			Sidebar: Screen{View: func(*App, Route) { ui.Text("Open items") }}}
		for _, setup := range shellSetup {
			setup(&shell)
		}
		a = Mount(shell)
		recovery.Observe(a)
	}, width, 800)
	t.Cleanup(tt.Close)
	tt.Advance(100 * time.Millisecond)
	return tt, a, route
}

func decisionKeys(tt *ui.Tester, seq string) {
	for _, ch := range seq {
		switch ch {
		case '\n':
			tt.Key(0, ui.KeyEnter)
		case ' ':
			tt.Key(0, ui.KeySpace)
		default:
			mods := ui.Modifiers(0)
			if ch >= 'A' && ch <= 'Z' {
				mods = ui.Shift
				ch += 'a' - 'A'
			}
			key := ui.KeyA + ui.Key(ch-'a')
			if ch >= '0' && ch <= '9' {
				key = ui.Key0 + ui.Key(ch-'0')
			}
			tt.Key(mods, key)
		}
	}
}

func decisionText(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	if !tt.HasText(want) {
		t.Fatalf("want %q on screen, got %q", want, tt.Texts())
	}
}

func decisionNote(t *testing.T, tt *ui.Tester, keys, head, body string) {
	t.Helper()
	decisionKeys(tt, keys)
	decisionText(t, tt, head)
	if active, noIME := tt.TextInputActive(); !active || noIME {
		t.Fatalf("note editor not in native Insert: active %v, no IME %v", active, noIME)
	}
	tt.Type(body)
	tt.Key(0, ui.KeyEscape) // leave Insert
	tt.Key(0, ui.KeyEscape) // keep the draft and return to the reader
}

func TestDecisionRetiredKeysAreInert(t *testing.T) {
	const prior = "Earlier anchor block."
	const block = "**Some** prose anchor with more words."
	const last = "Later anchor block."
	tt, a, route := mountDecisionTest(t, decisionTestFixture(t, prior+"\n\n"+block+"\n\n"+last), decisionDemoRef, 1280, nil)
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
	land := func() {
		press("gg/")
		tt.Type("anchor")
		press("<CR>")
	}
	check := func(t *testing.T, seq string, mode keys.Mode) {
		t.Helper()
		const rendered = "Some prose anchor with more words."
		box, ok := tt.Find(rendered)
		if !ok {
			t.Fatal("fixture did not render the middle block")
		}
		target := a.Target(StageRegion)
		tt.SetClipboard("untouched")
		press(seq)
		if got, ok := tt.Find(rendered); !ok || got != box || a.Target(StageRegion) != target ||
			a.Route() != route || a.Focus() != StageRegion || !a.region(StageRegion).host.FocusWithin() ||
			a.active().scope.Peek() != (keyScope{keys.Decision, mode}) || a.top.Peek() != nil ||
			a.pending.Peek() != "" || tt.Clipboard() != "untouched" {
			t.Errorf("%s/%s changed the rendered reader, its stop, scope, focus or clipboard", mode, seq)
		}
	}
	for _, mode := range []keys.Mode{keys.Normal, keys.Visual} {
		for _, seq := range retiredReaderMotions {
			t.Run(string(mode)+"/"+seq, func(t *testing.T) {
				land()
				if mode == keys.Visual {
					press("v")
				}
				check(t, seq, mode)
				press("<Esc>")
			})
		}
	}
	for _, seq := range []string{"ciw", "caw", "cip", "cap", "cis", "cas", "<leader>ts"} {
		t.Run(seq, func(t *testing.T) {
			land()
			check(t, seq, keys.Normal)
			if a.active().scope.Peek() != (keyScope{keys.Decision, keys.Normal}) {
				press("<Esc><Esc>")
				return
			}
			press("jy") // a retired operand must not leave an annotation armed
			if tt.Clipboard() != last || a.active().scope.Peek() != (keyScope{keys.Decision, keys.Normal}) {
				t.Errorf("%s left the reader unable to move and copy the next block", seq)
			}
			press("<Esc><Esc>")
		})
	}
}

func TestDecisionBlockSearchAndYank(t *testing.T) {
	const first = "Start here."
	const second = "**Match** once and Match twice."
	const third = "A final Match."
	const source = first + "\n\n" + second + "\n\n" + third
	tt, a, _ := mountDecisionTest(t, decisionTestFixture(t, source), decisionDemoRef, 1280, nil)
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
	copyWith := func(seq, want string) {
		t.Helper()
		tt.SetClipboard("untouched")
		press(seq)
		if got := tt.Clipboard(); got != want || a.active().scope.Peek() != (keyScope{keys.Decision, keys.Normal}) {
			t.Errorf("%s copied %q, want %q and Normal mode", seq, got, want)
		}
	}
	press("gg/")
	tt.Type("Match")
	press("<CR>")
	copyWith("y", second)
	copyWith("ny", third) // Two matches in the same block make only one stop.
	copyWith("Ny", second)
	copyWith("<Down>y", third)
	copyWith("<Up>y", second)
	// The demo appends example diagrams to this basis at load time.
	copyWith("<leader>y", selectDecisionFacts(a, decisionDemoRef)().row.Text)
	copyWith("vjy", second+"\n\n"+third)
	copyWith("Vky", second+"\n\n"+third)
	copyWith("v<leader>y", second)
	decisionNote(t, tt, "cj", "note on the whole paragraph", "A note via a block motion")
	decisionText(t, tt, "A note via a block motion")
}

func TestDecisionFA7VisualBlockBytesAndWholeFence(t *testing.T) {
	const first = "😀 x x"
	const paragraph = "Select **only the word** and keep the full paragraph."
	const fenced = "```mermaid\nflowchart LR\n  A[One] --> B[Two]\n```"
	const source = first + "\n\n" + paragraph + "\n\n" + fenced + "\n\n```mermaid\nnot a diagram\n```\n"
	var open []ReadbackOptions
	tt, _, _ := mountDecisionTest(t, decisionTestFixture(t, source), decisionDemoRef, 1280, func(o *DecisionOptions) {
		o.openReadback = func(_ *App, _ Run, r ReadbackOptions) { open = append(open, r) }
	})
	decisionNote(t, tt, "ggVc", "note on the whole paragraph", "repeated rune")
	decisionNote(t, tt, "ggjVc", "note on the whole paragraph", "marked up paragraph")
	decisionNote(t, tt, "gg2j mn", "note on the whole paragraph", "whole diagram fence")
	decisionText(t, tt, "Your notes · 3 · not sent")
	decisionKeys(tt, " ad")
	if len(open) != 1 {
		t.Fatalf("readback entry was not called once: %d; %q", len(open), tt.Texts())
	}
	got := map[string]MarkdownRange{}
	for _, n := range open[0].Notes {
		got[n.Text] = MarkdownRange{n.Start, n.End}
	}
	paragraphStart := len(first) + 2
	fenceStart := paragraphStart + len(paragraph) + 2
	for note, want := range map[string]MarkdownRange{
		"repeated rune": {0, len(first)}, "marked up paragraph": {paragraphStart, paragraphStart + len(paragraph)}, "whole diagram fence": {fenceStart, fenceStart + len(fenced)},
	} {
		if got[note] != want {
			t.Errorf("%s annotated %+v, want original byte range %+v", note, got[note], want)
		}
	}
}

func TestDecisionFA7ClippedFenceNoteUsesFullSourceRange(t *testing.T) {
	const head = "😀 First paragraph.\r\n\r\n"
	const opener = "````go\r\n"
	visible := opener + "// visible code\r\n" + strings.Repeat("\r\n", 1996)
	fence := visible + "// hidden code\r\n````"
	source := head + fence + "\r\n\r\nBeyond the cut."
	var open []ReadbackOptions
	tt, _, _ := mountDecisionTest(t, decisionTestFixture(t, source), decisionDemoRef, 1280, func(o *DecisionOptions) {
		o.openReadback = func(_ *App, _ Run, r ReadbackOptions) { open = append(open, r) }
	})
	clickFenceCopy(t, tt, strings.ReplaceAll(visible[len(opener):], "\r\n", "\n"))
	if tt.HasText("hidden code") || tt.HasText("Beyond the cut.") {
		t.Fatalf("decision rendered content beyond the clip")
	}
	decisionNote(t, tt, "ggjVc", "note on the whole paragraph", "Check this fence.")
	decisionKeys(tt, " ad")
	if len(open) != 1 || len(open[0].Notes) != 1 {
		t.Fatalf("readback did not receive the fence note: %+v", open)
	}
	n := open[0].Notes[0]
	if n.Start != len(head) || n.End != len(head)+len(fence) {
		t.Fatalf("note range = [%d,%d), want full original fence [%d,%d)", n.Start, n.End, len(head), len(head)+len(fence))
	}
}

func TestDecisionFA3FA11FK2FM11DraftAndHeaderVeto(t *testing.T) {
	var previews int
	tt, a, route := mountDecisionTest(t, decisionTestFixture(t, "A passage to annotate.\n\nThen more basis."), decisionDemoRef, 1280, func(o *DecisionOptions) {
		o.openReadback = func(_ *App, _ Run, _ ReadbackOptions) { previews++ }
	})
	decisionText(t, tt, "Review the design")
	decisionText(t, tt, "◆")
	decisionKeys(tt, " mw")
	decisionText(t, tt, "◇")
	tt.Compose("に", 1)
	tt.Type("日本")
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	if active, noIME := tt.TextInputActive(); !active || !noIME {
		t.Fatal("jk did not return the note editor to Normal")
	}
	tt.Key(0, ui.KeyEscape)
	decisionText(t, tt, "日本")
	a.Show(Route{Kind: RouteHome})
	tt.Frame()
	a.Show(route)
	tt.Frame()
	decisionText(t, tt, "日本")
	decisionKeys(tt, " ad")
	if previews != 1 {
		t.Fatalf("open decision did not enter readback: %d", previews)
	}
	decisionKeys(tt, " mw")
	tt.Type(" preserved")
	tt.Advance(4 * time.Second) // recorded replacement arrives with the editor still mounted
	if a.Route() != route || a.Focus() != StageRegion {
		t.Fatalf("server changed route or focus: %#v, %v", a.Route(), a.Focus())
	}
	if active, noIME := tt.TextInputActive(); !active || noIME {
		t.Fatal("replacement took focus away from the working draft")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	decisionText(t, tt, "Superseded by #3 · this request can no longer be answered")
	decisionText(t, tt, "preserved")
	decisionKeys(tt, " ad")
	if previews != 1 {
		t.Fatalf("replacement did not veto readback: %d", previews)
	}
}

func TestDecisionFA9FA10ThenFacts(t *testing.T) {
	for _, tc := range []struct{ status, outcome, word string }{
		{"pending", "", "queued"}, {"running", "", "running"}, {"waiting", "", "waiting"}, {"sleeping", "", "sleeping"},
		{"completing", "", "finishing"}, {"terminal", "completed", "completed"}, {"terminal", "failed", "failed"},
		{"terminal", "aborted", "aborted"}, {"terminal", "faulted", "faulted"}, {"blocked", "", "blocked · its extension is not on the server"},
		{"pending", "missing_task", "blocked · its extension is not on the server"}, {"missing_task", "", "blocked · its extension is not on the server"}, {"frozen", "", "frozen"},
	} {
		got := describeDecisionThen(client.ThenTask{Status: tc.status, Outcome: tc.outcome})
		if got.word != tc.word || got.faulted != (tc.outcome == "faulted") {
			t.Errorf("%s/%s: %+v; want %s", tc.status, tc.outcome, got, tc.word)
		}
	}
	ref := client.DecisionRef{Project: "render-core", ID: "w1:6:design#1"}
	tt, _, _ := mountDecisionTest(t, design.Fixture, ref, 1280, nil)
	decisionText(t, tt, "The work after this answer failed")
	decisionText(t, tt, "faulted")
	decisionText(t, tt, "send again")
	decisionKeys(tt, " td")
	decisionText(t, tt, "basis")
	decisionText(t, tt, "conversation")
	decisionKeys(tt, " ar")
	decisionText(t, tt, "◆ SEND AGAIN")
	decisionText(t, tt, "same answer")
	tt.Key(0, ui.KeyEscape)
	decisionText(t, tt, "The work after this answer failed")
}

func TestDecisionFA7MountedWideAndFolded(t *testing.T) {
	const source = "Words from a single paragraph, first passage and second passage.\n\nNext paragraph.\n"
	tt, _, _ := mountDecisionTest(t, decisionTestFixture(t, source), decisionDemoRef, 1256, nil)
	decisionNote(t, tt, "vc", "note on the whole paragraph", "first comment")
	decisionNote(t, tt, "jvc", "note on the whole paragraph", "second comment")
	wide, ok := tt.Find("first comment")
	wideNext, ok2 := tt.Find("second comment")
	if !ok || !ok2 || wide.X < 900 || wideNext.Y <= wide.Y+wide.H {
		t.Fatalf("margin did not place and stack the notes: %+v %+v", wide, wideNext)
	}
	line, ok := tt.Find("Next paragraph.")
	if !ok {
		t.Fatal("first passage has no native bounds")
	}
	img := tt.Image()
	leaderX := int(wide.X) - 24 // inside the open gap, not in prose or the note card
	foundLeader := false
	for y := int(line.Y) - 1; y <= int(line.Y)+int(line.H); y++ {
		if img.RGBAAt(leaderX, y) != img.RGBAAt(leaderX, y-1) && img.RGBAAt(leaderX, y) == img.RGBAAt(leaderX-10, y) {
			foundLeader = true
			break
		}
	}
	if !foundLeader {
		t.Fatalf("no leader in the gap at the passage's first line: %+v", line)
	}
	tt.Resize(999, 800)
	narrow, ok := tt.Find("first comment")
	paragraph, ok2 := tt.Find(strings.TrimSpace(strings.Split(source, "\n")[0]))
	if !ok || !ok2 || narrow.X >= wide.X || narrow.Y <= paragraph.Y {
		t.Fatalf("note didn't fold beneath its real paragraph: %+v, %+v", narrow, paragraph)
	}
}

func TestDecisionEditorSurvivesMarginFold(t *testing.T) {
	tt, _, _ := mountDecisionTest(t, decisionTestFixture(t, "A first passage.\n\nAnother paragraph."), decisionDemoRef, 1256, nil)
	decisionKeys(tt, "vc")
	tt.Type("wide ")
	tt.Resize(850, 800)
	if active, noIME := tt.TextInputActive(); !active || noIME {
		t.Fatal("folding the margin lost native Insert")
	}
	tt.Compose("日", 1)
	tt.Type("日本")
	tt.Resize(1256, 800)
	tt.Type(" again")
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	decisionText(t, tt, "wide 日本 again")
	decisionKeys(tt, "dd")
	if tt.HasText("wide 日本 again") {
		t.Fatal("dd did not discard the draft")
	}
	decisionKeys(tt, "u")
	decisionText(t, tt, "wide 日本 again")
}

func TestDecisionFA3FA11MountedReadback(t *testing.T) {
	tt, a, route := mountDecisionTest(t, decisionTestFixture(t, "This is the basis.\n\nMore to read."), decisionDemoRef, 1280, nil)
	decisionKeys(tt, " mw")
	assertShellButton(t, tt, "Answer", true)
	tt.Type("Keep this note on the whole")
	tt.Key(0, ui.KeyEscape)
	// Closing the route with the editor still open preserves committed text.
	a.Show(Route{Kind: RouteHome})
	tt.Frame()
	a.Show(route)
	tt.Frame()
	decisionText(t, tt, "Keep this note on the whole")
	a.FocusSidebar()
	tt.Frame()
	assertShellButton(t, tt, "Answer", true)
	decisionKeys(tt, " ad")
	if a.Focus() != SidebarRegion || a.Route() != route {
		t.Fatal("answer from the sidebar opened a float or changed route")
	}
	a.FocusStage()
	tt.Frame()
	assertShellButton(t, tt, "Answer", false)
	decisionKeys(tt, "Gk ad")
	if a.Target(StageRegion).Choice != "revise" {
		t.Fatal("reader did not pin the choice before opening readback")
	}
	decisionText(t, tt, "◆ ANSWER")
	decisionText(t, tt, "READBACK")
	assertShellButton(t, tt, "Answer", true)
	tt.Advance(4 * time.Second)
	if a.Focus() != FloatRegion || a.Route() != route {
		t.Fatal("supersession moved the readback or stage")
	}
	decisionKeys(tt, "y")
	decisionText(t, tt, "NOT RECORDED")
	tt.Key(0, ui.KeyEscape)
	decisionText(t, tt, "Superseded by #3")
	decisionText(t, tt, "Keep this note on the whole")
}

func TestDecisionMountedRecordedReceiptClearsDrafts(t *testing.T) {
	var notes local.NotesFile
	tt, a, route := mountDecisionTest(t, design.Fixture, decisionDemoRef, 1280, func(o *DecisionOptions) { notes = o.Notes })
	decisionKeys(tt, "Gk ad")
	decisionText(t, tt, "◆ ANSWER")
	tt.Advance(450 * time.Millisecond)
	decisionKeys(tt, "y")
	tt.Advance(1300 * time.Millisecond) // cross the scheduled continuation refresh
	decisionText(t, tt, "answered revise")
	decisionText(t, tt, "Reported where? Say what the command prints.") // still shown as recorded
	if a.Route() != route || a.Focus() != StageRegion || tt.HasText("Drafts kept on this device") {
		t.Fatalf("receipt left the wrong view or repeated the sent notes as drafts: %q", tt.Texts())
	}
	if raw, err := notes.Read(); err != nil || strings.Contains(string(raw), "Reported where?") {
		t.Fatalf("recorded note was not removed from local drafts: %s, %v", raw, err)
	}
}

func TestDecisionBasisLinkAndPastNotes(t *testing.T) {
	const basis = "Before [unsafe](ftp://example.invalid/) and [Open](https://example.invalid/path) or [later](https://example.invalid/later), <b>literal</b>. ![image](https://example.invalid/no-request.png)\n"
	tt, a, route := mountDecisionTest(t, decisionTestFixture(t, basis), decisionDemoRef, 1100, nil)
	decisionText(t, tt, "Before unsafe and Open or later, literal.")
	if tt.HasText("<b>literal</b>") {
		t.Fatal("the known Markdown tag showed as typed")
	}
	decisionKeys(tt, "gx")
	decisionText(t, tt, "Open external link?")
	decisionText(t, tt, "https://example.invalid/path")
	if a.Route() != route || a.Focus() != FloatRegion || len(tt.OpenedURLs()) != 0 {
		t.Fatal("gx should only enter confirmation")
	}
	decisionKeys(tt, "y")
	if got := tt.OpenedURLs(); len(got) != 1 || got[0] != "https://example.invalid/path" {
		t.Fatalf("gx then y opened %v, want the first eligible link", got)
	}
	decisionText(t, tt, "Earlier: #1 revise · 2 notes")
	decisionKeys(tt, "za")
	decisionText(t, tt, "Open #1")
}

func TestDecisionSnapshotGatewayKeepsDraftOnCaptureError(t *testing.T) {
	const note = "Keep both the prose and screenshot."
	var f map[string]any
	if err := json.Unmarshal(decisionTestFixture(t, "Available basis."), &f); err != nil {
		t.Fatal(err)
	}
	get := func(o map[string]any, k string) map[string]any { return o[k].(map[string]any) }
	d := get(get(get(get(get(f, "calls"), "decision"), decisionDemoPath), "result"), "decision")
	d["annotationImages"] = true
	discovery := get(get(get(get(f, "server"), "discovery"), "reply"), "refused")
	discovery["calls"] = append(discovery["calls"].([]any), "putAttachment")
	fixture, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	ref := client.SnapshotRef{ID: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.png", Name: "screen.png"}
	var finish func(client.SnapshotRef, error)
	var handed []ReadbackOptions
	tt, a, route := mountDecisionTest(t, fixture, decisionDemoRef, 1280, func(o *DecisionOptions) {
		o.NoteImages = DecisionNoteImages{HasPaste: func(*App) bool { return true }, Capture: func(_ *App, got client.DecisionRef, done func(client.SnapshotRef, error)) {
			if got != decisionDemoRef {
				t.Fatalf("capture used wrong decision: %v", got)
			}
			finish = done
		}}
		o.openReadback = func(_ *App, _ Run, opts ReadbackOptions) { handed = append(handed, opts) }
	})
	decisionKeys(tt, " mw")
	tt.Type(note)
	tt.Key(ui.Cmd, ui.KeyV)
	if finish == nil {
		t.Fatal("native note paste did not reach the supported screenshot gateway")
	}
	finish(client.SnapshotRef{}, errors.New("disk full"))
	tt.Frame()
	decisionText(t, tt, "Screenshot could not be attached")
	tt.Key(ui.Cmd, ui.KeyV)
	a.Show(Route{Kind: RouteHome})
	tt.Frame()
	finish(ref, nil) // finishes after the note editor is gone
	tt.Frame()
	if a.Route().Kind != RouteHome || a.Focus() != StageRegion {
		t.Fatal("capture receipt changed route or focus")
	}
	a.Show(route)
	tt.Frame()
	decisionText(t, tt, note)
	decisionText(t, tt, "screen.png")
	decisionKeys(tt, " ad")
	if len(handed) != 1 || len(handed[0].Notes) != 1 || handed[0].Notes[0].Text != note || len(handed[0].Attachments) != 1 ||
		len(handed[0].Attachments[0]) != 1 || handed[0].Attachments[0][0] != ref {
		t.Fatalf("readback lost the note or its snapshot: %+v", handed)
	}
}

func TestDecisionHintTargetsLandWithoutFollowingOrAnswering(t *testing.T) {
	var hints []DecisionHintStop
	const source = "First passage.\n\nSecond passage."
	tt, a, route := mountDecisionTest(t, decisionTestFixture(t, source), decisionDemoRef, 1280, func(o *DecisionOptions) {
		o.RegisterHint = func(_ *App, h DecisionHintStop) { hints = append(hints, h) }
	})
	find := func(match func(DecisionHintStop) bool) DecisionHintStop {
		t.Helper()
		for i := len(hints) - 1; i >= 0; i-- {
			h := hints[i]
			if match(h) && h.Element.Valid() {
				return h
			}
		}
		t.Fatal("required painted hint stop was not registered")
		return DecisionHintStop{}
	}
	basis := find(func(h DecisionHintStop) bool {
		return h.Kind == DecisionBasisHint && h.Passage.Start == strings.Index(source, "Second")
	})
	if !basis.Land() {
		t.Fatal("native basis hint failed to land")
	}
	decisionKeys(tt, "y")
	if tt.Clipboard() != "Second passage." {
		t.Fatalf("keyboard cursor did not follow the hint: %q", tt.Clipboard())
	}
	choice := find(func(h DecisionHintStop) bool { return h.Kind == DecisionChoiceHint && h.Target.Choice == "revise" })
	if !choice.Land() || a.Target(StageRegion).Choice != "revise" || a.Focus() != StageRegion {
		t.Fatal("choice hint did more than select the native row")
	}
	decisionKeys(tt, " td")
	linked := find(func(h DecisionHintStop) bool { return h.Kind == DecisionLinkHint && h.Link.Conv.ID == 3 })
	if !linked.Land() || a.Route() != route || a.Focus() != StageRegion {
		t.Fatal("details hint followed the link instead of landing")
	}
}

func TestDecisionNativeSnapshots(t *testing.T) {
	out := os.Getenv("TAU_DECISION_SNAP_DIR")
	if out != "" {
		if err := RegisterFonts(); err != nil {
			t.Fatal(err)
		}
	}
	for _, width := range []float32{720, 999, 1280, 1512} {
		tt, _, _ := mountDecisionTest(t, design.Fixture, decisionDemoRef, width, nil, func(o *ShellOptions) {
			o.Variant = EmberLight
			o.SidebarVisible = true
		})
		decisionText(t, tt, "Review the design")
		if title, ok := tt.Find("Review the design"); !ok || title.Y < 44 || title.Y > 94 {
			t.Fatalf("first page at width %.0f starts without its title: %+v", width, title)
		}
		decisionText(t, tt, "NDJSON export of the event log")
		decisionText(t, tt, "Your notes")
		decisionText(t, tt, "2 h 45 m ago")
		saveDecisionSnap(t, tt, out, "decision", width)
		nativeDecisionSearch(tt, "two exports of the same store are byte-equal.")
		decisionKeys(tt, "vc")
		decisionText(t, tt, "note on the whole paragraph")
		tt.Type("Byte-equal only while history keeps its key order across core versions. Say whether it does.")
		tt.Advance(100 * time.Millisecond) // native layout measures the folded dock or margin slot
		if box, ok := tt.Find("Note"); !ok || box.Y < 240 || box.Y >= 800 {
			t.Fatalf("note at width %.0f did not align to its visible passage: %+v", width, box)
		}
		saveDecisionSnap(t, tt, out, "decision-note-insert", width)
		tt.Key(0, ui.KeyEscape)
		tt.Key(0, ui.KeyEscape)
		decisionKeys(tt, "G5k")
		decisionText(t, tt, "Mermaid diagram")
		decisionText(t, tt, "diagram not drawn · syntax error")
		saveDecisionSnap(t, tt, out, "decision-diagrams", width)
	}
}

func saveDecisionSnap(t *testing.T, tt *ui.Tester, dir, scene string, width float32) {
	t.Helper()
	if dir == "" {
		return
	}
	size := map[float32]string{720: "720", 999: "999", 1280: "1280", 1512: "1512"}[width]
	f, err := os.Create(filepath.Join(dir, scene+"-"+size+".png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, tt.Image()); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
