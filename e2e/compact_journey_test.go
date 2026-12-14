//go:build e2e

package e2e

import (
	"encoding/json"
	"slices"
	"strconv"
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
	const previous = "The newest prompt before the compact open."
	peer.write(client.Bind{Project: project, Workdir: s.Home})
	ref := peer.write(client.Start{Project: project, Model: fauxModel, Text: oldest}).Started
	peer.Show(client.Stage, ref)
	peer.until("host commits the oldest reply", replied(ref, "echo: "+oldest))
	for _, text := range []string{"An earlier prompt.", "Another earlier prompt.", previous} {
		peer.write(client.InputWrite{Conv: ref, Text: text})
		peer.until("host commits a distinct seeded reply", replied(ref, "echo: "+text))
	}
	seeded := conversation(&peer.model, ref)
	const pageSize = 6
	if len(seeded.Entries) <= pageSize {
		t.Fatalf("need more than %d committed entries before open, got %d", pageSize, len(seeded.Entries))
	}
	before := agentTextID(seeded, "echo: "+previous)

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
	initial := conversation(&reader.model, ref)
	if initial.Live.State != client.Idle || len(initial.Entries) != 0 || !initial.OlderPending || initial.Gap.Pending {
		t.Fatalf("cold open did not expose idle state without history: live=%+v, entries=%d, older pending=%v, gap=%+v",
			initial.Live, len(initial.Entries), initial.OlderPending, initial.Gap)
	}

	// This turn didn't exist when the reader received its first SSE frame. It
	// must reach the reader through that live stream, with history still held.
	const later = "A prompt sent after the compact stream is live."
	const newest = "echo: " + later
	peer.write(client.InputWrite{Conv: ref, Text: later})
	peer.until("host commits the post-open reply", replied(ref, newest))
	committed := conversation(&peer.model, ref)
	latest := agentTextID(committed, newest)
	if len(committed.Entries) <= len(seeded.Entries) || latest <= before {
		t.Fatalf("peer did not append a reply after entry %d: newest=%d, entries=%d", before, latest, len(committed.Entries))
	}
	reader.until("post-open reply arrives before any history is released", replied(ref, newest))
	laterEntries := committed.Entries[len(seeded.Entries):]
	if c := conversation(&reader.model, ref); !c.OlderPending || !slices.Equal(c.Entries, laterEntries) {
		t.Fatalf("stream did not deliver only the newer commits while history was held: entries=%+v, older pending=%v", c.Entries, c.OlderPending)
	}

	wire.allowHistory()
	reader.until("the first page ends automatic paging at a prompt", func(m *client.Model) bool {
		return !conversation(m, ref).OlderPending
	})
	c := conversation(&reader.model, ref)
	wantRecent := append(slices.Clone(seeded.Entries[len(seeded.Entries)-pageSize:]), laterEntries...)
	if !slices.Equal(c.Entries, wantRecent) || c.OlderDone || c.Gap.Pending ||
		agentTextID(c, "echo: "+previous) != before || agentTextID(c, newest) != latest || agentTextID(c, "echo: "+oldest) != 0 {
		t.Fatalf("recent history did not merge exactly the six pre-open entries: entries=%+v, older done=%v, gap=%+v", c.Entries, c.OlderDone, c.Gap)
	}
	first, calls := wire.compactTrace()
	wantFirst := observedWindow{before: before, entries: 0}
	if first != wantFirst {
		t.Fatalf("first compact SSE window = %+v, want %+v", first, wantFirst)
	}
	wantCalls := []observedCall{
		{name: "open", Project: ref.Project, Conversation: ref.ID, InitialEntryLimit: "0"},
		{name: "history", Project: ref.Project, Conversation: ref.ID, Order: "descending", Max: first.before, Limit: pageSize},
	}
	if !slices.Equal(calls, wantCalls) {
		t.Errorf("requests before explicit Older = %+v, want %+v", calls, wantCalls)
	}

	reader.Older(ref)
	reader.until("explicit Older reaches the start", func(m *client.Model) bool { return conversation(m, ref).OlderDone })
	c = conversation(&reader.model, ref)
	if !slices.Equal(c.Entries, committed.Entries) || agentTextID(c, "echo: "+oldest) == 0 || agentTextID(c, newest) != latest {
		t.Fatalf("Older did not restore the oldest reply while retaining the newest: entries=%+v", c.Entries)
	}
	_, calls = wire.compactTrace()
	if len(calls) != 3 || calls[2].name != "history" || calls[2].Order != "descending" ||
		calls[2].Cursor == "" || calls[2].Max != first.before {
		t.Fatalf("explicit Older did not continue descending history with a cursor and the original max=%d: %+v", first.before, calls)
	}

	reader.Show(client.Stage, client.ConvRef{})
	reader.Show(client.Stage, ref)
	reader.until("retained conversation reopens live at the newest reply", replied(ref, newest))
	reopened := conversation(&reader.model, ref)
	if !slices.Equal(reopened.Entries, c.Entries) || !slices.Equal(reopened.Blocks, c.Blocks) || reopened.Gap.Pending || reopened.OlderPending {
		t.Fatal("reopening lost or replaced retained history")
	}
	_, calls = wire.compactTrace()
	resume := observedCall{name: "open", Project: ref.Project, Conversation: ref.ID, After: jsonToken(strconv.FormatUint(uint64(latest), 10))}
	if len(calls) != 4 || calls[3] != resume {
		t.Fatalf("reopening did not resume from real entry %d without rereading history: %+v", latest, calls)
	}
	t.Logf("cold open: after=%q initialEntryLimit=%q (empty means absent); zero entries in the first frame, then live through %d with history held; descending %d at before=%d, Older continued at the same bound, reopen after=%s initialEntryLimit=%q",
		calls[0].After, calls[0].InitialEntryLimit, latest, pageSize, before, calls[3].After, calls[3].InitialEntryLimit)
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
