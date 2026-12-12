package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

var readerRef = client.ConvRef{Project: "notes-cli", ID: 4}

func mountReaderTest(t *testing.T, store *ui.Store[client.Model], ref client.ConvRef, nav *ReaderNavigation, opts ReaderOptions, w, h float32) (*ui.Tester, *ConversationReader) {
	t.Helper()
	var r *ConversationReader
	if opts.Markdown == nil {
		opts.Markdown = func(part ReaderMarkdown) { ui.Text(part.Source).Style(Type("prose").Style()) }
	}
	tt := ui.NewTester(func() { r = MountConversationReader(store, ref, nav, opts) }, w, h)
	t.Cleanup(tt.Close)
	return tt, r
}

// The same entries and timestamps as Rust's "one finished turn" layout
// example, at the Model boundary. Transport and Markdown draw independently.
func finishedExample() client.Conv {
	i, a, j, b := entry(8, client.Input), entry(9, client.Agent), entry(10, client.Input), entry(11, client.Agent)
	i.At, a.At, a.Spent, j.At, b.At = stamp(1000), stamp(42000), 1000, stamp(50000), stamp(51000)
	return client.Conv{
		Ref:     readerRef,
		Entries: []client.Entry{i, a, j, b},
		Blocks:  []client.Block{textBlock(8, 0, "First input"), textBlock(9, 0, "First reply"), textBlock(10, 0, "Second input"), textBlock(11, 0, "Second reply")},
		Live:    client.Live{State: client.Running, Task: 9},
	}
}

func TestReaderCompletedTurn(t *testing.T) {
	store := ui.NewStore(client.Model{Open: []client.Conv{finishedExample()}})
	var pinned []ReaderPin
	tt, r := mountReaderTest(t, store, readerRef, &ReaderNavigation{}, ReaderOptions{Motion: true, OnSelect: func(p ReaderPin) { pinned = append(pinned, p) }}, 720, 370)
	requireReaderText(t, tt, "First reply", "Boogied for 42 s", "Boogieing…")
	reply, _ := tt.Find("First reply")
	summary, _ := tt.Find("Boogied for 42 s")
	glyph, found := tt.Find("Turn summary mark")
	if !found || glyph.X != reply.X || glyph.X+glyph.W > summary.X || reply.Y+reply.H > summary.Y || glyph.Y >= summary.Y+summary.H || summary.Y >= glyph.Y+glyph.H {
		t.Fatalf("summary not below the reply at its start axis: glyph=%+v summary=%+v reply=%+v", glyph, summary, reply)
	}
	f, err := os.Create(filepath.Join(t.ArtifactDir(), "finished-turn.png"))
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

	tt.Advance(4 * time.Second)
	requireReaderText(t, tt, "Boogied for 42 s", "Befuddling…")
	if tt.HasExactText("Boogieing…") {
		t.Fatal("working verb did not rotate")
	}
	// The shell's j/k call Move; the reader doesn't install a second keymap.
	if !r.Select(stop(ReaderHead, 8)) {
		t.Fatal("missing first input stop")
	}
	for range 8 {
		r.Move(1, ReaderAllStops)
	}
	for range 3 {
		r.Move(-1, ReaderAllStops)
	}
	want := []ReaderStop{stop(ReaderHead, 8), stop(ReaderText, 8), stop(ReaderHead, 9), stop(ReaderText, 9),
		stop(ReaderHead, 10), stop(ReaderText, 10), stop(ReaderHead, 11), stop(ReaderText, 11),
		stop(ReaderHead, 11), stop(ReaderText, 10), stop(ReaderHead, 10)}
	var got []ReaderStop
	for _, p := range pinned {
		if p.Ref != readerRef {
			t.Fatalf("wrong conversation pin: %+v", p)
		}
		got = append(got, p.Stop)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("walk pins = %+v, want %+v", got, want)
	}
}

// Publish a fresh Open slice, just as client does. Each edited nested slice
// below is replaced too; otherwise equality across publications is meaningless.
func updateReaderConv(store *ui.Store[client.Model], index int, change func(*client.Conv)) {
	store.Update(func(m *client.Model) {
		m.Open = slices.Clone(m.Open)
		change(&m.Open[index])
	})
}

func requireReaderText(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if !tt.HasExactText(label) {
			t.Fatalf("missing %q in %q", label, tt.Texts())
		}
	}
}

func TestReaderWakeBudget(t *testing.T) {
	conv := client.Conv{Ref: readerRef}
	for i := client.EntryID(1); i <= 50; i++ {
		conv.Entries = append(conv.Entries, entry(i, client.Input))
		conv.Blocks = append(conv.Blocks, textBlock(i, 0, fmt.Sprintf("history %02d", i)))
	}
	a := entry(51, client.Agent)
	conv.Entries = append(conv.Entries, a)
	conv.Blocks = append(conv.Blocks, callBlock(51, 0, "running", "bash"), textBlock(51, 1, "committed reply"))
	conv.Live = client.Live{State: client.Running, Task: 9, Writing: true}
	conv.Tools = []client.Tool{{Call: "running", Name: "bash", Output: "old tool output"}}
	conv.Tail = []client.Block{textBlock(0, 0, "old writing")}
	other := client.Conv{Ref: client.ConvRef{Project: "render-core", ID: readerRef.ID}}
	store := ui.NewStore(client.Model{Open: []client.Conv{conv, other}})
	var drawn []string
	tt, r := mountReaderTest(t, store, readerRef, &ReaderNavigation{}, ReaderOptions{Markdown: func(p ReaderMarkdown) {
		drawn = append(drawn, p.Source)
		ui.Text(p.Source).Style(Type("prose").Style())
	}}, 640, 380)
	requireReaderText(t, tt, "old writing", "old tool output", "committed reply")
	for _, tc := range []struct {
		name     string
		change   func()
		bindings int
		drawn    []string
		text     []string
	}{
		{"metrics", func() { store.Update(func(m *client.Model) { m.Metrics = []client.Series{{}} }) }, 0, nil, nil},
		{"another conversation", func() {
			updateReaderConv(store, 1, func(c *client.Conv) { c.Entries = []client.Entry{entry(1, client.Input)} })
		}, 0, nil, nil},
		{"unread local docs", func() {
			updateReaderConv(store, 0, func(c *client.Conv) { c.Queue = []client.QueueItem{{ID: 1}}; c.Name = "renamed" })
		}, 0, nil, nil},
		{"writing", func() {
			updateReaderConv(store, 0, func(c *client.Conv) { c.Tail = []client.Block{textBlock(0, 0, "new writing")} })
		}, 1, []string{"new writing"}, []string{"new writing", "old tool output"}},
		{"tool output", func() {
			updateReaderConv(store, 0, func(c *client.Conv) {
				c.Tools = []client.Tool{{Call: "running", Name: "bash", Output: "new tool output"}}
			})
		}, 1, nil, []string{"new tool output", "new writing"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			drawn = nil
			before, derives := tt.Stats(), r.derivations
			tc.change()
			tt.Frame()
			if got := tt.Stats().Bindings - before.Bindings; got != tc.bindings || r.derivations != derives || !slices.Equal(tc.drawn, drawn) {
				t.Fatalf("bindings = %d (want %d), derivations = %d (want 0), Markdown redraws = %q (want %q)", got, tc.bindings, r.derivations-derives, drawn, tc.drawn)
			}
			requireReaderText(t, tt, tc.text...)
		})
	}
	if len(tt.Untracked())+len(tt.OwnedWrites())+len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactive diagnostics: %v %v %v", tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}

func TestReaderIdleOnlyRedrawsFinishingRowAndWorkingLine(t *testing.T) {
	store := ui.NewStore(client.Model{Open: []client.Conv{finishedExample()}})
	var drawn []string
	tt, r := mountReaderTest(t, store, readerRef, &ReaderNavigation{}, ReaderOptions{Markdown: func(p ReaderMarkdown) { drawn = append(drawn, p.Source); ui.Text(p.Source) }}, 640, 380)
	requireReaderText(t, tt, "Boogied for 42 s", "Boogieing…")
	drawn = nil
	before, derives := tt.Stats().Bindings, r.derivations
	updateReaderConv(store, 0, func(c *client.Conv) { c.Live.State = client.Idle })
	tt.Frame()
	requireReaderText(t, tt, "Boogied for 42 s", "Alchemized for 1.0 s")
	if tt.HasExactText("Boogieing…") || !slices.Equal(drawn, []string{"Second reply"}) || r.derivations-derives != 1 {
		t.Fatalf("idle is not limited to the new summary and working line: texts %v, redraws %q, derivations %d", tt.Texts(), drawn, r.derivations-derives)
	}
	if delta := tt.Stats().Bindings - before; delta < 2 || delta > 4 {
		t.Fatalf("idle ran %d bindings, want the list + one row and working line", delta)
	}
}

func TestReaderFollowPauseSurvivesSwitch(t *testing.T) {
	conv := client.Conv{Ref: readerRef, Live: client.Live{Writing: true}, Tail: []client.Block{textBlock(0, 0, "short tail")}}
	for id := client.EntryID(1); id <= 12; id++ {
		conv.Entries = append(conv.Entries, entry(id, client.Input))
		conv.Blocks = append(conv.Blocks, textBlock(id, 0, fmt.Sprintf("input %d", id)))
	}
	other := conv
	other.Ref = client.ConvRef{Project: "other", ID: conv.Ref.ID}
	store := ui.NewStore(client.Model{Open: []client.Conv{conv, other}})
	nav := &ReaderNavigation{}
	grow := func(index int, s string) {
		updateReaderConv(store, index, func(c *client.Conv) { c.Tail = []client.Block{textBlock(0, 0, s)} })
	}
	tt, r := mountReaderTest(t, store, readerRef, nav, ReaderOptions{}, 500, 230)
	requireReaderText(t, tt, "short tail")
	if !r.AtEnd() {
		t.Fatal("does not open following the end")
	}
	grow(0, strings.Repeat("flowing text\n", 25))
	tt.Frame()
	if !r.AtEnd() {
		t.Fatal("tail growth lost follow")
	}
	r.ToggleFollow()
	tt.Frame()
	grow(0, strings.Repeat("paused text\n", 60))
	tt.Frame()
	if r.AtEnd() {
		t.Fatal("explicit pause at end did not hold during streaming")
	}

	otherTT, otherR := mountReaderTest(t, store, other.Ref, nav, ReaderOptions{}, 500, 230)
	if !nav.Paused() {
		t.Fatal("explicit pause did not survive a conversation switch")
	}
	requireReaderText(t, otherTT, "↓ latest")
	grow(1, strings.Repeat("other tail\n", 45))
	otherTT.Frame()
	if otherR.AtEnd() {
		t.Fatal("explicit pause was lost on growth in the other conversation")
	}
	otherR.ScrollToEnd()
	otherTT.Frame()
	if nav.Paused() || !otherR.AtEnd() {
		t.Fatal("G did not resume and land in one frame")
	}
	grow(1, strings.Repeat("following again\n", 68))
	otherTT.Frame()
	if !otherR.AtEnd() {
		t.Fatal("G did not restore following on subsequent growth")
	}
}

func TestReaderDisclosureAndActionPins(t *testing.T) {
	conv := client.Conv{Ref: readerRef, Entries: []client.Entry{entry(1, client.Agent), result(2, "a", false), result(3, "b", false)},
		Blocks: []client.Block{callBlock(1, 0, "a", "read"), callBlock(1, 1, "b", "bash"), textBlock(2, 0, "actual output")}}
	store := ui.NewStore(client.Model{Open: []client.Conv{conv}})
	var picks []ReaderPin
	var actions []ReaderAction
	tt, r := mountReaderTest(t, store, readerRef, &ReaderNavigation{}, ReaderOptions{OnSelect: func(p ReaderPin) { picks = append(picks, p) }, OnAction: func(a ReaderAction) { actions = append(actions, a) }}, 640, 380)
	if err := tt.Click("2 tool calls · read, bash"); err != nil {
		t.Fatal(err)
	}
	requireReaderText(t, tt, "read", "bash")
	if len(picks) != 1 || picks[0] != (ReaderPin{Ref: readerRef, Stop: toolStop(ReaderToolGroup, "a")}) {
		t.Fatalf("wrong group pin: %+v", picks)
	}
	if err := tt.Click("read"); err != nil {
		t.Fatal(err)
	}
	requireReaderText(t, tt, "actual output")
	if picks[len(picks)-1] != (ReaderPin{Ref: readerRef, Stop: toolStop(ReaderTool, "a")}) {
		t.Fatalf("wrong call pin: %+v", picks)
	}
	// An activation captured in the other project cannot affect the group.
	if r.Activate(ReaderPin{Ref: client.ConvRef{Project: "other", ID: readerRef.ID}, Stop: toolStop(ReaderToolGroup, "a")}) {
		t.Fatal("accepted a pin belonging to another conversation")
	}
	updateReaderConv(store, 0, func(c *client.Conv) { c.Live = client.Live{State: client.Stopped} })
	tt.Frame()
	if err := tt.Click("continue"); err != nil {
		t.Fatal(err)
	}
	if len(actions) != 1 || actions[0].Kind != ReaderContinue || actions[0].Pin.Ref != readerRef {
		t.Fatalf("continue not routed from the drawn row: %+v", actions)
	}
}

func TestFS4ReaderToolEscapesWithoutChangingCopy(t *testing.T) {
	const name = "read\u202e"
	const args = "report\u200b\nsecond"
	const output = "done\u202c\nlast\u200b\n"
	call := callBlock(1, 0, "call", name)
	call.Argument, call.ArgumentText = "path", args
	conv := client.Conv{Ref: readerRef, Entries: []client.Entry{entry(1, client.Agent)}, Blocks: []client.Block{call},
		Live: client.Live{State: client.Running, Task: 9}, Tools: []client.Tool{{Call: "call", Name: name, Output: output}}}
	tt, _ := mountReaderTest(t, ui.NewStore(client.Model{Open: []client.Conv{conv}}), readerRef, &ReaderNavigation{}, ReaderOptions{}, 720, 380)
	requireReaderText(t, tt, "readU+202E", "reportU+200B", "reportU+200B\nsecond", "doneU+202C\nlastU+200B", "· running readU+202E")
	for _, text := range tt.Texts() {
		if strings.ContainsAny(text, "\u202e\u202c\u200b") {
			t.Fatalf("invisible character in native text %q", text)
		}
	}
	for _, want := range []struct{ label, text string }{{"Copy input", args}, {"Copy output", output}} {
		if err := tt.Click(want.label); err != nil {
			t.Fatal(err)
		}
		if got := tt.Clipboard(); got != want.text {
			t.Fatalf("%s wrote %q, want original %q", want.label, got, want.text)
		}
	}
}
