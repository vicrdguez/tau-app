package app

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

var (
	workA = Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "alpha", ID: 7}}
	workB = Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "beta", ID: 7}}
	workD = Route{Kind: RouteDecision, Decision: client.DecisionRef{Project: "alpha", ID: "w1:7:design#2"}}
)

// Bind real document handles for isolated shell mounts.
func installTestWorkspace(o *ShellOptions, s PairedSession, opts WorkspaceOptions) *WorkspaceState {
	o.Model = s.Model
	opts.WorkspaceFile, opts.JumpsFile = s.Server.WorkspaceFile(), s.Server.JumpsFile()
	opts.Client, opts.ServerURL, opts.Device = s.Client, s.Server.URL(), s.Server.Device()
	return InstallWorkspace(o, opts)
}

func workspaceServer(t *testing.T, snapshot string) local.Server {
	t.Helper()
	_, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Workspace, []byte(snapshot)); err != nil {
		t.Fatal(err)
	}
	return server
}

func workspaceTest(t *testing.T, width float32, server local.Server, initial Route, store *ui.Store[client.Model], opts WorkspaceOptions, wire func(*App, PairedSession) *client.Client, configure ...func(*ShellOptions)) (*ui.Tester, *App, *WorkspaceState) {
	t.Helper()
	keymap, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatalf("keymap: %v", err)
	}
	var a *App
	var w *WorkspaceState
	tt := ui.NewTester(func() {
		page := Screen{Ctx: keys.List, View: func(*App, Route) { ui.Text("Stage probe") }}
		conv := Screen{Ctx: keys.Conversation, View: page.View}
		s := PairedSession{Server: server, Model: store}
		if wire != nil {
			s.Client = wire(a, s)
			ui.OnCleanup(s.Client.Close)
		}
		o := ShellOptions{Model: store, Keys: keymap, Initial: initial, ReduceMotion: true,
			Pages: Pages{Start: page, Home: page, Faults: page, Conversations: page, Timeline: page,
				Projects: page, Metrics: page, Conversation: conv, Decision: page, Project: page},
		}
		for _, apply := range configure {
			apply(&o)
		}
		w = installTestWorkspace(&o, s, opts)
		a = Mount(o)
	}, width, 600)
	t.Cleanup(tt.Close)
	return tt, a, w
}

func workspaceKeys(tt *ui.Tester, codes ...ui.Key) {
	for _, k := range codes {
		tt.Key(0, k)
	}
}

func workspaceTextCount(tt *ui.Tester, s string) int {
	n := 0
	for _, v := range tt.Texts() {
		if v == s {
			n++
		}
	}
	return n
}

func TestFM1FM9FC15WorkspaceCountsAndStatusOnce(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[]}`)
	store := ui.NewStore(client.Model{InboxAt: client.Stamp{Present: true}, Link: client.Link{State: client.Retrying, EndReason: "stopping"},
		Inbox: []client.Decision{{Ref: workD.Decision, RequestedAt: client.Stamp{Millis: 9, Present: true}, Status: "open"},
			{Ref: client.DecisionRef{Project: "beta", ID: "x:7:design#1"}, RequestedAt: client.Stamp{Millis: 2, Present: true}, Status: "open"}},
	})
	at := client.Stamp{Present: true}
	store.Update(func(m *client.Model) {
		m.ProjectsAt = at
		m.Projects = []client.Project{{ID: "alpha", ConversationsAt: at, FaultsAt: at, Faults: []client.Fault{
			{Task: 8, EndedAt: client.Stamp{Millis: 30, Present: true}}, // newest, but hidden
			{Task: 9, EndedAt: client.Stamp{Millis: 20, Present: true}},
			{Task: 10, EndedAt: client.Stamp{Millis: 10, Present: true}},
		}},
			{ID: "beta", ConversationsAt: at, FaultsAt: at}}
		m.Conversations = []client.ConvRow{{Ref: workA.Conversation, State: client.Stopped}}
		m.Outbox = []client.Pending{{ID: "uncertain", State: "unknown"}, {ID: "queued", State: "waiting"}}
	})
	if err := server.Write(local.Home, []byte(`{"hiddenFaults":[{"Project":"alpha","Task":8}]}`)); err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Places, []byte(`{"conversations":{"filter":{"project":"beta","state":"running"}}}`)); err != nil {
		t.Fatal(err)
	}
	places := newTestListPlaces(server, PlaceOptions{})
	outbox := 0
	opts := WorkspaceOptions{
		Counts: places.Counts, ShowFailed: places.ShowFailed, FailureHidden: places.FailureHidden,
		Outbox: func(a *App) {
			outbox++
			a.Float(Float{Ctx: keys.Outbox, Title: "Outbox", Body: func() { ui.Text("Unknown write") }})
		},
	}
	tt, a, _ := workspaceTest(t, 1512, server, Route{Kind: RouteFaults}, store, opts, nil, func(o *ShellOptions) {
		pages := places.Screens()
		o.Pages.Home, o.Pages.Conversations = pages.Home, pages.Conversations
	})
	check := func(side bool) {
		t.Helper()
		if _, found := tt.AccessByRole(ui.RoleGroup, "Sidebar"); found != side {
			t.Fatalf("Sidebar accessible=%v, want %v", found, side)
		}
		for _, s := range []string{"◆ 2", "× 2", "? 1", "◷ server stopped · retrying"} {
			if n := workspaceTextCount(tt, s); n != 1 {
				t.Fatalf("%q drawn %d times: %q", s, n, tt.Texts())
			}
		}
		for _, name := range []string{"2 open decisions", "2 failures", "1 write without a reply"} {
			assertShellButton(t, tt, name, false)
		}
	}
	check(true)
	tt.Resize(1000, 600)
	check(true)
	tt.Resize(800, 600)
	check(false)
	tt.Key(ui.Ctrl, ui.KeyH)
	check(true)
	if a.Target(SidebarRegion) != (Target{Place: RouteHome}) || a.Focus() != SidebarRegion {
		t.Fatal("C-h did not focus the current Home row")
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	check(false)
	clickShell(t, tt, "2 open decisions")
	if a.Route().Decision.Project != "beta" || a.Focus() != StageRegion {
		t.Fatal("Needs tag did not land on the oldest decision")
	}
	clickShell(t, tt, "2 failures")
	if a.Route().Kind != RouteHome || a.Target(StageRegion) != (Target{Project: "alpha", Task: 9}) || !tt.HasExactText("Failed 2") {
		t.Fatalf("Failed tag did not land on the first visible failure: %+v %q", a.Target(StageRegion), tt.Texts())
	}
	a.Show(Route{Kind: RouteConversations})
	tt.Frame()
	if !tt.HasExactText("beta · running") {
		t.Fatalf("Failed tag changed the Conversations project or state filter: %q", tt.Texts())
	}
	clickShell(t, tt, "1 write without a reply")
	if outbox != 1 || !tt.HasExactText("OUTBOX") {
		t.Fatal("unknown tag did not open Outbox")
	}
}

func TestFK2FS5FM10WorkspaceIdentityOrderAndMarks(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[]}`)
	m := ui.NewStore(client.Model{InboxAt: client.Stamp{Present: true},
		Inbox:         []client.Decision{{Ref: workD.Decision, Title: "Inspect the proposal", Status: "open"}},
		Conversations: []client.ConvRow{{Ref: workB.Conversation, Name: "Beta original"}, {Ref: workA.Conversation, Name: "Alpha original"}},
	})
	tt, a, w := workspaceTest(t, 1280, server, Route{Kind: RouteHome}, m, WorkspaceOptions{}, nil)
	w.Track(workA)
	w.Track(workB)
	w.Track(workD) // joins Alpha, not the end of Beta
	w.Track(workA)
	tt.Frame()
	if a.Route().Kind != RouteHome || workspaceTextCount(tt, "Alpha original #7") != 1 || !tt.HasExactText("#2") || !tt.HasExactText("◆") {
		t.Fatalf("background receipt, identity suffix or open mark lost: %q", tt.Texts())
	}
	workspaceKeys(tt, ui.KeyBracketRight, ui.KeyB)
	if a.Route() != workA {
		t.Fatalf("cycle began at %+v, want Alpha", a.Route())
	}
	tt.Key(ui.Ctrl, ui.KeyH)
	m.Update(func(m *client.Model) {
		m.Conversations = []client.ConvRow{{Ref: workA.Conversation, Name: "Alpha from poll"}, {Ref: workB.Conversation, Name: "Beta original"}}
		m.Open = []client.Conv{{Ref: workA.Conversation, Name: "Alpha renamed", StreamLive: true, ReceivedAt: m.InboxAt}}
		m.Inbox = nil
		m.Decisions = []client.Decision{{Ref: workD.Decision, Title: "Inspect the proposal", Status: "superseded"}}
	})
	tt.Frame()
	if a.Focus() != SidebarRegion || a.Target(SidebarRegion).Conv != workA.Conversation || a.Route() != workA ||
		!tt.HasExactText("Alpha renamed #7") || tt.HasExactText("Alpha original #7") || tt.HasExactText("◆") {
		t.Fatalf("data changed focus/order or left a stale mark: %q", tt.Texts())
	}
	workspaceKeys(tt, ui.KeyJ, ui.KeyEnter)
	if a.Route() != workD || a.Focus() != StageRegion {
		t.Fatal("Alpha's decision was not next in the same group")
	}
	workspaceKeys(tt, ui.KeyBracketRight, ui.KeyB)
	if a.Route() != workB {
		t.Fatal("numeric identity collided across projects")
	}
}

// A refusal can arrive after the list named the decision, without a
// successful detail read. Retain that real label, but not the open mark.
func TestWorkspaceRetainsGoneDecisionLabelAndStop(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[{"project":"alpha","items":[{"kind":"decision","id":"w1:7:design#2"}]}]}`)
	m := ui.NewStore(client.Model{})
	tt, a, _ := workspaceTest(t, 1280, server, Route{Kind: RouteHome}, m, WorkspaceOptions{}, nil)
	m.Update(func(m *client.Model) {
		m.InboxAt = client.Stamp{Present: true}
		m.Inbox = []client.Decision{{Ref: workD.Decision, Title: "Review the plan", Status: "open"}}
	})
	tt.Frame()
	const name = "Review the plan #2"
	if row, ok := tt.AccessByRole(ui.RoleButton, name); !ok || row.Description != "open decision" {
		t.Fatalf("inbox did not name and mark the open item: %q", tt.Texts())
	}
	tt.Key(ui.Ctrl, ui.KeyH)
	workspaceKeys(tt, ui.Key6, ui.KeyJ) // Home, across the places and heading to the first open item
	if a.Target(SidebarRegion) != defaultTarget(workD) {
		t.Fatal("could not select the decision")
	}
	m.Update(func(m *client.Model) {
		m.Inbox = nil
		m.InboxAt.Millis++
		m.Decisions = []client.Decision{{Ref: workD.Decision, Refusal: client.Refusal{Code: "unknown_decision"}}}
	})
	tt.Frame()
	if row, ok := tt.AccessByRole(ui.RoleButton, name); !ok || row.Description != "gone from the server" || tt.HasExactText("◆") {
		t.Fatalf("gone decision lost its last title or kept its diamond: %q", tt.Texts())
	}
	if a.Route().Kind != RouteHome || a.Focus() != SidebarRegion || a.Target(SidebarRegion) != defaultTarget(workD) {
		t.Fatal("a remote update moved the route or cursor")
	}
}

func TestFM11WorkspaceCloseDraftAndRestart(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[]}`)
	draft := []byte(`{"kept":"draft belongs to its object"}`)
	if err := server.Write(local.ComposerDrafts, draft); err != nil {
		t.Fatal(err)
	}
	store := ui.NewStore(client.Model{})
	tt, a, w := workspaceTest(t, 1280, server, Route{Kind: RouteHome}, store, WorkspaceOptions{}, nil)
	w.Track(workA)
	w.Track(workB)
	a.Navigate(workA)
	anchor := Target{Conv: workA.Conversation, Entry: 83, Call: "tool-2"}
	a.SetTarget(StageRegion, anchor)
	workspaceKeys(tt, ui.KeySpace, ui.KeyT, ui.KeyD)
	workspaceKeys(tt, ui.KeySpace, ui.KeyT, ui.KeyB)
	a.Navigate(workB)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyH)
	workspaceKeys(tt, ui.Key2, ui.KeyK, ui.KeyX) // cross Beta's heading to close Alpha
	if a.Route() != workB || a.Focus() != SidebarRegion {
		t.Fatal("closing an inactive item moved the stage or took the keys")
	}
	workspaceKeys(tt, ui.KeyX) // close the shown item; no open items remain
	if a.Route().Kind != RouteHome || a.Focus() != StageRegion {
		t.Fatal("closing last item did not fall back to Home")
	}
	if got, err := server.Read(local.ComposerDrafts); err != nil || !bytes.Equal(got, draft) {
		t.Fatalf("close touched the draft: %v %q", err, got)
	}
	a.Navigate(workA)
	a.SetTarget(StageRegion, anchor)
	a.Navigate(workB)
	tt.Frame()
	tt2, b, w2 := workspaceTest(t, 1280, server, Route{Kind: RouteHome}, store, WorkspaceOptions{}, nil)
	if !w2.DetailsVisible() || tt2.HasExactText("Open") || tt2.HasExactText("OPEN") {
		t.Fatal("device visibility choices did not survive")
	}
	tt2.Key(ui.Ctrl, ui.KeyO)
	if b.Route() != workA || b.Target(StageRegion) != anchor {
		t.Fatalf("persistent jumplist did not restore the last anchor: %+v %+v", b.Route(), b.Target(StageRegion))
	}
	b.Show(Route{Kind: RouteHome})
	workspaceKeys(tt2, ui.KeyBracketRight, ui.KeyB, ui.KeyBracketLeft, ui.KeyB)
	if b.Route() != workA || b.Target(StageRegion) != anchor {
		t.Fatal("open item cursor did not survive restart")
	}
}

func TestWorkspaceOpenTreeExpansionRestart(t *testing.T) {
	const legacy = `{"sidebarVisible":false,"sidebarWidth":248,"detailsVisible":true,"groups":[
		{"project":"alpha","items":[{"kind":"conversation","id":9},{"kind":"conversation","id":7},{"kind":"conversation","id":13},{"kind":"conversation","id":11}]},
		{"project":"beta","items":[{"kind":"conversation","id":9}]},
		{"project":"gamma","folded":true,"items":[{"kind":"project"},{"kind":"conversation","id":9}]}
	]}`
	root := t.TempDir()
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
	dir := filepath.Join(root, "profile")
	profile, err := local.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := profile.Remember("https://example.test", "tree-test", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Workspace, []byte(legacy)); err != nil {
		t.Fatal(err)
	}
	restart := func() local.Server {
		t.Helper()
		p, err := local.Open(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		s, ok, err := p.Current()
		if !ok || err != nil {
			t.Fatalf("reopen profile: ok=%t, err=%v", ok, err)
		}
		return s
	}
	read := func(s local.Server) *WorkspaceState {
		return installTestWorkspace(&ShellOptions{}, PairedSession{Server: s}, WorkspaceOptions{})
	}
	child, other, otherChild := treeConv("alpha", 9), treeConv("alpha", 11), treeConv("alpha", 13)
	betaChild, gammaChild := treeConv("beta", 9), treeConv("gamma", 9)
	gammaRoot := treeConv("gamma", 7)
	m := client.Model{Conversations: []client.ConvRow{
		polled("alpha", 7, 0, "First", client.Idle), polled("alpha", 9, 7, "First child", client.Idle),
		polled("alpha", 11, 0, "Second", client.Idle), polled("alpha", 13, 11, "Second child", client.Idle),
		polled("beta", 7, 0, "Same ID in Beta", client.Idle), polled("beta", 9, 7, "Beta child", client.Idle),
		polled("gamma", 7, 0, "Gamma", client.Idle), polled("gamma", 9, 7, "Gamma child", client.Idle),
	}}
	alpha, beta, gamma := groupHeading("alpha"), groupHeading("beta"), groupHeading("gamma")
	w := read(server)
	wantTreeRows(t, w.openTree(&m), alpha, defaultTarget(workA), defaultTarget(other), beta, defaultTarget(workB), gamma)
	w.items.SetConversationExpanded(workA.Conversation, true)
	w.saveItems()
	w.items.SetConversationExpanded(other.Conversation, true)
	w.saveItems()
	w = read(restart())
	wantTreeRows(t, w.openTree(&m), alpha, defaultTarget(workA), defaultTarget(child), defaultTarget(other), defaultTarget(otherChild), beta, defaultTarget(workB), gamma)
	w.items.SetConversationExpanded(other.Conversation, false)
	w.saveItems()

	// Restart without the poll, then close the real root. A save during the gap
	// must not prune the expansion that its surviving child will use later.
	tt, a, w := workspaceTest(t, 1280, restart(), workA, ui.NewStore(client.Model{}), WorkspaceOptions{}, nil)
	wantTreeRows(t, w.openTree(&client.Model{}), alpha, defaultTarget(child), defaultTarget(workA), defaultTarget(otherChild), defaultTarget(other), beta, defaultTarget(betaChild), gamma)
	w.close(a, Run{})
	if slices.Contains(w.itemRoutes(), workA) || !slices.Contains(w.itemRoutes(), child) {
		t.Fatalf("closing root changed the wrong real routes: %v", w.itemRoutes())
	}
	tt.Close()

	w = read(restart())
	tree := w.openTree(&m)
	rows := wantTreeRows(t, tree, alpha, defaultTarget(workA), defaultTarget(child), defaultTarget(other), beta, defaultTarget(workB), gamma)
	if rows[1].Actual || rows[1].Route != workA || !rows[6].Actual || !rows[6].Folded {
		t.Fatalf("root should be context, and the legacy project should stay open and folded: %+v, %+v", rows[1], rows[6])
	}
	if got := rows[6].HiddenRoutes(); !slices.Equal(got, []Route{gammaChild}) {
		t.Fatalf("folded project's hidden routes = %v; want its real child only", got)
	}
	for _, target := range []Target{defaultTarget(gammaRoot), defaultTarget(gammaChild)} {
		if got := nearestSidebarTarget(tree, target); got != gamma {
			t.Fatalf("nearest to %v in folded project = %v, want heading", target, got)
		}
	}
	if w.sidebarVisible || w.sidebarWidth != 248 || !w.DetailsVisible() {
		t.Fatal("saving choices did not preserve legacy workspace settings")
	}

	// Removing the last actual item removes the group and its choice; reopening
	// the same project should not resurrect either the old fold or a fake item.
	tt, a, w = workspaceTest(t, 1280, restart(), betaChild, ui.NewStore(m), WorkspaceOptions{}, nil)
	w.items.SetConversationExpanded(workB.Conversation, true)
	w.saveItems()
	wantTreeRows(t, w.openTree(&m), alpha, defaultTarget(workA), defaultTarget(child), defaultTarget(other), beta, defaultTarget(workB), defaultTarget(betaChild), gamma)
	w.close(a, Run{})
	tt.Close()
	w = read(restart())
	wantTreeRows(t, w.openTree(&m), alpha, defaultTarget(workA), defaultTarget(child), defaultTarget(other), gamma)
	w.Track(betaChild)
	wantTreeRows(t, w.openTree(&m), alpha, defaultTarget(workA), defaultTarget(child), defaultTarget(other), gamma, beta, defaultTarget(workB))
}

func TestWorkspaceDoesNotOverwriteUnreadableState(t *testing.T) {
	bad := `{"sidebarVisible":"broken","groups":[]}`
	server := workspaceServer(t, bad)
	badJumps := []byte(`{"entries":3}`)
	if err := server.Write(local.Jumps, badJumps); err != nil {
		t.Fatal(err)
	}
	tt, a, w := workspaceTest(t, 1200, server, Route{Kind: RouteHome}, ui.NewStore(client.Model{}), WorkspaceOptions{}, nil)
	w.Track(workA)
	a.Navigate(workA)
	workspaceKeys(tt, ui.KeySpace, ui.KeyT, ui.KeyD)
	for doc, want := range map[local.Document]string{local.Workspace: bad, local.Jumps: string(badJumps)} {
		if got, err := server.Read(doc); err != nil || string(got) != want {
			t.Fatalf("%s was overwritten: %q %v", doc, got, err)
		}
	}
}

func TestWorkspaceFindAndPeekUseSelectedTarget(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[]}`)
	findCalls := 0
	find := func(a *App, _ Run) {
		findCalls++
		a.Float(Float{Ctx: keys.Picker, Title: "Find", Body: func() { ui.Text("Find reader") }})
	}
	opts := WorkspaceOptions{
		Peek: func(_ *App, shown func() PlacePeek) {
			ui.Text(func() string { return "Peek reader: " + string(shown().Conversation.Project) })
		},
	}
	tt, a, w := workspaceTest(t, 800, server, Route{Kind: RouteHome}, ui.NewStore(client.Model{}), opts, nil, func(o *ShellOptions) {
		o.Global = map[keys.CommandID]Handler{"find.object": find}
	})
	w.Track(workA)
	w.Track(workB)
	tt.Key(ui.Ctrl, ui.KeyH)
	workspaceKeys(tt, ui.KeyK, ui.KeyEnter) // Find above Home
	if findCalls != 1 || a.Focus() != FloatRegion || !tt.HasExactText("Find reader") {
		t.Fatal("distinct Find row did not open the picker")
	}
	workspaceKeys(tt, ui.KeyEscape)
	a.Show(workA)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyH)
	tt.Key(ui.Shift, ui.KeyK)
	if a.Focus() != FloatRegion || !a.CursorActive(SidebarRegion) || !tt.HasExactText("Peek reader: alpha") {
		t.Fatalf("sidebar K did not borrow the pinned selection: %q", tt.Texts())
	}
	workspaceKeys(tt, ui.KeyJ)
	if a.Target(SidebarRegion).Conv != workB.Conversation || a.Route() != workA || tt.HasExactText("Peek reader: alpha") || tt.HasExactText("Peek reader: beta") {
		t.Fatal("peek movement changed the stage or did not debounce the reader")
	}
	tt.Advance(400 * time.Millisecond)
	if !tt.HasExactText("Peek reader: beta") {
		t.Fatalf("peek reader did not follow the sidebar: %q", tt.Texts())
	}
	workspaceKeys(tt, ui.KeyEnter)
	if a.Focus() != StageRegion || a.Route() != workB {
		t.Fatal("peek Enter did not open the pinned item on the stage")
	}
}

func TestFM13FC7WorkspaceServerShowsActualDemoStreams(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":false,"groups":[]}`)
	store := ui.NewStore(client.Model{})
	tt, a, _ := workspaceTest(t, 800, server, Route{Kind: RouteHome}, store, WorkspaceOptions{}, func(_ *App, s PairedSession) *client.Client {
		ctx := ui.Current()
		// Native key presses each advance a tester frame. Hold initial demo
		// delivery long enough to read Server before its first real frame.
		ready := ctx.Now().Add(500 * time.Millisecond)
		after := func(d time.Duration, fn func()) func() {
			return ctx.After(max(d, ready.Sub(ctx.Now())), fn)
		}
		c := client.DemoWithScenario(design.Fixture, client.Env{Local: s.Server, Now: ctx.Now, After: after, Post: ctx.Post, Commit: s.Model.Update}, client.DemoRevoked)
		c.Show(client.Stage, client.ConvRef{Project: "notes-cli", ID: 4})
		c.Show(client.Peek, client.ConvRef{Project: "render-core", ID: 3})
		return c
	})
	if !tt.HasExactText("○ connecting") {
		t.Fatal("launch claimed a calm server")
	}
	workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyS)
	if !tt.HasExactText("SERVER") || !tt.HasExactText("Inbox") || !tt.HasExactText("waiting for connection") || tt.HasExactText("live") {
		t.Fatalf("server before receiving a frame: %q", tt.Texts())
	}
	tt.Advance(600 * time.Millisecond)
	if !tt.HasExactText("SERVER") || !tt.HasExactText("Inbox") || !tt.HasExactText("live") || !tt.HasExactText("protocol 1") || tt.HasExactText("○ connecting") {
		t.Fatalf("live inbox missing: %q", tt.Texts())
	}
	for _, value := range []string{"notes-cli #4 · live", "render-core #3 · live"} {
		if !tt.HasExactText(value) {
			t.Fatalf("missing independent open stream %q: %q", value, tt.Texts())
		}
	}
	workspaceKeys(tt, ui.KeyQ)
	if a.Focus() != StageRegion {
		t.Fatal("Server q did not restore stage focus")
	}
	tt.Advance(2 * time.Second)
	if !tt.HasExactText("× revoked") || !tt.HasText("Nothing more is sent") || a.Focus() != StageRegion || a.Route().Kind != RouteHome {
		t.Fatalf("revocation hid the state or stole focus: %q", tt.Texts())
	}
}

func TestFM13WorkspaceOfflineFirstNoticeAndRecovery(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":false,"groups":[]}`)
	model := ui.NewStore(client.Model{})
	tt, a, _ := workspaceTest(t, 800, server, Route{Kind: RouteHome}, model, WorkspaceOptions{}, nil)
	model.Update(func(m *client.Model) { m.Link = client.Link{State: client.Offline, At: client.Stamp{Present: true}} })
	tt.Frame()
	if !tt.HasText("Offline since") || tt.HasText("showing the state as of then") {
		t.Fatalf("first offline band claimed a cached frame: %q", tt.Texts())
	}
	tt.Key(ui.Ctrl, ui.KeyH)
	model.Update(func(m *client.Model) {
		m.Link = client.Link{State: client.LiveLink, LastReceived: client.Stamp{Present: true}}
		m.InboxAt = m.Link.LastReceived
	})
	tt.Frame()
	if tt.HasText("Offline since") || a.Focus() != SidebarRegion || a.Route().Kind != RouteHome {
		t.Fatalf("recovery left a stale notice or moved focus: %s", strings.Join(tt.Texts(), " | "))
	}
}
