//go:build e2e

package e2e

import (
	"slices"
	"strings"
	"testing"

	"tau/internal/client"
)

const fauxModel = "faux/echo"

// These assertions catch different failures: no actual pair/streams, a write
// receipt without a committed reply, stop classified as failure, forgetting a
// frame on disconnect, reopening from the wrong ID, missing middle history,
// replacing the newest window during backfill, and accepting retired frames.
func TestLiveClientReconnect(t *testing.T) {
	s := sharedServer
	wire := observe(t, s.URL)
	a := dial(t, s, wire.URL, "reader")
	a.until("live inbox and write authority", func(m *client.Model) bool {
		return m.Link.State == client.LiveLink && m.InboxAt.Present && m.InboxLive() && m.WriteReady()
	})
	const project = "client-journey"
	a.write(client.Bind{Project: project, Workdir: s.Home})
	const first = "reply from the real provider"
	s.Script(t, first)
	ref := a.write(client.Start{Project: project, Model: fauxModel, Text: "first request"}).Started
	if ref.Project != project || ref.ID == 0 {
		t.Fatalf("create did not return a conversation in %s: %v", project, ref)
	}
	a.Show(client.Stage, ref)
	a.until("created ref opens and streams writing", func(m *client.Model) bool {
		c := conversation(m, ref)
		return c.StreamLive && c.Live.State == client.Running && tailText(c) != ""
	})
	a.until("same ref commits the expected reply and becomes idle", replied(ref, first))
	if initial, ok := a.model.FirstInput(ref); !ok || initial != "first request" {
		t.Fatalf("first input of created ref = %q, %v", initial, ok)
	}
	other := a.write(client.Start{Project: project, Model: fauxModel, Text: "peek seed"}).Started
	a.Show(client.Peek, other)
	a.until("peek ref independently streams its reply", replied(other, "echo: peek seed"))
	if !conversation(&a.model, ref).StreamLive {
		t.Fatal("opening Peek dropped Stage")
	}

	slow := strings.Repeat("one more piece of streaming text. ", 400)
	s.Script(t, slow)
	a.write(client.InputWrite{Conv: ref, Text: "cancel this turn"})
	a.until("running turn has a drawn task and text", streaming(ref))
	a.write(client.Stop{Conv: ref, Task: conversation(&a.model, ref).Live.Task})
	a.until("stop produces a real aborted row, not a failed or finished turn", func(m *client.Model) bool {
		c := conversation(m, ref)
		return c.Live.State == client.Stopped && c.Live.Reason == "aborted" && len(c.Entries) > 0 &&
			c.Entries[len(c.Entries)-1].Kind == client.Agent && !c.Entries[len(c.Entries)-1].Finished
	})

	// The server itself dies. After restart the reader alone stays cut while a
	// second paired client writes past the real server's open window.
	s.Script(t, slow)
	a.write(client.InputWrite{Conv: ref, Text: "interrupt this turn"})
	a.until("nonempty writing frame before server death", streaming(ref))
	before := conversation(&a.model, ref)
	wire.cut.Store(true)
	s.Crash(t)
	a.until("link and active streams report disconnect", func(m *client.Model) bool {
		return m.Link.State == client.Retrying && !m.InboxLive() && !conversation(m, ref).StreamLive
	})
	held := conversation(&a.model, ref)
	if held.Live.State != client.Running || !strings.HasPrefix(tailText(held), tailText(before)) || !slices.Equal(held.Entries, before.Entries) {
		t.Fatal("disconnect erased or replaced the last real running frame")
	}
	last := held.Entries[len(held.Entries)-1].ID
	s.Restart(t)
	b := dial(t, s, s.URL, "writer")
	b.Show(client.Stage, ref)
	b.until("second device can write to the restarted conversation", func(m *client.Model) bool {
		c := conversation(m, ref)
		return m.WriteReady() && c.StreamLive && c.Live.State != client.Running
	})
	const middle = "an unseen reply in the middle"
	s.Script(t, middle)
	b.write(client.InputWrite{Conv: ref, Text: "missed input"})
	b.until("second device sees the middle reply", replied(ref, middle))
	middleID := agentTextID(conversation(&b.model, ref), middle)
	newestHeldByPeer := middleID
	// Each turn adds at least an input and an agent entry. The pinned
	// server keeps up to 100 entries on resume before falling back to 50.
	for range 51 {
		b.write(client.InputWrite{Conv: ref, Text: "x"})
		b.until("second device completes another turn", func(m *client.Model) bool {
			c := conversation(m, ref)
			return c.Live.State == client.Idle && len(c.Entries) > 0 &&
				c.Entries[len(c.Entries)-1].Finished && c.Entries[len(c.Entries)-1].ID > newestHeldByPeer
		})
		// The write receipt can precede the input frame. Wait for the new
		// agent entry, not simply a previously held idle state.
		entries := conversation(&b.model, ref).Entries
		newestHeldByPeer = entries[len(entries)-1].ID
	}
	const newest = "newest reply survives the history merge"
	s.Script(t, newest)
	b.write(client.InputWrite{Conv: ref, Text: "newest input"})
	b.until("second device sees newest reply", replied(ref, newest))
	latest := agentTextID(conversation(&b.model, ref), newest)

	wire.cut.Store(false)
	a.Reconnect()
	gapVisible := func(m *client.Model) bool {
		c := conversation(m, ref)
		return c.StreamLive && c.Gap.Pending && c.Gap.After == last && c.Gap.Before > last &&
			agentTextID(c, newest) == latest && agentTextID(c, middle) == 0
	}
	a.until("reopen exposes a genuine middle gap before history is released", gapVisible)
	gap := conversation(&a.model, ref).Gap
	wire.waitGapHistory(t, ref, gap)

	// Reconnect again with the newer window held but the gap still unfilled.
	// The next open must use the same contiguous checkpoint, not latest.
	a.Reconnect()
	a.until("the replacement stream is live with the gap still held", gapVisible)
	wire.waitGapHistory(t, ref, gap)
	wire.assertReopens(t, ref, last, 2)
	wire.allowHistory()
	a.until("backfilled middle and newest entries coexist on the original ref", func(m *client.Model) bool {
		c := conversation(m, ref)
		return m.InboxLive() && c.StreamLive && !c.Gap.Pending && agentTextID(c, middle) == middleID && agentTextID(c, newest) == latest
	})
	wire.requireCalls(t, "pair", "inbox", "bind", "create", "input", "stop")

	// Let the retired Stage stream receive genuine entries, but leave its
	// callbacks queued on the event loop until Show replaces the slot.
	const retired = "echo: from a retiring stream"
	seen := wire.watchFrame(retired)
	b.write(client.InputWrite{Conv: ref, Text: "from a retiring stream"})
	b.until("peer observes the last reply", replied(ref, retired))
	waitFrame(t, seen)
	a.waitPosted("at least one old-stream callback queued before changing Stage")
	retained := conversation(&a.model, ref)
	a.Show(client.Stage, other)
	a.until("replacement Stage generation is live", func(m *client.Model) bool {
		for _, st := range m.StreamStatuses() {
			if st.Kind == client.StreamOpen && st.Project == other.Project && st.Conversation == other.ID && st.Slot == client.Stage && st.Phase == client.StreamLive {
				return true
			}
		}
		return false
	})
	if c := conversation(&a.model, ref); c.StreamLive || c.Live != retained.Live ||
		!slices.Equal(c.Entries, retained.Entries) || !slices.Equal(c.Blocks, retained.Blocks) || !slices.Equal(c.Tail, retained.Tail) {
		t.Fatal("a late frame from the retired Stage generation changed what it held")
	}
}

func streaming(ref client.ConvRef) func(*client.Model) bool {
	return func(m *client.Model) bool {
		c := conversation(m, ref)
		return c.Live.State == client.Running && c.Live.Task != 0 && tailText(c) != ""
	}
}

func replied(ref client.ConvRef, text string) func(*client.Model) bool {
	return func(m *client.Model) bool {
		c := conversation(m, ref)
		id := agentTextID(c, text)
		return c.StreamLive && c.Live.State == client.Idle && id != 0 && c.Entries[len(c.Entries)-1].ID == id
	}
}

func agentTextID(c client.Conv, text string) client.EntryID {
	for _, entry := range c.Entries {
		if entry.Kind != client.Agent || !entry.Finished {
			continue
		}
		for _, block := range c.Blocks {
			if block.Entry == entry.ID && block.Kind == client.TextBlock && block.Text == text {
				return entry.ID
			}
		}
	}
	return 0
}

func tailText(c client.Conv) string {
	var b strings.Builder
	for _, block := range c.Tail {
		if block.Kind == client.TextBlock {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

func conversation(m *client.Model, ref client.ConvRef) client.Conv {
	for _, c := range m.Open {
		if c.Ref == ref {
			return c
		}
	}
	return client.Conv{}
}
