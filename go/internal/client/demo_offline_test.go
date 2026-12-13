package client_test

import (
	"slices"
	"testing"
	"time"

	"tau/go/internal/client"
)

// The initial Home data must be real, the cut must not look like stopping,
// and neither retry attempts nor polls may replace the last good snapshots.
func TestDemoOfflineKeepsLastSnapshotAcrossRetries(t *testing.T) {
	l, c, m := demoHarness(t, 0, client.DemoOffline)
	otherLoop, _, other := demoHarness(t, 0, client.DemoOffline)
	epoch := l.now
	stamp := func(d time.Duration) client.Stamp {
		return client.Stamp{Millis: epoch.Add(d).UnixMilli(), Present: true}
	}
	advanceTo := func(d time.Duration) { l.advance(epoch.Add(d).Sub(l.now)) }
	c.Show(client.Stage, notes4)
	c.Show(client.Peek, render3)
	if m.Link.State != client.Connecting || m.InboxAt.Present {
		t.Fatal("DemoOffline did not start by connecting")
	}
	advanceTo(100 * time.Millisecond)
	inbox, inboxAt, last := m.Inbox, m.InboxAt, m.Link.LastReceived
	handshakeAt, projectsAt, conversations := m.HandshakeAt, m.ProjectsAt, m.Conversations
	stage, peek := demoOpen(t, m, notes4), demoOpen(t, m, render3)
	if m.Link.State != client.LiveLink || !m.HandshakeAt.Present || !m.InboxLive() || len(inbox) != 3 || inbox[0].Ref != design2 || !last.Present || !stage.StreamLive || !peek.StreamLive {
		t.Fatalf("missing live first frames: link=%+v inbox=%+v stage/peek live=%t/%t", m.Link, inbox, stage.StreamLive, peek.StreamLive)
	}
	var project client.Project
	for _, p := range m.Projects {
		if p.ID == render3.Project {
			project = p
			break
		}
	}
	if !projectsAt.Present || !project.ConversationsAt.Present || !project.FaultsAt.Present || !project.Timeline.StreamLive || len(conversations) == 0 || len(stage.Tools) == 0 || peek.Name != "Export the event log" {
		t.Fatalf("missing initial catalogue, polls, timeline or transcript: project=%+v", project)
	}

	assertHeld := func() {
		t.Helper()
		if m.InboxLive() || m.InboxAt != inboxAt || !slices.Equal(m.Inbox, inbox) || m.Link.LastReceived != last {
			t.Fatalf("cut changed inbox data or freshness: link=%+v inbox=%+v", m.Link, m.Inbox)
		}
		for _, before := range []client.Conv{stage, peek} {
			got := demoOpen(t, m, before.Ref)
			if got.StreamLive || got.ReceivedAt != before.ReceivedAt || got.Name != before.Name || !slices.Equal(got.Entries, before.Entries) || !slices.Equal(got.Tools, before.Tools) {
				t.Fatalf("cut changed retained transcript %v: live=%t received=%+v", got.Ref, got.StreamLive, got.ReceivedAt)
			}
		}
		if m.HandshakeAt != handshakeAt || m.ProjectsAt != projectsAt || !slices.Equal(m.Conversations, conversations) {
			t.Fatal("discovery, catalogue or conversations refreshed while severed")
		}
		for _, p := range m.Projects {
			if p.ID == project.ID && (p.ConversationsAt != project.ConversationsAt || p.FaultsAt != project.FaultsAt || !slices.Equal(p.Faults, project.Faults) || p.Timeline.StreamLive || p.Timeline.ReceivedAt != project.Timeline.ReceivedAt) {
				t.Fatal("a severed poll or timeline reported new data")
			}
		}
	}

	advanceTo(time.Second)
	if m.Link.State != client.Retrying || m.Link.EndReason != "" || m.Link.At != stamp(2*time.Second) {
		t.Fatalf("expected a quiet cut, with first retry in one second: %+v", m.Link)
	}
	assertHeld()
	otherLoop.advance(100 * time.Millisecond)
	if other.Link.State != client.LiveLink || !other.InboxLive() || len(other.Inbox) != 3 {
		t.Fatalf("the first cut leaked into a second session: %+v", other.Link)
	}

	c.RefreshCatalogue()
	c.SetFocused(false)
	c.SetFocused(true)
	advanceTo(2010 * time.Millisecond)
	if m.Link.State != client.Retrying || m.Link.At != stamp(4010*time.Millisecond) {
		t.Fatalf("the reopened streams should fail without first frames and back off: %+v", m.Link)
	}
	advanceTo(61*time.Second - time.Millisecond)
	if m.Link.State != client.Retrying {
		t.Fatalf("offline before 60 seconds of downtime: %+v", m.Link)
	}
	assertHeld()
	advanceTo(61 * time.Second)
	want := client.Link{State: client.Offline, At: stamp(time.Second), LastReceived: last}
	if m.Link != want {
		t.Fatalf("offline deadline should report the cut time, not the last frame or retry: got %+v, want %+v", m.Link, want)
	}
	for range 2 {
		c.Reconnect()
		l.advance(time.Minute)
		if m.Link != want {
			t.Fatalf("manual reconnect changed the offline link: %+v", m.Link)
		}
		assertHeld()
	}
	if other.Link.State != client.LiveLink || !other.InboxLive() {
		t.Fatal("advancing and reconnecting the offline session affected the other session")
	}
}
