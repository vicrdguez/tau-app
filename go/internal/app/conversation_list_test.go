package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"tau/go/internal/client"
)

func receivedChanges() client.Model {
	m := changeFixture()
	m.ProjectsAt, m.InboxAt = placeStamp, placeStamp
	m.Projects = []client.Project{{ID: "p", ConversationsAt: placeStamp, FaultsAt: placeStamp, Timeline: client.Conv{ReceivedAt: placeStamp}}}
	return m
}

func TestChanges09NativeClickFrozenPollAndEnter(t *testing.T) {
	store := ui.NewStore(receivedChanges())
	p := NewListPlaces(PlaceOptions{Server: placeServer(t)})
	tt, a := mountPlaces(t, store, p, RouteConversations, 880, "", true)
	p.SetPlaceFilter(a, RouteConversations, PlaceFilter{State: client.Failed})
	tt.Frame()
	if err := tt.Click("Failed child"); err != nil || a.Route().Conversation != convRef("p", 5) {
		t.Fatal(err, a.Route())
	}
	tt.Key(ui.Ctrl, ui.KeyO)
	if a.Target(StageRegion).Conv != convRef("p", 5) {
		t.Fatal(a.Target(StageRegion))
	}
	tt.Frame()
	store.Update(func(m *client.Model) {
		m.Conversations = append(slices.Clone(m.Conversations), polled("p", 18, 3, "Newest member", client.Failed), polled("p", 20, 0, "Newest change", client.Failed))
	})
	tt.Frame()
	for i, row := range []string{"Original root", "Hidden failure", "Failed child", "Newest member", "Newest change"} {
		if i == 0 {
			continue
		}
		prev := []string{"Original root", "Hidden failure", "Failed child", "Newest member"}[i-1]
		if convBounds(t, tt, prev).Y >= convBounds(t, tt, row).Y {
			t.Fatal("frozen order moved", prev, row)
		}
	}
	if a.Target(StageRegion).Conv != convRef("p", 5) {
		t.Fatal(a.Target(StageRegion))
	}
	tt.Key(ui.Ctrl, ui.KeyH)
	tt.Frame()
	if convBounds(t, tt, "Newest change").Y >= convBounds(t, tt, "Original root").Y || convBounds(t, tt, "Newest member").Y >= convBounds(t, tt, "Failed child").Y {
		t.Fatal("blur did not restore newest first", tt.Texts())
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	placeKey(tt, ui.KeyEnter)
	if a.Route().Conversation != convRef("p", 5) {
		t.Fatal(a.Route())
	}
}

func TestChanges10MountIgnoresStreamingAndEqualPoll(t *testing.T) {
	m := receivedChanges()
	m.Open = []client.Conv{{Ref: convRef("p", 3), Name: "Live", StreamLive: true, Tail: []client.Block{{Kind: client.TextBlock, Text: "a"}}}}
	store := ui.NewStore(m)
	tt, _ := mountPlaces(t, store, NewListPlaces(PlaceOptions{Server: placeServer(t)}), RouteConversations, 720, "", false)
	for _, tc := range []struct {
		name   string
		update func(*client.Model)
	}{
		{"tail", func(m *client.Model) {
			m.Open = slices.Clone(m.Open)
			m.Open[0].Tail = []client.Block{{Kind: client.TextBlock, Text: "ab"}}
		}},
		{"another stream", func(m *client.Model) {
			m.Open = append(slices.Clone(m.Open), client.Conv{Ref: convRef("elsewhere", 3), Name: "Unrelated"})
		}},
		{"equal poll", func(m *client.Model) { m.Conversations = slices.Clone(m.Conversations) }},
		{"notice", func(m *client.Model) { m.Notices = []client.Notice{{Message: "Unrelated"}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := tt.Stats().Bindings
			store.Update(tc.update)
			tt.Frame()
			if got := tt.Stats().Bindings - before; got != 0 {
				t.Fatalf("unrelated update ran %d bindings", got)
			}
		})
	}
	before := tt.Stats().Bindings
	store.Update(func(m *client.Model) { m.Open = slices.Clone(m.Open); m.Open[0].Name = "Renamed" })
	tt.Frame()
	if !tt.HasExactText("Renamed") || tt.Stats().Bindings <= before {
		t.Fatal("no live list update")
	}
}

func TestChanges12LiveRenameUpdatesListAndSharedPeekLabel(t *testing.T) {
	ref := convRef("p", 3)
	m := receivedChanges()
	m.Open = []client.Conv{{Ref: ref, Name: "Live original", StreamLive: true}}
	store := ui.NewStore(m)
	peek := func(a *App, get func() PlacePeek) {
		name := a.Model.Select(func(m *client.Model) string {
			return labelOf(m, get().Conversation, placeLabelFacts(m, PlaceOptions{}, get().Conversation)).Text
		})
		ui.Text(name)
	}
	tt, _ := mountPlaces(t, store, NewListPlaces(PlaceOptions{Server: placeServer(t), Peek: peek}), RouteConversations, 1190, "", false)
	tt.Key(0, ui.KeyBracketRight)
	tt.Key(0, ui.KeyG)
	tt.Advance(310 * time.Millisecond)
	store.Update(func(m *client.Model) { m.Open = slices.Clone(m.Open); m.Open[0].Name = "Live renamed" })
	tt.Frame()
	requireLabelCopies(t, tt, "Live renamed", "Live original")
	store.Update(func(m *client.Model) {
		m.Conversations = slices.Clone(m.Conversations)
		m.Conversations[0].Name = "Late stale poll"
	})
	tt.Frame()
	requireLabelCopies(t, tt, "Live renamed", "Late stale poll")
	store.Update(func(m *client.Model) { m.Open = slices.Clone(m.Open); m.Open[0].StreamLive = false })
	tt.Frame()
	requireLabelCopies(t, tt, "Late stale poll", "Live renamed")
}

func TestConversationListCountsAndGroupJumps(t *testing.T) {
	m := receivedChanges()
	m.InboxAt = client.Stamp{}
	store := ui.NewStore(m)
	tt, a := mountPlaces(t, store, NewListPlaces(PlaceOptions{Server: placeServer(t)}), RouteConversations, 710, "", false)
	placeText(t, tt, "counting…")
	store.Update(func(m *client.Model) { m.InboxAt = placeStamp })
	tt.Frame()
	placeText(t, tt, "2 changes in flight")
	placeKey(tt, ui.KeyBracketRight, ui.KeyG)
	if a.Target(StageRegion).Conv != convRef("p", 3) {
		t.Fatal(a.Target(StageRegion))
	}
	placeKey(tt, ui.KeyJ, ui.KeyBracketLeft, ui.KeyG)
	if a.Target(StageRegion).Conv != convRef("p", 3) {
		t.Fatal(a.Target(StageRegion))
	}
	placeKey(tt, ui.KeyBracketLeft, ui.KeyG)
	if a.Target(StageRegion).Conv != convRef("p", 9) {
		t.Fatal(a.Target(StageRegion))
	}
	placeKey(tt, ui.KeySlash)
	tt.Type("Running child")
	placeKey(tt, ui.KeyEnter)
	placeText(t, tt, "Running child")
	placeText(t, tt, "Original root")
	placeText(t, tt, "2 changes in flight")
	placeText(t, tt, "Other worker")
	if a.Target(StageRegion).Conv != convRef("p", 7) {
		t.Fatal("search did not land on the match", a.Target(StageRegion))
	}
}

func TestConversationListNativeLayoutAndHomeRunningPeek(t *testing.T) {
	m := receivedChanges()
	m.Conversations[0].Name = strings.Repeat("LongRoot", 12)
	m.Conversations = append(m.Conversations, polled("p", 8, 3, "Second worker", client.Running))
	for _, kind := range []RouteKind{RouteConversations, RouteHome} {
		store := ui.NewStore(m)
		p := NewListPlaces(PlaceOptions{Server: placeServer(t), Peek: func(_ *App, _ func() PlacePeek) {}})
		tt, a := mountPlaces(t, store, p, kind, 380, "", false)
		root := convBounds(t, tt, "#3")
		member := convBounds(t, tt, "Running child")
		single := convBounds(t, tt, "Other worker")
		suffix := convBounds(t, tt, "· whole change")
		count := convBounds(t, tt, "2 of 6 running")
		if member.X-single.X != 16 || !(root.Y < member.Y && suffix.X+suffix.W <= count.X && count.X+count.W <= root.X && root.X+root.W <= 380) {
			t.Fatal(kind, root, member, single, suffix, count)
		}
		if kind == RouteHome {
			placeText(t, tt, "Running 3 · in 2 changes")
			placeText(t, tt, "Second worker")
			if convBounds(t, tt, "Failed child").Y >= root.Y || tt.HasExactText("Idle child") {
				t.Fatal("non-running child within Running", tt.Texts())
			}
		}
		for n := 0; n < 12 && a.Target(StageRegion).Conv != convRef("p", 3); n++ {
			placeKey(tt, ui.KeyJ)
		}
		if a.Target(StageRegion).Conv != convRef("p", 3) {
			t.Fatal("change head not a cursor stop", a.Target(StageRegion))
		}
		tt.Key(ui.Shift, ui.KeyK)
		tt.Advance(310 * time.Millisecond)
		placeText(t, tt, "whole change · 6 conversations · 2 running · 2 failed")
	}
}

func requireLabelCopies(t *testing.T, tt *ui.Tester, text, absent string) {
	t.Helper()
	n := 0
	for _, s := range tt.Texts() {
		if s == text {
			n++
		}
	}
	if n != 2 || tt.HasExactText(absent) {
		t.Fatalf("peek and list should agree on %q without %q: %q", text, absent, tt.Texts())
	}
}

func convBounds(t *testing.T, tt *ui.Tester, text string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("missing visible bounds for %q: %q", text, tt.Texts())
	}
	return r
}
