package app

import (
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
)

var (
	peekRunning = client.ConvRef{Project: "render-core", ID: 7}
	peekNotes   = client.ConvRef{Project: "notes-cli", ID: 4}
	peekDesign  = client.DecisionRef{Project: "render-core", ID: "w1:3:design#2"}
	peekWatch   = client.DecisionRef{Project: "forecasts", ID: "w2:2:mygo-release#2"}
)

// Mount the real consumers on one Demo session. Only destinations that are
// unrelated to Peek are replaced; server facts always go through the paired client.
func peekTester(t *testing.T, fixture []byte, scenario client.DemoScenario, width float32, initial Route, start func(*client.Client)) (*ui.Tester, *App, *ui.Store[client.Model], *WorkspaceState) {
	t.Helper()
	profile, server, epoch, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	m := ui.NewStore(client.Model{})
	var a *App
	var w *WorkspaceState
	tt := ui.NewTester(func() {
		ctx := ui.Current()
		born := ctx.Now()
		clock := func() time.Time { return epoch.UTC().Add(ctx.Now().Sub(born)) }
		c := client.DemoWithScenario(fixture, client.Env{Local: server, Now: clock, Post: ctx.Post, After: ctx.After, Commit: m.Update}, scenario)
		ui.OnCleanup(c.Close)
		if start != nil {
			start(c)
		}
		s := PairedSession{Client: c, Model: m, Server: server, Profile: profile}
		peek := NewPeek(s.Client)
		p := newTestListPlaces(server, PlaceOptions{Client: c, Now: clock, Peek: peek})
		pages := p.Screens()
		if initial.Kind == RouteStart {
			pages.Start = newStartPage(s.Client, s.Model, s.Server.StartFile()).screen()
		}
		pages.Decision = Screen{Ctx: keys.Decision, View: func(*App, Route) { ui.Text("Opened decision") }}
		pages.Conversation = Screen{Ctx: keys.Conversation, View: func(*App, Route) { ui.Text("Opened conversation") }}
		o := ShellOptions{Initial: initial, Pages: pages, ReduceMotion: true, Keys: defaultEditorKeys()}
		w = installTestWorkspace(&o, s, WorkspaceOptions{Peek: peek, Counts: p.Counts, ShowFailed: p.ShowFailed, FailureHidden: p.FailureHidden})
		a = Mount(o)
		p.Observe(a)
	}, width, 800)
	t.Cleanup(tt.Close)
	tt.Advance(150 * time.Millisecond)
	return tt, a, m, w
}

func requirePeekStream(t *testing.T, m *ui.Store[client.Model], slot client.Slot, want client.ConvRef) {
	t.Helper()
	snapshot := m.Peek()
	rows := snapshot.StreamStatuses()
	i := slices.IndexFunc(rows, func(s client.StreamStatus) bool { return s.Kind == client.StreamOpen && s.Slot == slot })
	if want == (client.ConvRef{}) && i < 0 {
		return
	}
	if i < 0 || rows[i].Project != want.Project || rows[i].Conversation != want.ID || rows[i].Phase != client.StreamLive {
		t.Fatalf("slot %v: want live %v (zero means absent); observed %+v", slot, want, rows)
	}
}

func TestPeekHomeRailAndFloat(t *testing.T) {
	for _, width := range []float32{1280, 999, 720} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			tt, a, m, _ := peekTester(t, design.Fixture, client.DemoNormal, width, Route{Kind: RouteHome}, nil)
			narrow := a.StageWidth() < 1000
			if narrow {
				tt.Key(ui.Shift, ui.KeyK)
			}
			if (a.Focus() == FloatRegion) != narrow || tt.HasExactText("approve · revise · abort") {
				t.Fatal("K must only open a narrow float; content must wait for the row to settle", tt.Texts())
			}
			tt.Advance(360 * time.Millisecond)
			placeText(t, tt, "approve · revise · abort")
			placeText(t, tt, "2,335 characters")
			placeText(t, tt, "NDJSON export of the event log")
			requirePeekStream(t, m, client.Peek, client.ConvRef{}) // Decision is not an open conversation.
			bounds, _ := tt.Find("2,335 characters")
			if !narrow && bounds.X < width-440 || narrow && bounds.Y < 480 {
				t.Fatal("basis is not in the expected rail/float", bounds)
			}
			peekCapture(t, tt, fmt.Sprintf("go-home-%g", width))
			if !narrow {
				tt.Key(ui.Shift, ui.KeyK)
				if a.Focus() != StageRegion || a.Target(StageRegion).Decision != peekDesign {
					t.Fatal("wide K moved focus or selection")
				}
				a.SetTarget(StageRegion, Target{Conv: peekNotes})
				tt.Advance(350 * time.Millisecond)
				requirePeekStream(t, m, client.Peek, peekNotes)
				peekCapture(t, tt, "go-home-running-1280")
				return
			}
			tt.Key(0, ui.KeyJ)
			moved := a.Target(StageRegion)
			if moved.Decision.ID != "w2:2:pi-durable-2#1" || tt.HasExactText("approve · revise · abort") {
				t.Fatal("float j did not move the actual cursor and discard old content", moved, tt.Texts())
			}
			tt.Key(0, ui.KeyEnter)
			if a.Route().Kind != RouteHome || a.Focus() != FloatRegion {
				t.Fatal("Enter acted before a new preview was drawn", a.Route())
			}
			tt.Advance(330 * time.Millisecond)
			placeText(t, tt, "yes · no · void · not yet")
			tt.Key(0, ui.KeyK)
			tt.Advance(330 * time.Millisecond)
			placeText(t, tt, "approve · revise · abort")
			tt.Key(0, ui.KeyEnter)
			if a.Route().Decision != peekDesign || a.Focus() != StageRegion {
				t.Fatal("Enter did not open the drawn decision", a.Route())
			}
		})
	}
}

func TestPeekDistinctStageSettlingAndRelease(t *testing.T) {
	tt, a, m, _ := peekTester(t, design.Fixture, client.DemoNormal, 1280, Route{Kind: RouteConversations}, func(c *client.Client) { c.Show(client.Stage, peekNotes) })
	cursor := Target{Conv: peekRunning}
	a.SetTarget(StageRegion, cursor)
	tt.Frame()
	requirePeekStream(t, m, client.Stage, peekNotes)
	requirePeekStream(t, m, client.Peek, client.ConvRef{})
	tt.Advance(310 * time.Millisecond)
	requirePeekStream(t, m, client.Peek, peekRunning)
	placeText(t, tt, "last agent text")
	if !tt.HasText("Two facts shape the policy") || !tt.HasText("running · turn") {
		t.Fatal("held working state missing", tt.Texts())
	}
	peekCapture(t, tt, "go-conversation-peek-1280")
	assertStable := func() {
		t.Helper()
		if a.Route().Kind != RouteConversations || a.Target(StageRegion) != cursor || a.Focus() != StageRegion || a.active().scope.Get().mode != keys.Normal {
			t.Fatal("data took keys, cursor or route", a.Route(), a.Target(StageRegion), a.Focus())
		}
	}
	assertStable()
	tt.Key(0, ui.KeyJ)
	requirePeekStream(t, m, client.Peek, client.ConvRef{})
	if tt.HasText("Two facts shape the policy") {
		t.Fatal("old conversation leaked after moving")
	}
	tt.Key(0, ui.KeyK)
	tt.Advance(310 * time.Millisecond)
	requirePeekStream(t, m, client.Peek, peekRunning)
	assertStable()
	tt.Resize(999, 800)
	requirePeekStream(t, m, client.Peek, client.ConvRef{})
	tt.Key(ui.Shift, ui.KeyK)
	tt.Advance(330 * time.Millisecond)
	requirePeekStream(t, m, client.Peek, peekRunning)
	tt.Key(0, ui.KeyEscape)
	requirePeekStream(t, m, client.Peek, client.ConvRef{})
	requirePeekStream(t, m, client.Stage, peekNotes)
	assertStable()
	tt.Key(ui.Shift, ui.KeyK)
	tt.Key(0, ui.KeyEscape) // Cancel the in-flight settle, not just the open stream.
	tt.Advance(500 * time.Millisecond)
	requirePeekStream(t, m, client.Peek, client.ConvRef{})
	requirePeekStream(t, m, client.Stage, peekNotes)
}

func TestPeekSidebarSharesContentAndLeavesDecisionWatch(t *testing.T) {
	// Replay the watched request leaving and then reappearing. Its synthetic
	// closure can only be lifted by the still-active Watch, not the Peek read.
	f := peekFixture(t, func(root map[string]any) {
		inbox := root["streams"].(map[string]any)["inbox"].(map[string]any)
		initial := inbox["first"].(map[string]any)["ops"].([]any)[0].([]any)[1].(map[string]any)
		row := initial["forecasts"].(map[string]any)["w2:2:mygo-release"]
		inbox["later"].([]any)[1] = map[string]any{"ops": []any{[]any{"s", []any{"forecasts", "w2:2:mygo-release"}, row}}}
	})
	tt, a, m, _ := peekTester(t, f, client.DemoNormal, 1280, Route{Kind: RouteHome}, func(c *client.Client) { c.Watch(peekWatch) })
	tt.Key(ui.Ctrl, ui.KeyH)
	a.SetTarget(SidebarRegion, Target{Decision: peekDesign})
	tt.Frame()
	tt.Key(ui.Shift, ui.KeyK)
	tt.Advance(350 * time.Millisecond)
	placeText(t, tt, "2,335 characters")
	if n := workspaceTextCount(tt, "approve · revise · abort"); n != 1 {
		t.Fatalf("sidebar preview duplicated or lost the Home reader: %d", n)
	}
	tt.Key(0, ui.KeyK) // the real project is now its heading, before this decision
	if a.Target(SidebarRegion) != groupHeading(peekDesign.Project) || a.Route().Kind != RouteHome {
		t.Fatal("sidebar k did not reach the real project heading")
	}
	tt.Key(0, ui.KeyK)
	if a.Target(SidebarRegion).Conv != peekNotes || a.Route().Kind != RouteHome || tt.HasExactText("2,335 characters") {
		t.Fatal("sidebar k failed to move without stale preview", a.Target(SidebarRegion), tt.Texts())
	}
	tt.Advance(340 * time.Millisecond)
	requirePeekStream(t, m, client.Peek, peekNotes)
	if !tt.HasText("falls back to notes.json") {
		t.Fatal("sidebar lacks the same running tool detail", tt.Texts())
	}
	peekCapture(t, tt, "go-sidebar-peek-1280")
	tt.Key(0, ui.KeyEscape)
	requirePeekStream(t, m, client.Peek, client.ConvRef{})
	if a.Focus() != SidebarRegion || a.Target(SidebarRegion).Conv != peekNotes || a.Route().Kind != RouteHome {
		t.Fatal("Esc didn't return to the opener's typed cursor", a.Focus(), a.Target(SidebarRegion))
	}
	tt.Advance(400 * time.Millisecond)
	requireDecisionStatus(t, m, peekWatch, "closed")
	tt.Advance(time.Second)
	requireDecisionStatus(t, m, peekWatch, "open")
}

func TestPeekStartGlobalKeyRequiresDrawnItem(t *testing.T) {
	tt, a, m, _ := peekTester(t, design.Fixture, client.DemoNormal, 999, Route{Kind: RouteStart}, nil)
	tt.Key(0, ui.KeyEscape) // Leave the real Start editor in Normal.
	if a.active().scope.Get().mode != keys.Normal {
		t.Fatal("Start editor didn't leave Insert")
	}
	start := a.Target(StageRegion)
	tt.Type("K") // The editor receives printable commands as native text input.
	placeText(t, tt, "No item to peek")
	if a.Focus() != StageRegion || a.Target(StageRegion) != start || a.Route().Kind != RouteStart {
		t.Fatal("K on Start invented a target or moved focus")
	}
	requirePeekStream(t, m, client.Peek, client.ConvRef{})

	// Start doesn't draw an object stop by default. Supply one through the
	// shell's typed target seam, to exercise the same global binding as Sidebar.
	target := Target{Conv: peekNotes}
	a.SetTarget(StageRegion, target)
	tt.Frame()
	tt.Type("K")
	tt.Advance(350 * time.Millisecond)
	requirePeekStream(t, m, client.Peek, peekNotes)
	placeText(t, tt, "1 queued · steer")
	tt.Key(0, ui.KeyEscape)
	requirePeekStream(t, m, client.Peek, client.ConvRef{})
	if a.Focus() != StageRegion || a.Target(StageRegion) != target || a.Route().Kind != RouteStart || a.active().scope.Get().mode != keys.Normal {
		t.Fatalf("closing Peek didn't return to the same Start target and mode: focus=%v target=%+v route=%+v scope=%+v", a.Focus(), a.Target(StageRegion), a.Route(), a.active().scope.Get())
	}
}

func requireDecisionStatus(t *testing.T, m *ui.Store[client.Model], ref client.DecisionRef, status string) {
	t.Helper()
	rows := m.Peek().Decisions
	if !slices.ContainsFunc(rows, func(d client.Decision) bool { return d.Ref == ref && d.Status == status }) {
		t.Fatalf("watched %v did not become %s: %+v", ref, status, rows)
	}
}

func TestPeekLiveRenameAndMarkdown(t *testing.T) {
	f := peekFixture(t, func(root map[string]any) {
		conv := root["streams"].(map[string]any)["open render-core #7"].(map[string]any)
		// DemoStreaming closes the Mermaid fence in this frame. Append the
		// rename to the same real open stream, not directly to the UI store.
		frame := conv["later"].([]any)[0].(map[string]any)
		frame["ops"] = append(frame["ops"].([]any), []any{"s", []any{"name"}, "`Recorded rename`"})
	})
	tt, a, m, w := peekTester(t, f, client.DemoStreaming, 1280, Route{Kind: RouteConversations}, nil)
	w.Track(Route{Kind: RouteConversation, Conversation: peekRunning})
	before := Target{Conv: peekRunning}
	a.SetTarget(StageRegion, before)
	tt.Frame()
	tt.Advance(340 * time.Millisecond)
	if !tt.HasText("flowchart LR") || tt.HasText("diagram not drawn") {
		t.Fatal("unclosed Mermaid must paint as code", tt.Texts())
	}
	if _, ok := tt.Find("Mermaid diagram"); ok {
		t.Fatal("drew an unclosed diagram")
	}
	tt.Advance(time.Second)
	if _, ok := tt.Find("Mermaid diagram"); !ok {
		t.Fatal("closed Mermaid didn't draw", tt.Texts())
	}
	// The renamed item is a child of #3; open its branch, not its page.
	tt.ClickAt(foldHeading(t, tt, "Export the event log #3", false).Center())
	if n := workspaceTextCount(tt, "Recorded rename"); n != 2 {
		t.Fatalf("rename must be plain and in the list and Peek once each: %d in %q", n, tt.Texts())
	}
	sidebarOpenButton(t, tt, "Recorded rename #7")
	requirePeekStream(t, m, client.Peek, peekRunning)
	if a.Target(StageRegion) != before || a.Focus() != StageRegion {
		t.Fatal("stream renamed the UI's selection or stole focus")
	}
	peekCapture(t, tt, "go-peek-mermaid-1280")
}

func TestPeekBasisUsesInertMarkdownAndCodeFallback(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	f := peekFixture(t, func(root map[string]any) {
		basis := root["calls"].(map[string]any)["decision"].(map[string]any)["render-core/w1:3:design#2"].(map[string]any)["result"].(map[string]any)
		basis["text"] = "[follow me](" + server.URL + ")\n\n![remote picture](" + server.URL + "/file.png)\n\n![local picture](file:///tmp/local.png)\n\n" + mermaidFence("not a diagram\n")
	})
	tt, a, m, _ := peekTester(t, f, client.DemoNormal, 1280, Route{Kind: RouteHome}, nil)
	tt.Advance(350 * time.Millisecond)
	for _, want := range []string{"remote picture", "local picture", "diagram not drawn · no diagram type found", "not a diagram"} {
		if !tt.HasText(want) {
			t.Fatalf("missing inert/fallback rendering %q: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("follow me"); err != nil {
		t.Fatal(err)
	}
	before := m.Peek().Outbox
	placeKey(tt, ui.KeySpace, ui.KeyA, ui.KeyD, ui.KeyY)
	if got := requests.Load(); got != 0 || len(tt.OpenedURLs()) != 0 || a.Route().Kind != RouteHome || a.Focus() != StageRegion || !slices.Equal(m.Peek().Outbox, before) {
		t.Fatalf("preview gained link/image or answer authority: requests=%d urls=%v route=%v focus=%v outbox=%+v", got, tt.OpenedURLs(), a.Route(), a.Focus(), m.Peek().Outbox)
	}
}

func TestPeekTypedDetails(t *testing.T) {
	tt, a, m, _ := peekTester(t, design.Fixture, client.DemoNormal, 1280, Route{Kind: RouteFaults}, nil)
	selectRow := func(k RouteKind, target Target) {
		a.Show(Route{Kind: k})
		tt.Frame()
		a.SetTarget(StageRegion, target)
		tt.Advance(350 * time.Millisecond)
	}
	selectRow(RouteFaults, Target{Project: "render-core", Task: 19})
	for _, want := range []string{"w1.design_answer", "index.lock", "task 19", "approve · by phone", "Open the decision to send the same answer again"} {
		if !tt.HasText(want) {
			t.Fatalf("fault doesn't show %q: %q", want, tt.Texts())
		}
	}
	requirePeekStream(t, m, client.Peek, client.ConvRef{})
	selectRow(RouteProjects, Target{Project: "render-core"})
	placeText(t, tt, "/home/vrod/src/render")
	placeText(t, tt, "websearch · tool · all set")
	selectRow(RouteTimeline, Target{Project: "render-core", Entry: 35})
	requirePeekStream(t, m, client.Peek, client.ConvRef{Project: "render-core", ID: 3})
	if !tt.HasText("w1.event ·") || !tt.HasText("by task 18") || !tt.HasExactText("Export the event log") {
		t.Fatal("event didn't show its facts and linked conversation", tt.Texts())
	}
	selectRow(RouteConversations, Target{Conv: client.ConvRef{Project: "render-core", ID: 3}})
	if n := workspaceTextCount(tt, "whole change · 3 conversations · 1 running · 0 failed"); n != 1 {
		t.Fatalf("change summary must appear once: %d in %q", n, tt.Texts())
	}
}

func peekFixture(t *testing.T, patch func(map[string]any)) []byte {
	t.Helper()
	var root map[string]any
	d := json.NewDecoder(strings.NewReader(string(design.Fixture)))
	d.UseNumber()
	if err := d.Decode(&root); err != nil {
		t.Fatal(err)
	}
	patch(root)
	b, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func peekCapture(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("TAU_PEEK_EVIDENCE")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
