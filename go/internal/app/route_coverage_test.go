package app

import (
	"bytes"
	"fmt"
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

func (c *keyAudit) openFloat(name, seq string, want keys.Context) bool {
	c.t.Helper()
	if command, ok := strings.CutPrefix(seq, ":"); ok && command != "" {
		c.press(":")
		c.tt.Type(command)
		c.press("<CR>")
	} else {
		c.press(seq)
	}
	if c.a.Focus() != FloatRegion || c.a.active().scope.Peek().ctx != want {
		c.t.Logf("%s %s: route=%v scope=%+v status=%q", name, seq, c.a.Route(), c.a.active().scope.Peek(), c.a.echo.Peek())
		c.gap("%s %s did not open %s", name, seq, want)
		return false
	}
	c.audit(name)
	return true
}

func (c *keyAudit) dismiss(name string) {
	c.press("<Esc>")
	if c.a.Focus() == FloatRegion {
		c.gap("%s <Esc> did not dismiss its float", name)
		// Don't let one broken exit mask tests of other floats.
		c.a.CloseFloat()
		c.tt.Frame()
	}
}

func (c *keyAudit) startFloats() {
	c.checkStartClipboard()
	c.checkEditorNewline("Start", "What do you want to work on?")
	// Seed an actual departure for :jumps, whose empty case is a status line.
	c.a.Navigate(Route{Kind: RouteHome})
	c.tt.Frame()
	c.a.Navigate(Route{Kind: RouteStart})
	c.tt.Frame()
	for _, f := range []struct {
		name, seq string
		ctx       keys.Context
	}{
		{"Palette", "<leader>;", keys.Picker}, {"Command line", ":", keys.Picker},
		{"Find objects", "<leader>.", keys.Picker}, {"Key help", "<leader>hk", keys.Picker},
		{"Settings", "<leader>hs", keys.Settings}, {"Server", "<leader>os", keys.Server},
		{"Outbox", "<leader>ru", keys.Outbox}, {"Start project picker", "<M-p>", keys.Picker},
		{"Start workflow picker", "<M-w>", keys.Picker}, {"Bind project", "<leader>pb", keys.Bind},
		{"Messages", ":messages", keys.Picker}, {"Jump list", ":jumps", keys.Picker},
	} {
		c.press("<Esc>") // Start restores the editor in Insert when a float returns.
		if c.openFloat(f.name, f.seq, f.ctx) {
			if f.ctx == keys.Bind {
				c.press("<Esc>") // Insert -> checklist, not dismiss
				if scope := c.a.active().scope.Peek(); scope != (keyScope{keys.Bind, keys.CommandMode}) {
					c.gap("Bind project <Esc> did not enter checklist")
				}
			}
			c.dismiss(f.name)
		}
	}
}

func (c *keyAudit) checkStartClipboard() {
	const label = "What do you want to work on?"
	const draft = "alpha café"
	c.tt.Type(draft)
	c.press("<Esc>0w")
	c.tt.SetClipboard("keep clipboard")
	c.press("<leader>y")
	if c.tt.Clipboard() != draft+"\n" || c.a.active().scope.Peek() != (keyScope{keys.Start, keys.Normal}) {
		c.gap("Start start/n <leader>y yank.clipboard")
	}
	c.press("0wve")
	c.tt.SetClipboard("keep clipboard")
	c.press("<leader>y")
	if c.tt.Clipboard() != "café" || c.a.active().scope.Peek() != (keyScope{keys.Start, keys.Visual}) {
		c.gap("Start start/v <leader>y yank.clipboard")
	}
	if field, ok := c.tt.AccessByRole(ui.RoleTextField, label); !ok || field.Value != draft {
		c.gap("Start clipboard keys changed the draft")
	}
	c.press("<Esc>A<CR>") // leave the same draft open in Insert for newline proof
}

func (c *keyAudit) conversationCoverage() {
	c.press(":")
	c.tt.Type("textobjects")
	c.press("<CR>")
	if c.tt.HasExactText("Text objects") || c.a.Keymap().Applies("textobject.tau", keys.Conversation) {
		c.gap("Conversation offers standalone :textobjects instead of yank-prefix help")
	}
	if c.a.Focus() == FloatRegion {
		c.dismiss("Conversation command line")
	}
	c.readerMotions("Conversation")
	c.conversationViewport()
	if c.openFloat("Conversation model picker", "<leader>cm", keys.Picker) {
		c.dismiss("Conversation model picker")
	}
	if c.openFloat("Conversation thinking picker", "<leader>ct", keys.Picker) {
		c.dismiss("Conversation thinking picker")
	}
	bindings := c.a.Keymap().ActiveBindings(keys.Conversation, keys.Normal)
	for _, seq := range []string{"i", "a", "o"} {
		if !hasEffectiveBinding(bindings, seq, "composer.focus") {
			c.gap("Conversation missing default %s composer.focus", seq)
		}
	}
	for _, binding := range bindings {
		if binding.Command != "composer.focus" {
			continue
		}
		if !c.readerSearch("the") {
			c.gap("Conversation needs a prose stop to check composer.focus")
			return
		}
		// i/a stand alone here. yi/ya are yank-object prefixes in the reader.
		seq := keys.Written(binding.Sequence)
		c.press(seq)
		active, noIME := c.tt.TextInputActive()
		if c.a.active().scope.Peek() != (keyScope{keys.Composer, keys.Insert}) || !active || noIME || !c.tt.Focused("Composer") {
			c.gap("Conversation %s did not focus native Composer Insert as advertised", seq)
			c.press("<Esc>")
			continue
		}
		c.audit("Composer")
		// A different fragment for each key, so typing cannot pass by leaving
		// the preceding key's draft unchanged.
		draft := "native café via " + seq
		c.tt.Type(draft)
		if field, ok := c.tt.AccessByRole(ui.RoleTextField, "Composer"); !ok || !strings.Contains(field.Value, draft) {
			c.gap("Conversation %s did not type %q into the native Composer: %+v", seq, draft, field)
		}
		c.checkEditorNewline("Composer", "Composer")
		c.press("<Esc><Esc>")
		if c.a.active().scope.Peek() != (keyScope{keys.Conversation, keys.Normal}) {
			c.gap("Composer Escape did not restore Conversation reader focus after %s", seq)
			return
		}
	}
}

func (c *keyAudit) decisionCoverage() {
	c.checkTextObjectHelp("Decision", "ciw")
	c.press("Gk") // the fixture's revise choice
	if c.openFloat("Answer readback", "<leader>ad", keys.Readback) {
		// A root modal must not let an inherited global route take its keys.
		c.press("<leader>oh")
		if c.a.Focus() != FloatRegion || c.a.active().scope.Peek().ctx != keys.Readback {
			c.gap("Readback leaked global open.home")
		}
		c.dismiss("Answer readback")
	}
	c.press("gg<leader>mw")
	c.tt.Frame()
	if c.a.active().scope.Peek().ctx != keys.Note {
		c.t.Logf("Decision note opener: scope=%+v status=%q", c.a.active().scope.Peek(), c.a.echo.Peek())
		c.gap("Decision <leader>mw did not open the note editor")
		return
	}
	c.audit("Note")
	c.checkEditorNewline("Note", "Note")
	c.press("<Esc>q")
	c.readerMotions("Decision")
	c.decisionPages()
}

func (c *keyAudit) checkTextObjectHelp(name, example string) {
	c.press(":")
	c.tt.Type("textobjects")
	c.press("<CR>")
	if !c.tt.HasText(example) || c.a.Focus() != FloatRegion || c.a.active().scope.Peek().ctx != keys.Picker {
		c.gap("%s :textobjects did not show reader-specific %s grammar", name, example)
	} else {
		c.audit(name + " textobject help")
	}
	if c.a.Focus() == FloatRegion {
		c.dismiss(name + " textobject help")
	}
}

func (c *keyAudit) checkEditorNewline(name, label string) {
	c.tt.Type("before")
	c.press("<CR>")
	c.tt.Type("after")
	if field, ok := c.tt.AccessByRole(ui.RoleTextField, label); !ok || !strings.Contains(field.Value, "before\nafter") {
		c.gap("%s %s/i <CR> editor.newline did not edit the draft", name, c.a.active().scope.Peek().ctx)
	}
}

func (c *keyAudit) projectCoverage() {
	c.checkTextObjectHelp("Project", "␣yiw")
	c.tt.Resize(1280, 480)
	c.readerMotions("Project")
	c.projectHalfPages()
	c.tt.Resize(1280, 800)
	c.tt.Frame()
	for _, f := range []struct{ name, seq string }{{"Add extensions", "<leader>pa"}, {"Remove extensions", "<leader>pr"}} {
		if c.openFloat(f.name, f.seq, keys.Bind) {
			c.dismiss(f.name)
		}
	}
	c.a.SetTarget(StageRegion, Target{Project: "render-core", Option: client.OptionKey{Extension: "w1", Name: "base"}})
	c.tt.Frame()
	c.press("i")
	if c.a.active().scope.Peek().ctx != keys.Field {
		c.gap("Project i did not focus option field")
		return
	}
	c.audit("Field")
}

func (c *keyAudit) auditChart() {
	for _, f := range []struct{ name, seq string }{
		{"Chart metric", "<leader>mm"}, {"Chart window", "<leader>mr"},
		{"Chart project", "<leader>pf"}, {"Chart split", "<leader>mg"},
		{"Chart keep", "<leader>mf"}, {"Chart plot", "<leader>mt"},
	} {
		if c.openFloat(f.name, f.seq, keys.Picker) {
			c.dismiss(f.name)
		}
	}
	c.press("K")
	if c.a.Focus() == FloatRegion || c.a.echo.Peek() == "" {
		c.gap("Chart chart/n K did not report chart limits instead of Peek")
	}
	bindings := c.a.Keymap().ActiveBindings(keys.Chart, keys.Normal)
	for seq, want := range map[string]keys.CommandID{"j": "chart.strip", "k": "chart.strip", "h": "chart.time", "l": "chart.time", "K": "chart.limits"} {
		if !hasEffectiveBinding(bindings, seq, want) {
			c.gap("Chart chart/n %s did not shadow parent with %s", seq, want)
		}
	}
	// Chart's document cursor is independent of its data target and it has
	// no yank command. Its inherited motions are tested on the painted
	// histogram and overflowing split plot in chart_key_coverage_test.go.
}

func hasEffectiveBinding(bindings []keys.Binding, seq string, command keys.CommandID) bool {
	return slices.ContainsFunc(bindings, func(b keys.Binding) bool { return b.Command == command && keys.Written(b.Sequence) == seq })
}

func TestWorkspaceSharedDecisionNavigation(t *testing.T) {
	a, tt := coverageWorkspace(t, 1280, nil)
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
	press("<Esc>gd")
	if a.Route().Kind != RouteStart {
		t.Fatalf("gd invented a link on Start: %v", a.Route())
	}
	press("]q")
	if got := a.Route(); got.Kind != RouteDecision || got.Decision != coverageDecision {
		t.Fatalf("first ]q did not open the oldest inbox decision: %v", got)
	}
	tt.Advance(80 * time.Millisecond)
	press("2]q")
	other := a.Route().Decision
	if other.ID == "" || other == coverageDecision {
		t.Fatalf("counted ]q did not move from the pinned decision: %v", a.Route())
	}
	press("2[q")
	if got := a.Route().Decision; got != coverageDecision {
		t.Fatalf("reverse count did not return to %v: %v", coverageDecision, got)
	}
	press("<C-h>g")
	// A change in the sidebar selection between g and d must not select a
	// different project's conversation. No direct dispatch is used here.
	a.SetTarget(SidebarRegion, Target{Decision: other})
	tt.Frame()
	press("d")
	if got := a.Route(); got.Kind != RouteConversation || got.Conversation != (client.ConvRef{Project: "render-core", ID: 3}) {
		t.Fatalf("gd did not follow pinned decision's conversation: %+v", got)
	}
}

func TestWorkspaceNarrowPeekKeyCoverage(t *testing.T) {
	a, tt := coverageWorkspace(t, 900, nil)
	c := keyAudit{t: t, a: a, tt: tt}
	for _, kind := range []RouteKind{RouteHome, RouteConversations, RouteTimeline, RouteFaults, RouteProjects, RouteMetrics} {
		if !a.Show(coverageRoute(kind)) {
			continue // the main audit reports the missing route
		}
		tt.Advance(60 * time.Millisecond)
		c.press("<Esc>")
		name := placeName(kind) + " Peek"
		if c.openFloat(name, "K", keys.Peek) {
			route := a.Route()
			c.press("<leader>op")
			if a.Route() != route || a.active().scope.Peek().ctx != keys.Peek {
				c.gap("%s leaked global open.projects", name)
			}
			c.dismiss(name)
		}
	}
	if a.Show(coverageRoute(RouteProject)) {
		a.FocusSidebar()
		tt.Frame()
		if c.openFloat("Sidebar open item Peek", "K", keys.Peek) {
			c.dismiss("Sidebar open item Peek")
		}
		from := a.Route()
		c.press("x")
		if a.Route() == from {
			c.gap("Sidebar sidebar/n x did not close the drawn open item")
		}
		if _, ok := projectByID(a.Model.Peek(), from.Project); !ok {
			c.gap("Sidebar sidebar/n x changed the server project instead of closing its item")
		}
	}
	c.finish()
}

func (c *keyAudit) checkHideIsNotAlias(name string, region Region) {
	route, target := c.a.Route(), c.a.Target(region)
	c.press(":")
	if c.a.active().scope.Peek().ctx != keys.Picker {
		c.gap("%s did not open command line for :hide check", name)
		return
	}
	c.tt.Type("hide")
	c.press("<CR>")
	if c.a.Route() != route || c.a.Target(region) != target {
		c.gap("%s :hide ran without a failure or outbox row", name)
	}
	if c.a.Focus() == FloatRegion {
		c.dismiss(name + " command line")
	}
}

func (c *keyAudit) listBuiltins(name string, region Region) {
	press := func(before, key string) {
		if before != "" {
			c.press(before)
		}
		pinned := c.a.Target(region)
		c.press(key)
		if c.a.Target(region) == pinned {
			c.gap("%s [builtin] list_motions %s did not move from %s", name, key, before)
		}
	}
	for _, seq := range declaredBuiltins(c.t)["list_motions"] {
		switch seq {
		case "j", "G", "<C-d>":
			press("gg", seq)
		case "k", "gg", "<C-u>":
			press("G", seq)
		case "/", "?":
			search := fmt.Sprintf("%s [builtin] list_motions %s search", name, seq)
			if c.openFloat(search, seq, keys.Picker) {
				c.dismiss(search)
			}
		case "n", "N": // both directions are checked after submitting a real query below
		default:
			c.gap("%s [builtin] list_motions %s has no behavior probe", name, seq)
		}
	}
	if region == SidebarRegion {
		c.checkHideIsNotAlias(name, region)
		if c.openFloat("Sidebar row search", "/", keys.Picker) {
			c.tt.Type("o")
			c.press("<CR>")
			first := c.a.Target(region)
			press("", "n")
			c.press("N")
			if c.a.Target(region) != first {
				c.gap("Sidebar [builtin] list_motions N did not return to previous match")
			}
		} else {
			c.gap("Sidebar [builtin] list_motions n/N needs a submitted search")
		}
		if !hasEffectiveBinding(c.a.Keymap().ActiveBindings(keys.Sidebar, keys.Normal), "x", "view.close") {
			c.gap("Sidebar sidebar/n x did not shadow parent row.hide")
		}
		return
	}
	if c.a.Route().Kind == RouteMetrics {
		c.checkHideIsNotAlias(name, region)
		if c.openFloat("Metrics pin search", "/", keys.Picker) {
			c.tt.Type("pi.") // both recorded pins have a pi namespace
			c.press("<CR>")
			first := c.a.Target(region)
			press("", "n")
			c.press("N")
			if c.a.Target(region) != first {
				c.gap("Metrics [builtin] list_motions N did not return to previous pin match")
			}
		}
		if !hasEffectiveBinding(c.a.Keymap().ActiveBindings(keys.Metrics, keys.Normal), "x", "metrics.unpin") {
			c.gap("Metrics metrics/n x did not shadow parent row.hide")
		}
		c.press("gg")
		pin := c.a.Target(region)
		c.press("x")
		if c.a.Target(region) == pin || !c.tt.HasText("Unpinned ") {
			c.gap("Metrics metrics/n x did not unpin the drawn pin")
		}
		c.press("u")
		return
	}
	query := map[RouteKind]string{
		RouteHome: "Forecast is due", RouteConversations: "the", RouteTimeline: "Forecast is due",
		RouteFaults: "w", RouteProjects: "o",
	}[c.a.Route().Kind]
	c.press("gg/")
	if c.a.Focus() == FloatRegion && c.a.active().scope.Peek().ctx == keys.Picker {
		c.tt.Type(query)
		c.press("<CR>")
		first := c.a.Target(region)
		press("", "n")
		c.press("N")
		if c.a.Target(region) != first {
			c.gap("%s [builtin] list_motions N did not return to previous %q match", name, query)
		}
	} else {
		c.gap("%s [builtin] list_motions n/N missing a submitted search", name)
	}
	// list.open is inherited independently by each list screen. Prove its
	// effective l opens the first actual row with that row's typed identity.
	c.press("gg")
	from, target := c.a.Route(), c.a.Target(region)
	c.press("l")
	to := c.a.Route()
	match := target.Decision.ID != "" && to.Decision == target.Decision || target.Conv.ID != 0 && to.Conversation == target.Conv ||
		from.Kind == RouteProjects && to.Kind == RouteProject && to.Project == target.Project ||
		(from.Kind == RouteTimeline || from.Kind == RouteFaults) && to.Kind != from.Kind && (to.Decision.Project == target.Project || to.Conversation.Project == target.Project)
	if !match {
		c.gap("%s list/n l list.open did not follow the drawn row", name)
	}
	c.a.Show(from)
	c.tt.Frame()
}

func (c *keyAudit) readerSearch(query string) bool {
	c.press("gg/")
	if c.a.Focus() != FloatRegion || c.a.active().scope.Peek().ctx != keys.Picker {
		return false
	}
	c.tt.Type(query)
	c.press("<CR>")
	if c.a.Focus() == FloatRegion {
		c.dismiss("Reader search")
		return false
	}
	return true
}

func (c *keyAudit) visualCharacter() string {
	c.tt.SetClipboard("")
	c.press("v")
	if c.a.active().scope.Peek().mode != keys.Visual {
		return ""
	}
	if c.a.Route().Kind == RouteProject {
		c.press("<leader>y")
	} else {
		c.press("y")
	}
	if c.a.active().scope.Peek().mode == keys.Visual {
		c.press("<Esc>")
	}
	return c.tt.Clipboard()
}

const standaloneColumn = "Second visible column"
const standaloneTable = "| Left anchor | " + standaloneColumn + " | Third visible column | Fourth visible column | Right anchor |\n" +
	"|---|---|---|---|---|\n| first data | second data | third data | fourth data | fifth data"

func coverageConversationText(t *testing.T, source string) (*App, *ui.Tester) {
	t.Helper()
	fixture := conversationFixtureAgentText(t, source)
	a, tt := coverageWorkspace(t, 640, func(_ local.Profile, o *RootOptions) {
		o.Dial = func(env client.Env) *client.Client { return client.Demo(fixture, env) }
	})
	if !a.Show(Route{Kind: RouteConversation, Conversation: convFixtureIdle}) {
		t.Fatal("real Conversation screen unavailable")
	}
	tt.Advance(75 * time.Millisecond)
	return a, tt
}

func TestWorkspaceConversationTableHorizontalBuiltins(t *testing.T) {
	// This is a standalone table at the initial reader stop, not a table
	// reached by moving through the blocks of a mixed Markdown message.
	a, tt := coverageConversationText(t, standaloneTable)
	const column = standaloneColumn
	start := tableHeaderOnScreen(t, tt, column)
	point := ui.Point{X: start.box.X + 8, Y: start.box.Y + start.box.H/2}
	tt.Scroll(point, 52, 0)
	pan := tableHeaderOnScreen(t, tt, column)
	tt.Scroll(point, 20, 0)
	more := tableHeaderOnScreen(t, tt, column)
	if !(more.box.X < pan.box.X && pan.box.X < start.box.X && more.ink < pan.ink && pan.ink < start.ink) {
		t.Fatalf("standalone native wheel did not paint overflow on both sides: %+v -> %+v -> %+v", start, pan, more)
	}
	tt.Scroll(point, -20, 0)
	if got := tableHeaderOnScreen(t, tt, column); got != pan {
		t.Fatalf("reverse wheel did not restore the intermediate table position: %+v -> %+v", pan, got)
	}
	t.Logf("standalone wheel +52: header X %.1f -> %.1f DIP, painted ink X %d -> %d px", start.box.X, pan.box.X, start.ink, pan.ink)
	stop := a.Target(StageRegion)
	for _, mode := range []keys.Mode{keys.Normal, keys.Visual} {
		if mode == keys.Visual {
			coveragePress(t, tt, "V")
		}
		for _, seq := range []string{"zl", "zh", "2zl", "2zh"} {
			coveragePress(t, tt, seq)
			if got := tableHeaderOnScreen(t, tt, column); got != pan {
				t.Errorf("Conversation %s [builtin] %s panned a wheel-only standalone table: %+v -> %+v", mode, seq, pan, got)
				tt.Scroll(point, -1000, 0)
				tt.Scroll(point, 52, 0)
			}
			if a.Target(StageRegion) != stop || !a.region(StageRegion).host.FocusWithin() || a.active().scope.Peek() != (keyScope{keys.Conversation, mode}) {
				t.Errorf("Conversation %s changed the standalone table stop or physical %s key scope", seq, mode)
			}
		}
	}
	tt.SetClipboard("")
	coveragePress(t, tt, "y")
	if got := tt.Clipboard(); got != standaloneTable {
		t.Fatalf("standalone Visual yank = %q, want the original table %q", got, standaloneTable)
	}
}

func TestWorkspaceConversationTableSourceKeyCoverage(t *testing.T) {
	const source = standaloneTable + " |"
	_, tt := coverageConversationText(t, source)
	if node, ok := tt.AccessByRole(ui.RoleColumnHeader, standaloneColumn); !ok || node.Offscreen {
		t.Fatal("the standalone source fixture did not paint a native table")
	}
	for _, seq := range []string{"yy", "Vy"} {
		tt.SetClipboard("")
		coveragePress(t, tt, seq)
		if got := tt.Clipboard(); got != source {
			t.Errorf("Conversation %s did not copy the table's exact source: got %q, want %q", seq, got, source)
		}
	}
}

func TestWorkspaceProjectFittedHorizontalBuiltins(t *testing.T) {
	// The launcher permits 640×480. Even long workdir and option values
	// wrap inside the actual Project column at that size.
	path := "/home/vrod/src/render/" + strings.Repeat("long-project-directory/", 12) + "path-tail"
	branch := strings.Repeat("topic_branch_", 28) + "branch-tail"
	rewrite := func(fixture []byte, old, new string) []byte {
		t.Helper()
		out := bytes.Replace(fixture, []byte(old), []byte(new), 1)
		if bytes.Equal(out, fixture) {
			t.Fatalf("recorded Project fixture no longer contains %s", old)
		}
		return out
	}
	fixture := rewrite(design.Fixture, `"workdir": "/home/vrod/src/render"`, `"workdir": "`+path+`"`)
	fixture = rewrite(fixture, `"reviewer": "openai/gpt-5.1"`, `"base": "`+branch+`", "reviewer": "openai/gpt-5.1"`)
	a, tt := coverageWorkspace(t, 640, func(_ local.Profile, o *RootOptions) {
		o.Dial = func(env client.Env) *client.Client { return client.Demo(fixture, env) }
	})
	tt.Resize(640, 480)
	if !a.Show(coverageRoute(RouteProject)) {
		t.Fatal("real Project screen unavailable")
	}
	tt.Advance(80 * time.Millisecond)
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
	press("gg")
	check := func(text string) {
		t.Helper()
		stage, _ := tt.Find("Stage")
		box, found := tt.Find(text)
		if !found || box.X < stage.X || box.X+box.W > stage.X+stage.W || box.H <= Type("mono.small").Line {
			t.Fatalf("long Project text did not wrap inside the reachable stage: text=%+v stage=%+v", box, stage)
		}
		target := a.Target(StageRegion)
		for _, key := range []string{"zl", "zh"} {
			press(key)
			if got, ok := tt.Find(text); !ok || got != box || a.Target(StageRegion) != target {
				t.Fatalf("Project %s panned or moved off a fitted text row: %+v -> %+v", key, box, got)
			}
		}
	}
	check(path)
	press("/")
	tt.Type("branch-tail")
	press("<CR>")
	if want := (client.OptionKey{Extension: "w1", Name: "base"}); a.Target(StageRegion).Option != want {
		t.Fatalf("search did not reach the tail of the wrapped base option: %+v", a.Target(StageRegion))
	}
	check(branch)
}

func (c *keyAudit) projectHalfPages() {
	c.press("gg")
	anchor := func() ui.Rect {
		c.t.Helper()
		p, ok := c.tt.Find("working directory")
		if !ok {
			c.t.Fatal("Project workdir is not laid out")
		}
		return p
	}
	top := anchor()
	point := ui.Point{X: top.X + 30, Y: top.Y + 5}
	c.tt.Scroll(point, 0, 10_000)
	if anchor().Y >= top.Y {
		c.t.Fatal("Project fixture did not overflow vertically")
	}
	c.tt.Scroll(point, 0, -10_000)
	c.press("ggM") // start inside the first half page, not on its first row
	before := anchor()
	start := c.a.Target(StageRegion)
	c.press("<C-d>")
	down := anchor()
	if down.Y >= before.Y || c.a.Target(StageRegion) == start || !c.tt.HasText("designer") {
		c.gap("Project [builtin] reader_motions <C-d> did not move from gg")
	}
	// Start on the top visible row of the last page. A half page up
	// must reveal a row above the current viewport.
	c.tt.Scroll(point, 0, 10_000)
	c.press("H")
	before = anchor()
	start = c.a.Target(StageRegion)
	c.press("<C-u>")
	if anchor().Y <= before.Y || c.a.Target(StageRegion) == start {
		c.gap("Project [builtin] reader_motions <C-u> did not move from G")
	}
}

func (c *keyAudit) decisionPages() {
	c.tt.Resize(1280, 480)
	c.press("gg")
	anchor := func() ui.Rect {
		c.t.Helper()
		b, ok := c.tt.Find("NDJSON export of the event log")
		if !ok {
			c.t.Fatal("recorded Decision heading was not laid out")
		}
		return b
	}
	top := anchor()
	point := ui.Point{X: top.X + 40, Y: top.Y + 8}
	c.tt.Scroll(point, 0, 50)
	if anchor().Y >= top.Y {
		c.t.Fatal("Decision basis did not overflow vertically")
	}
	c.tt.Scroll(point, 0, -10_000)
	copyHere := func() string {
		c.tt.SetClipboard("")
		c.press("y")
		return c.tt.Clipboard()
	}
	c.press("ggM")
	const heading = "# NDJSON export of the event log"
	if got := copyHere(); got != heading {
		c.t.Fatalf("expected the opening Decision heading, yanked %q", got)
	}
	c.press("<C-d>")
	if here := copyHere(); here != "## Shape of a line" {
		c.gap("Decision [builtin] reader_motions <C-d> did not move from gg")
		// Start the reverse check at actual prose even if the Down key failed.
		c.press("/")
		c.tt.Type("Shape of a line")
		c.press("<CR>")
	}
	c.press("<C-u>")
	if copyHere() != heading {
		c.gap("Decision [builtin] reader_motions <C-u> did not return from Shape of a line")
	}

	// At 800 DIP a full-page key can reach another cursor stop without
	// scrolling. At 480 DIP check both the actual destination and scroll.
	c.press("gg")
	before := anchor().Y
	c.press("<C-f>")
	first, _, _ := strings.Cut(copyHere(), "\n")
	after := anchor().Y
	c.t.Logf("Decision <C-f>: heading Y %.1f -> %.1f DIP, yanked %q", before, after, first)
	if after >= before || first != "- Lines end with `\\n`. The output has no header and no trailing comma." {
		c.gap("Decision [builtin] reader_motions <C-f> from gg did not reach the line-rules list and scroll down")
	}
	c.press("G") // independent starting point for the reverse key
	if got := copyHere(); got != "abort" {
		c.t.Fatalf("expected the final Decision choice, yanked %q", got)
	}
	before = anchor().Y
	c.press("<C-b>")
	after, got := anchor().Y, copyHere()
	c.t.Logf("Decision <C-b>: heading Y %.1f -> %.1f DIP, yanked %q", before, after, got)
	if after <= before || got != "## Export path" {
		c.gap("Decision [builtin] reader_motions <C-b> from G did not reach Export path and scroll up")
	}
}

func (c *keyAudit) conversationViewport() {
	c.tt.Resize(1280, 480)
	c.press("gg")
	transcript, ok := c.tt.Find("Conversation transcript")
	if !ok {
		c.t.Fatal("real native transcript was not mounted")
	}
	point := ui.Point{X: transcript.X + 42, Y: transcript.Y + 20}
	const prose = "I'll read how the log is stored first."
	anchor := func() ui.Rect {
		c.t.Helper()
		p, ok := c.tt.Find(prose)
		if !ok {
			c.t.Fatalf("transcript lost its opening prose: %q", c.tt.Texts())
		}
		return p
	}
	c.tt.Scroll(point, 0, -10_000)
	top := anchor()
	c.tt.Scroll(point, 0, 40)
	if anchor().Y >= top.Y {
		c.t.Fatal("Conversation fixture did not overflow vertically")
	}
	stop := c.a.Target(StageRegion)
	// These four keys scroll the viewport without changing the stop.
	// Seed the reverse keys independently with real wheel scroll.
	for _, tc := range []struct {
		down, up string
		step     float32
	}{
		{"<C-f>", "<C-b>", transcript.H},
		{"<C-e>", "<C-y>", Type("prose").Line},
	} {
		c.tt.Scroll(point, 0, -10_000)
		c.press(tc.down)
		p, found := c.tt.Find(prose)
		if (found && p.Y != top.Y-tc.step) || (!found && top.Y-tc.step >= transcript.Y) {
			c.gap("Conversation [builtin] reader_motions %s did not scroll by %g DIP", tc.down, tc.step)
		}
		if c.a.Target(StageRegion) != stop {
			c.gap("Conversation [builtin] reader_motions %s moved the cursor while scrolling", tc.down)
		}
		c.tt.Scroll(point, 0, -10_000)
		c.tt.Scroll(point, 0, tc.step)
		if p, found := c.tt.Find(prose); found && p.Y >= top.Y {
			c.t.Fatalf("wheel setup for %s did not advance the viewport", tc.up)
		}
		c.press(tc.up)
		if p, found := c.tt.Find(prose); !found || p.Y != top.Y || c.a.Target(StageRegion) != stop {
			c.gap("Conversation [builtin] reader_motions %s did not restore the viewport without moving the cursor", tc.up)
		}
	}
	c.press("gg/")
	c.tt.Type(prose)
	c.press("<CR>")
	stop = c.a.Target(StageRegion)
	c.press("zt")
	start := anchor().Y
	c.press("zz")
	middle := anchor().Y
	c.press("zb")
	bottom := anchor().Y
	if start != transcript.Y || c.a.Target(StageRegion) != stop {
		c.gap("Conversation [builtin] reader_motions zt did not align searched prose at the top")
	}
	if middle <= start {
		c.gap("Conversation [builtin] reader_motions zz did not move from gg5j")
	}
	if bottom <= middle || c.a.Target(StageRegion) != stop {
		c.gap("Conversation [builtin] reader_motions zz/zb did not align the same stop in the middle and bottom")
	}
	c.tt.Resize(1280, 800)
}

func (c *keyAudit) readerMotions(name string) {
	// Decision's prose cursor is finer than Target. Use the currently
	// selected paragraph's actual yank to distinguish those stops.
	stop := func() string {
		if c.a.Route().Kind == RouteDecision {
			c.tt.SetClipboard("")
			c.press("y")
			return c.tt.Clipboard()
		}
		return fmt.Sprint(c.a.Target(StageRegion))
	}
	moved := func(init, key string, observe func() string) {
		c.press(init)
		before := observe()
		c.press(key)
		if after := observe(); before == after {
			c.gap("%s [builtin] reader_motions %s did not move from %s", name, key, init)
		}
	}
	viewport := func() string {
		// Sample what was painted (including clipped row bounds), not the
		// scroll request or the handler's boolean result.
		var out strings.Builder
		nodes := c.tt.Access().Nodes
		for _, n := range nodes {
			if n.Label == "" || n.Bounds.W <= 0 || n.Bounds.H <= 0 {
				continue
			}
			for i := n.Parent; i >= 0; i = nodes[i].Parent {
				if nodes[i].Label == "Stage" {
					fmt.Fprintf(&out, "%s:%g,%g;", n.Label, n.Bounds.X, n.Bounds.Y)
					break
				}
			}
		}
		return out.String()
	}
	ctx := c.a.active().scope.Peek().ctx
	query := "the"
	if ctx == keys.Project {
		query = "claude" // designer and implementer in the recorded options
	}
	bindings := c.a.Keymap().ActiveBindings(ctx, keys.Normal)
	motions := declaredBuiltins(c.t)["reader_motions"]
	if ctx == keys.Conversation {
		// Review 8 retires exactly these shared keys in Conversation. Checking
		// only the active inventory would let removed/inert bindings disappear.
		for _, seq := range motions {
			if !slices.Contains(conversationRetiredMotions, seq) && !hasEffectiveBinding(bindings, seq, "") {
				c.gap("Conversation [builtin] reader_motions %s missing from effective bindings", seq)
			}
		}
		motions = nil
		for _, binding := range bindings {
			if binding.Command == "" && binding.Context != keys.Global {
				motions = append(motions, keys.Written(binding.Sequence))
			}
		}
	}
	for _, seq := range motions {
		if ctx != keys.Conversation && !hasEffectiveBinding(bindings, seq, "") {
			continue // e.g. Chart j/k/h/l have nearer command bindings
		}
		if (ctx == keys.Project && (seq == "<C-d>" || seq == "<C-u>")) ||
			(ctx == keys.Decision && slices.Contains([]string{"<C-d>", "<C-u>", "<C-f>", "<C-b>"}, seq)) {
			continue // exact half-page probes on the overflowing readers
		}
		if ctx == keys.Conversation {
			if slices.Contains(conversationRetiredMotions, seq) {
				c.gap("Conversation still advertises retired reader motion %s", seq)
				continue
			}
			if slices.Contains([]string{"j", "k", "<Up>", "<Down>", "{", "}", "v", "V", "<C-d>", "<C-u>", "<C-f>", "<C-b>", "<C-e>", "<C-y>", "zt", "zz", "zb"}, seq) {
				continue // whole-block copy/paint, 10n stops, and viewport probes
			}
		}
		switch seq {
		case "j", "G", "}", ")":
			moved("gg", seq, stop)
		case "k", "gg", "{", "(":
			moved("G", seq, stop)
		case "H":
			moved("G", seq, stop)
		case "M", "L":
			moved("gg", seq, stop)
		case "<C-d>", "<C-f>", "<C-e>":
			moved("gg", seq, viewport)
		case "<C-u>", "<C-b>", "<C-y>":
			moved("G", seq, viewport)
		case "zt", "zz", "zb":
			moved("gg5j", seq, viewport)
		case "zh", "zl":
			switch ctx {
			case keys.Decision:
				// Native Markdown keeps wheel-only table scrolling (review 6).
				// TestWorkspaceNativeTableKeyCoverage drives mixed content in
				// both routes, with separate standalone and plain-source probes.
			case keys.Project:
				// TestWorkspaceProjectFittedHorizontalBuiltins checks wrapped values.
			default:
				c.gap("%s [builtin] reader_motions %s has no horizontal behavior probe", name, seq)
			}
		case "v", "V":
			c.press("ggj" + seq)
			if c.a.active().scope.Peek().mode != keys.Visual {
				c.gap("%s [builtin] reader_motions %s did not enter Visual", name, seq)
			} else {
				c.press("<Esc>")
				if c.a.active().scope.Peek().mode != keys.Normal {
					c.gap("%s [builtin] visual <Esc> did not return to Normal", name)
				}
			}
		case "/", "?":
			label := fmt.Sprintf("%s [builtin] reader_motions %s search", name, seq)
			if c.openFloat(label, seq, keys.Picker) {
				c.dismiss(label)
			}
		case "h", "l", "w", "b", "e", "0", "$":
			start := "0"
			if slices.Contains([]string{"h", "b", "0"}, seq) {
				start = "$"
			}
			if c.readerSearch(query) {
				if seq != "e" && !(ctx == keys.Project && seq == "h") {
					c.press(start)
				}
				before := c.visualCharacter()
				c.press(seq)
				after := c.visualCharacter()
				if before == "" || after == "" || before == after {
					c.gap("%s [builtin] reader_motions %s did not move the prose character", name, seq)
				}
			} else {
				c.gap("%s [builtin] reader_motions %s needs a prose search stop", name, seq)
			}
		case "n", "N", "*", "#":
			if c.readerSearch(query) {
				position := stop
				if ctx == keys.Project {
					// Search can change the column within one row. Yank its
					// suffix without moving the Project cursor to witness that.
					position = func() string {
						c.tt.SetClipboard("")
						c.press("<leader>y$")
						return stop() + ":" + c.tt.Clipboard()
					}
				}
				before := position()
				c.press(seq)
				if position() == before {
					c.gap("%s [builtin] reader_motions %s did not advance a search match", name, seq)
				}
			} else {
				c.gap("%s [builtin] reader_motions %s needs a submitted search", name, seq)
			}
		default:
			c.gap("%s [builtin] reader_motions %s has no behavior probe", name, seq)
		}
	}
}
