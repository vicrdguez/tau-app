package app

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

func TestSidebarSearchUsesDrawnNamesAndTypedStops(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[]}`)
	third := Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "gamma", ID: 7}}
	m := ui.NewStore(client.Model{Conversations: []client.ConvRow{
		{Ref: workA.Conversation, Name: "Review Alpha"}, {Ref: workB.Conversation, Name: "Review Beta"}, {Ref: third.Conversation, Name: "Review Gamma"},
	}})
	tt, a, w := workspaceTest(t, 999, server, workB, m, WorkspaceOptions{}, nil, func(o *ShellOptions) {
		keymap, problems, err := keys.Load(design.Keymap, []byte("[keys.\"list.open\"]\n\"<CR>\" = \"f\"\n"))
		if err != nil || len(problems) != 0 {
			t.Fatal(err, problems)
		}
		o.Keys = keymap
	})
	// Start in the middle of three matches which have the same numeric ID.
	w.Track(workA)
	w.Track(third)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyH)
	at := func(want Route) {
		t.Helper()
		if a.Focus() != SidebarRegion || a.Route() != workB || a.Target(SidebarRegion) != want.target() {
			t.Fatalf("want Sidebar at %v over Beta; got %v %v %v", want, a.Focus(), a.Target(SidebarRegion), a.Route())
		}
	}
	at(workB)
	workspaceKeys(tt, ui.Key2, ui.KeySlash) // advance twice: Alpha, Gamma
	if !tt.Focused("Search Sidebar rows") {
		t.Fatalf("/ didn't take the overlay's keys: %q", tt.Texts())
	}
	tt.Type("REVIEW")
	m.Update(func(m *client.Model) {
		m.Conversations = slices.Clone(m.Conversations)
		slices.Reverse(m.Conversations)
		m.Open = []client.Conv{{Ref: third.Conversation, Name: "Renamed Gamma", StreamLive: true, Live: client.Live{State: client.Running}}}
	})
	tt.Frame()
	if a.Route() != workB || a.Focus() != FloatRegion || !tt.HasExactText("Renamed Gamma") || !tt.HasExactText("▸") {
		t.Fatalf("remote update moved focus/route or dropped the new name/mark: %q", tt.Texts())
	}
	workspaceKeys(tt, ui.KeyEnter)
	at(third)
	workspaceKeys(tt, ui.KeyN)
	at(workB)
	tt.Key(ui.Shift, ui.KeyN)
	at(workA)
	tt.Key(ui.Shift, ui.KeySlash)
	tt.Type("review")
	workspaceKeys(tt, ui.KeyEnter)
	at(workB)
	workspaceKeys(tt, ui.KeyN)
	at(workA)
	workspaceKeys(tt, ui.KeyEnter) // rebound; not a native click/activation
	at(workA)
	workspaceKeys(tt, ui.KeyF)
	if a.Route() != workA || a.Focus() != StageRegion {
		t.Fatal("effective open did not act on the Sidebar's retained Alpha stop")
	}
}

func TestSidebarLocalActionsUsePinnedPlaceOrFailure(t *testing.T) {
	profile, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Workspace, []byte(`{"sidebarVisible":true,"groups":[]}`)); err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Places, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"motion"}, false); err != nil {
		t.Fatal(err)
	}
	m := ui.NewStore(placeModel())
	p := NewListPlaces(PlaceOptions{Server: server})
	var a *App
	tt := ui.NewTester(func() {
		o := ShellOptions{Model: m, Pages: p.Screens(), Initial: Route{Kind: RouteTimeline}}
		o.Pages.Conversation = Screen{Ctx: keys.Conversation, View: func(*App, Route) { ui.Text("Conversation") }}
		InstallCommands(&o, profile)
		w := InstallWorkspace(&o, PairedSession{Server: server, Model: m}, WorkspaceOptions{
			Places: p, Counts: p.Counts, ShowFailed: p.ShowFailed, FailureHidden: p.FailureHidden,
		})
		w.Track(Route{Kind: RouteConversation, Conversation: placeA})
		w.Track(Route{Kind: RouteConversation, Conversation: placeB})
		a = Mount(o)
	}, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Key(ui.Ctrl, ui.KeyH)
	workspaceKeys(tt, ui.KeyK, ui.KeySpace, ui.KeyP, ui.KeyF) // Timeline stage, Conversations pinned
	if !tt.Focused("Filter projects and states") {
		t.Fatalf("filter did not use the pinned Conversations place: %q", tt.Texts())
	}
	tt.Type("failed")
	workspaceKeys(tt, ui.KeyEnter)
	if a.Route().Kind != RouteTimeline || a.Focus() != SidebarRegion || a.Target(SidebarRegion).Place != RouteConversations {
		t.Fatal("filter changed the route or its opener")
	}
	// Move to the failed open item; :hide is not x, and does not change open items.
	workspaceKeys(tt, ui.Key4, ui.KeyJ)
	hide := func() {
		tt.Key(ui.Shift, ui.KeySemicolon)
		tt.Type("hide")
		workspaceKeys(tt, ui.KeyEnter)
	}
	hide()
	placeText(t, tt, "First change")
	if a.Focus() != SidebarRegion || a.Target(SidebarRegion).Conv != placeA || a.Route().Kind != RouteTimeline || tt.HasExactText("× 1") {
		t.Fatalf(":hide closed/moved the item or left it in the failure count: %q", tt.Texts())
	}
	var saved homeLocal
	if b, err := server.Read(local.Home); err != nil || json.Unmarshal(b, &saved) != nil || !slices.Contains(saved.Runs, placeA) {
		t.Fatalf(":hide didn't persist the typed local failure: %q (%v)", b, err)
	}
	if len(m.Peek().Outbox) != 0 {
		t.Fatal("sidebar hide wrote to the server")
	}
	workspaceKeys(tt, ui.KeyJ)
	hide()
	placeText(t, tt, "only failures can be hidden")
	workspaceKeys(tt, ui.KeyEscape)
	// The stage filter wasn't touched. :show-hidden on Conversations affects
	// that list's actual rows, never the global failure count or another place.
	if got := ui.Untrack(func() PlaceFilter { return p.Filter(RouteTimeline) }); got != (PlaceFilter{}) {
		t.Fatal("filter leaked into the underlying Timeline", got)
	}
	workspaceKeys(tt, ui.Key5, ui.KeyK, ui.KeySpace, ui.KeyT, ui.KeyH, ui.KeyEnter)
	if a.Route().Kind != RouteConversations || a.Focus() != StageRegion || a.Target(StageRegion).Conv != placeA {
		t.Fatalf("filtered Conversations did not show its hidden run: %v %v %q", a.Route(), a.Target(StageRegion), tt.Texts())
	}
	placeText(t, tt, "failed")
	if tt.HasExactText("× 1") {
		t.Fatal("show hidden changed the failure badge")
	}
}

func TestWorkspaceStatusFollowsSidebarThroughFloatFocus(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[]}`)
	model := placeModel()
	model.Link = client.Link{State: client.Retrying, EndReason: "stopping"}
	model.Inbox = []client.Decision{{Ref: workD.Decision, Status: "open", Title: "Read the plan"}}
	store := ui.NewStore(model)
	p := NewListPlaces(PlaceOptions{Server: server})
	tt, a, _ := workspaceTest(t, 1280, server, Route{Kind: RouteHome}, store, WorkspaceOptions{
		Counts: p.Counts, ShowFailed: p.ShowFailed,
	}, nil, func(o *ShellOptions) { o.Pages.Home = p.Screens().Home })
	check := func(region string) {
		t.Helper()
		box := convBounds(t, tt, region)
		for _, name := range []string{"1 open decision", "1 failure", "◷ server stopped · retrying"} {
			b := convBounds(t, tt, name)
			if b.X < box.X || b.Y < box.Y || b.X+b.W > box.X+box.W+1 || b.Y+b.H > box.Y+box.H+1 {
				t.Errorf("%q at %+v is not in %s %+v", name, b, region, box)
			}
		}
		for _, text := range []string{"◆ 1", "× 1", "◷ server stopped · retrying"} {
			if n := workspaceTextCount(tt, text); n != 1 {
				t.Errorf("%q painted %d times in %s", text, n, region)
			}
		}
		placeText(t, tt, "Needs you")
		placeText(t, tt, "1") // plain number in the Home group heading, not a second tag
		placeText(t, tt, "Failed 1")
	}
	check("Sidebar")
	for _, width := range []float32{720, 999, 1280} {
		tt.Resize(width, 800)
		if width == 1280 {
			workspaceKeys(tt, ui.KeySpace, ui.KeyT, ui.KeyB) // leave the wide sidebar explicitly hidden
		}
		check("Bottom bar")
		tt.Key(ui.Ctrl, ui.KeyH)
		check("Sidebar")
		tt.Key(ui.Shift, ui.KeyG)
		workspaceKeys(tt, ui.KeyEnter)
		tt.Advance(300 * time.Millisecond)
		if a.Focus() != FloatRegion || !tt.HasExactText("SERVER") {
			t.Fatal("Server was not opened from the overlay")
		}
		check("Sidebar")
		workspaceKeys(tt, ui.KeyEscape)
		tt.Key(ui.Ctrl, ui.KeyL)
		check("Bottom bar")
	}
}
