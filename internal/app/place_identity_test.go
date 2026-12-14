package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/conversations"
	"tau/internal/local"
)

func TestIdentityPlaces(t *testing.T) {
	s := placeServer(t)
	const oldSlots = `"faults":{"cursor":"fault alpha/24"},"future":{"keep":true},"home":{"cursor":"decision alpha/w1:7:design#2"},"projects":{"cursor":"project alpha"},"timeline":{"cursor":"event alpha/19"}`
	writeIdentityDoc(t, s, local.Places, `{"conversations":{"filter":{"project":"alpha","state":"failed"},"cursor":"conversation alpha/7"},`+oldSlots+`}`)
	p := newTestListPlaces(s, PlaceOptions{})
	want := map[RouteKind]placePreference{
		RouteConversations: {Filter: PlaceFilter{Project: "alpha", State: client.Failed}, Cursor: Target{Conv: workA.Conversation}},
		RouteFaults:        {Cursor: Target{Project: "alpha", Task: 24}},
		RouteHome:          {Cursor: Target{Decision: workD.Decision}},
		RouteProjects:      {Cursor: Target{Project: "alpha"}},
		RouteTimeline:      {Cursor: Target{Project: "alpha", Entry: 19}},
	}
	check := func(p *ListPlaces) {
		t.Helper()
		for k, pref := range want {
			if got := p.places[k].Peek(); got != pref {
				t.Errorf("%s preference: got %+v, want %+v", placeName(k), got, pref)
			}
		}
	}
	check(p)
	p.togglePlaceHidden(nil, RouteConversations)
	const cursor = `{"Place":0,"Sidebar":0,"Project":"","Conv":{"Project":"alpha","ID":7},"Decision":{"Project":"","ID":""},"Entry":0,"Call":"","Stop":{"Kind":0,"Entry":0,"Block":0,"Part":0,"Call":""},"Task":0,"Choice":"","Option":{"Extension":"","Name":""},"Write":"","Metric":"","Source":"","Pin":"","Fact":0}`
	requireIdentityDoc(t, s, local.Places, `{"conversations":{"filter":{"project":"alpha","state":"failed"},"cursor":`+cursor+`,"showHidden":true},`+oldSlots+`}`)
	pref := want[RouteConversations]
	pref.Hidden = true
	want[RouteConversations] = pref
	check(newTestListPlaces(s, PlaceOptions{}))

	const bad = `{"conversations":{"cursor":"conversation alpha/not-a-number"},"timeline":{"filter":{"project":"alpha"}}}`
	writeIdentityDoc(t, s, local.Places, bad)
	p = newTestListPlaces(s, PlaceOptions{})
	a := &App{echo: ui.NewSignal("")}
	p.SetPlaceFilter(a, RouteTimeline, PlaceFilter{Project: "beta"})
	if p.Filter(RouteTimeline) != (PlaceFilter{Project: "alpha"}) || !strings.Contains(a.echo.Peek(), "Could not save places.json") {
		t.Fatal("editing another place should report the unreadable document without publishing the edit")
	}
	requireIdentityDoc(t, s, local.Places, bad)
}

func TestIdentityDuplicateChildListing(t *testing.T) {
	root, child := convRef("alpha", 1), convRef("alpha", 2)
	ready := client.Stamp{Present: true}
	m := client.Model{InboxAt: ready, ProjectsAt: ready,
		Projects: []client.Project{{ID: "alpha", ConversationsAt: ready, FaultsAt: ready}},
		Conversations: []client.ConvRow{
			polled("alpha", 1, 0, "Root", client.Idle),
			polled("alpha", 2, 1, "First child row", client.Failed),
			polled("alpha", 2, 1, "Last child row", client.Failed),
		},
		Open: []client.Conv{{Ref: child, Name: "Stream name"}},
	}
	pref := placePreference{Filter: PlaceFilter{State: client.Failed}}
	project := func(h homeLocal) placeSnapshot {
		return placeProjection(&m, RouteConversations, pref, h, PlaceOptions{})
	}
	rows := project(homeLocal{}).rows
	if len(rows) != 3 || rows[0].kind != placeProjectHead || rows[0].detail != "2 failed shown · 3 in all" ||
		rows[1].conv != root || rows[1].title != "Root" || rows[1].change.Kind != conversations.ChangeHead || rows[1].change.Counts != (conversations.ChangeCounts{Total: 2, Failed: 1}) ||
		rows[2].conv != child || rows[2].change.Kind != conversations.Member || rows[2].title != "Last child row" || rows[2].hidden {
		t.Fatalf("want a raw-row project header, a distinct-ID group, and the last poll label: %+v", rows)
	}
	m.Open[0].StreamLive = true
	h := homeLocal{Runs: []client.ConvRef{child}}
	hidden := project(h)
	if len(hidden.rows) != 0 || hidden.empty != "2 failed runs hidden on this device" || hidden.counts.Failed != 2 {
		t.Fatalf("hidden duplicates should count as two runs, without a context-only root: %+v", hidden)
	}
	pref.Hidden = true
	rows = project(h).rows
	if len(rows) != 3 || rows[2].title != "Stream name" || !rows[2].hidden {
		t.Fatalf("show-hidden should restore one marked child whose live name wins: %+v", rows)
	}
	if shown, hidden := placeCounts(&m, homeLocal{}), placeCounts(&m, h); !shown.FailedKnown || !hidden.FailedKnown || shown.Failed != 2 || hidden.Failed != 0 {
		t.Fatalf("Home failures before/after hiding: %+v / %+v", shown, hidden)
	}
}

func TestChanges14RawHeaderAndIdleFilter(t *testing.T) {
	ready := client.Stamp{Present: true}
	m := client.Model{InboxAt: ready, ProjectsAt: ready,
		Projects: []client.Project{{ID: "p", ConversationsAt: ready, FaultsAt: ready}},
		Conversations: []client.ConvRow{
			polled("p", 1, 0, "Root", client.Idle),
			polled("p", 2, 0, "Earlier poll row", client.Running),
			polled("p", 2, 1, "Stopped worker", client.Stopped),
			polled("p", 3, 1, "Hidden failure", client.Failed),
		},
	}
	h := homeLocal{Runs: []client.ConvRef{convRef("p", 3)}}
	for _, tc := range []struct {
		state client.RunState
		want  string
	}{
		{"", "1 running · 1 failed · 4 in all"},
		{client.Idle, "2 idle shown · 4 in all"},
	} {
		pref := placePreference{Filter: PlaceFilter{Project: "p", State: tc.state}}
		got := placeProjection(&m, RouteConversations, pref, h, PlaceOptions{})
		rows := got.rows
		if len(rows) != 3 || rows[0].detail != tc.want || rows[1].conv != convRef("p", 1) ||
			rows[1].change.Counts != (conversations.ChangeCounts{Total: 3, Failed: 1}) || rows[2].conv != convRef("p", 2) || rows[2].state != client.Stopped {
			t.Errorf("filter %q: want header %q and stopped worker under its root: %+v", tc.state, tc.want, got)
		}
	}
	if got := placeCounts(&m, h); got.Running != 1 || got.Failed != 0 {
		t.Fatalf("Home badges count the raw running row and exclude hidden failures: %+v", got)
	}
}

func TestChanges15DuplicateLabelsInHomeFailuresAndOpen(t *testing.T) {
	ready := client.Stamp{Present: true}
	ref := convRef("p", 1)
	m := client.Model{InboxAt: ready, ProjectsAt: ready,
		Projects: []client.Project{{ID: "p", ConversationsAt: ready, FaultsAt: ready}},
		Conversations: []client.ConvRow{
			polled("p", 1, 0, "First poll name", client.Failed),
			polled("p", 1, 0, "Last poll name", client.Failed),
		},
		Open: []client.Conv{
			{Ref: ref, Name: "First stream name", StreamLive: true},
			{Ref: ref, Name: "Last held name"},
		},
	}
	pref := placePreference{Filter: PlaceFilter{State: client.Failed}}
	rows := placeProjection(&m, RouteConversations, pref, homeLocal{}, PlaceOptions{}).rows
	if len(rows) != 2 || rows[1].title != "Last held name" {
		t.Fatalf("the grouped list takes the last held name when any matching stream is live: %+v", rows)
	}
	var titles []string
	for _, row := range placeProjection(&m, RouteHome, placePreference{}, homeLocal{}, PlaceOptions{}).rows {
		if row.kind == placeFailure {
			titles = append(titles, row.title)
		}
	}
	if len(titles) != 2 || titles[0] != "First stream name" || titles[1] != "First stream name" {
		t.Fatalf("Home failures retain both raw rows with the first stream name: %q", titles)
	}
	if got := workspaceFullConvFace(&m, ref).text; got != "First stream name" {
		t.Fatalf("Open title = %q, want first stream name", got)
	}
}
