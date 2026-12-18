package app

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

var transcriptAssistantRef = client.ConvRef{Project: "@tau", ID: 4}

// Failure cases: a reply can masquerade as activity; a wrong/reversed or absent
// result can bless the wrong path; a later running turn can hide old failures;
// a hostile path can spoof chrome; details can discard original evidence.
func TestAssistantActivityEvidence(t *testing.T) {
	edit := callBlock(2, 0, "edit-ok", "edit")
	edit.Arguments = `{"path":"Notes/train.md","edits":[{"oldText":"On the train","newText":"On the train\n1. Review the export design."}]}`
	failed := callBlock(2, 1, "edit-fail", "edit")
	failed.Arguments = `{"path":"Notes/missing.md","edits":[{"oldText":"absent","newText":"other"}]}`
	unknown := callBlock(2, 2, "no-result", "write")
	unknown.Arguments = `{"path":"Notes/unknown.md","content":"unconfirmed"}`
	unsafe := callBlock(2, 3, "unsafe", "write")
	unsafe.Arguments = `{"path":"Notes/\u202e.md","content":"sample"}`
	shell := callBlock(2, 4, "shell", "bash")
	shell.Arguments = `{"command":"pwd"}`
	write := callBlock(2, 5, "write", "write")
	write.Arguments = `{"path":"Notes/new.md","content":"A new note\n"}`
	longTool := callBlock(13, 1, "long", strings.Repeat("name", 80)+"\u202e")
	system := entry(8, client.Chrome)
	system.RecordKind = "pi.system"
	missingCall := result(9, "earlier-page-call", true)
	missingCall.Tool = "read"
	pastError := entry(11, client.Agent)
	pastError.Error = "Model rejected the request."
	conv := client.Conv{
		Ref: transcriptAssistantRef, StreamLive: true,
		Entries: []client.Entry{entry(1, client.Input), entry(2, client.Agent), result(3, "edit-fail", true), result(4, "edit-ok", false),
			result(5, "unsafe", false), result(6, "shell", false), result(7, "write", false), system, missingCall, entry(10, client.Input), pastError, entry(12, client.Input), entry(13, client.Agent)},
		Blocks: []client.Block{textBlock(1, 0, "Update the train note."), edit, failed, unknown, unsafe, shell, write,
			textBlock(3, 0, "No matching text."), textBlock(4, 0, "Updated one match.\n"), textBlock(6, 0, "/srv\n"),
			{Entry: 8, Kind: client.ToolAddedBlock, Name: "read"}, textBlock(9, 0, "Earlier read failed."), textBlock(10, 0, "And one more thing…"), callBlock(13, 0, "live", "bash"), longTool},
		Live:  client.Live{State: client.Running},
		Tools: []client.Tool{{Call: "edit-ok", Name: "edit"}, {Call: "live", Name: "bash", Output: "Still going."}},
	}
	tt, r, _ := assistantReaderTest(t, conv, "tau-ink", 1000, 880, ReaderOptions{})
	requireReaderText(t, tt, "Edited Notes/train.md", "Edit failed · Notes/missing.md", "Write · no result · Notes/unknown.md", "Write · succeeded", "Shell · succeeded", "Wrote Notes/new.md", "Read · failed (call not loaded)", "Shell · running", "Model reply failed")
	conversationTexts(t, tt, "No result · namename")
	if strings.Contains(strings.Join(tt.Texts(), " "), "\u202e") || tt.HasText("No matching text.") || tt.HasText("Review the export design.") {
		t.Fatal("collapsed activity leaked body text or a control character")
	}
	if err := tt.Click("Edited Notes/train.md"); err != nil {
		t.Fatal(err)
	}
	conversationTexts(t, tt, "Before", "After", "1. Review the export design.", "Updated one match.")
	pin := r.Cursor()
	if pin.Ref != conv.Ref || pin.Stop != toolStop(ReaderTool, "edit-ok") {
		t.Fatalf("activity selected the wrong stop: %+v", pin)
	}
	for _, want := range []struct{ label, text string }{{"Copy input", edit.Arguments}, {"Copy output", "Updated one match.\n"}} {
		if err := tt.Click(want.label); err != nil {
			t.Fatal(err)
		}
		if got := tt.Clipboard(); got != want.text {
			t.Fatalf("%s = %q, want %q", want.label, got, want.text)
		}
	}
	if !r.SetFold(pin, false) {
		t.Fatal("activity stopped responding to native folding")
	}
	tt.Frame()
	for label, detail := range map[string]string{
		"Edit failed · Notes/missing.md":  "No matching text.",
		"Read · failed (call not loaded)": "Earlier read failed.",
		"System · tools changed":          "Added: read",
	} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		conversationTexts(t, tt, detail)
		if !r.SetFold(r.Cursor(), false) {
			t.Fatalf("cannot fold %s", label)
		}
		tt.Frame()
	}
}

// A compact slot isn't available source or a successful edit. It must remain
// actionable after a refused exact read, and replacement must keep the tool
// selection and original output instead of moving to the following reply.
func TestAssistantDeferredLoadAndRetry(t *testing.T) {
	const answer = "A reply held beside the deferred tool result."
	const call = `{"id":2,"conversationId":812,"kind":"pi.assistant","model":[{"content":[{"type":"toolCall","id":"edit-2","name":"edit","arguments":{"path":"note.md","edits":[{"oldText":"Before","newText":"After"}]}}]}]}`
	const result = `{"id":4,"conversationId":812,"kind":"pi.tool-result","model":[{"toolCallId":"edit-2","toolName":"edit","content":[{"type":"text","text":"Updated one match.\n"}]}]}`
	m := mountAssistantTestWithHistory(t, true, 0,
		assistantHistoryEntry(1, "pi.user", "Update the note.", time.Time{}), call,
		assistantHistoryEntry(3, "pi.assistant", answer, time.Time{}))
	m.await(t, func() bool { return m.HasText(answer) })
	m.frames <- `{"ops":[["p",["entries"],3,0,[{"type":"deferred","id":4,"conversationId":812,"storedBytes":1000}]]]}`
	m.await(t, func() bool { return m.HasText("Entry not loaded") })
	conversationTexts(t, m.Tester, "Edit · result unknown · note.md", "Entry not loaded · 1000 B", "Load (Enter)", answer)
	if m.HasText("Edited note.md") || m.HasText("No messages yet") || len(m.history) != 0 {
		t.Fatal("a withheld result looked complete or triggered an unrelated read")
	}
	m.click(t, "Edit · result unknown · note.md")
	conversationTexts(t, m.Tester, "Before", "After")
	if m.HasText("No text output recorded") {
		t.Fatal("absence of loaded output was treated as known")
	}
	m.Key(ui.Shift, ui.KeyG)
	m.Key(0, ui.KeyEnter)
	want := historyReaderRequest{Min: 4, Max: 4}
	first := m.historyRequest(t, want)
	conversationTexts(t, m.Tester, "Loading entry…", answer)
	first <- `{"refused":{"code":"unavailable","message":"Body read refused"}}`
	m.await(t, func() bool { return m.HasText("Retry (Enter)") })
	conversationTexts(t, m.Tester, "Body read refused", "Edit · result unknown · note.md", answer)
	m.click(t, "Retry (Enter)")
	m.historyRequest(t, want) <- historyReaderPage("", result)
	m.await(t, func() bool { return m.HasText("Edited note.md") })
	if got := m.app.Target(StageRegion).Stop; got != toolStop(ReaderTool, "edit-2") {
		t.Fatalf("loaded result moved the cursor to %+v", got)
	}
	if m.HasText("Entry not loaded") || m.HasText("result unknown") {
		t.Fatal("loaded result did not replace the placeholder")
	}
	m.SetClipboard("unchanged")
	m.Key(0, ui.KeyY)
	m.Key(0, ui.KeyY)
	if got := m.Clipboard(); got != "Updated one match.\n" {
		t.Fatalf("copy after loading = %q", got)
	}
}

// Both widths use the same measured column. Real Markdown (not a text stub)
// keeps paragraph/copy stops and should not generate an activity row from prose.
func TestAssistantReaderLayout(t *testing.T) {
	const input = "I have ten minutes before my train. What needs me?"
	const prose = "I’d review the **export design** first."
	const last = "The agent says it edited Notes/train.md, but there is no tool record for that."
	conv := client.Conv{Ref: transcriptAssistantRef, ReceivedAt: stamp(1), OlderDone: true,
		Entries: []client.Entry{entry(1, client.Input), entry(2, client.Agent)},
		Blocks:  []client.Block{textBlock(1, 0, input), textBlock(2, 0, prose+"\n\n"+last)},
	}
	for _, width := range []float32{1280, 720} {
		tt, r, _ := assistantReaderTest(t, conv, "tau-ink", width, 440, ReaderOptions{})
		conversationTexts(t, tt, input, "export design", "no tool record for that.")
		list := assistantBounds(t, tt, "Conversation transcript")
		user := assistantBounds(t, tt, input)
		reply := assistantBounds(t, tt, last)
		// A fitting transcript leaves spare room above the turns, not below them.
		if gap := list.Y + list.H - (reply.Y + reply.H); gap < 0 || gap > 48 {
			t.Errorf("%g: final reply ends %g DIP from the transcript bottom; want 0–48 DIP", width, gap)
		}
		assistantSpeakerPixels(t, tt, "I’d review the export design first.", "tau-ink")
		if list.W > 800 || list.X < 24 || list.X != (width-list.W)/2 || user.X <= list.X+list.W*.2 || user.X+user.W < list.X+list.W-80 || user.X+user.W > list.X+list.W-50 {
			t.Fatalf("%g: not a right bubble in a centered inset column: list=%+v, input=%+v", width, list, user)
		}
		if tt.HasText("Edited Notes/train.md") || tt.HasText("Turn summary mark") || tt.HasText("Attach file") || tt.HasText("Select project") {
			t.Fatalf("unexpected activity or actions in an ordinary answer: %q", tt.Texts())
		}
		p := stop(ReaderText, 2)
		source, partial := r.Source(p, ReaderBlockSource)
		if !r.Select(p) || partial || source != prose || !r.BeginVisual() || !r.Move(1, ReaderAllStops, p) {
			t.Fatal("assistant prose lost reader navigation, visual selection, or original Markdown")
		}
		if text, active, incomplete := r.VisualSource(r.Cursor().Stop); !active || incomplete || text != conv.Blocks[1].Text {
			t.Fatalf("visual yank = %q (active: %v, incomplete: %v)", text, active, incomplete)
		}
	}
}

func TestAssistantHistoryAndLiveReader(t *testing.T) {
	conv := client.Conv{Ref: transcriptAssistantRef, ReceivedAt: stamp(1), StreamLive: true,
		Entries: []client.Entry{entry(1, client.Input), entry(4, client.Agent)},
		Blocks:  []client.Block{textBlock(1, 0, "Past question"), textBlock(4, 0, "Committed answer")},
		Gap:     client.Gap{After: 1, Before: 3, Pending: true}, Live: client.Live{State: client.Running, Writing: true, Generation: 1},
		Tail: []client.Block{textBlock(0, 0, "First live paragraph.\n\nStreaming now")},
	}
	var requests int
	tt, r, store := assistantReaderTest(t, conv, "tau-paper", 720, 390, ReaderOptions{OnAction: func(a ReaderAction) {
		if a.Kind == ReaderOlder && a.Pin.Ref == transcriptAssistantRef {
			requests++
		}
	}})
	conversationTexts(t, tt, "fetching entries missed while away", "First live paragraph.", "Assistant · writing")
	assistantSpeakerPixels(t, tt, "First live paragraph.", "tau-paper")
	if *nativeEvidence != "" {
		assistantEvidence(t, "working-paper", tt)
	}
	const earlier = "Earlier messages"
	if button, ok := tt.AccessByRole(ui.RoleButton, earlier); !ok || button.Disabled || !button.Focusable {
		t.Fatalf("Earlier messages is not an enabled, focusable button: %+v", button)
	}
	if err := tt.Click(earlier); err != nil || requests != 1 {
		t.Fatalf("Older did not route to the same chat: %v, requests=%d", err, requests)
	}
	if err := tt.Focus(earlier); err != nil {
		t.Fatal(err)
	}
	for i, key := range []ui.Key{ui.KeyEnter, ui.KeySpace} {
		tt.Key(0, key)
		if requests != i+2 {
			t.Fatalf("keyboard press did not request exactly one page: key=%v, requests=%d", key, requests)
		}
	}
	updateReaderConv(store, 0, func(c *client.Conv) { c.OlderPending = true })
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, earlier); ok {
		t.Fatal("Earlier messages is still offered while a page is loading")
	}
	conversationTexts(t, tt, "Loading conversation history…")
	r.ScrollToEnd()
	tt.Frame()
	r.ToggleFollow()
	tt.Frame()
	updateReaderConv(store, 0, func(c *client.Conv) {
		c.Tail = []client.Block{textBlock(0, 0, strings.Repeat("New **text**\n", 36))}
	})
	tt.Frame()
	if r.AtEnd() {
		t.Fatal("the live Markdown grew without honoring explicit pause")
	}
	if err := tt.Click("Follow latest"); err != nil || !r.AtEnd() {
		t.Fatalf("follow did not resume: %v", err)
	}
	updateReaderConv(store, 0, func(c *client.Conv) {
		c.Live = client.Live{State: client.Failed, Reason: "model error", Detail: "Provider unavailable."}
	})
	tt.Frame()
	conversationTexts(t, tt, "Run failed", "Provider unavailable.")
	if tt.HasText("Assistant · writing") {
		t.Fatal("reader still reports writing after failure")
	}
}

func TestAssistantInputRowsAlignWithTranscript(t *testing.T) {
	m := mountAssistantTest(t, true)
	m.await(t, func() bool { return m.HasText("What’s on your mind?") })
	m.model(t, "a", "First model")
	m.Type("Reject and restore")
	m.Key(ui.Cmd, ui.KeyEnter)
	m.take(t, "input")
	m.await(t, func() bool { return m.HasText("restore draft") })
	m.frames <- `{"ops":[["s",["entries"],[{"type":"full","entry":{"id":91,"conversationId":812,"kind":"pi.assistant","model":[{"content":[{"type":"text","text":"A committed reply."}]}]}}]],["s",["docs","pi.inbox"],{"items":[{"id":44,"mode":"followUp","content":"Queued by a peer"}]}]]}`
	m.await(t, func() bool { return m.HasText("A committed reply.") && m.HasText("Queued by a peer") })
	for _, width := range []float32{1280, 520} {
		m.Resize(width, 800)
		left := assistantBounds(t, m.Tester, "A committed reply.").X
		right := width - left // the transcript and composer share a centered measure
		for _, label := range []string{"Queued by a peer", "Reject and restore", "restore draft"} {
			bounds := assistantBounds(t, m.Tester, label)
			if bounds.X != left || bounds.X+bounds.W > right || label == "restore draft" && bounds.X+bounds.W != right {
				t.Errorf("%g DIP: %q bounds %+v do not align to column [%g, %g]", width, label, bounds, left, right)
			}
		}
	}
}

func TestAssistantActivityRevealsDetailsWithoutResumingFollow(t *testing.T) {
	for _, detail := range []struct{ name, output string }{
		{"fits", "Updated the note."},
		{"taller than reader", strings.Repeat("Long output line.\n", 80)},
	} {
		t.Run(detail.name, func(t *testing.T) {
			edit := callBlock(2, 0, "edit", "edit")
			edit.Arguments = `{"path":"train.md","edits":[{"oldText":"Original title","newText":"New title"}]}`
			conv := client.Conv{Ref: transcriptAssistantRef, OlderDone: true,
				Entries: []client.Entry{entry(1, client.Input), entry(2, client.Agent), result(3, "edit", false), entry(4, client.Agent)},
				Blocks: []client.Block{textBlock(1, 0, "Update my train note."), edit, textBlock(3, 0, detail.output),
					textBlock(4, 0, "I updated the title."),
				},
			}
			tt, r, _ := assistantReaderTest(t, conv, "tau-paper", 800, 236, ReaderOptions{})
			r.ToggleFollow()
			tt.Frame()
			if err := tt.Click("Edited train.md"); err != nil {
				t.Fatal(err)
			}
			view := assistantBounds(t, tt, "Conversation transcript")
			heading := assistantBounds(t, tt, "Edited train.md")
			after := assistantBounds(t, tt, "New title")
			if heading.Y < view.Y || after.Y+after.H > view.Y+view.H || !r.nav.Paused() {
				t.Fatalf("details not visible with pause retained: list=%+v heading=%+v after=%+v paused=%v", view, heading, after, r.nav.Paused())
			}
		})
	}
}

func TestAssistantMarkMotion(t *testing.T) {
	variant, moving := ui.NewSignal(Variant("tau-ink")), ui.NewSignal(false)
	tt := ui.NewTester(func() { assistantMark(variant.Get, 32, moving.Get) }, 32, 32)
	defer tt.Close()
	rest := tt.Image().Pix
	tt.Advance(400 * time.Millisecond)
	if !bytes.Equal(rest, tt.Image().Pix) {
		t.Fatal("the still mark animated")
	}
	moving.Set(true)
	tt.Advance(400 * time.Millisecond)
	if bytes.Equal(rest, tt.Image().Pix) {
		t.Fatal("the working mark did not animate")
	}
	moving.Set(false)
	tt.Frame()
	if !bytes.Equal(rest, tt.Image().Pix) {
		t.Fatal("the mark did not return to still on motion off")
	}
	variant.Set("tau-paper")
	tt.Frame()
	if bytes.Equal(rest, tt.Image().Pix) {
		t.Fatal("mark did not repaint in Paper")
	}
}

func TestAssistantNativeEvidence(t *testing.T) {
	if *nativeEvidence == "" {
		t.Skip("capture only with -visual-out")
	}
	if err := validateNativeOutput(); err != nil {
		t.Fatal(err)
	}
	edit := callBlock(4, 0, "edit", "edit")
	edit.Arguments = `{"path":"Notes/train.md","edits":[{"oldText":"On the train","newText":"On the train\n1. Review the export design in render-core.\n2. Resolve both predictions in forecasts."}]}`
	conv := client.Conv{Ref: transcriptAssistantRef, ReceivedAt: stamp(1),
		Entries: []client.Entry{entry(1, client.Input), entry(2, client.Agent), entry(3, client.Input), entry(4, client.Agent), result(5, "edit", false), entry(6, client.Agent)},
		Blocks: []client.Block{
			textBlock(1, 0, "I have ten minutes before my train. What needs me?"),
			textBlock(2, 0, "I’d start with **render-core**. The export design is waiting for your review, and that decision will unblock the team.\n\nThen give **forecasts** a quick look. Two predictions are due, but they can wait until you’re on the train."),
			textBlock(3, 0, "Put both in my train note, in that order."),
			edit, textBlock(5, 0, "Successfully replaced text in Notes/train.md."),
			textBlock(6, 0, "I added both under **On the train**, with the export review first."),
		},
	}
	opts := ReaderOptions{CursorActive: func() bool { return false }, OnAction: func(ReaderAction) {}}
	ink, _, _ := assistantReaderTest(t, conv, "tau-ink", 1280, 520, opts)
	conversationTexts(t, ink, "export design is waiting", "Edited Notes/train.md")
	assistantSpeakerPixels(t, ink, "I added both under On the train, with the export review first.", "tau-ink")
	assistantEvidence(t, "transcript-ink", ink)
	conv.Entries, conv.Blocks = conv.Entries[2:], conv.Blocks[2:]
	conv.OlderDone = true
	paper, _, _ := assistantReaderTest(t, conv, "tau-paper", 800, 400, opts)
	if err := paper.Click("Edited Notes/train.md"); err != nil {
		t.Fatal(err)
	}
	conversationTexts(t, paper, "Before", "After", "Successfully replaced text")
	assistantEvidence(t, "edit-expanded-paper", paper)
	for _, palette := range []Variant{"tau-ink", "tau-paper"} {
		marks := ui.NewTester(func() {
			ui.Row().Style(style.Height(style.Percent(100)), style.Align(style.Center), style.Justify(style.Center), style.Gap(34), style.Background(palette.Color("surface.read"))).Children(func() {
				for _, size := range []float32{154, 32, 15} {
					assistantMark(func() Variant { return palette }, size, func() bool { return false })
				}
			})
		}, 330, 206)
		assistantEvidence(t, "marks-"+string(palette), marks)
		marks.Close()
	}
}

func assistantReaderTest(t *testing.T, c client.Conv, v Variant, w, h float32, opts ReaderOptions) (*ui.Tester, *ConversationReader, *ui.Store[client.Model]) {
	t.Helper()
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	store := ui.NewStore(client.Model{Open: []client.Conv{c}})
	opts.Variant = func() Variant { return v }
	var r *ConversationReader
	tt := ui.NewTester(func() {
		view := &conversationView{variant: opts.Variant}
		md := func(row ReaderMarkdown) { view.markdown(row) }
		opts.Markdown, opts.StreamMarkdown = md, md
		r = MountConversationReader(store, c.Ref, &ReaderNavigation{}, opts)
	}, w, h)
	t.Cleanup(tt.Close)
	return tt, r, store
}

func assistantBounds(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("no visible bounds for %q: %q", label, tt.Texts())
	}
	return r
}

// Sample the actual drawing, not the existence of a decorative view. The
// speaker must paint in the gutter beside the first line, not under the clip
// edge or on the preceding tool row.
func assistantSpeakerPixels(t *testing.T, tt *ui.Tester, prose string, v Variant) {
	t.Helper()
	list := assistantBounds(t, tt, "Conversation transcript")
	text := assistantBounds(t, tt, prose)
	im, bg := tt.Image(), v.Color("surface.read")
	n := 0
	for y := int(text.Y); y < int(text.Y+text.H); y++ {
		for x := int(list.X); x < int(list.X)+33; x++ {
			d := int(im.RGBAAt(x, y).R) - int(bg.R)
			if d > 32 || d < -32 {
				n++
			}
		}
	}
	if n < 24 {
		t.Fatalf("speaker mark not visible beside %q at %+v: %d contrasting pixels", prose, text, n)
	}
}

func assistantEvidence(t *testing.T, name string, tt *ui.Tester) {
	t.Helper()
	if err := writeNativePNG(filepath.Join(*nativeEvidence, "assistant", name+".png"), tt.Image()); err != nil {
		t.Fatal(err)
	}
}
