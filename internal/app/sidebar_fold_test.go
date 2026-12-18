package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

const foldWorkspace = `{"sidebarVisible":true,"groups":[
  {"project":"alpha","items":[{"kind":"conversation","id":7},{"kind":"decision","id":"w1:7:design#2"},{"kind":"project"}]},
  {"project":"beta","items":[{"kind":"conversation","id":7}]},
  {"project":"gamma","items":[{"kind":"conversation","id":3}]}
]}`

var foldGamma = Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "gamma", ID: 3}}

func foldModel() *ui.Store[client.Model] {
	return ui.NewStore(client.Model{
		ProjectsAt: client.Stamp{Present: true}, InboxAt: client.Stamp{Present: true},
		Projects: []client.Project{{ID: "alpha"}, {ID: "beta"}, {ID: "gamma"}},
		Conversations: []client.ConvRow{
			{Ref: workA.Conversation, Name: "Review the failed migration with a very long conversation label", State: client.Failed},
			{Ref: workB.Conversation, Name: "Hidden needles from the running conversation", State: client.Running},
			{Ref: foldGamma.Conversation, Name: "Review the Gamma follow-up"},
		},
		Inbox: []client.Decision{{Ref: workD.Decision, Title: "Confirm the compatibility decision with a very long label", Status: "open"}},
	})
}

func foldHeading(t *testing.T, tt *ui.Tester, project string, expanded bool) ui.Rect {
	t.Helper()
	name := "Open items for " + project
	description := "Collapsed"
	if expanded {
		description = "Expanded"
	}
	b, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok || b.Expanded != expanded || b.Description != description || b.Disabled || !b.Focusable {
		t.Fatalf("%q disclosure: %+v (present=%t), want expanded=%t, description %q, and enabled", name, b, ok, expanded, description)
	}
	return b.Bounds
}

func foldAt(t *testing.T, a *App, want Target, stage Route) {
	t.Helper()
	if a.Focus() != SidebarRegion || a.Target(SidebarRegion) != want || a.Route() != stage {
		t.Fatalf("want Sidebar at %+v over %+v; got %v %+v over %+v", want, stage, a.Focus(), a.Target(SidebarRegion), a.Route())
	}
}

func TestSidebarFoldPointerKeepsStartEditor(t *testing.T) {
	a, tt := coverageWorkspace(t, 1512, nil)
	press := func(s string) { coveragePress(t, tt, s) }
	const editor = "What do you want to work on?"
	tt.Type("A live Start draft")
	box := foldHeading(t, tt, "render-core", true)
	tt.ClickAt(box.Center())
	foldHeading(t, tt, "render-core", false)
	if a.Focus() != StageRegion || a.Route().Kind != RouteStart || !tt.Focused(editor) || !tt.HasExactText("INSERT") {
		t.Fatal("pointer disclosure took the native editor or changed the route or key mode")
	}
	tt.Type(" stays put")
	if f, ok := tt.AccessByRole(ui.RoleTextField, editor); !ok || f.Value != "A live Start draft stays put" {
		t.Fatalf("draft or insertion point changed: %+v", f)
	}
	tt.ClickAt(foldHeading(t, tt, "render-core", false).Center())
	foldHeading(t, tt, "render-core", true)
	press("<Esc><C-h>]g]gjK") // the expanded Start journey must still reach the first item
	tt.Advance(300 * time.Millisecond)
	if a.Focus() != FloatRegion || !tt.HasExactText("PEEK") || a.Route().Kind != RouteStart {
		t.Fatal("expanded ]g ]g j no longer reaches the first conversation for Peek")
	}
	press("<Esc><CR>")
	if a.Route().Kind != RouteConversation || !tt.HasText("Port the config loader from JSON to TOML") {
		t.Fatal("Enter after Peek did not open the first expanded conversation")
	}
}

func TestSidebarFoldNavigation(t *testing.T) {
	server := workspaceServer(t, foldWorkspace)
	profile := local.Memory()
	places := newTestListPlaces(server, PlaceOptions{})
	peek := func(_ *App, read func() PlacePeek) { ui.Text(func() string { return "Peek: " + read().Title }) }
	tt, a, _ := workspaceTest(t, 1280, server, workD, foldModel(), WorkspaceOptions{Places: places, Peek: peek}, nil,
		func(o *ShellOptions) { InstallCommands(o, profile) })
	press := func(s string) { coveragePress(t, tt, s) }
	project := Route{Kind: RouteProject, Project: "alpha"}
	at := func(want Target) { t.Helper(); foldAt(t, a, want, workD) }

	press("<C-h>za")
	box := foldHeading(t, tt, "alpha", false)
	alpha := a.Target(SidebarRegion)
	if alpha == defaultTarget(project) || alpha == defaultTarget(workD) || a.Route() != workD || a.Focus() != SidebarRegion {
		t.Fatalf("za did not replace the pinned item with a distinct heading: %+v", alpha)
	}
	for _, fragment := range []string{"Review the failed migration", "Confirm the compatibility decision"} {
		if tt.HasText(fragment) {
			t.Fatalf("folded child still drawn: %q", fragment)
		}
	}
	heading := sidebarOpenButton(t, tt, "alpha")
	if heading.Description != "open decision, failed" || heading.Bounds.Y != box.Y {
		t.Fatalf("folded heading lost its aggregate or name action: %+v", heading)
	}
	press("<C-l>")
	want := a.Color("surface.current") // current-row token in the default tau-ink theme
	if got := tt.Image().RGBAAt(int(heading.Bounds.X+heading.Bounds.W/2), int(box.Center().Y)); got.R != want.R || got.G != want.G || got.B != want.B {
		t.Fatalf("folded heading lost the current highlight when unfocused: %v", got)
	}
	press("<C-h>")
	at(alpha)
	press("K")
	if a.Focus() != FloatRegion || !tt.HasExactText("Peek: alpha") {
		t.Fatal("the real project on a folded heading was not peekable")
	}
	press("<Esc>")
	press(":")
	tt.Type("hide")
	press("<CR>")
	if !tt.HasText("only failures can be hidden") {
		t.Fatalf(":hide acted on the folded group: %q", tt.Texts())
	}
	press("<Esc>")
	at(alpha)
	press("/")
	tt.Type("failed migration")
	press("<CR>")
	at(alpha)
	if !tt.HasExactText("No matching rows.") {
		t.Fatal("Sidebar search included a folded conversation")
	}
	press("/")
	tt.Type("alpha")
	press("<CR>")
	at(alpha)
	if tt.HasExactText("No matching rows.") {
		t.Fatal("Sidebar search omitted the folded heading")
	}
	gs(tt)
	// New, Find, five places, three headings, Beta and Gamma items, Server.
	hints := paintedHints(tt, a)
	if len(hints) != 13 {
		t.Fatalf("wanted hints for only thirteen visible navigable stops, got %d", len(hints))
	}
	label := ""
	for _, hint := range hints {
		if heading.Bounds.Contains(hint.box.Center()) {
			label = hint.label
		}
	}
	if label == "" {
		t.Fatal("folded heading did not paint a hint")
	}
	typeHint(tt, label)
	at(alpha)
	press("j")
	at(groupHeading("beta"))
	press("kza")
	at(alpha) // expanding keeps the heading under the cursor
	foldHeading(t, tt, "alpha", true)
	press("j")
	at(defaultTarget(workA))
	press("]g[g")
	at(alpha)
	press("l")
	if a.Route() != project || a.Focus() != StageRegion {
		t.Fatal("heading name did not open the Project page")
	}

	press("<C-h>]gza") // fold Beta independently while the stage stays on Alpha
	foldHeading(t, tt, "beta", false)
	foldHeading(t, tt, "alpha", true)
	press("[gKj") // Peek skips headings without real items and hidden items
	for range 2 {
		press("j")
	}
	tt.Advance(350 * time.Millisecond)
	if a.Focus() != FloatRegion || a.Target(SidebarRegion) != defaultTarget(foldGamma) || !tt.HasExactText("Peek: Review the Gamma follow-up") {
		t.Fatalf("Peek j did not skip folded Beta: %q", tt.Texts())
	}
	for range 3 {
		press("k")
	}
	tt.Advance(350 * time.Millisecond)
	if a.Target(SidebarRegion) != alpha || !tt.HasExactText("Peek: alpha") {
		t.Fatal("Peek k did not skip folded Beta and return to the real project heading")
	}
	press("K]b")
	if a.Route() != workB || a.Focus() != StageRegion {
		t.Fatal("]b skipped the hidden Beta item")
	}
	press("]b[b")
	if a.Route() != workB {
		t.Fatal("[b skipped the hidden Beta item")
	}
	press("<C-h>za")
	foldAt(t, a, groupHeading("beta"), workB)
	press("<leader>hk")
	tt.Type("toggle fold")
	if !tt.HasExactText("toggle fold") || !tt.HasExactText("sidebar · Normal") || !tt.HasExactText("za") {
		t.Fatalf("Keys help omitted Sidebar za: %q", tt.Texts())
	}
}

func TestSidebarFoldCloseAndJump(t *testing.T) {
	tt, a, _ := workspaceTest(t, 1280, workspaceServer(t, foldWorkspace), Route{Kind: RouteHome}, foldModel(), WorkspaceOptions{}, nil)
	press := func(s string) { coveragePress(t, tt, s) }
	home := Route{Kind: RouteHome}
	press("<C-h>2]gj")
	foldAt(t, a, defaultTarget(workB), home)
	gs(tt)
	typeHint(tt, hintAt(t, tt, a, "Server")) // creates a jump from Beta's item
	tt.ClickAt(foldHeading(t, tt, "beta", true).Center())
	press("<C-o>")
	foldHeading(t, tt, "beta", false)
	beta := a.Target(SidebarRegion)
	if beta == defaultTarget(workB) || beta == (Target{Sidebar: SidebarServer}) {
		t.Fatal("jump to a now-hidden child didn't land on its heading")
	}
	press("x") // Beta is a context-only heading
	foldAt(t, a, beta, home)
	if !tt.HasExactText("Only open items can be closed") {
		t.Fatal("x treated a context heading as an open item")
	}
	gs(tt)
	typeHint(tt, hintAt(t, tt, a, "Server")) // creates a jump from the folded heading
	tt.ClickAt(foldHeading(t, tt, "beta", false).Center())
	press("<C-o>")
	foldAt(t, a, beta, home) // heading is still a stop after expanding
	press("za[gx")           // close the real Alpha project without closing its members
	foldAt(t, a, beta, home)
	foldHeading(t, tt, "beta", false)
	sidebarOpenButton(t, tt, "Confirm the compatibility decision with a very long label #2")
}

func TestSidebarFoldWorkspaceRestart(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
	profile, err := local.Open(filepath.Join(root, "profile"), nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := profile.Remember("https://example.test", "fold-test", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Workspace, []byte(foldWorkspace)); err != nil {
		t.Fatal(err)
	}
	m := foldModel()
	mount := func(server local.Server) (*ui.Tester, *App) {
		t.Helper()
		tt, a, _ := workspaceTest(t, 1280, server, workB, m, WorkspaceOptions{}, nil, func(o *ShellOptions) { InstallCommands(o, local.Memory()) })
		return tt, a
	}
	tt, _ := mount(server)
	foldHeading(t, tt, "beta", true) // legacy snapshot has no folded field
	coveragePress(t, tt, "<C-h>za")
	foldHeading(t, tt, "beta", false)
	m.Update(func(m *client.Model) {
		m.Conversations = append([]client.ConvRow(nil), m.Conversations...)
		m.Conversations[1].Name = "Renamed while folded"
	})
	tt.Frame()
	m.Update(func(m *client.Model) {
		m.Open = []client.Conv{{Ref: workB.Conversation, StreamRefusal: client.Refusal{Code: "unknown_conversation"}}}
	})
	tt.Frame()
	tt.Close()

	profile, err = local.Open(filepath.Join(root, "profile"), nil)
	if err != nil {
		t.Fatal(err)
	}
	server, ok, err := profile.Current()
	if err != nil || !ok {
		t.Fatalf("reopen profile: ok=%t, err=%v", ok, err)
	}
	tt, a := mount(server)
	foldHeading(t, tt, "alpha", true)
	foldHeading(t, tt, "beta", false)
	requireResizeLayout(t, tt, 248, 248, 1032)
	coveragePress(t, tt, "<C-h>zaj")
	foldAt(t, a, defaultTarget(workB), workB)
	if !tt.HasExactText("Renamed while folded #7") {
		t.Fatal("folding stopped background label retention")
	}
	coveragePress(t, tt, "za<C-l>:")
	tt.Type("q")
	coveragePress(t, tt, "<CR>") // close the current hidden item, not the heading
	if a.Route() != foldGamma || tt.HasText("beta") {
		t.Fatalf("closing the last hidden item didn't remove its group: %v %q", a.Route(), tt.Texts())
	}
	tt.Close()
	tt, _ = mount(server) // opening Beta anew after restart must not restore the old fold
	foldHeading(t, tt, "beta", true)
}

func TestSidebarFoldInvalidSnapshotIsKept(t *testing.T) {
	const invalid = `{"sidebarVisible":true,"groups":[{"project":"beta","folded":"yes","items":[{"kind":"project"}]}]}`
	server := workspaceServer(t, invalid)
	tt, _, _ := workspaceTest(t, 1280, server, workA, foldModel(), WorkspaceOptions{}, nil)
	coveragePress(t, tt, "<C-h>za")
	foldHeading(t, tt, "alpha", false)
	if got, err := server.Read(local.Workspace); err != nil || string(got) != invalid {
		t.Fatalf("invalid folded field was silently overwritten: %s (%v)", got, err)
	}
}

func TestSidebarFoldNativeEvidence(t *testing.T) {
	if *nativeEvidence == "" {
		t.Skip("requires -visual-out for review captures")
	}
	if err := validateNativeOutput(); err != nil {
		t.Fatal(err)
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	tt, _, _ := workspaceTest(t, 1280, workspaceServer(t, foldWorkspace), workD, foldModel(), WorkspaceOptions{}, nil)
	capture := func(name string) {
		t.Helper()
		if err := writeNativePNG(filepath.Join(*nativeEvidence, "sidebar-fold", name+".png"), tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	foldHeading(t, tt, "alpha", true)
	requireResizeLayout(t, tt, 248, 248, 1032)
	capture("default-expanded")
	coveragePress(t, tt, "<C-h>za")
	foldHeading(t, tt, "alpha", false)
	capture("default-folded-current")
	tt.PressButton(ui.Point{X: 246, Y: 60}, 0, 1)
	tt.ReleaseButton(ui.Point{X: 426, Y: 60}, 0)
	requireResizeLayout(t, tt, 428, 428, 852)
	coveragePress(t, tt, "za<C-l>")
	foldHeading(t, tt, "alpha", true)
	capture("resized-expanded")
	tt.Resize(720, 600)
	coveragePress(t, tt, "<C-h>]gza")
	requireResizeLayout(t, tt, 360, 0, 720)
	foldHeading(t, tt, "beta", false)
	foldHeading(t, tt, "alpha", true)
	capture("narrow-overlay-mixed")
}
