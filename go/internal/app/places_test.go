package app

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

// FM1/2/4/5/7/8/13: don't count partially known, hidden or stopped work;
// don't confuse an elapsed time or a filtered list with the Home totals.
// FK1/2/9: keys use the drawn ID, and incoming data can't take the sidebar's
// keys. Test physical keys rather than invoking handlers (native Enter is a
// separate activation path on mygo lists).
// FS5: long labels and whole optional slots must not eat the identity.

var placeStamp = client.Stamp{Present: true, Millis: 10}
var placeA = client.ConvRef{Project: "orchard", ID: 1}
var placeB = client.ConvRef{Project: "orchard", ID: 2}
var placeC = client.ConvRef{Project: "orchard", ID: 3}

func placeModel() client.Model {
	return client.Model{InboxAt: placeStamp, ProjectsAt: placeStamp, Projects: []client.Project{{ID: "orchard", ConversationsAt: placeStamp, FaultsAt: placeStamp, Timeline: client.Conv{ReceivedAt: placeStamp, Ref: client.ConvRef{Project: "orchard", ID: 91}}}, {ID: "north", ConversationsAt: placeStamp, FaultsAt: placeStamp, Timeline: client.Conv{ReceivedAt: placeStamp, Ref: client.ConvRef{Project: "north", ID: 91}}}}, Conversations: []client.ConvRow{{Ref: placeA, Name: "First change", State: client.Failed}, {Ref: placeB, Name: "Second change", State: client.Running}, {Ref: placeC, Name: "Third change", State: client.Stopped}}}
}

func placeServer(t *testing.T) local.Server {
	t.Helper()
	s, err := local.Memory().Remember("http://localhost:23456", "tester", "token")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mountPlaces(t *testing.T, model *ui.Store[client.Model], places *ListPlaces, kind RouteKind, width float32, override string, sidebar bool, starts ...func(*App)) (*ui.Tester, *App) {
	t.Helper()
	m, problems, err := keys.Load(design.Keymap, []byte(override))
	if err != nil || len(problems) != 0 {
		t.Fatal(err, problems)
	}
	var a *App
	detail := Screen{Ctx: keys.Conversation, View: func(_ *App, r Route) { ui.Text("Detail route") }}
	pages := places.Screens()
	pages.Conversation, pages.Decision, pages.Project = detail, detail, detail
	tt := ui.NewTester(func() {
		a = Mount(ShellOptions{Model: model, Keys: m, Pages: pages, Initial: Route{Kind: kind}, ReduceMotion: true, SidebarVisible: sidebar, Sidebar: Screen{Ctx: keys.List, View: func(*App, Route) { ui.Text("Test sidebar") }}})
		for _, start := range starts {
			start(a)
		}
		places.Observe(a)
	}, width, 800)
	tt.Frame()
	return tt, a
}

func placeText(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	if !slices.Contains(tt.Texts(), want) {
		t.Fatalf("missing %q in %v", want, tt.Texts())
	}
}

func placeKey(tt *ui.Tester, k ...ui.Key) {
	for _, key := range k {
		tt.Key(0, key)
	}
}

func TestFM13FM2HomeBeforeFirstFramesAndCalm(t *testing.T) {
	m := ui.NewStore(client.Model{})
	p := NewListPlaces(PlaceOptions{Server: placeServer(t)})
	tt, a := mountPlaces(t, m, p, RouteHome, 720, "", false)
	placeText(t, tt, "Home")
	placeText(t, tt, "Nothing received from the server yet")
	if c := p.Counts(a); c.NeedsKnown || c.FailedKnown {
		t.Fatal(c)
	}
	m.Update(func(m *client.Model) { m.InboxAt = placeStamp; m.Projects = []client.Project{{ID: "orchard"}} })
	tt.Frame()
	placeText(t, tt, "Nothing received from the server yet")
	m.Update(func(m *client.Model) { *m = placeModel(); m.Conversations = nil })
	tt.Frame()
	placeText(t, tt, "Nothing needs you")
	placeText(t, tt, "No events yet. Bare conversations write none.")
	if c := p.Counts(a); !c.NeedsKnown || !c.FailedKnown || c.Needs != 0 || c.Failed != 0 {
		t.Fatal(c)
	}
}

func TestFM4FM8HideFailsUntilNextRun(t *testing.T) {
	server := placeServer(t)
	m := ui.NewStore(placeModel())
	p := NewListPlaces(PlaceOptions{Server: server})
	tt, a := mountPlaces(t, m, p, RouteHome, 720, "", false)
	placeText(t, tt, "Failed 1")
	placeKey(tt, ui.KeyX)
	tt.Frame()
	if c := p.Counts(a); c.Failed != 0 {
		t.Fatal(c)
	}
	if b, err := server.Read(local.Home); err != nil || len(b) == 0 {
		t.Fatalf("hide not persisted: %s %v", b, err)
	}
	change := func(state client.RunState) {
		m.Update(func(m *client.Model) {
			m.Conversations = slices.Clone(m.Conversations)
			m.Conversations[0].State = state
		})
		tt.Frame()
	}
	change(client.Failed)
	if p.Counts(a).Failed != 0 {
		t.Fatal("same failure reappeared")
	}
	change(client.Running)
	change(client.Failed)
	placeText(t, tt, "Failed 1")
	change(client.Stopped)
	if p.Counts(a).Failed != 0 {
		t.Fatal("stop counted as failure")
	}
	ref := client.DecisionRef{Project: "orchard", ID: "w:1:review#1"}
	m.Update(func(m *client.Model) {
		m.Projects = slices.Clone(m.Projects)
		m.Projects[0].Faults = []client.Fault{{Task: 19, Decision: ref, Conv: placeA, Kind: "Previous fault"}, {Task: 20, Decision: ref, Conv: placeA, Kind: "New failure"}}
	})
	tt.Frame()
	placeText(t, tt, "Failed 2")
	p.FaultRestarted(a, ref, 19)
	tt.Frame()
	placeText(t, tt, "Failed 1")
	placeText(t, tt, "New failure")
	if tt.HasExactText("Previous fault") {
		t.Fatal("successful resend did not hide the prior task")
	}
}

func TestFM5SinceCountsOnlyTimedFactsOnThisDevice(t *testing.T) {
	server := placeServer(t)
	m := ui.NewStore(placeModel())
	p := NewListPlaces(PlaceOptions{Server: server})
	tt, a := mountPlaces(t, m, p, RouteHome, 999, "", false)
	p.WindowFocused(a, false)
	tt.Advance(6 * time.Minute)
	after := client.Stamp{Millis: a.ctx.Now().UnixMilli(), Present: true}
	m.Update(func(m *client.Model) {
		m.Inbox = []client.Decision{{Ref: client.DecisionRef{Project: "orchard", ID: "w:2:q#1"}, Status: "open", RequestedAt: after}, {Ref: client.DecisionRef{Project: "orchard", ID: "w:2:q#2"}, Status: "open"}}
	})
	p.WindowFocused(a, true)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ")
	if !strings.Contains(joined, "on this device") || !strings.Contains(joined, "1 new for you") || strings.Contains(joined, "2 new for you") || strings.Contains(joined, "1 new fault") {
		t.Fatal(joined)
	}
}

func TestFM7PlaceFilterKeyboardAndRestoreIndependently(t *testing.T) {
	server := placeServer(t)
	m := ui.NewStore(placeModel())
	p := NewListPlaces(PlaceOptions{Server: server})
	tt, a := mountPlaces(t, m, p, RouteConversations, 720, "", true)
	tt.Key(ui.Ctrl, ui.KeyH)
	if a.Focus() != SidebarRegion {
		t.Fatal("sidebar did not take keys")
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	placeKey(tt, ui.KeySpace, ui.KeyP, ui.KeyF)
	placeText(t, tt, "all projects")
	if a.Focus() != FloatRegion || !tt.Focused("Filter projects and states") {
		t.Fatal("shared filter input lacks focus", a.Focus(), tt.Texts())
	}
	placeKey(tt, ui.KeyTab)
	if !tt.Focused("Filter projects and states") {
		t.Fatal("Tab let focus escape the filter input")
	}
	tt.Type("idle")
	placeKey(tt, ui.KeyEnter)
	if a.Focus() != StageRegion || a.Target(StageRegion).Conv != placeC {
		t.Fatal("idle filter excluded a stopped row, or didn't restore stage focus", a.Focus(), a.Target(StageRegion))
	}
	placeKey(tt, ui.KeySpace, ui.KeyP, ui.KeyF)
	tt.Type("failed")
	placeKey(tt, ui.KeyEnter)
	tt.Frame()
	if got := p.Filter(RouteConversations); got.State != client.Failed {
		t.Fatal(got, tt.Texts())
	}
	placeKey(tt, ui.KeySpace, ui.KeyO, ui.KeyT, ui.KeySpace, ui.KeyP, ui.KeyF)
	tt.Type("north")
	placeKey(tt, ui.KeyEnter)
	tt.Frame()
	if got := p.Filter(RouteTimeline); got.Project != "north" || a.Focus() != StageRegion {
		t.Fatal(got, a.Focus(), tt.Texts())
	}
	placeKey(tt, ui.KeySpace, ui.KeyP, ui.KeyF)
	tt.Type("orchard")
	placeKey(tt, ui.KeyEscape)
	if p.Filter(RouteTimeline).Project != "north" || a.Focus() != StageRegion {
		t.Fatal("cancel changed filter or focus", p.Filter(RouteTimeline), a.Focus())
	}
	p = NewListPlaces(PlaceOptions{Server: server})
	if p.Filter(RouteConversations).State != client.Failed || p.Filter(RouteTimeline).Project != "north" || p.Filter(RouteFaults) != (PlaceFilter{}) {
		t.Fatal("place filters not restored independently")
	}
	tt, a = mountPlaces(t, m, p, RouteHome, 720, "", false)
	if a.Route().Kind != RouteHome || slices.Contains(tt.Texts(), "north") {
		t.Fatal(tt.Texts())
	}
	placeText(t, tt, "Failed 1")
}

func TestFK1ListNativeEnterRespectsOverrideAndChangeMotion(t *testing.T) {
	m := ui.NewStore(placeModel())
	p := NewListPlaces(PlaceOptions{Server: placeServer(t)})
	tt, a := mountPlaces(t, m, p, RouteConversations, 720, "[keys.\"list.open\"]\n\"<CR>\" = \"f\"\n", false)
	first := a.Target(StageRegion)
	if first.Conv != placeC {
		t.Fatal(first)
	}
	placeKey(tt, ui.KeyEnter)
	if a.Route().Kind != RouteConversations {
		t.Fatal("native Enter bypassed override")
	}
	placeKey(tt, ui.Key2)
	tt.Key(0, ui.KeyBracketRight)
	placeKey(tt, ui.KeyG)
	if got := a.Target(StageRegion).Conv; got != placeA {
		t.Fatal("signed count", got)
	}
	placeKey(tt, ui.KeyF)
	if r := a.Route(); r.Kind != RouteConversation || r.Conversation != placeA {
		t.Fatal(r)
	}
	tt.Key(ui.Ctrl, ui.KeyO)
	if a.Route().Kind != RouteConversations || a.Target(StageRegion).Conv != placeA {
		t.Fatal("jump didn't restore typed stop", a.Route(), a.Target(StageRegion))
	}
}

func TestFK1FK2FreezeRenameRegroupWithoutTakingSidebar(t *testing.T) {
	m := ui.NewStore(placeModel())
	p := NewListPlaces(PlaceOptions{Server: placeServer(t)})
	tt, a := mountPlaces(t, m, p, RouteConversations, 1280, "", true)
	placeKey(tt, ui.KeyJ)
	if a.Target(StageRegion).Conv != placeB {
		t.Fatal(a.Target(StageRegion))
	}
	m.Update(func(m *client.Model) {
		m.Conversations = append(slices.Clone(m.Conversations), client.ConvRow{Ref: client.ConvRef{Project: "orchard", ID: 10}, Name: "Late arrival"})
		m.Open = []client.Conv{{Ref: placeB, Name: "Live rename", StreamLive: true}}
	})
	tt.Frame()
	placeText(t, tt, "Live rename")
	b, _ := tt.Find("Live rename")
	c, _ := tt.Find("Third change")
	late, _ := tt.Find("Late arrival")
	if c.Y >= b.Y || late.Y <= b.Y || a.Target(StageRegion).Conv != placeB {
		t.Fatalf("order/cursor moved %v %v %v %v", b, c, late, a.Target(StageRegion))
	}
	tt.Key(ui.Ctrl, ui.KeyH)
	m.Update(func(m *client.Model) {
		m.Conversations = slices.Clone(m.Conversations)
		m.Conversations[1].Owner = client.Owner{Conv: 1, Present: true}
		m.Inbox = []client.Decision{{Ref: client.DecisionRef{Project: "orchard", ID: "w:1:q#1"}, Conv: placeA, Status: "open"}}
	})
	tt.Frame()
	placeText(t, tt, "· whole change")
	if a.Focus() != SidebarRegion || a.Target(StageRegion).Conv != placeB || a.Route().Kind != RouteConversations {
		t.Fatal("server moved scope, route or stop")
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	placeKey(tt, ui.KeyEnter)
	if a.Route().Conversation != placeB {
		t.Fatal(a.Route())
	}
}

func TestFS5FK9HomeVisibleCursorSlotsAndPeek(t *testing.T) {
	model := placeModel()
	model.Conversations[0].Name = strings.Repeat("loooooooooong ", 25)
	model.Projects[0].Faults = []client.Fault{{Task: 9, Conv: placeA, Kind: "w.task", Decision: client.DecisionRef{Project: "orchard", ID: "w:1:review#1"}}}
	m := ui.NewStore(model)
	p := NewListPlaces(PlaceOptions{Server: placeServer(t), Peek: func(_ *App, get func() PlacePeek) { ui.Text(func() string { return "Preview " + get().Title }) }})
	tt, a := mountPlaces(t, m, p, RouteHome, 1280, "", true)
	placeText(t, tt, "#1")
	placeText(t, tt, "orchard")
	r, ok := tt.Find("w.task")
	if !ok {
		t.Fatal(tt.Texts())
	}
	// A painted coral pixel on the inside edge of the selected row; when the
	// sidebar takes the keys this same location must no longer be coral.
	x, y := 276, int(r.Y+r.H/2)
	on := tt.Image().RGBAAt(x, y)
	tt.Key(ui.Ctrl, ui.KeyH)
	tt.Frame()
	off := tt.Image().RGBAAt(x, y)
	if a.Focus() != SidebarRegion || on == off || int(on.R) < int(on.B)+30 {
		t.Fatalf("stage cursor pixel %v => %v at %d,%d", on, off, x, y)
	}
	tt, a = mountPlaces(t, m, NewListPlaces(p.PlaceOptions), RouteHome, 720, "", true)
	tt.Key(ui.Shift, ui.KeyK)
	tt.Advance(310 * time.Millisecond)
	placeText(t, tt, "Preview w.task")
	placeKey(tt, ui.KeyEnter)
	if got := a.Route(); got.Kind != RouteDecision || got.Decision.ID != "w:1:review#1" {
		t.Fatal(got)
	}
}

func savePlacesEvidence(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("TAU_PLACES_EVIDENCE"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}
