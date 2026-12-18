package main

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The 390×800 mounted benchmark's answer is 1,600 characters, and a 1.4 MB
// result follows it. Check real viewport geometry, not virtualized overscan.
func TestPhoneDeferredBodyLoadAndRetry(t *testing.T) {
	const load, retry = "Load entry #59", "Retry entry #59"
	const marker = "fixture 58 "
	answer := marker + strings.Repeat("x", 1600-len(marker))
	p, peer, _ := enterCompactReader(t,
		fullReaderSlot(readerEntry(54, "Earlier reply "+strings.Repeat("x", 1550))),
		fullReaderSlot(`{"id":55,"conversationId":4,"kind":"pi.user","model":[{"content":"Latest prompt"}]}`),
		fullReaderSlot(readerEntry(56, "Working on it")), fullReaderSlot(readerEntry(57, "Almost there")),
		fullReaderSlot(readerEntry(58, answer)),
		deferredReaderSlot(59, 4, 1400030),
	)
	awaitPhone(t, p, func() bool { return p.HasText(marker) })
	answerInPhoneViewport(t, p, answer)
	phoneHistoryAbsent(t, p, "No messages yet.", "Loading entry")
	visible(t, p, "1.34 MiB")
	conversationInReader(t, p, load, 390, 776)

	tap(t, p, load)
	call := exactPhoneEntryLoad(t, p, peer, 59)
	visible(t, p, "Loading entry")
	phoneHistoryAbsent(t, p, load, retry)
	answerInPhoneViewport(t, p, answer)
	call.send <- `{"result":{"items":[]}}`
	awaitPhone(t, p, func() bool { _, ok := p.Find(retry); return ok })
	visible(t, p, "Couldn't load")
	phoneHistoryAbsent(t, p, "Loading entry", "No messages yet.")

	tap(t, p, retry)
	call = exactPhoneEntryLoad(t, p, peer, 59)
	visible(t, p, "Loading entry")
	phoneHistoryAbsent(t, p, "Couldn't load")
	const outputStart, outputEnd = "Long result begins.\n", "\nLong result ends."
	output := outputStart + strings.Repeat("x", 1400000) + outputEnd
	call.send <- readerHistory(readerResult(59, 4, "long", output))
	awaitPhone(t, p, func() bool { _, ok := p.Find("Tool: bash, Completed"); return ok })
	phoneHistoryAbsent(t, p, "Long result begins.", retry, "Loading entry")
	answerInPhoneViewport(t, p, answer)
	if len(peer.pages) != 0 {
		t.Fatal("loading one body started another history read")
	}

	tap(t, p, "Tool: bash, Completed")
	visible(t, p, "Long result begins.")
	phoneHistoryAbsent(t, p, "Long result ends.")
	conversationInReader(t, p, "Copy full output", 390, 776)
	tap(t, p, "Copy full output")
	if got := p.Clipboard(); got != output {
		t.Fatalf("clipboard did not retain the original output: %d bytes, want %d", len(got), len(output))
	}
}

func TestPhoneDeferredInheritedActivityRejoins(t *testing.T) {
	p, peer, _ := enterCompactReader(t,
		fullReaderSlot(`{"id":54,"conversationId":2,"kind":"pi.user","model":[{"content":"Inherited prompt"}]}`),
		deferredReaderSlot(55, 2, 8192),
		fullReaderSlot(readerResult(56, 2, "inherited", "Inherited output")),
		fullReaderSlot(readerToolCall(57, 2, "other", "grep", "Find something")),
		fullReaderSlot(readerEntry(58, "Fork answer")), deferredReaderSlot(59, 4, 4096),
	)
	awaitPhone(t, p, func() bool { return p.HasText("Fork answer") })
	conversationInReader(t, p, "Inherited prompt", 390, 776)
	tap(t, p, "Tool: grep, Result unknown")
	visible(t, p, "Find something", "Output not available in loaded history.")
	phoneHistoryAbsent(t, p, "No result yet", "No output recorded.")
	tap(t, p, "Tool: grep, Result unknown")

	tap(t, p, "Tool: bash, Completed")
	conversationInReader(t, p, "Inherited output", 390, 776)
	conversationInReader(t, p, "Load entry #55", 390, 776)
	tap(t, p, "Load entry #55")
	exactPhoneEntryLoad(t, p, peer, 55).send <- readerHistory(readerToolCall(55, 2, "inherited", "bash", "Inherited arguments"))
	awaitPhone(t, p, func() bool { return p.HasText("Inherited arguments") })
	conversationInReader(t, p, "Inherited output", 390, 776)
	phoneHistoryAbsent(t, p, "Load entry #55", "Loading entry")
	if got := strings.Count(strings.Join(p.Texts(), "\n"), "Inherited output"); got != 1 {
		t.Fatalf("activity output appeared %d times after rejoining call and result", got)
	}
}

func TestPhoneDeferredBodyPreservesPausedReader(t *testing.T) {
	p, peer, open := enterCompactReader(t,
		fullReaderSlot(`{"id":54,"conversationId":4,"kind":"pi.user","model":[{"content":"Prompt"}]}`),
		deferredReaderSlot(55, 2, 8192), fullReaderSlot(readerEntry(56, "Paused reader anchor")),
		fullReaderSlot(readerEntry(57, "Later reply "+strings.Repeat("words ", 100))),
		fullReaderSlot(readerEntry(58, "Newest reply "+strings.Repeat("words ", 280))),
	)
	awaitPhone(t, p, func() bool { return p.HasText("Newest reply") })
	for range 12 {
		if _, ok := conversationTextBox(p, "Load entry #55", 390, 776); ok {
			break
		}
		conversationSwipe(p, 390, 160, 640)
	}
	conversationInReader(t, p, "Load entry #55", 390, 776)
	visible(t, p, "Jump to latest")
	tap(t, p, "Load entry #55")
	// Move past the slot while the response is pending. A taller replacement
	// above the viewport must not move the unrelated visible reading stop.
	conversationSwipe(p, 390, 350, 165)
	if slot, ok := p.Find("Loading entry… #55"); ok && slot.Y+slot.H > target(t, p, "Conversation transcript").Y {
		t.Fatalf("pending slot still intersects the viewport: %v", slot)
	}
	before := conversationInReader(t, p, "Paused reader anchor", 390, 776)
	open.send <- readerTail("Still streaming")
	loaded := "Complete inherited reply — " + strings.Repeat("substantial text ", 32) + "with its last line intact."
	exactPhoneEntryLoad(t, p, peer, 55).send <- readerHistory(`{"id":55,"conversationId":2,"kind":"pi.assistant","model":[{"content":[{"type":"thinking","thinking":"not displayed"},{"type":"text","text":` + fmt.Sprintf("%q", loaded) + `}]}]}`)
	awaitPhone(t, p, func() bool { return p.HasText(loaded) })
	visible(t, p, "Jump to latest")
	after := conversationInReader(t, p, "Paused reader anchor", 390, 776)
	if math.Abs(float64(after.Y-before.Y)) > 1 {
		t.Fatalf("loading body jumped away from nearby reading stop: %v → %v", before, after)
	}
	tap(t, p, "Jump to latest")
	conversationInReader(t, p, "Still streaming", 390, 776)
	open.send <- readerTail("Still streaming, with more text")
	awaitPhone(t, p, func() bool { return p.HasText("with more text") })
	conversationInReader(t, p, "Still streaming, with more text", 390, 776)
}

// Ink changes must not remount the text row or disturb an open activity.
// Shape changes still need to add/remove rows and update live calls; committing
// must replace the tail, not leave a stale or duplicate copy in the viewport.
func TestPhoneLiveTailGrowthAndCommit(t *testing.T) {
	p, _, open := enterCompactReader(t,
		fullReaderSlot(readerToolCall(56, 4, "held", "bash", "Held arguments")),
		fullReaderSlot(readerResult(57, 4, "held", "Held output")),
		fullReaderSlot(readerEntry(58, "Previous answer")),
	)
	awaitPhone(t, p, func() bool { return p.HasExactText("Previous answer") })
	tap(t, p, "Tool: bash, Completed")
	const held, live = "Held output", "Tool: grep, Waiting"
	open.send <- `{"ops":[["s",["docs","pi.live","generation"],{"message":{"timestamp":100,"content":[{"type":"unknown"},{"type":"toolCall","id":"live","name":"grep","arguments":{"query":"Initial live arguments"}},{"type":"text","text":""}]}}]]}`
	awaitPhone(t, p, func() bool { _, ok := p.Find(live); return ok })
	phoneHistoryAbsent(t, p, "Initial live arguments")

	const first = "Partial reply"
	open.send <- `{"ops":[["s",["docs","pi.live","generation","message","content",2,"text"],"Partial reply"]]}`
	awaitPhone(t, p, func() bool { return p.HasExactText(first) })
	before := conversationInReader(t, p, first, 390, 776)
	made := p.Stats().Made
	const more = "Partial reply with more words"
	open.send <- `{"ops":[["s",["docs","pi.live","generation","message","content",2,"text"],"Partial reply with more words"],["s",["docs","pi.live","generation","message","timestamp"],101]]}`
	awaitPhone(t, p, func() bool { return p.HasExactText(more) })
	conversationInReader(t, p, more, 390, 776)
	conversationInReader(t, p, held, 390, 776)
	if got := p.Stats().Made - made; got != 0 {
		t.Errorf("updating existing live text mounted %d new nodes", got)
	}

	grown := more + strings.Repeat("\nAnother line of streamed text.", 10)
	open.send <- fmt.Sprintf(`{"ops":[["s",["docs","pi.live","generation","message","content",2,"text"],%q]]}`, grown)
	awaitPhone(t, p, func() bool { return p.HasExactText(grown) })
	if after := conversationInReader(t, p, grown, 390, 776); after.H <= before.H {
		t.Fatalf("streamed text did not grow in the viewport: %v → %v", before, after)
	}
	phoneHistoryAbsent(t, p, "Jump to latest")

	tap(t, p, live)
	visible(t, p, "Initial live arguments")
	open.send <- `{"ops":[["s",["docs","pi.live","generation","message","content",1,"arguments","query"],"Updated live arguments"],["s",["docs","pi.live","generation","message","content",2,"text"],""],["p",["docs","pi.live","generation","message","content"],3,0,[{"type":"text","text":"New tail block"}]]]}`
	awaitPhone(t, p, func() bool { return p.HasExactText("New tail block") })
	conversationInReader(t, p, "New tail block", 390, 776)
	conversationInReader(t, p, "Updated live arguments", 390, 776)
	phoneHistoryAbsent(t, p, more, "Initial live arguments")

	const committed = "Final committed reply"
	open.send <- fmt.Sprintf(`{"ops":[["p",["entries"],3,0,[%s,%s,%s]],["d",["docs","pi.live","generation"]]]}`,
		fullReaderSlot(readerToolCall(59, 4, "live", "grep", "Updated live arguments")),
		fullReaderSlot(readerResult(60, 4, "live", "Committed tool output")), fullReaderSlot(readerEntry(61, committed)))
	awaitPhone(t, p, func() bool { return p.HasExactText(committed) })
	conversationInReader(t, p, committed, 390, 776)
	conversationInReader(t, p, "Committed tool output", 390, 776)
	phoneHistoryAbsent(t, p, "New tail block", live)
}

func enterCompactReader(t *testing.T, slots ...string) (*ui.Tester, *recentReaderPeer, readerExchange) {
	t.Helper()
	p, peer, _ := mountReaderPeer(t, 390, 800, true)
	peer.entered.Store(true)
	tap(t, p, "Conversation reader #4")
	open := readerCall(t, p, peer.opens)
	if view, limit := string(open.body["entryView"]), string(open.body["initialEntryLimit"]); view != `"compact"` || limit != "6" {
		t.Fatalf("expected compact first frame with six positions: %v", open.body)
	}
	open.send <- readerWindow(0, "["+strings.Join(slots, ",")+"]")
	return p, peer, open
}

func exactPhoneEntryLoad(t *testing.T, p *ui.Tester, peer *recentReaderPeer, id int) readerExchange {
	t.Helper()
	load := readerCall(t, p, peer.pages)
	if want := fmt.Sprint(id); len(load.body) != 4 || string(load.body["project"]) != `"reader"` || string(load.body["conversation"]) != "4" ||
		string(load.body["minEntryId"]) != want || string(load.body["maxEntryId"]) != want {
		t.Fatalf("expected ordinary history for just entry %d in reader #4, got %s", id, load.body)
	}
	return load
}

func answerInPhoneViewport(t *testing.T, p *ui.Tester, complete string) {
	t.Helper()
	answer := target(t, p, complete)
	reader := target(t, p, "Conversation transcript")
	if answer.Y+answer.H <= reader.Y || answer.Y >= reader.Y+reader.H || answer.W <= 0 {
		t.Fatalf("complete answer %v is outside the reader viewport %v", answer, reader)
	}
}

func deferredReaderSlot(id, origin, size int) string {
	return fmt.Sprintf(`{"type":"deferred","id":%d,"conversationId":%d,"storedBytes":%d}`, id, origin, size)
}

func fullReaderSlot(entry string) string { return `{"type":"full","entry":` + entry + `}` }

func readerHistory(entry string) string { return `{"result":{"items":[` + entry + `]}}` }

func readerToolCall(id, origin int, call, tool, args string) string {
	return fmt.Sprintf(`{"id":%d,"conversationId":%d,"kind":"pi.assistant","model":[{"content":[{"type":"toolCall","id":%q,"name":%q,"arguments":{"command":%q}}]}]}`, id, origin, call, tool, args)
}

func readerResult(id, origin int, call, output string) string {
	return fmt.Sprintf(`{"id":%d,"conversationId":%d,"kind":"pi.tool-result","model":[{"toolCallId":%q,"toolName":"bash","content":[{"type":"text","text":%q}]}]}`, id, origin, call, output)
}
