package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

func TestWorkspaceConnectUsesEffectiveNormalSubmit(t *testing.T) {
	km, problems, err := keys.Load(design.Keymap, []byte("[keys.\"connect.submit\"]\n\"<CR>\" = \"<C-g>\"\n"))
	if err != nil || len(problems) != 0 {
		t.Fatalf("Connect override: %v %v", err, problems)
	}
	const address = "https://tau.example.test"
	calls := make(chan [2]string, 2)
	tt := testRoot(t, RootOptions{Profile: local.Memory(), Keys: km, Paired: workspaceMount,
		Pair: func(_ context.Context, _ local.Profile, server, code string, _ bool) (local.Server, error) {
			calls <- [2]string{server, code}
			return local.Server{}, client.PairCodeRefused
		},
	})
	enterPairFields(t, tt, address, testPairCode)
	coveragePress(t, tt, "<Esc><CR>")
	select {
	case <-calls:
		t.Fatal("retired Enter reached the pair boundary")
	default:
	}
	coveragePress(t, tt, "<C-g>")
	waitRoot(t, tt, "effective Normal Ctrl-G did not submit Connect", func() bool { return len(calls) != 0 })
	if got := <-calls; got != ([2]string{address, testPairCode}) {
		t.Fatal("Normal submit did not use the edited address and code")
	}
}

func TestWorkspaceCommonKeyBehavior(t *testing.T) {
	quit := 0
	a, tt := coverageWorkspace(t, 1280, func(_ local.Profile, o *RootOptions) {
		o.Platform.Quit = func() { quit++ }
	})
	const draft = "Keep this native draft."
	tt.Type(draft)
	coveragePress(t, tt, "<Esc>")
	coveragePress(t, tt, "q")
	if tt.Focused("What do you want to work on?") {
		t.Error("Normal q did not leave the native editor")
	}
	coveragePress(t, tt, "<C-h>")
	if got := a.Focus(); got != SidebarRegion {
		t.Fatalf("Ctrl-H focused %v, not sidebar", got)
	}
	coveragePress(t, tt, "q")
	if got := a.Focus(); got != StageRegion {
		t.Fatalf("sidebar q focused %v, not stage", got)
	}
	coveragePress(t, tt, "<Esc><leader>rp")
	if !tt.HasText("This device is paired") || a.Route().Kind != RouteStart {
		t.Fatalf("paired recover.pair did not explain the current pairing: %q", tt.Texts())
	}
	coveragePress(t, tt, ":")
	tt.Type("qa")
	coveragePress(t, tt, "<CR>")
	if quit != 1 {
		t.Errorf(":qa requested native quit %d times, want one", quit)
	}
	// Leave and come back through the same paired session: q and quit do
	// not discard text. The injected platform boundary didn't exit Tester.
	coveragePress(t, tt, "<leader>oh")
	coveragePress(t, tt, "<leader>cn")
	if field, ok := tt.AccessByRole(ui.RoleTextField, "What do you want to work on?"); !ok || field.Value != draft {
		t.Errorf("draft after leaving editor: %+v", field)
	}
}

func TestWorkspaceKeyCoverageNativeHints(t *testing.T) {
	t.Run("empty Start pane", func(t *testing.T) {
		a, tt := coverageWorkspace(t, 1280, nil)
		coveragePress(t, tt, "<Esc>gs")
		if tt.HasExactText("HINT") || !tt.HasText("nothing to label here") || a.Route().Kind != RouteStart {
			t.Fatal("Normal Start should report the empty hint pane without leaving the draft")
		}
	})
	t.Run("Decision note", func(t *testing.T) {
		a, tt := coverageWorkspace(t, 1280, nil)
		route := coverageRoute(RouteDecision)
		if !a.Show(route) {
			t.Fatal("real Decision screen unavailable")
		}
		tt.Advance(80 * time.Millisecond)
		press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
		press("gg<leader>mw")
		const draft = "unsent hint audit note"
		tt.Type(draft)
		press("<Esc>")
		if got := a.active().scope.Peek(); got != (keyScope{keys.Note, keys.Normal}) {
			t.Fatalf("expected a real Normal note editor, got %+v", got)
		}
		before := a.Target(StageRegion)
		beforeField, found := tt.AccessByRole(ui.RoleTextField, "Note")
		if !found || !strings.Contains(beforeField.Value, draft) {
			t.Fatalf("real Note must contain the unsent draft: %+v", beforeField)
		}
		press("gs")
		if tt.HasExactText("HINT") {
			// A distinct passage is painted behind this editor. If its
			// label is offered, typing it must move, not silently do nothing.
			label := hintAt(t, tt, a, "Shape of a line")
			press(label)
			if got := a.Target(StageRegion); got == before || got.Choice != "" || got.Basis.Point.BlockStart == 0 {
				t.Errorf("Note offered an inert hint %q for a drawn basis passage: %+v", label, got)
			}
		} else if a.Target(StageRegion) != before || a.echo.Peek() == "" {
			t.Error("an unavailable Note hint pane must say why and keep the cursor")
		}
		field, found := tt.AccessByRole(ui.RoleTextField, "Note")
		if a.Route() != route || a.Focus() != StageRegion || !found || field.Value != beforeField.Value {
			t.Errorf("Note hints moved focus to another region, acted, or lost the draft: %+v", field)
		}
	})
	for _, tc := range []struct {
		name, text string
		kind       RouteKind
		ctx        keys.Context
	}{
		{"Composer", "I'll read how the log is stored first.", RouteConversation, keys.Composer},
		{"Field", "working directory", RouteProject, keys.Field},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := coverageWorkspace(t, 1280, nil)
			route := coverageRoute(tc.kind)
			if !a.Show(route) {
				t.Fatal("real screen unavailable")
			}
			tt.Advance(80 * time.Millisecond)
			press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
			if tc.kind == RouteConversation {
				press("ggo<Esc>")
			} else {
				a.SetTarget(StageRegion, Target{Project: route.Project, Option: client.OptionKey{Extension: "w1", Name: "base"}})
				tt.Frame()
				press("i<Esc>")
			}
			prior := a.active().scope.Peek()
			if prior != (keyScope{tc.ctx, keys.Normal}) {
				t.Fatalf("expected native Normal %s, got %+v", tc.ctx, prior)
			}
			before := a.Target(StageRegion)
			press("gs")
			if !tt.HasExactText("HINT") {
				t.Fatal("gs did not paint the active pane's hints")
			}
			press("<Esc>")
			if got := a.active().scope.Peek(); got != prior || a.Target(StageRegion) != before {
				t.Errorf("Hint Escape did not retain the native editing scope: %+v", got)
			}
			if !tt.HasExactText("HINT") {
				press("gs")
			}
			label := hintAt(t, tt, a, tc.text)
			press(label)
			if got := a.active().scope.Peek(); got.mode != keys.Normal || a.Route() != route || a.Focus() != StageRegion || a.Target(StageRegion) == before {
				t.Errorf("painted label %q at %q did not move the cursor without acting: scope %+v, target %+v", label, tc.text, got, a.Target(StageRegion))
			}
			if tc.kind == RouteProject && a.Target(StageRegion) != (Target{Project: route.Project}) {
				t.Errorf("hint did not land on the Project working directory: %+v", a.Target(StageRegion))
			}
		})
	}
}

func TestWorkspaceVisualBadgeAndNativeSelection(t *testing.T) {
	t.Run("editor", func(t *testing.T) {
		a, tt := coverageWorkspace(t, 1280, nil)
		const field = "What do you want to work on?"
		tt.Type("alpha βeta\nnext line")
		coveragePress(t, tt, "<Esc>ggw")
		check := func(badge string, start, end int) {
			t.Helper()
			lo, hi := -1, -1
			for _, node := range tt.Access().Nodes {
				if node.Label == field && node.Value == "alpha βeta\nnext line" {
					lo, hi = node.SelStart, node.SelEnd
					break
				}
			}
			if lo != start || hi != end || !tt.Focused(field) {
				t.Errorf("%s: native selection [%d,%d), want [%d,%d) with editor focus", badge, lo, hi, start, end)
			}
			checkCoverageBadge(t, a, tt, badge, keys.Start, keys.Visual)
		}
		coveragePress(t, tt, "v")
		check("VISUAL", 6, 7)
		coveragePress(t, tt, "V") // same resolver mode; the native selection changes form
		check("V-LINE", 0, 10)
		coveragePress(t, tt, "v")
		check("VISUAL", 6, 7)
		coveragePress(t, tt, "<Esc>")
		checkCoverageBadge(t, a, tt, "NORMAL", keys.Start, keys.Normal)
		if !tt.Focused(field) {
			t.Error("Visual Escape should leave editing focus in the native field")
		}
	})
	t.Run("reader", func(t *testing.T) {
		const prose = "Alpha βeta gamma."
		fixture := conversationFixtureAgentText(t, prose)
		a, tt := coverageWorkspace(t, 1280, func(_ local.Profile, o *RootOptions) {
			o.Dial = func(env client.Env) *client.Client { return client.Demo(fixture, env) }
		})
		if !a.Show(Route{Kind: RouteConversation, Conversation: convFixtureIdle}) {
			t.Fatal("real Conversation screen unavailable")
		}
		tt.Advance(75 * time.Millisecond)
		press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
		press("/")
		tt.Type("βeta")
		press("<CR>")
		stop := a.Target(StageRegion)
		for _, enter := range []string{"v", "V"} {
			press(enter)
			checkCoverageBadge(t, a, tt, "VISUAL", keys.Conversation, keys.Visual)
			a.FocusSidebar()
			tt.Frame()
			checkCoverageBadge(t, a, tt, "NORMAL", keys.Sidebar, keys.Normal)
			press("q")
			checkCoverageBadge(t, a, tt, "VISUAL", keys.Conversation, keys.Visual)
			if !a.region(StageRegion).host.FocusWithin() || a.Target(StageRegion) != stop {
				t.Errorf("%s did not return from the sidebar to the same selected stop", enter)
			}
			tt.SetClipboard("unchanged")
			press("y")
			if got := tt.Clipboard(); got != prose {
				t.Errorf("%s then y copied %q, want whole block %q", enter, got, prose)
			}
			checkCoverageBadge(t, a, tt, "NORMAL", keys.Conversation, keys.Normal)
		}
		press("V<Esc>")
		checkCoverageBadge(t, a, tt, "NORMAL", keys.Conversation, keys.Normal)
	})
}

func checkCoverageBadge(t *testing.T, a *App, tt *ui.Tester, label string, ctx keys.Context, mode keys.Mode) {
	t.Helper()
	if got := a.active().scope.Peek(); got != (keyScope{ctx, mode}) {
		t.Errorf("%s: active scope = %+v, want %s/%s", label, got, ctx, mode)
	}
	box, ok := tt.Find(label)
	if !ok {
		t.Errorf("%s/%s: mode badge did not paint %q", ctx, mode, label)
		return
	}
	if mode == keys.Visual {
		ink := a.Color("state.stale")
		frame := tt.Image()
		for x := int(box.X) - 13; x < int(box.X); x++ {
			c := frame.RGBAAt(x, int(box.Y+box.H/2))
			if c.R == ink.R && c.G == ink.G && c.B == ink.B {
				return
			}
		}
		t.Errorf("%s/%s: %q badge did not paint its steel edge", ctx, mode, label)
	}
}

func TestWorkspaceRootForgetRequiresPhysicalConfirmation(t *testing.T) {
	_, tt := coverageWorkspace(t, 1280, nil)
	coveragePress(t, tt, "<Esc>")
	coveragePress(t, tt, ":")
	tt.Type("forget-server")
	coveragePress(t, tt, "<CR>")
	if !tt.HasText("Forget ") {
		t.Fatalf("Root did not open its forget confirmation: %q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "forgets"); ok {
		t.Error("confirmation is a key hint, not a clickable authority")
	}
	coveragePress(t, tt, "<CR>")
	tt.KeyRepeat(0, ui.KeyY)
	if !tt.HasText("Forget ") || tt.HasText("Connect to a tau server") {
		t.Fatal("Enter or repeated y acted as a confirmation")
	}
	coveragePress(t, tt, "y")
	waitRoot(t, tt, "fresh y did not remove the selected server", func() bool { return tt.HasText("Connect to a tau server") })
}

func TestWorkspaceAnswerCannotBeConfirmedByPaletteOrClick(t *testing.T) {
	a, tt := coverageWorkspace(t, 1280, nil)
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
	press("<Esc><leader>oh:")
	tt.Type("answer")
	press("<CR>")
	if a.Route().Kind != RouteHome || a.Focus() == FloatRegion && a.active().scope.Peek().ctx == keys.Readback {
		t.Fatal("a list palette invocation acquired decision authority")
	}
	if a.Focus() == FloatRegion {
		press("<Esc>")
	}
	press("<CR>")
	tt.Advance(80 * time.Millisecond)
	if a.Route().Decision != coverageDecision {
		t.Fatalf("the real list did not open the expected decision: %+v", a.Route())
	}
	press("Gk")
	if err := tt.Click("Answer"); err != nil {
		t.Fatal(err)
	}
	if a.active().scope.Peek().ctx != keys.Readback {
		t.Fatalf("Answer click should only open readback: %q", tt.Texts())
	}
	tt.Advance(450 * time.Millisecond)
	if err := tt.Click("Press Y to send this answer"); err != nil {
		t.Fatal(err)
	}
	press(":<CR>")
	tt.KeyRepeat(0, ui.KeyY)
	for _, p := range a.Model.Peek().Outbox {
		if p.Kind == "answer" && p.Decision == coverageDecision {
			t.Fatal("click, Enter, palette or a repeat sent an answer")
		}
	}
	if a.active().scope.Peek().ctx != keys.Readback {
		t.Fatal("readback lost keys to the command line or a repeated y")
	}
	press("y")
	tt.Advance(1300 * time.Millisecond)
	if !tt.HasText("answered revise") {
		t.Fatalf("fresh y did not send the fixture's answer: %q", tt.Texts())
	}
}

func TestWorkspaceDecisionReplyKeyCoverage(t *testing.T) {
	a, tt := coverageWorkspace(t, 1280, nil)
	c := keyAudit{t: t, a: a, tt: tt}
	if !a.Show(coverageRoute(RouteDecision)) {
		t.Fatal("real Decision screen unavailable")
	}
	tt.Advance(80 * time.Millisecond)
	c.press("Gk")
	if !c.openFloat("Readback before inbox update", "<leader>ad", keys.Readback) {
		c.finish()
		return
	}
	tt.Advance(3 * time.Second) // Demo replaces the open decision while it is being read.
	c.press("y")
	if a.Focus() != FloatRegion || a.active().scope.Peek().ctx != keys.Reply || !tt.HasText("Not recorded.") {
		t.Fatalf("expected a real Reply after the changed inbox veto: context=%s status=%q", a.active().scope.Peek().ctx, a.echo.Peek())
	}
	for _, p := range a.Model.Peek().Outbox {
		if p.Kind == "answer" && p.Decision == coverageDecision {
			t.Fatal("changed inbox did not veto the pinned answer")
		}
	}
	c.audit("Decision reply")
	c.dismiss("Decision reply")
	if a.Route().Decision != coverageDecision {
		t.Fatal("dismissing Reply changed the underlying decision")
	}
	c.finish()
}

func TestWorkspaceBindEffectiveKeysAndWrite(t *testing.T) {
	a, tt := coverageWorkspace(t, 960, func(p local.Profile, _ *RootOptions) {
		if err := p.EditSetting([]string{"keys", "project.bind", "<leader>pb"}, "<leader>ph"); err != nil {
			t.Fatal(err)
		}
	})
	coveragePress(t, tt, "<Esc>")
	coveragePress(t, tt, "<leader>pb")
	if tt.HasExactText("Bind a project") {
		t.Fatal("superseded default key still opens Bind")
	}
	// Read the physical key from the effective map, but pin its spelling
	// independently so an ignored settings override cannot pass this test.
	var rebound string
	for _, b := range a.Keymap().ActiveBindings(keys.Start, keys.Normal) {
		if b.Command == "project.bind" {
			rebound = keys.Written(b.Sequence)
		}
	}
	if rebound != "<leader>ph" {
		t.Fatalf("active Bind key = %q; want saved override", rebound)
	}
	coveragePress(t, tt, rebound)
	if !tt.Focused("name") {
		t.Fatalf("rebound key did not invoke Bind: %q", tt.Texts())
	}
	tt.Type("scratch broken")
	coveragePress(t, tt, "<C-w><BS>")
	coveragePress(t, tt, "<Tab>")
	if !tt.Focused("working directory") {
		t.Fatal("Bind Insert Tab didn't move to working directory")
	}
	tt.Type("discard")
	coveragePress(t, tt, "<C-u><S-Tab>")
	if f, ok := tt.AccessByRole(ui.RoleTextField, "name"); !ok || !tt.Focused("name") || f.Value != "scratch" {
		t.Fatalf("Bind name after erasing and moving back: %+v", f)
	}
	coveragePress(t, tt, "<CR>")
	tt.Type("/home/vrod/src/scratch")
	coveragePress(t, tt, "<Esc>")
	if s := a.active().scope.Peek(); s != (keyScope{keys.Bind, keys.CommandMode}) {
		t.Fatalf("first Esc should leave Insert in Bind, got %+v", s)
	}
	// Moving and toggling must affect what Bind asks to send. Cancel the
	// first preview and submit the second extension selection to Demo.
	coveragePress(t, tt, "j<Space><CR>")
	if !tt.HasText("Bind scratch with w2?") {
		t.Fatalf("checklist motion/toggle did not select w2: %q", tt.Texts())
	}
	coveragePress(t, tt, "n<Space>k<Space><CR>")
	if a.active().scope.Peek().ctx != keys.Confirm || !tt.HasText("Bind scratch with w1?") {
		t.Fatalf("no exact confirm for the edited values: %q", tt.Texts())
	}
	coveragePress(t, tt, "<CR>")
	tt.KeyRepeat(0, ui.KeyY)
	bindPending := func() (client.Pending, bool) {
		for _, p := range a.Model.Peek().Outbox {
			if p.Kind == "bind" && p.Conv.Project == "scratch" {
				return p, true
			}
		}
		return client.Pending{}, false
	}
	if _, sent := bindPending(); a.active().scope.Peek().ctx != keys.Confirm || sent {
		t.Fatal("confirmation got through a non-fresh press")
	}
	coveragePress(t, tt, "y")
	if _, sent := bindPending(); !sent {
		t.Fatal("fresh y did not submit the actual Bind")
	}
	tt.Advance(350 * time.Millisecond)
	// Demo only acknowledges the exact recorded body (project, server path
	// and extensions); a different body remains in the outbox without a reply.
	if p, sent := bindPending(); !sent || p.State != client.WriteDone {
		t.Fatalf("fixture did not acknowledge the actual Bind: kind=%s project=%s state=%s", p.Kind, p.Conv.Project, p.State)
	}
}
