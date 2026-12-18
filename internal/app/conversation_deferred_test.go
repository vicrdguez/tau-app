package app

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
)

func TestConversationDeferredLoadAndRetry(t *testing.T) {
	// Match the desktop timing fixture's 1600-byte reply and later oversized tool.
	const marker = "fixture 58 "
	answer := marker + strings.Repeat("x", 1600-len(marker))
	full := func(body string) string { return `{"type":"full","entry":` + body + `}` }
	call := `{"id":57,"conversationId":4,"kind":"pi.assistant","model":[{"content":[{"type":"toolCall","id":"late","name":"lookup","arguments":{"query":"linked input"}}]}]}`
	m := mountHistoryReader(t, 0, `{}`,
		full(historyReaderEntry(56, "pi.user", "Current prompt")), full(call),
		full(historyReaderEntry(58, "pi.assistant", answer)),
		`{"type":"deferred","id":59,"conversationId":2,"storedBytes":1400030}`)
	m.await(t, func() bool { return m.HasText(marker) })
	visibleAnswer := func() {
		t.Helper()
		if len(pageScrollPaint(t, m.Tester, []string{answer})) != 1 {
			t.Fatal("the latest answer isn't in the viewport alongside the later tool")
		}
		if _, ok := m.AccessByRole(ui.RoleButton, "Follow latest"); ok {
			t.Fatal("handling the deferred entry interrupted follow")
		}
	}
	conversationTexts(t, m.Tester, "Entry not loaded · 1.34 MiB", "Load (Enter)", "result unknown")
	if m.HasExactText("No messages yet") || m.HasExactText("no result") {
		t.Fatal("withheld content was treated as absent")
	}
	visibleAnswer()

	// Enter targets the selected slot, not the origin conversation or a page.
	m.SetClipboard("unchanged")
	m.Key(0, ui.KeyY)
	m.Key(0, ui.KeyY)
	if m.Clipboard() != "unchanged" {
		t.Fatal("copy wrote placeholder text instead of leaving the clipboard alone")
	}
	m.Key(ui.Shift, ui.KeyK)
	conversationTexts(t, m.Tester, "Entry not loaded")
	if m.HasText("Copy source") {
		t.Fatal("inspect offered an invented source for the slot")
	}
	load := func() chan<- string {
		t.Helper()
		var req historyReaderCall
		m.await(t, func() bool {
			select {
			case req = <-m.history:
				return true
			default:
				return false
			}
		})
		if req.Conversation != 4 || req.Min != 59 || req.Max != 59 || req.EntryView != "" {
			t.Fatalf("not an exact body load in the viewed conversation: %+v", req.historyReaderRequest)
		}
		m.await(t, func() bool { return m.HasText("Loading entry…") })
		visibleAnswer()
		return req.reply
	}
	m.Key(0, ui.KeyEnter)
	load() <- `{"refused":{"code":"unavailable","message":"Body read refused"}}`
	m.await(t, func() bool { return m.HasText("Body read refused") })
	conversationTexts(t, m.Tester, "Retry (Enter)", "1.34 MiB")
	visibleAnswer()
	retry, ok := m.AccessByRole(ui.RoleButton, "Retry (Enter)")
	if !ok || retry.Bounds.W <= 0 {
		t.Fatal("retry is not a visible pointer action")
	}
	m.ClickAt(retry.Bounds.Center())
	output := "Tool output begins.\n" + strings.Repeat("output line\n", 127000) + "Original tool output ends."
	result := fmt.Sprintf(`{"id":59,"conversationId":2,"kind":"pi.tool-result","model":[{"toolCallId":"late","toolName":"lookup","content":[{"type":"text","text":%q}]}]}`, output)
	load() <- historyReaderPage("", result)
	m.await(t, func() bool { return m.HasExactText("ok") })
	visibleAnswer()
	if m.HasText("Tool output begins") || m.HasText("Entry not loaded") || m.HasText("result unknown") {
		t.Fatal("loaded result was not rejoined to its collapsed call")
	}
	// The resolved selection still addresses the same tool; no cursor fallback
	// to the answer, and copy gets the original large body, not the rendering.
	m.Key(0, ui.KeyY)
	m.Key(0, ui.KeyY)
	if got := m.Clipboard(); got != output {
		t.Fatalf("copy after result load = %d bytes, want original %d", len(got), len(output))
	}
}

func TestConversationDeferredPausedThroughExpansionAndLiveText(t *testing.T) {
	const loaded = "First paragraph of the requested body."
	const newest = "Live text arrives while the reader is paused."
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 1250, 670)
	update := func(change func(*client.Conv)) { updateConversationFrame(t, m, change) }
	update(func(c *client.Conv) {
		c.Entries = []client.Entry{entry(1, client.Agent), {ID: 2, Kind: client.Deferred, StoredBytes: 770}, entry(3, client.Agent)}
		c.Blocks = []client.Block{textBlock(1, 0, strings.Repeat("Previous paragraph.\n\n", 24)), textBlock(3, 0, strings.Repeat("Following paragraph.\n\n", 24))}
		c.Live = client.Live{State: client.Idle}
	})
	m.Key(ui.Shift, ui.KeyG)
	m.leader(ui.KeyT, ui.KeyF)
	// From the last paragraph, jump to the previous message and step up to
	// the preceding withheld slot. Align that selected slot at the top.
	m.Key(0, ui.KeyBracketLeft)
	m.Key(0, ui.KeyM)
	m.Key(0, ui.KeyK)
	m.Key(0, ui.KeyZ)
	m.Key(0, ui.KeyT)
	if m.app.Target(StageRegion).Stop.Entry != 2 {
		t.Fatal("failed to select the withheld entry")
	}
	paint := func(label string) float32 {
		t.Helper()
		got := pageScrollPaint(t, m.Tester, []string{label})
		if len(got) != 1 {
			t.Fatalf("%q was not painted in the viewport", label)
		}
		return got[0].y
	}
	y := paint("Entry not loaded · 770 B")
	update(func(c *client.Conv) {
		c.Entries = append([]client.Entry(nil), c.Entries...)
		c.Entries[1].Loading = true
	})
	if math.Abs(float64(paint("Loading entry… · 770 B")-y)) > .5 {
		t.Fatal("loading moved the selected slot")
	}
	m.SetClipboard("unchanged")
	m.Key(0, ui.KeyY) // Pin the still-withheld stop before the body arrives.
	update(func(c *client.Conv) {
		c.Entries = append([]client.Entry(nil), c.Entries...)
		c.Entries[1] = entry(2, client.Agent)
		c.Blocks = []client.Block{c.Blocks[0], textBlock(2, 0, loaded+"\n\n"+strings.Repeat("Expanded paragraph.\n\n", 30)), c.Blocks[1]}
	})
	if got := m.app.Target(StageRegion).Stop; got.Entry != 2 {
		t.Fatalf("the cursor left the loaded entry: %+v", got)
	}
	m.Key(0, ui.KeyY)
	if m.Clipboard() != "unchanged" {
		t.Fatal("a pending yank was redirected to the newly loaded body")
	}
	if y = paint(loaded); y > 48 {
		t.Fatalf("loading scrolled away from the selected entry's start: %.1f DIP", y)
	}
	update(func(c *client.Conv) {
		c.Live = client.Live{State: client.Running, Task: 7, Writing: true}
		c.Tail = []client.Block{textBlock(0, 0, newest)}
	})
	if math.Abs(float64(paint(loaded)-y)) > .5 || len(pageScrollPaint(t, m.Tester, []string{newest})) != 0 {
		t.Fatal("live text took over the paused viewport")
	}
	m.Key(ui.Shift, ui.KeyG)
	paint(newest)
	update(func(c *client.Conv) { c.Tail = []client.Block{textBlock(0, 0, newest+" Appended.")} })
	paint(newest + " Appended.")
	if _, ok := m.AccessByRole(ui.RoleButton, "Follow latest"); ok {
		t.Fatal("G did not resume live follow")
	}
}

func TestConversationDeferredUnpairedAndPartialSource(t *testing.T) {
	const output = "Literal output\nfrom an unpaired result."
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 1200, 800)
	update := func(change func(*client.Conv)) { updateConversationFrame(t, m, change) }
	update(func(c *client.Conv) {
		c.Entries = []client.Entry{entry(1, client.Agent), {ID: 2, Kind: client.Deferred, StoredBytes: 900},
			{ID: 3, Kind: client.Result, Call: "hidden-call", Tool: "lookup"}, entry(4, client.Agent)}
		c.Blocks = []client.Block{textBlock(1, 0, "Before the slot."), textBlock(3, 0, output), textBlock(4, 0, "After the slot.")}
		c.Live = client.Live{State: client.Idle}
	})
	conversationTexts(t, m.Tester, "unpaired result", "lookup", "After the slot.")
	if m.HasText("Literal output") {
		t.Fatal("unpaired result opened by default")
	}
	if err := m.Click("lookup"); err != nil {
		t.Fatal(err)
	}
	conversationTexts(t, m.Tester, "Literal output")
	m.Key(ui.Shift, ui.KeyK)
	conversationTexts(t, m.Tester, "Copy source", "Literal output")
	m.Key(0, ui.KeyEscape)
	m.Key(0, ui.KeyY)
	m.Key(0, ui.KeyY)
	if m.Clipboard() != output {
		t.Fatal("unpaired result lost its original output")
	}
	m.Key(0, ui.KeySlash)
	conversationTexts(t, m.Tester, "Search loaded text")
	m.Type("missing needle")
	m.Key(0, ui.KeyEnter)
	conversationTexts(t, m.Tester, "not found in loaded text")

	m.Key(0, ui.KeyUp) // Select the slot before the result.
	m.Key(0, ui.KeyV)
	m.Key(0, ui.KeyDown)
	m.Key(0, ui.KeyY)
	conversationTexts(t, m.Tester, "selection contains an entry that isn't loaded")
	if m.Clipboard() != output {
		t.Fatal("Visual copy silently replaced the clipboard with a partial selection")
	}
	update(func(c *client.Conv) {
		c.Entries = append([]client.Entry(nil), c.Entries...)
		c.Entries[1] = entry(2, client.Agent)
		b := callBlock(2, 0, "hidden-call", "lookup")
		b.Arguments = `{"query":"joined input"}`
		c.Blocks = []client.Block{c.Blocks[0], b, c.Blocks[1], c.Blocks[2]}
	})
	conversationTexts(t, m.Tester, "ok", "Literal output", "joined input")
	if m.HasExactText("unpaired result · ok") || m.HasText("Entry not loaded") {
		t.Fatal("the real call and result did not rejoin")
	}
}

func TestPeekConversationDeferredDoesNotClaimCompleteText(t *testing.T) {
	ref := historyReaderRef
	store := ui.NewStore(client.Model{Open: []client.Conv{{Ref: ref, ReceivedAt: stamp(10), OlderDone: true,
		Entries: []client.Entry{entry(1, client.Agent), {ID: 2, Kind: client.Deferred, StoredBytes: 900}},
		Blocks:  []client.Block{textBlock(1, 0, "Reply already held.")},
	}}})
	tt := ui.NewTester(func() {
		Mount(ShellOptions{Model: store, Keys: defaultEditorKeys(), Initial: Route{Kind: RouteHome},
			Pages: Pages{Home: Screen{Ctx: keys.List, View: func(a *App, _ Route) { peekConversation(a, ref, nil) }}},
		})
	}, 800, 720)
	t.Cleanup(tt.Close)
	conversationTexts(t, tt, "1 entry not loaded", "last loaded agent text", "Reply already held.")
	if tt.HasText("No messages yet") {
		t.Fatal("preview inferred empty history")
	}
}
