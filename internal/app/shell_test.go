package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

var (
	shellFirst = Target{Conv: client.ConvRef{Project: "first", ID: 7}}
	shellOther = Target{Conv: client.ConvRef{Project: "other", ID: 7}}
)

type shellProbe struct {
	app      *App
	store    *ui.Store[client.Model]
	runs     []Run
	exits    int
	revealed Target
}

func mountShellProbe(t *testing.T, width float32, initial Route) (*ui.Tester, *shellProbe) {
	t.Helper()
	keymap, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatalf("keymap: %v", err)
	}
	p := &shellProbe{store: ui.NewStore(client.Model{Conversations: []client.ConvRow{{Ref: shellFirst.Conv}}})}
	record := func(_ *App, r Run) { p.runs = append(p.runs, r) }
	list := Screen{
		Ctx: keys.List,
		View: func(a *App, route Route) {
			ui.OnCleanup(func() { p.exits++ })
			ui.Text(func() string { return string(a.Target(StageRegion).Conv.Project) })
			a.Chip("list.open")
		},
		Run: map[keys.CommandID]Handler{
			"list.open": func(a *App, r Run) {
				record(a, r)
				if r.Route.Kind == RouteHome {
					a.Show(Route{Kind: RouteConversations})
				}
			},
			"group.next": record,
		},
		Why: func(a *App, r Run) string {
			if r.Command != "group.next" || a.Model.Select(func(m *client.Model) bool {
				return slices.ContainsFunc(m.Conversations, func(row client.ConvRow) bool { return row.Ref == r.Target.Conv })
			}).Get() {
				return ""
			}
			return "row is gone"
		},
		Reveal: func(_ *App, target Target, space float32) {
			if space > 0 {
				p.revealed = target
			}
		},
	}
	decision := Screen{
		Ctx:    keys.Decision,
		Reveal: list.Reveal,
		Header: func(a *App, _ Route) { a.Chip("auth.answer", ChipOptions{Label: "Answer"}) },
		View:   func(a *App, _ Route) { ui.Text("Decision basis") },
		Run:    map[keys.CommandID]Handler{"auth.answer": record},
		Why: func(_ *App, r Run) string {
			if r.Target == shellOther {
				return "not open"
			}
			return ""
		},
	}
	tt := ui.NewTester(func() {
		p.app = Mount(ShellOptions{
			Model: p.store, Keys: keymap, Initial: initial, Target: shellFirst,
			Pages:          Pages{Home: list, Conversations: list, Decision: decision},
			SidebarVisible: true, ReduceMotion: true,
			Sidebar: Screen{
				View: func(a *App, _ Route) { ui.Text("Sidebar contents") },
				Run:  map[keys.CommandID]Handler{"list.open": record},
			},
			HiddenStatus: func(*App) { ui.Text("○ connecting") },
		})
	}, width, 600)
	return tt, p
}

func TestShellPinnedTargetCountAndStaleIdentity(t *testing.T) {
	tt, p := mountShellProbe(t, 1200, Route{Kind: RouteHome})
	tt.Key(0, ui.Key3)
	tt.Key(0, ui.KeyBracketRight)
	if !tt.HasExactText("3]") {
		t.Fatalf("no pending count and keys: %q", tt.Texts())
	}
	p.store.Update(func(m *client.Model) { m.Conversations = append(m.Conversations, client.ConvRow{Ref: shellOther.Conv}) })
	p.app.SetTarget(StageRegion, shellOther)
	tt.Frame()
	tt.Key(0, ui.KeyG)
	if len(p.runs) != 1 || p.runs[0].Count != 3 || p.runs[0].Target != shellFirst {
		t.Fatalf("sequence did not keep the first drawn row and count: %+v", p.runs)
	}
	tt.Key(0, ui.KeyBracketRight) // physical ] now pins the other project, with the same conversation ID
	p.store.Update(func(m *client.Model) { m.Conversations = m.Conversations[:1] })
	p.app.SetTarget(StageRegion, shellFirst)
	tt.Frame()
	tt.Key(0, ui.KeyG)
	if len(p.runs) != 1 || !tt.HasExactText("row is gone") {
		t.Fatalf("stale pin retargeted instead of vetoing: %+v %q", p.runs, tt.Texts())
	}
}

func TestShellRerouteHistoryAndOpen(t *testing.T) {
	tt, p := mountShellProbe(t, 1200, Route{Kind: RouteHome})
	if !tt.HasExactText("⏎") {
		t.Fatalf("default Enter not printed: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyF)
	if len(p.runs) != 0 {
		t.Fatal("unbound f dispatched")
	}
	clickShell(t, tt, "open / edit under cursor")
	if len(p.runs) != 1 || !p.runs[0].Click || keys.Display(p.runs[0].Keys) != "⏎" || p.exits != 1 {
		t.Fatalf("native click did not dispatch the design binding and clean the page: %+v exits=%d", p.runs, p.exits)
	}
	tt.Key(ui.Ctrl, ui.KeyO)
	if p.app.Route().Kind != RouteHome || p.app.Target(StageRegion) != shellFirst {
		t.Fatal("jump back failed to restore route and anchor")
	}
	tt.Key(ui.Ctrl, ui.KeyH)
	tt.Key(ui.Ctrl, ui.KeyI)
	if p.app.Route().Kind != RouteConversations || p.app.Focus() != StageRegion {
		t.Fatal("jump forward did not restore the route independently of focus")
	}
	tt.Key(0, ui.KeyBracketRight)
	p.app.Show(Route{Kind: RouteHome}) // same key context; the old prefix must still die
	p.app.SetTarget(StageRegion, shellFirst)
	tt.Frame()
	tt.Key(0, ui.KeyG)
	if len(p.runs) != 1 || !tt.HasExactText("g") {
		t.Fatalf("suffix did not start a fresh prefix after reroute: %+v %q", p.runs, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	if tt.HasText("Which-key") {
		t.Fatal("a cancelled timer opened which-key")
	}
	tt.Key(0, ui.KeyEnter)
	if len(p.runs) != 2 || p.runs[1].Click || keys.Display(p.runs[1].Keys) != "⏎" {
		t.Fatalf("physical Enter and chip diverged: %+v", p.runs)
	}
}

func TestShellChipPreflightAndClickVeto(t *testing.T) {
	allBlocked := ui.NewSignal(true)
	clickBlocked := ui.NewSignal(true)
	var runs []Run
	tt, a := commandWindow(local.Memory(), func(o *ShellOptions) {
		o.Pages.Home.View = func(a *App, _ Route) {
			a.FocusInput(StageRegion, ui.TextInput(ui.NewSignal("")).Label("Draft"))
			a.Chip("list.open")
		}
		o.Pages.Home.Run = map[keys.CommandID]Handler{"list.open": func(_ *App, r Run) { runs = append(runs, r) }}
		o.Pages.Home.Why = func(_ *App, r Run) string {
			if allBlocked.Get() {
				return "row is gone"
			}
			if r.Click && clickBlocked.Get() {
				return "pointer action refused"
			}
			return ""
		}
	})
	t.Cleanup(tt.Close)
	const label = "open / edit under cursor"
	assertShellButton(t, tt, label, true)
	clickShell(t, tt, label)
	if len(runs) != 0 || tt.HasExactText("row is gone") {
		t.Fatal("disabled chip should be silent")
	}
	if err := tt.Focus("Draft"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	if len(runs) != 0 || !tt.HasExactText("row is gone") {
		t.Fatalf("the physical command should explain its veto: %+v %q", runs, tt.Texts())
	}
	allBlocked.Set(false)
	tt.Frame()
	assertShellButton(t, tt, label, false)
	clickShell(t, tt, label)
	if len(runs) != 0 || !tt.HasExactText("pointer action refused") {
		t.Fatal("the actual click must recheck availability with its click provenance")
	}
	clickBlocked.Set(false)
	chip, _ := tt.AccessByRole(ui.RoleButton, label)
	a.SetTarget(StageRegion, shellOther) // not yet painted
	tt.ClickAt(chip.Bounds.Center())
	if len(runs) != 1 || !runs[0].Click || runs[0].Target != shellFirst || keys.Written(runs[0].Keys) != "<CR>" {
		t.Fatalf("the chip did not dispatch its advertised command on the drawn stop: %+v", runs)
	}
	clickShell(t, tt, label)
	if len(runs) != 2 || runs[1].Target != shellOther {
		t.Fatalf("the next click did not sample the newly drawn stop: %+v", runs)
	}
}

func TestShellFA11FK13WhichKeyAndFloatPriority(t *testing.T) {
	tt, p := mountShellProbe(t, 1200, Route{Kind: RouteDecision, Decision: client.DecisionRef{Project: "first", ID: "w1:7:design#1"}})
	assertShellButton(t, tt, "Answer", false)
	tt.Key(0, ui.KeySpace)
	tt.Advance(260 * time.Millisecond) // Key and Advance also lay out one tester frame each.
	if tt.HasExactText("␣ leader") || !tt.HasExactText("␣") {
		t.Fatalf("which-key opened early or pending was not drawn: %q", tt.Texts())
	}
	tt.Advance(45 * time.Millisecond)
	if !tt.HasExactText("␣ leader") || p.app.Focus() != StageRegion || !tt.HasExactText("NORMAL") {
		t.Fatalf("which-key did not appear as display only: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyA)
	if !tt.HasExactText("every command reads back what it sends before y") || !tt.HasExactText("␣a") {
		t.Fatalf("visible which-key did not change table immediately: %q", tt.Texts())
	}
	assertShellButton(t, tt, "Answer", true)
	tt.Advance(time.Second) // a prefix never times out
	tt.KeyRepeat(0, ui.KeyD)
	if len(p.runs) != 0 {
		t.Fatal("repeated authority key ran")
	}
	tt.Key(0, ui.KeySpace)
	tt.Key(0, ui.KeyA)
	tt.Key(0, ui.KeyD)
	if len(p.runs) != 1 || p.runs[0].Target != shellFirst {
		t.Fatal("fresh authority sequence did not run")
	}

	p.app.SetScope(StageRegion, keys.Note, keys.Insert)
	tt.Frame()
	assertShellButton(t, tt, "Answer", true)
	p.app.SetScope(StageRegion, keys.Decision, keys.Normal)
	p.app.SetTarget(StageRegion, shellOther)
	tt.Frame()
	if !tt.HasExactText("Answer · off") {
		t.Fatalf("disabled reason not represented: %q", tt.Texts())
	}
	p.app.SetTarget(StageRegion, shellFirst)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyH)
	assertShellButton(t, tt, "Answer", true)
	picked := 0
	query := ui.NewSignal("")
	picker := Float{
		Ctx: keys.Picker, Title: "Test picker", Keep: shellFirst,
		Body: func() { p.app.FocusInput(FloatRegion, ui.TextInput(query).Label("Picker query")) },
		Foot: func() { p.app.Chip("picker.keys", ChipOptions{Region: FloatRegion, Label: "choose", Design: "<CR>"}) },
		Run: map[keys.CommandID]Handler{"picker.keys": func(a *App, r Run) {
			if keys.Display(r.Keys) == "⏎" {
				picked++
				a.CloseFloat()
			}
		}},
	}
	p.app.Float(picker)
	tt.Frame()
	tt.Type("abc")
	if query.Peek() != "abc" || !tt.HasExactText("COMMAND") || p.revealed != shellFirst {
		t.Fatalf("float focus, badge or keep failed: query=%q texts=%q keep=%+v", query.Peek(), tt.Texts(), p.revealed)
	}
	tt.Key(0, ui.KeySpace)
	tt.Key(0, ui.KeyO)
	tt.Key(0, ui.KeyH)
	tt.Key(ui.Ctrl, ui.KeyL)
	if p.app.Route().Kind != RouteDecision || p.app.Focus() != FloatRegion {
		t.Fatal("page/global command leaked through float")
	}
	assertShellButton(t, tt, "Answer", true)
	clickShell(t, tt, "choose")
	if picked != 1 || p.app.Focus() != SidebarRegion || !tt.HasExactText("NORMAL") || tt.HasExactText("Test picker") {
		t.Fatalf("native float chip did not close and restore sidebar: picked=%d %q", picked, tt.Texts())
	}
	picker.Run = nil // Esc is the shell's default when the float doesn't handle it.
	p.app.Float(picker)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if p.app.Focus() != SidebarRegion {
		t.Fatal("native Escape did not close the picker")
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	assertShellButton(t, tt, "Answer", false)
	clickShell(t, tt, "Answer")
	if len(p.runs) != 2 || !p.runs[1].Click {
		t.Fatal("restored stage click did not dispatch")
	}
}

func TestShellFK9NarrowLayoutAndAccessibility(t *testing.T) {
	tt, p := mountShellProbe(t, 800, Route{Kind: RouteHome})
	check := func(w, x float32, side bool) {
		t.Helper()
		stage, ok := tt.Find("Stage")
		if !ok || stage.X != x || stage.Y != 44 || stage.W != w-x || stage.H != 530 {
			t.Fatalf("stage layout: %+v present=%v", stage, ok)
		}
		bar, ok := tt.Find("Bottom bar")
		if !ok || bar.Y != 574 || bar.H != 26 {
			t.Fatalf("bottom bar: %+v", bar)
		}
		_, drawn := tt.AccessByRole(ui.RoleGroup, "Sidebar")
		if drawn != side || tt.HasExactText("○ connecting") == side {
			t.Fatalf("sidebar/status visibility: %q", tt.Texts())
		}
		if side {
			b, ok := tt.Find("Sidebar")
			if !ok || b.X != 0 || b.W != 248 || b.H != 574 {
				t.Fatalf("sidebar layout: %+v", b)
			}
		}
	}
	check(800, 0, false)
	tt.Key(0, ui.KeySpace)
	tt.Key(0, ui.KeyT)
	tt.Key(0, ui.KeyB)
	check(800, 0, true)
	if p.app.Focus() != SidebarRegion {
		t.Fatal("narrow toggle did not give sidebar the keys")
	}
	tt.Key(0, ui.KeyEscape)
	check(800, 0, false)
	tt.Resize(1000, 600)
	check(1000, 248, true) // narrow overlay never changed the stored choice
}

func assertShellButton(t *testing.T, tt *ui.Tester, label string, disabled bool) {
	t.Helper()
	n, ok := tt.AccessByRole(ui.RoleButton, label)
	if !ok || n.Disabled != disabled {
		t.Fatalf("button %q found=%v disabled=%v, want disabled=%v; %q", label, ok, n.Disabled, disabled, tt.Texts())
	}
}

func clickShell(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
}
