package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

func TestAssistantWorkspaceNavigation(t *testing.T) {
	const saved = `{"sidebarVisible":true,"sidebarWidth":288,"groups":[{"project":"alpha","items":[{"kind":"conversation","id":7,"label":"Read the plan"}]}]}`
	server := workspaceServer(t, saved)
	store := ui.NewStore(client.Model{Link: client.Link{State: client.Offline}})
	tt, a, _ := workspaceTest(t, 1280, server, workA, store, WorkspaceOptions{
		Counts: func(*App) PlaceCounts {
			return PlaceCounts{NeedsKnown: true, Needs: 2, FailedKnown: true, Failed: 1, Unknown: 3}
		},
	}, nil, func(o *ShellOptions) {
		o.Pages.Assistant = Screen{Ctx: keys.Conversation, Mode: keys.Insert, View: func(*App, Route) { ui.Text("Assistant view") }}
	})
	want := Route{Kind: RouteAssistant}
	check := func(route Route, sidebar bool) {
		t.Helper()
		_, shown := tt.AccessByRole(ui.RoleGroup, "Sidebar")
		if a.Route() != route || a.Focus() != StageRegion || shown != sidebar {
			t.Fatalf("route %v, focus %v, sidebar %t; want route %v, stage focus, sidebar %t", a.Route(), a.Focus(), shown, route, sidebar)
		}
	}
	launch, ok := tt.AccessByRole(ui.RoleButton, "Tau Assistant")
	if !ok || launch.Disabled || launch.Description != "Space o a" || launch.Bounds.Y >= convBounds(t, tt, "New").Y || launch.Bounds.Y >= convBounds(t, tt, "Find").Y {
		t.Fatalf("want one enabled Tau Assistant button with Space o a above New and Find, got %+v", launch)
	}
	cursor := Target{Conv: workA.Conversation, Entry: 42}
	a.SetTarget(StageRegion, cursor)
	tt.Frame()
	before, err := server.Read(local.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	coveragePress(t, tt, "<leader>oa")
	check(want, false)
	if got := convBounds(t, tt, "Stage"); got.X != 0 || got.W != 1280 {
		t.Fatalf("Assistant stage not full width: %v", got)
	}
	workspaceText(t, tt, "Offline since")
	for _, name := range []string{"◆ 2", "× 1", "? 3", "INSERT"} {
		if n := workspaceTextCount(tt, name); n != 1 {
			t.Errorf("want one %q in the assistant shell, got %d", name, n)
		}
	}
	// Simulate reader jumps such as gg or G recording their former stop.
	// Neither a changed Assistant stop nor an older Assistant visit may
	// intercept Back on the way to the workspace.
	from := a.here()
	a.SetTarget(StageRegion, Target{Entry: 1})
	a.left(from)
	workspaceClick(t, tt, "Back") // works without leaving Insert first
	check(workA, true)
	if a.Target(StageRegion) != cursor || convBounds(t, tt, "Sidebar").W != 288 {
		t.Fatal("Back lost the selected workspace stop or sidebar width")
	}

	// Pointer entry remains available even when the stage is editing. The
	// keyboard shortcut itself must still be limited to Normal.
	a.SetScope(StageRegion, keys.Composer, keys.Insert)
	tt.Frame()
	coveragePress(t, tt, "<leader>oa")
	check(workA, true)
	workspaceClick(t, tt, "Tau Assistant")
	check(want, false)
	a.SetScope(StageRegion, keys.Conversation, keys.Normal)
	tt.Key(ui.Ctrl, ui.KeyH)
	if a.Route() != want || a.Focus() != SidebarRegion || convBounds(t, tt, "Stage").X != 0 {
		t.Fatal("Ctrl-H did not summon the sidebar as a temporary overlay")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Tau Assistant"); !ok {
		t.Fatal("temporary sidebar dropped the Assistant stop")
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	check(want, false)
	// Old visits can still be adjacent in the persisted jump list, for
	// example after leaving the Assistant through a different route.
	a.jumps.Record(spot{Route: want, Target: Target{Entry: 2}}, a.here())
	tt.Key(ui.Ctrl, ui.KeyO)
	check(workA, true)
	if a.Target(StageRegion) != cursor {
		t.Fatal("Ctrl-O did not return to the same workspace stop")
	}
	tt.Key(ui.Ctrl, ui.KeyI)
	check(want, false)
	workspaceClick(t, tt, "Back")
	check(workA, true)
	tt.Key(ui.Ctrl, ui.KeyH)
	coveragePress(t, tt, "gg<CR>")
	check(want, false)
	workspaceClick(t, tt, "Back")
	check(workA, true)

	// Assistant did not become a project, an open item, or a preference edit.
	requireIdentityDoc(t, server, local.Workspace, string(before))
}

func TestAssistantHeaderAtNarrowWidth(t *testing.T) {
	profile := local.Memory()
	if err := profile.EditSetting([]string{"motion"}, false); err != nil {
		t.Fatal(err)
	}
	server, err := profile.Remember("https://build.example.test:447", "laptop", "secret-pairing-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Workspace, []byte(`{"sidebarVisible":false,"groups":[]}`)); err != nil {
		t.Fatal(err)
	}
	tt, a, _ := workspaceTest(t, 720, server, Route{Kind: RouteHome}, ui.NewStore(client.Model{}), WorkspaceOptions{}, nil, func(o *ShellOptions) {
		o.Pages.Assistant = Screen{Ctx: keys.Conversation, View: func(*App, Route) {}, Header: func(*App, Route) {
			ui.Text("Close history")
		}}
		InstallCommands(o, profile)
	})
	coveragePress(t, tt, "<leader>oa")
	const info = "About this shared chat"
	header := convBounds(t, tt, "Stage header")
	var right float32
	for _, name := range []string{"Back", "Tau Assistant", "Close history", "Shared chat · build.example.test:447", info, "Switch to tau-paper"} {
		box := convBounds(t, tt, name)
		if box.W <= 0 || box.X+0.01 < right || box.X+box.W > header.X+header.W || box.Y < header.Y || box.Y+box.H > header.Y+header.H {
			t.Fatalf("%q is missing, overlaps another control, or is outside the header: %v in %v", name, box, header)
		}
		right = box.X + box.W
	}
	for i := 0; i < 8 && !tt.Focused(info); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(info) {
		t.Fatal("Info is not reachable by Tab")
	}
	tt.Key(0, ui.KeyEnter)
	for _, text := range []string{"paired devices", "share this chat and its model", "server account", "stored on the server", "model provider"} {
		workspaceText(t, tt, text)
	}
	if a.Focus() != FloatRegion {
		t.Fatal("Info did not present a dismissible panel")
	}
	tt.Key(0, ui.KeyEscape)
	workspaceClick(t, tt, "Switch to tau-paper")
	if _, ok := tt.AccessByRole(ui.RoleButton, "Switch to tau-ink"); !ok {
		t.Fatal("Appearance didn't switch to Paper")
	}
	tt.Resize(1280, 600)
	coveragePress(t, tt, "<leader>tb")
	if a.Focus() != SidebarRegion {
		t.Fatal("toggle on Assistant did not temporarily reveal the sidebar")
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	workspaceClick(t, tt, "Back")
	if a.Route().Kind != RouteHome {
		t.Fatal("Back did not restore Home")
	}
	if _, shown := tt.AccessByRole(ui.RoleGroup, "Sidebar"); shown {
		t.Fatal("Assistant overwrote the user's hidden-sidebar preference")
	}
}
