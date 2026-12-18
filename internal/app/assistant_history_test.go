package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

// Failures: History appears on welcome or steals Q from an editor/project;
// replies, queue, or chrome look like prompts; UTC/missing timestamps are
// guessed; a live update retargets a selected prompt; the covered reader or
// composer still receives keys, pointer or accessibility; Escape/Close moves
// a paused viewport or loses the draft; G/Back stops working; opening or moving
// in the index fetches older pages, or pending/error/gap reads look complete.
var assistantHistoryNow = time.Date(2026, time.December, 16, 0, 30, 0, 0, time.FixedZone("test local", -8*60*60))

func assistantHistoryEntry(id int, kind, text string, at time.Time) string {
	timestamp := ""
	if !at.IsZero() {
		timestamp = fmt.Sprintf(`,"timestamp":%d`, at.UnixMilli())
	}
	return fmt.Sprintf(`{"id":%d,"conversationId":812,"kind":%q,"model":[{"content":[{"type":"text","text":%q}]%s}]}`, id, kind, text, timestamp)
}

func assistantFullSlots(entries ...string) string {
	slots := make([]string, 0, len(entries))
	for _, entry := range entries {
		slots = append(slots, `{"type":"full","entry":`+entry+`}`)
	}
	return strings.Join(slots, ",")
}

func assistantHistoryFrame(entries ...string) string {
	return fmt.Sprintf(`{"ops":[["s",["entries"],[%s]]]}`, assistantFullSlots(entries...))
}

func assistantCompactPage(next string, entries ...string) string {
	return fmt.Sprintf(`{"result":{"items":[%s],"next":%q}}`, assistantFullSlots(entries...), next)
}

func (m *assistantTest) historyRequest(t *testing.T, want historyReaderRequest) chan<- string {
	t.Helper()
	var call historyReaderCall
	m.await(t, func() bool {
		select {
		case call = <-m.history:
			return true
		default:
			return false
		}
	})
	want.Conversation = int(assistantTestRef.ID)
	if call.historyReaderRequest != want {
		t.Fatalf("assistant history request = %+v, want %+v", call.historyReaderRequest, want)
	}
	return call.reply
}

func TestAssistantHistoryNativeIndex(t *testing.T) {
	m := mountAssistantTest(t, true)
	m.frozenAt = assistantHistoryNow
	m.await(t, func() bool { return m.HasText("What’s on your mind?") })
	if _, ok := m.AccessByRole(ui.RoleButton, "History"); ok {
		t.Fatal("welcome offered History")
	}
	const repeat = "Actually, do this instead."
	m.frames <- assistantHistoryFrame(
		assistantHistoryEntry(81, "pi.user", "Prompt with no date", time.Time{}),
		assistantHistoryEntry(82, "pi.user", "Monday's question", assistantHistoryNow.Add(-40*time.Hour)),
		assistantHistoryEntry(83, "pi.user", "Before local midnight", assistantHistoryNow.Add(-time.Hour)),
		assistantHistoryEntry(84, "pi.user", "A first prompt today", assistantHistoryNow.Add(-10*time.Minute)),
		assistantHistoryEntry(85, "pi.user", repeat, assistantHistoryNow),
		assistantHistoryEntry(86, "pi.compaction", "Compaction is not an input", assistantHistoryNow),
		assistantHistoryEntry(87, "pi.assistant", "Reply from Tau", assistantHistoryNow))
	m.frames <- `{"ops":[["s",["docs","pi.inbox"],{"items":[{"id":44,"mode":"followUp","content":"Queued but not yet an input"}]}]]}`
	m.await(t, func() bool { return m.HasText("Reply from Tau") && m.HasText("Queued but not yet an input") })
	m.Type("Draft Q")
	m.Key(ui.Shift, ui.KeyQ)
	m.Key(0, ui.KeyEscape)
	m.Key(ui.Shift, ui.KeyQ) // still in the composer's Normal mode
	if m.HasText("Your messages") || m.draft(t) != "Draft Q" {
		t.Fatal("Q stole keys from the composer or changed the draft")
	}
	m.Key(0, ui.KeyEscape)
	m.Key(ui.Shift, ui.KeyV)
	m.Key(ui.Shift, ui.KeyQ)
	if m.HasText("Your messages") {
		t.Fatal("Q opened History in Visual")
	}
	m.Key(0, ui.KeyEscape)
	m.Key(ui.Shift, ui.KeyQ)
	if _, ok := m.AccessByRole(ui.RoleHeading, "Your messages"); !ok {
		t.Fatalf("Q did not open the accessible index: %s", m.Texts())
	}
	for _, node := range m.AccessAll() {
		if (node.Role == ui.RoleListItem || node.Role == ui.RoleHeading) && node.Selectable {
			t.Errorf("passive History row %q is exposed as a second action", node.Name)
		}
	}
	if node, ok := m.AccessByRole(ui.RoleButton, repeat); !ok || node.Description != "Current selection" {
		t.Fatalf("the selected prompt is not exposed as a jump button: %+v", node)
	}
	var y float32
	for _, label := range []string{"Today", repeat, "A first prompt today", "Yesterday", "Before local midnight", "Mon, Dec 14", "Monday's question", "Date unknown", "Prompt with no date"} {
		b := assistantBounds(t, m.Tester, label)
		if b.Y <= y {
			t.Fatalf("wrong day grouping or order at %q: %v (%v)", label, b, y)
		}
		y = b.Y
	}
	for _, label := range []string{"Reply from Tau", "Compaction is not an input", "Queued but not yet an input"} {
		if m.HasText(label) {
			t.Errorf("non-input leaked into History: %q", label)
		}
	}
	if _, ok := m.AccessByRole(ui.RoleTextField, "Message tau"); ok {
		t.Fatal("the hidden composer is exposed to assistive technology")
	}
	m.Key(0, ui.KeyDown) // A first prompt today
	m.frames <- assistantHistoryFrame(assistantHistoryEntry(88, "pi.user", repeat, assistantHistoryNow.Add(time.Minute)))
	m.await(t, func() bool { return workspaceTextCount(m.Tester, repeat) == 2 })
	m.Key(0, ui.KeyUp) // the original repeat, not the new one
	m.Key(0, ui.KeyEnter)
	if got := m.app.Target(StageRegion); got.Conv != assistantTestRef || got.Entry != 85 || m.HasText("Your messages") {
		t.Fatalf("keyboard jump lost the stable ID after a peer input: %+v\n%s", got, m.Texts())
	}
	m.click(t, "History")
	m.click(t, "Monday's question")
	if got := m.app.Target(StageRegion); got.Conv != assistantTestRef || got.Entry != 82 || len(pageScrollPaint(t, m.Tester, []string{"Monday's question"})) != 1 || m.closed.Load() != 0 {
		t.Fatalf("pointer jump did not reveal the exchange in the same live reader: %+v", got)
	}
}

func TestAssistantHistoryRestoresPassageAndDraft(t *testing.T) {
	m := mountAssistantTest(t, true)
	m.await(t, func() bool { return m.HasText("What’s on your mind?") })
	m.app.Show(Route{Kind: RouteHome})
	m.await(t, func() bool { return m.closed.Load() == 1 && m.HasText("Home") })
	coveragePress(t, m.Tester, "<leader>oa")
	var lines []string
	for i := range 56 {
		lines = append(lines, fmt.Sprintf("A sentence to pause over (%02d).", i))
	}
	m.frames <- assistantHistoryFrame(
		assistantHistoryEntry(81, "pi.user", "A long answer please", assistantHistoryNow),
		assistantHistoryEntry(82, "pi.assistant", strings.Join(lines, "\n\n")+"\n\nOriginal latest reply", assistantHistoryNow))
	m.await(t, func() bool { return m.HasText("Original latest reply") })
	m.Type("Unsent draft")
	m.Scroll(pageScrollViewport(t, m.Tester).Center(), 0, -623)
	before := pageScrollPaint(t, m.Tester, lines)
	if len(before) == 0 || len(pageScrollPaint(t, m.Tester, []string{"Original latest reply"})) != 0 {
		t.Fatalf("test did not pause in the middle of the reply: %+v", before)
	}
	m.click(t, "History") // explicit pointer action while editing
	for _, key := range []ui.Key{ui.KeyI, ui.KeySlash, ui.KeyV} {
		m.Key(0, key)
	}
	m.Key(ui.Shift, ui.KeyG)
	if active, _ := m.TextInputActive(); active || m.HasText("Search conversation") || m.HasText("Follow latest") {
		t.Fatalf("hidden reader or editor took keys: %s", m.Texts())
	}
	if _, ok := m.AccessByRole(ui.RoleList, "Conversation transcript"); ok {
		t.Fatal("hidden transcript was still accessible")
	}
	m.frames <- assistantHistoryFrame(assistantHistoryEntry(83, "pi.user", "New request from peer", assistantHistoryNow),
		assistantHistoryEntry(84, "pi.assistant", "New reply while History is open", assistantHistoryNow))
	m.await(t, func() bool { return m.HasText("New request from peer") })
	m.Key(0, ui.KeyEscape)
	if got := pageScrollPaint(t, m.Tester, lines); !slices.Equal(got, before) {
		t.Fatalf("Escape changed the wheel-scrolled passage: %v → %v", before, got)
	}
	m.click(t, "History")
	m.click(t, "Close history")
	if got := pageScrollPaint(t, m.Tester, lines); !slices.Equal(got, before) || m.draft(t) != "Unsent draft" {
		t.Fatalf("Close changed the passage or draft: %v → %v; %q", before, got, m.draft(t))
	}
	m.Key(ui.Shift, ui.KeyG)
	if len(pageScrollPaint(t, m.Tester, []string{"New reply while History is open"})) != 1 {
		t.Fatal("G did not return to the live end")
	}
	m.frames <- assistantHistoryFrame(assistantHistoryEntry(85, "pi.assistant", "One more peer reply", assistantHistoryNow))
	m.await(t, func() bool { return len(pageScrollPaint(t, m.Tester, []string{"One more peer reply"})) == 1 })
	m.click(t, "History")
	m.click(t, "Back")
	m.await(t, func() bool { return m.closed.Load() == 2 && m.HasText("Home") })
	coveragePress(t, m.Tester, "<leader>oa")
	m.await(t, func() bool { return m.HasText("One more peer reply") })
	if m.HasText("Your messages") || m.draft(t) != "Unsent draft" {
		t.Fatal("Back/re-entry restored the index instead of the live reader, or lost the draft")
	}
}

const assistantHistoryDeferredNotice = "Only loaded messages are shown. Use Load (Enter) in the chat."

// Failures: an unknown slot looks like a complete empty index or a prompt;
// History hides how to load it, requests it on its own, or keeps reporting
// partial results after an explicit load makes the actual prompt jumpable.
func TestAssistantHistoryDeferredEntry(t *testing.T) {
	const reply = "The small reply for the large note."
	const question = "Can you summarize the large note?"
	m := mountAssistantTestWithHistory(t, true, 0,
		`{"id":2,"conversationId":812,"kind":"pi.system"}`,
		assistantHistoryEntry(3, "pi.assistant", reply, assistantHistoryNow))
	m.Resize(720, 600)
	m.await(t, func() bool { return m.HasText(reply) })
	m.click(t, "History")
	conversationTexts(t, m.Tester, "No user messages yet")
	m.Key(0, ui.KeyEscape)

	m.frames <- `{"ops":[["p",["entries"],0,0,[{"type":"deferred","id":1,"conversationId":812,"storedBytes":71547}]]]}`
	m.await(t, func() bool { return m.HasText("Entry not loaded") })
	m.click(t, "History")
	if m.HasText("No user messages yet") {
		t.Errorf("History claimed a complete empty index with an unknown entry: %s", m.Texts())
	}
	conversationTexts(t, m.Tester, assistantHistoryDeferredNotice)
	if _, ok := m.AccessByRole(ui.RoleStatus, assistantHistoryDeferredNotice); !ok {
		t.Error("the partial index notice is not accessible as a status")
	}
	for _, label := range []string{"Load (Enter)", "Message without text", "Entry not loaded", reply, "System · tools changed"} {
		if _, ok := m.AccessByRole(ui.RoleButton, label); ok {
			t.Errorf("History exposed a non-prompt action: %q", label)
		}
	}
	m.Key(0, ui.KeyDown)
	m.Key(0, ui.KeyEnter)
	if !m.HasText("Your messages") || len(m.history) != 0 {
		t.Fatal("History treated the unknown entry as a jump or requested it automatically")
	}
	m.Key(0, ui.KeyEscape)
	m.click(t, "Load (Enter)")
	m.historyRequest(t, historyReaderRequest{Min: 1, Max: 1}) <- historyReaderPage("", assistantHistoryEntry(1, "pi.user", question, assistantHistoryNow))
	m.await(t, func() bool { return m.HasText(question) })
	m.click(t, "History")
	if m.HasText(assistantHistoryDeferredNotice) {
		t.Fatal("History still reports a partial index after the last deferred entry loaded")
	}
	m.Key(0, ui.KeyEnter)
	if got := m.app.Target(StageRegion); got.Conv != assistantTestRef || got.Entry != 1 || !m.HasText(question) || m.HasText("Your messages") {
		t.Fatalf("History did not jump to the loaded question: %+v\n%s", got, m.Texts())
	}
}

// A mixed index still needs the load hint without hiding page progress,
// a refused page and its Retry action, or a reconnect gap.
func TestAssistantHistoryPaging(t *testing.T) {
	// The six inline positions contain no prompt, so the bounded continuation
	// starts at the actual omitted position before the user opens History.
	var recent []string
	for id := 93; id <= 98; id++ {
		recent = append(recent, assistantHistoryEntry(id, "pi.assistant", fmt.Sprintf("Inline reply %d", id), assistantHistoryNow))
	}
	m := mountAssistantTestWithHistory(t, true, 92, recent...)
	m.frozenAt = assistantHistoryNow
	first := m.historyRequest(t, historyReaderRequest{EntryView: "compact", Max: 92, Order: "descending", Limit: 6})
	m.click(t, "History")
	conversationTexts(t, m.Tester, "Your messages", "Loading conversation history")
	if m.HasText("No messages") || m.HasText("Earlier messages") {
		t.Fatal("pending compact history presented as empty or triggered another read")
	}
	first <- fmt.Sprintf(`{"result":{"items":[%s,{"type":"deferred","id":90,"conversationId":812,"storedBytes":71547}],"next":"older"}}`,
		assistantFullSlots(assistantHistoryEntry(92, "pi.assistant", "Held reply", assistantHistoryNow),
			assistantHistoryEntry(91, "pi.user", "Held question", assistantHistoryNow)))
	m.await(t, func() bool { return m.HasText("Held question") && m.HasText("Earlier messages") })
	conversationTexts(t, m.Tester, assistantHistoryDeferredNotice)
	m.Key(0, ui.KeyDown)
	if c := conversationIn(m.store.Peek().Open, assistantTestRef); c.OlderPending || len(m.history) != 0 {
		t.Fatal("opening or moving in History paged without an explicit request")
	}
	m.click(t, "Earlier messages")
	olderReq := historyReaderRequest{EntryView: "compact", Max: 92, Cursor: "older", Order: "descending", Limit: 100}
	older := m.historyRequest(t, olderReq)
	conversationTexts(t, m.Tester, "Held question", "Loading conversation history", assistantHistoryDeferredNotice)
	older <- `{"refused":{"code":"temporary","message":"Server could not read the log"}}`
	m.await(t, func() bool { return m.HasText("Retry history") })
	conversationTexts(t, m.Tester, "Held question", "Server could not read the log", assistantHistoryDeferredNotice)
	m.click(t, "Retry history")
	retry := m.historyRequest(t, olderReq)
	retry <- assistantCompactPage("", assistantHistoryEntry(91, "pi.user", "Held question", assistantHistoryNow),
		assistantHistoryEntry(82, "pi.user", "An earlier question", assistantHistoryNow.Add(-25*time.Hour)))
	m.await(t, func() bool { return m.HasText("An earlier question") })
	if workspaceTextCount(m.Tester, "Held question") != 1 || m.HasText("Earlier messages") || m.HasText("Retry history") {
		t.Fatalf("merged history was duplicated or still pageable: %s", m.Texts())
	}
	m.store.Update(func(state *client.Model) {
		state.Open = slices.Clone(state.Open)
		state.Open[0].Gap = client.Gap{After: 82, Before: 91, Pending: true}
	})
	m.Frame()
	conversationTexts(t, m.Tester, "Fetching entries missed while away", "Held question", "An earlier question", assistantHistoryDeferredNotice)
	m.click(t, "An earlier question")
	if got := m.app.Target(StageRegion).Entry; got != 82 {
		t.Fatalf("cannot land on a held input across a gap: selected %d", got)
	}
}

func TestProjectReaderQDoesNotOpenAssistantHistory(t *testing.T) {
	m := mountHistoryReader(t, 0, `{}`)
	m.await(t, func() bool { return m.HasText("No messages yet") })
	before := m.app.here()
	m.Key(ui.Shift, ui.KeyQ)
	if m.HasText("Your messages") || m.HasText("History") || m.app.here() != before {
		t.Fatal("Q opened History in an ordinary conversation")
	}
}

func TestAssistantHistoryNativeEvidence(t *testing.T) {
	if *nativeEvidence == "" {
		t.Skip("capture only with -visual-out")
	}
	if err := validateNativeOutput(); err != nil {
		t.Fatal(err)
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	m := mountAssistantTest(t, true)
	m.frozenAt = assistantHistoryNow
	m.await(t, func() bool { return m.HasText("What’s on your mind?") })
	m.frames <- assistantHistoryFrame(
		assistantHistoryEntry(1, "pi.user", "What’s the best way to keep basil fresh?", assistantHistoryNow.Add(-41*time.Hour)),
		assistantHistoryEntry(2, "pi.user", "What did we decide about release notes?", assistantHistoryNow.Add(-40*time.Hour)),
		assistantHistoryEntry(3, "pi.user", "Why do good ideas come to me on walks?", assistantHistoryNow.Add(-3*time.Hour)),
		assistantHistoryEntry(4, "pi.user", "Help me write a short thank-you to Lara.", assistantHistoryNow.Add(-2*time.Hour)),
		assistantHistoryEntry(5, "pi.user", "I have ten minutes before my train. What needs me?", assistantHistoryNow.Add(-time.Minute)),
		assistantHistoryEntry(6, "pi.user", "Put both in my train note, in that order.", assistantHistoryNow),
		assistantHistoryEntry(7, "pi.assistant", "I added both under On the train, with the export review first.", assistantHistoryNow))
	m.await(t, func() bool { return m.HasText("I added both under On the train") })
	m.click(t, "History")
	m.Resize(800, 600)
	m.app.SetVariant("tau-paper")
	m.Frame()
	conversationTexts(t, m.Tester, "Your messages", "Yesterday", "Mon, Dec 14", "Close history")
	assistantEvidence(t, "history-paper-800", m.Tester)
	m.Resize(1280, 800)
	m.app.SetVariant("tau-ink")
	m.Frame()
	assistantEvidence(t, "history-ink-1280", m.Tester)
}
