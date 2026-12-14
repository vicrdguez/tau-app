//go:build e2e

package e2e

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"tau/internal/client"
)

func TestLiveClientCompactWindow(t *testing.T) {
	s := newServer(t)
	peer := dial(t, s, s.URL, "compact-writer")
	ready := func(m *client.Model) bool { return m.InboxLive() && m.WriteReady() }
	peer.until("compact setup has write authority", ready)
	const project = "compact-window"
	const oldest = "The prompt reserved for Older."
	const previous = "The newest answer before the compact open."
	// Bigger than the host's 65,536-byte body budget, but small enough for
	// a normal v1 input. Script short answers so only the inputs are large.
	oversized := strings.Repeat("oversized input ", 4500)
	peer.write(client.Bind{Project: project, Workdir: s.Home})
	ref := peer.write(client.Start{Project: project, Model: fauxModel, Text: oldest}).Started
	peer.Show(client.Stage, ref)
	peer.until("host commits the oldest reply", replied(ref, "echo: "+oldest))
	seedLargeInput := func(answer string) client.EntryID {
		s.Script(t, answer)
		peer.write(client.InputWrite{Conv: ref, Text: oversized})
		peer.until("host commits the short reply to a large input", replied(ref, answer))
		entries := conversation(&peer.model, ref).Entries
		if len(entries) < 2 {
			t.Fatal("large-input turn did not yield an input and an answer position")
		}
		return entries[len(entries)-2].ID
	}
	olderLarge := seedLargeInput("A short reply in older history.")
	for _, text := range []string{"An earlier prompt.", "Another earlier prompt."} {
		peer.write(client.InputWrite{Conv: ref, Text: text})
		peer.until("host commits a distinct seeded reply", replied(ref, "echo: "+text))
	}
	inlineLarge := seedLargeInput(previous)
	seeded := conversation(&peer.model, ref)
	const pageSize = 6
	if len(seeded.Entries) <= pageSize {
		t.Fatalf("need more than %d committed entries before open, got %d", pageSize, len(seeded.Entries))
	}
	previousID := agentTextID(seeded, previous)
	recent := seeded.Entries[len(seeded.Entries)-pageSize:]
	firstBefore := seeded.Entries[len(seeded.Entries)-pageSize-1].ID

	wire := observe(t, s.URL)
	wire.mu.Lock()
	wire.compactRef = ref
	wire.mu.Unlock()
	reader := dial(t, s, wire.URL, "compact-reader")
	reader.until("compact reader pairs and reaches live inbox", ready)
	reader.Show(client.Stage, ref)
	reader.until("cold open becomes live with history held at the relay", func(m *client.Model) bool {
		return conversation(m, ref).StreamLive
	})
	first, calls := wire.compactTrace()
	view, cold := assertColdOpen(t, ref, calls)
	initial := conversation(&reader.model, ref)
	if initial.Live.State != client.Idle || initial.OlderDone || initial.Gap.Pending {
		t.Fatalf("cold open did not expose idle state with older entries still available: live=%+v, older done=%v, gap=%+v",
			initial.Live, initial.OlderDone, initial.Gap)
	}
	var inline []client.Entry
	wantFirst := observedWindow{before: previousID}
	if view == compactView {
		inline = recent
		wantFirst = observedWindow{before: firstBefore, entries: pageSize}
		if initial.OlderPending || len(calls) != cold || agentTextID(initial, previous) != previousID {
			t.Fatalf("compact first frame did not show the inline answer without a history request: calls=%+v, older pending=%v", calls, initial.OlderPending)
		}
		assertDeferredInput(t, initial, inlineLarge, len(oversized))
		// A readable prompt is already in the six positions. Only explicit
		// Older should ask for history; hold that read while new turns arrive.
		reader.Older(ref)
	} else if !initial.OlderPending {
		t.Fatal("legacy live-only open did not start bounded history")
	}
	if first != wantFirst || !slices.Equal(initial.Entries, inline) {
		t.Fatalf("first window = %+v, entries=%+v; want %+v, entries=%+v", first, initial.Entries, wantFirst, inline)
	}
	t.Logf("cold open: %d attempt(s), entryView=%s, first frame has %d positions and before=%d (blank entryView means omitted)",
		cold, view, first.entries, first.before)
	firstRead := observedCall{name: "history", Project: ref.Project, Conversation: ref.ID, Order: "descending", Max: first.before, EntryView: view, Limit: 100}
	if view == "" {
		firstRead.Limit = pageSize // legacy live-only open needs one automatic page
	}
	if held := wire.waitHeldHistory(t); held != firstRead {
		t.Fatalf("held descending request = %+v, want %+v", held, firstRead)
	}

	// This turn didn't exist when the reader received its first SSE frame. It
	// must reach the reader through that live stream, with history still held.
	const later = "A prompt sent after the compact stream is live."
	const newest = "echo: " + later
	peer.write(client.InputWrite{Conv: ref, Text: later})
	peer.until("host commits the post-open reply", replied(ref, newest))
	committed := conversation(&peer.model, ref)
	latest := agentTextID(committed, newest)
	if len(committed.Entries) <= len(seeded.Entries) || latest <= previousID {
		t.Fatalf("peer did not append a reply after entry %d: newest=%d, entries=%d", previousID, latest, len(committed.Entries))
	}
	reader.until("post-open reply arrives before any history is released", replied(ref, newest))
	laterEntries := committed.Entries[len(seeded.Entries):]
	if c := conversation(&reader.model, ref); !c.OlderPending || c.Gap.Pending || !slices.Equal(c.Entries, append(slices.Clone(inline), laterEntries...)) {
		t.Fatalf("stream did not append only the newer commits while history was held: entries=%+v, older pending=%v, gap=%+v", c.Entries, c.OlderPending, c.Gap)
	}

	wire.allowHistory()
	reader.until("first descending page finishes", func(m *client.Model) bool { return !conversation(m, ref).OlderPending })
	_, calls = wire.compactTrace()
	if len(calls) != cold+1 || calls[cold] != firstRead {
		t.Fatalf("first descending read did not use the original before: calls=%+v, want one history call %+v", calls, firstRead)
	}
	if view == "" {
		c := conversation(&reader.model, ref)
		if !slices.Equal(c.Entries, append(slices.Clone(recent), laterEntries...)) || c.OlderDone || c.Gap.Pending ||
			agentTextID(c, previous) != previousID || agentTextID(c, newest) != latest || agentTextID(c, "echo: "+oldest) != 0 {
			t.Fatalf("legacy history did not merge exactly the six pre-open entries and stop at a prompt: entries=%+v, older done=%v, gap=%+v", c.Entries, c.OlderDone, c.Gap)
		}
		reader.Older(ref)
		reader.until("explicit Older reaches the start", func(m *client.Model) bool { return conversation(m, ref).OlderDone })
		_, calls = wire.compactTrace()
		if len(calls) != cold+2 || calls[cold+1].Cursor == "" {
			t.Fatalf("legacy Older did not continue descending history with a cursor: %+v", calls)
		}
		wantOlder := firstRead
		wantOlder.Limit, wantOlder.Cursor = 100, calls[cold+1].Cursor
		if calls[cold+1] != wantOlder {
			t.Fatalf("legacy Older request = %+v, want %+v", calls[cold+1], wantOlder)
		}
	}
	c := conversation(&reader.model, ref)
	if !c.OlderDone || c.Gap.Pending || !slices.Equal(c.Entries, committed.Entries) ||
		agentTextID(c, "echo: "+oldest) == 0 || agentTextID(c, previous) != previousID || agentTextID(c, newest) != latest {
		t.Fatalf("Older did not restore the oldest reply while retaining the newest: entries=%+v, older done=%v, gap=%+v", c.Entries, c.OlderDone, c.Gap)
	}
	if view == compactView {
		assertDeferredInput(t, c, olderLarge, len(oversized))
		assertDeferredInput(t, c, inlineLarge, len(oversized))
	}
	beforeResume := len(calls)

	reader.Show(client.Stage, client.ConvRef{})
	reader.Show(client.Stage, ref)
	reader.until("retained conversation reopens live at the newest reply", replied(ref, newest))
	reopened := conversation(&reader.model, ref)
	if !slices.Equal(reopened.Entries, c.Entries) || !slices.Equal(reopened.Blocks, c.Blocks) || reopened.Gap.Pending || reopened.OlderPending {
		t.Fatal("reopening lost or replaced retained history")
	}
	_, calls = wire.compactTrace()
	resume := observedCall{name: "open", Project: ref.Project, Conversation: ref.ID,
		After: jsonToken(strconv.FormatUint(uint64(latest), 10)), EntryView: view}
	if len(calls) != beforeResume+1 || calls[beforeResume] != resume {
		t.Fatalf("reopening did not resume from real entry %d without rereading history: %+v, want final call %+v", latest, calls, resume)
	}
	wire.assertNoActionAfter(t, 0, "open")
	t.Logf("live through %d while history was held; descending history at first before=%d restored the oldest reply; reopened after=%s without rereading history", latest, first.before, resume.After)
}

func assertDeferredInput(t *testing.T, c client.Conv, id client.EntryID, size int) {
	t.Helper()
	i := slices.IndexFunc(c.Entries, func(e client.Entry) bool { return e.ID == id })
	if i < 0 || c.Entries[i].Kind != client.Deferred || c.Entries[i].Conv != c.Ref || c.Entries[i].StoredBytes < uint64(size) {
		t.Fatalf("entry %d did not retain a deferred slot with its origin and size: entries=%+v", id, c.Entries)
	}
	if slices.ContainsFunc(c.Blocks, func(b client.Block) bool { return b.Entry == id && b.Kind == client.TextBlock }) {
		t.Fatalf("deferred entry %d displayed body content", id)
	}
}

// Keep only the host frame's boundary and count, not its transcript or docs.
type observedWindow struct {
	before  client.EntryID
	entries int
}

func firstWindow(data []byte) observedWindow {
	var frame struct{ Ops [][]json.RawMessage }
	var doc struct {
		Before  client.EntryID
		Entries []json.RawMessage
	}
	if json.Unmarshal(data, &frame) != nil || len(frame.Ops) != 1 || len(frame.Ops[0]) != 2 || string(frame.Ops[0][0]) != `"r"` ||
		json.Unmarshal(frame.Ops[0][1], &doc) != nil || doc.Entries == nil {
		return observedWindow{entries: -1}
	}
	return observedWindow{before: doc.Before, entries: len(doc.Entries)}
}

func (o *observer) compactTrace() (observedWindow, []observedCall) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var calls []observedCall
	for _, c := range o.calls {
		if c.Project == o.compactRef.Project && c.Conversation == o.compactRef.ID && (c.name == "open" || c.name == "history") {
			calls = append(calls, c)
		}
	}
	return o.compactFirst, calls
}
