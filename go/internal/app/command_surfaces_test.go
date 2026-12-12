package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

func commandWindow(profile local.Profile, change func(*ShellOptions)) (*ui.Tester, *App) {
	var a *App
	tt := ui.NewTester(func() {
		o := ShellOptions{Initial: Route{Kind: RouteHome}, Target: shellFirst}
		page := Screen{Ctx: keys.List, View: func(a *App, _ Route) {
			f := ui.TextInput(ui.NewSignal("")).Label("Prior editor")
			a.FocusInput(StageRegion, f)
			a.Chip("palette")
			a.Chip("find.object")
		}}
		o.Pages = Pages{Home: page, Projects: page, Project: page, Decision: page, Conversation: page}
		if change != nil {
			change(&o)
		}
		InstallCommands(&o, profile)
		a = Mount(o)
	}, 1200, 800)
	return tt, a
}

func colon(tt *ui.Tester, word string) {
	tt.Key(ui.Shift, ui.KeySemicolon)
	tt.Type(word)
}

func TestCommandSurfacePinsFirstKeyAndVetoesStaleRows(t *testing.T) {
	var got []Run
	stale := ui.NewSignal(false)
	tt, a := commandWindow(local.Memory(), func(o *ShellOptions) {
		o.Pages.Home.Run = map[keys.CommandID]Handler{"list.open": func(_ *App, r Run) { got = append(got, r) }}
		o.Pages.Home.Why = func(_ *App, r Run) string {
			if r.Command == "list.open" && stale.Get() {
				return "row is gone"
			}
			return ""
		}
	})
	tt.Key(0, ui.KeySpace)
	a.SetTarget(StageRegion, shellOther)
	tt.Frame()
	tt.Key(0, ui.KeySemicolon)
	if !tt.Focused("Filter commands") {
		t.Fatalf("picker did not take native focus: %q", tt.Texts())
	}
	tt.Compose("ope", 3)
	tt.Key(0, ui.KeyEnter) // belongs to IME
	if len(got) != 0 || !tt.Focused("Filter commands") {
		t.Fatal("preedit executed a command")
	}
	tt.Type("open / edit")
	tt.Key(0, ui.KeyEnter)
	if len(got) != 1 || got[0].Target != shellFirst || got[0].Route.Kind != RouteHome {
		t.Fatalf("opener retargeted: %+v", got)
	}

	clickShell(t, tt, "commands")
	tt.Type("open / edit")
	stale.Set(true)
	tt.Frame()
	if !tt.HasExactText("row is gone") {
		t.Fatalf("missing disabled reason: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEscape)
	if len(got) != 1 || !tt.Focused("Prior editor") || a.Target(StageRegion) != shellOther {
		t.Fatalf("disabled/cancel altered dispatch, focus or selection: %+v %q", got, tt.Texts())
	}
	stale.Set(false)
	tt.Frame()
	clickShell(t, tt, "commands")
	tt.Type(":open")
	tt.Advance(400 * time.Millisecond)
	clickShell(t, tt, "open / edit under cursor")
	if len(got) != 2 || got[1].Target != shellOther || !got[1].Click {
		t.Fatalf("palette mouse selection did not dispatch the current opener's target: %+v", got)
	}
}

func TestColonCompletesRunsAndRecallsOnlyCommands(t *testing.T) {
	var got []Run
	tt, a := commandWindow(local.Memory(), func(o *ShellOptions) {
		o.Global = map[keys.CommandID]Handler{"server.forget": func(_ *App, r Run) { got = append(got, r) }}
	})
	colon(tt, "forget-s")
	tt.Key(0, ui.KeyTab)
	a.SetTarget(StageRegion, shellOther)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	if len(got) != 1 || got[0].Command != "server.forget" || got[0].Target != shellFirst {
		t.Fatalf("colon-only completion didn't invoke original target: %+v %q", got, tt.Texts())
	}
	colon(tt, "")
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyEscape)
	if len(got) != 1 || !tt.Focused("Prior editor") {
		t.Fatalf("recall/cancel ran or stole focus: %+v", got)
	}
	colon(tt, "")
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyEnter)
	if len(got) != 2 || got[1].Target != shellOther {
		t.Fatalf("recall reused stale invocation (or didn't run): %+v", got)
	}

	colon(tt, "forget-server secret-argument")
	tt.Key(0, ui.KeyEnter)
	if len(got) != 2 || slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "secret-argument") && !tt.Focused("Command line") }) {
		t.Fatal("unsupported arguments executed or reached command output")
	}
}

func TestFA8CommandSurfacesOnlyOpenReadback(t *testing.T) {
	profile, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	ref := client.DecisionRef{Project: "render-core", ID: "w1:3:design#2"}
	var model *ui.Store[client.Model]
	tt, _ := commandWindow(profile, func(o *ShellOptions) {
		model = ui.NewStore(client.Model{})
		ctx := ui.Current()
		c := client.Demo(design.Fixture, client.Env{Post: ctx.Post, After: ctx.After, Now: ctx.Now, Commit: model.Update, Local: server})
		ui.OnCleanup(c.Close)
		r := NewRecovery(c, server.Device())
		basis := func() client.Decision {
			return model.Select(func(m *client.Model) client.Decision {
				for _, d := range m.Decisions {
					if d.Ref == ref {
						return d
					}
				}
				return client.Decision{}
			}).Get()
		}
		o.Model, o.Initial, o.Target = model, Route{Kind: RouteDecision, Decision: ref}, Target{Decision: ref, Choice: "revise"}
		o.Pages.Decision = Screen{
			Ctx:  keys.Decision,
			View: func(*App, Route) { c.Watch(ref); ui.Text(func() string { return basis().Text }) },
			Why:  func(a *App, run Run) string { return r.ReadbackWhy(a, run, basis()) },
			Run: map[keys.CommandID]Handler{"auth.answer": func(a *App, run Run) {
				r.OpenReadback(a, run, ReadbackOptions{Basis: basis(), ShownPercent: 100})
			}},
		}
	})
	answers := func() int {
		n := 0
		for _, p := range model.Peek().Outbox {
			if p.Kind == "answer" && p.Decision == ref {
				n++
			}
		}
		return n
	}
	// Open during the held first fixture snapshot, before its later
	// superseding inbox frames can veto an otherwise valid readback.
	tt.Advance(150 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type(":answer")
	tt.Key(0, ui.KeyY)
	tt.Key(0, ui.KeyEscape)
	if answers() != 0 || tt.HasExactText("READBACK") {
		t.Fatal("typing or Escape ran the answer opener")
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type(":answer")
	tt.Advance(400 * time.Millisecond)
	clickShell(t, tt, "◆ answer this decision")
	if answers() != 0 || !tt.HasExactText("READBACK") {
		t.Fatalf("palette click did not just open real readback: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	colon(tt, "answer")
	tt.Key(0, ui.KeyEnter)
	if !tt.HasExactText("READBACK") {
		t.Fatalf("colon did not open real readback: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyY)
	if answers() != 0 {
		t.Fatal("answer armed before it had been on screen")
	}
	tt.Advance(500 * time.Millisecond)
	tt.Key(0, ui.KeyEnter)
	tt.KeyRepeat(0, ui.KeyY)
	clickShell(t, tt, "Press Y to send this answer")
	if answers() != 0 {
		t.Fatal("Enter, repeated y or click sent an answer")
	}
	tt.Key(0, ui.KeyY)
	if answers() != 1 {
		t.Fatalf("fresh y did not persist exactly one answer: %q", tt.Texts())
	}
}

func TestFindFixturePrefixesAndNavigation(t *testing.T) {
	profile, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	tt, a := commandWindow(profile, func(o *ShellOptions) {
		o.Model = ui.NewStore(client.Model{})
		ctx := ui.Current()
		c := client.Demo(design.Fixture, client.Env{Post: ctx.Post, After: ctx.After, Now: ctx.Now, Local: server, Commit: o.Model.Update})
		ui.OnCleanup(c.Close)
		InstallWorkspace(o, PairedSession{Client: c, Model: o.Model, Server: server, Profile: profile}, WorkspaceOptions{})
	})
	tt.Advance(2 * time.Second)
	for _, c := range []struct {
		query, label string
		route        Route
	}{
		{"p: notes-cli", "notes-cli", Route{Kind: RouteProject, Project: "notes-cli"}},
		{"c: explain how the outbox", "", Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "render-core", ID: 2}}},
		{"d: review the design", "Review the design", Route{Kind: RouteDecision}},
		{"e: implementer is building", "", Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "render-core", ID: 5}}},
	} {
		a.Show(Route{Kind: RouteHome})
		tt.Frame()
		if strings.HasPrefix(c.query, "p:") {
			// The real sidebar row clicks the same registered handler as ␣.
			clickShell(t, tt, "Find")
		} else {
			tt.Key(0, ui.KeySpace)
			tt.Key(0, ui.KeyPeriod)
		}
		tt.Type(c.query)
		if c.label != "" && !tt.HasExactText(c.label) {
			t.Fatalf("%s: missing held label %q: %q", c.query, c.label, tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		r := a.Route()
		if r.Kind != c.route.Kind || c.route.Project != "" && r.Project != c.route.Project ||
			c.route.Conversation != (client.ConvRef{}) && r.Conversation != c.route.Conversation {
			t.Fatalf("%q routed to %+v, expected %+v: %q", c.query, r, c.route, tt.Texts())
		}
	}
}

func TestSettingsMovesKeysInOneBatchAndHelpUsesThem(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TAU_TOKEN_DIR", t.TempDir())
	profile, err := local.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "settings.toml")
	const source = "# keep me\nreading_width = 840 # my column\nmotion = false\n"
	if err := os.WriteFile(file, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	tt, a := commandWindow(profile, nil)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Type("reading width")
	tt.Key(ui.Ctrl, ui.KeyL)
	if a.ReadingWidth() != 880 || !tt.HasExactText("880 px") {
		t.Fatalf("width did not change live: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	move := func(query string, tail ui.Key) {
		t.Helper()
		tt.Key(ui.Cmd, ui.KeyComma)
		tt.Type(query)
		tt.Key(0, ui.KeyEnter)
		tt.Key(0, ui.KeySpace)
		tt.Key(0, ui.KeyO)
		tt.Key(0, tail)
		tt.Key(0, ui.KeyEnter)
	}
	move(":home", ui.KeyC)
	if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "line ") }) {
		t.Fatalf("collision was not reported on the open surface: %q", tt.Texts())
	}
	data, _ := os.ReadFile(file)
	if strings.Contains(string(data), "[keys") {
		t.Fatal("half a swap was written")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(":conversations")
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeySpace)
	tt.Key(0, ui.KeyO)
	tt.Key(0, ui.KeyH)
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Type(":home")
	if !tt.HasExactText("␣oc") {
		t.Fatalf("Settings did not show effective key: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	colon(tt, "keys")
	tt.Key(0, ui.KeyEnter)
	tt.Type(":home")
	if !tt.HasExactText("␣oc") {
		t.Fatalf("help did not show effective key: %q", tt.Texts())
	}
	data, err = os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), "# keep me\nreading_width = 880 # my column") {
		t.Fatalf("comments lost: %v %s", err, data)
	}
	tt, a = commandWindow(profile, func(o *ShellOptions) {
		o.Pages.Conversations = o.Pages.Home
		o.Initial = Route{Kind: RouteConversations}
	})
	tt.Key(0, ui.KeySpace)
	tt.Key(0, ui.KeyO)
	tt.Key(0, ui.KeyC)
	if a.Route().Kind != RouteHome || a.ReadingWidth() != 880 {
		t.Fatal("physical swap or width did not survive reload")
	}
	if a.motion() {
		t.Fatal("persisted motion=false was ignored")
	}
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Type("motion")
	tt.Key(0, ui.KeyEnter)
	if !a.motion() {
		t.Fatal("motion did not change live")
	}
	tt.Key(0, ui.KeyEscape)
	colon(tt, "theme")
	tt.Key(0, ui.KeyEnter)
	if a.theme.Get() != EmberSoft {
		t.Fatal("theme did not change live")
	}
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Type(":home")
	tt.Key(ui.Ctrl, ui.KeyX)
	// One side of the swap cannot be reset by itself either.
	if !tt.HasExactText("␣oc") {
		t.Fatal("incomplete reset changed the active key")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(":conversations")
	tt.Key(ui.Ctrl, ui.KeyX)
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeySpace)
	tt.Key(0, ui.KeyO)
	tt.Key(0, ui.KeyC)
	if a.Route().Kind != RouteConversations {
		t.Fatal("reset did not restore the design key")
	}
}

func TestSettingsInstalledThroughPairedRoot(t *testing.T) {
	p, _, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EditSetting([]string{"theme"}, "ember-light"); err != nil {
		t.Fatal(err)
	}
	var theme style.Color
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: p, Dial: func(e client.Env) *client.Client { return client.Demo(design.Fixture, e) }, Paired: func(s PairedSession) ShellOptions {
			o := ShellOptions{Initial: Route{Kind: RouteHome}, Pages: Pages{Home: Screen{Ctx: keys.List, View: func(a *App, _ Route) {
				theme = a.Color("surface.read")
				ui.Text("Paired home")
			}}}}
			InstallCommands(&o, s.Profile)
			return o
		}})
	}, 1200, 800)
	if theme != EmberLight.Color("surface.read") || !tt.HasExactText("Paired home") {
		t.Fatalf("root defaults overrode the paired profile: %q", tt.Texts())
	}
	colon(tt, "forget-server")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("Forget tau.") {
		t.Fatalf("colon did not open the real confirmation: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.KeyRepeat(0, ui.KeyY)
	clickShell(t, tt, "y")
	if _, ok, err := p.Current(); err != nil || !ok {
		t.Fatal("Enter, mouse or held y forgot the server")
	}
	tt.Key(0, ui.KeyY)
	waitRoot(t, tt, "fresh y did not return to Connect", func() bool { return tt.Focused("Server address") })
}

func TestSettingsStartupRefusalDoesNotEchoRawValues(t *testing.T) {
	profile := local.Memory()
	for _, e := range []local.SettingEdit{
		{Path: []string{"theme"}, Value: "ember-light"},
		{Path: []string{"reading_width"}, Value: 99999},
		{Path: []string{"keys", "help.keys", "<leader>hk"}, Value: "<private-value>"},
	} {
		if err := profile.EditSetting(e.Path, e.Value); err != nil {
			t.Fatal(err)
		}
	}
	tt, a := commandWindow(profile, nil)
	if a.ReadingWidth() != 1200 || a.theme.Get() != EmberLight {
		t.Fatal("startup did not preserve the valid preference and clamp width")
	}
	tt.Key(ui.Cmd, ui.KeyComma)
	joined := strings.Join(tt.Texts(), " ")
	if strings.Contains(joined, "private-value") || !strings.Contains(joined, "line ") {
		t.Fatalf("missing/sensitive settings feedback: %q", joined)
	}
}

func TestMessagesAndJumpsUseShellHistory(t *testing.T) {
	profile, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	mount := func(o *ShellOptions) {
		InstallWorkspace(o, PairedSession{Model: ui.NewStore(client.Model{}), Server: server, Profile: profile}, WorkspaceOptions{})
	}
	tt, a := commandWindow(profile, mount)
	for i := 0; i < 240; i++ {
		a.Say(fmt.Sprintf("note %03d", i))
	}
	a.Say("bidi \u202e text")
	a.Navigate(Route{Kind: RouteProjects})
	colon(tt, "messages")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(400 * time.Millisecond)
	if _, ok := tt.Find("bidi U+202E text"); !ok {
		t.Fatal("latest message was clipped or its bidi control was not visibly escaped")
	}
	tt.Type("note 239")
	if !tt.HasExactText("note 239") {
		t.Fatalf("no latest shell message: %q", tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("note 000")
	if tt.HasExactText("note 000") {
		t.Fatal("shell history is unbounded")
	}
	tt.Key(0, ui.KeyEscape)
	colon(tt, "jumps")
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEnter)
	if a.Route().Kind != RouteHome || a.Target(StageRegion) != shellFirst {
		t.Fatalf("jump picker did not restore prior stop: %+v %+v", a.Route(), a.Target(StageRegion))
	}
	// Remount at the jump destination; persistence belongs to InstallWorkspace.
	tt, a = commandWindow(profile, mount)
	tt.Key(ui.Ctrl, ui.KeyI)
	if a.Route().Kind != RouteProjects {
		t.Fatal("jump picker lost live end")
	}
}
