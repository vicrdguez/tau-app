package app

import (
	"fmt"
	"reflect"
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

var coverageModes = []keys.Mode{keys.Normal, keys.Visual, keys.Insert, keys.CommandMode, keys.HintMode, keys.ReadbackMode, keys.PeekMode, keys.OutboxMode, keys.ServerMode}

// Check what dispatch can call, not what the palette advertises. Why can
// legitimately refuse the current stop; it is not a substitute for a handler.
func commandGaps(a *App, name string, s *regionState) []string {
	ctx := s.scope.Peek().ctx
	m := a.Keymap()
	var gaps []string
	seen := make(map[keys.CommandID]bool)
	for _, mode := range coverageModes {
		for _, b := range m.ActiveBindings(ctx, mode) {
			if b.Command == "" || !m.Applies(b.Command, ctx) {
				continue // builtins have separate behavioral checks; blocked commands must not run
			}
			seen[b.Command] = true
			if b.Command == "picker.refresh-models" && !slices.Contains([]string{"Conversation model picker", "Project model picker", "Start workflow picker"}, name) {
				// keymap.toml explicitly limits Ctrl-R to a picker that lists models.
				continue
			}
			if b.Command == "editor.newline" && mode == keys.Insert {
				// ModalField handles this before dispatch; native behavior is
				// checked in the mounted draft/field tests, not by a fake table row.
				continue
			}
			r := Run{Run: keys.Run{Command: b.Command, Keys: b.Design}, Route: a.Route(), Target: s.target.Peek()}
			if !coversCommand(a, s, r) {
				gaps = append(gaps, fmt.Sprintf("%s %s/%s %s %s", name, ctx, mode, keys.Written(b.Sequence), b.Command))
			}
		}
	}
	for _, e := range m.Entries() {
		if e.ID == "row.hide" && ctx == keys.Metrics {
			// A metric pin isn't a failure or an outbox row. Its x unpins;
			// the ex command :hide is intentionally not an alias for that.
			continue
		}
		if !seen[e.ID] && m.Applies(e.ID, ctx) && !coversCommand(a, s, Run{Run: keys.Run{Command: e.ID}, Route: a.Route()}) {
			gaps = append(gaps, fmt.Sprintf("%s %s :%s %s", name, ctx, e.Ex, e.ID))
		}
	}
	return gaps
}

func coversCommand(a *App, s *regionState, r Run) bool {
	if s.screen.Run[r.Command] != nil {
		return true
	}
	if s.region == FloatRegion {
		return cancelBinding(r)
	}
	return a.global[r.Command] != nil
}

func coverageWorkspace(t *testing.T, width float32, configure func(local.Profile, *RootOptions)) (*App, *ui.Tester) {
	t.Helper()
	profile, _, epoch, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"motion"}, false); err != nil {
		t.Fatal(err)
	}
	var a *App
	o := RootOptions{Profile: profile, demoEpoch: epoch, Dial: func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) },
		Paired: func(s PairedSession) ShellOptions {
			o := workspaceMount(s)
			bottom := o.BottomRight
			o.BottomRight = func(app *App) {
				a = app
				if bottom != nil {
					bottom(app)
				}
			}
			return o
		},
	}
	if configure != nil {
		configure(profile, &o)
	}
	tt := ui.NewTester(func() { MountRoot(o) }, width, 800)
	t.Cleanup(tt.Close)
	tt.Advance(150 * time.Millisecond)
	if a == nil {
		t.Fatal("paired workspace did not mount")
	}
	return a, tt
}

type keyAudit struct {
	t    *testing.T
	a    *App
	tt   *ui.Tester
	gaps []string
}

func (c *keyAudit) press(seq string) { c.t.Helper(); coveragePress(c.t, c.tt, seq) }
func (c *keyAudit) gap(format string, args ...any) {
	c.gaps = append(c.gaps, fmt.Sprintf(format, args...))
}
func (c *keyAudit) audit(name string) {
	c.gaps = append(c.gaps, commandGaps(c.a, name, c.a.active())...)
}
func (c *keyAudit) finish() {
	c.t.Helper()
	slices.Sort(c.gaps)
	gaps := slices.Compact(c.gaps)
	if len(gaps) != 0 {
		c.t.Errorf("%d workspace key gaps:\n%s", len(gaps), strings.Join(gaps, "\n"))
	}
}

var coverageDecision = client.DecisionRef{Project: "render-core", ID: "w1:3:design#2"}

func coverageRoute(kind RouteKind) Route {
	switch kind {
	case RouteProject:
		return Route{Kind: kind, Project: "render-core"}
	case RouteDecision:
		return Route{Kind: kind, Decision: coverageDecision}
	case RouteConversation:
		return Route{Kind: kind, Conversation: client.ConvRef{Project: "render-core", ID: 3}}
	default:
		return Route{Kind: kind}
	}
}

func TestWorkspaceKeyCoverage(t *testing.T) {
	a, tt := coverageWorkspace(t, 1280, nil)
	c := keyAudit{t: t, a: a, tt: tt}
	for i := int(RouteStart); i < reflect.TypeFor[Pages]().NumField(); i++ {
		kind := RouteKind(i)
		if kind == RouteDecision {
			continue // use a fresh inbox before Demo supersedes its first decision
		}
		name := reflect.TypeFor[Pages]().Field(i).Name
		if kind == RouteChart {
			a.Show(Route{Kind: RouteMetrics})
			tt.Frame()
			c.press("gg<CR>")
			if a.Route().Kind != RouteChart {
				c.gap("Chart not reachable from a real Metrics pin")
				continue
			}
		} else if !a.Show(coverageRoute(kind)) {
			c.gap("%s not mounted by workspaceMount", name)
			continue
		}
		tt.Advance(65 * time.Millisecond)
		c.audit(name)
		switch kind {
		case RouteHome, RouteConversations, RouteTimeline, RouteFaults, RouteProjects, RouteMetrics:
			c.listBuiltins(name, StageRegion)
		case RouteStart:
			c.startFloats()
		case RouteConversation:
			c.conversationCoverage()
		case RouteProject:
			c.projectCoverage()
		case RouteChart:
			c.auditChart()
		}
	}
	a.Show(Route{Kind: RouteHome})
	a.FocusSidebar()
	tt.Frame()
	c.audit("Sidebar")
	c.listBuiltins("Sidebar", SidebarRegion)
	c.finish()
}

func TestWorkspaceDecisionKeyCoverage(t *testing.T) {
	a, tt := coverageWorkspace(t, 1280, nil)
	c := keyAudit{t: t, a: a, tt: tt}
	if a.Show(coverageRoute(RouteDecision)) {
		tt.Advance(80 * time.Millisecond)
		c.audit("Decision")
		c.decisionCoverage()
	} else {
		c.gap("Decision not mounted by workspaceMount")
	}
	c.finish()
}

// Removing just one page's handler must not be masked by another page with
// the same context. Remove only a table entry, not the keymap or view.
func TestKeyCoverageDetectsMissingHandlerOnOneListPage(t *testing.T) {
	a, tt := coverageWorkspace(t, 960, nil)
	for _, kind := range []RouteKind{RouteHome, RouteTimeline} {
		if !a.Show(Route{Kind: kind}) {
			t.Fatal("expected real list page")
		}
		tt.Frame()
		s := a.active()
		h := s.screen.Run["list.open"]
		if h == nil {
			t.Fatalf("%v has no real list.open handler", kind)
		}
		if kind == RouteTimeline {
			delete(s.screen.Run, "list.open")
			t.Cleanup(func() { s.screen.Run["list.open"] = h })
		}
		gaps := commandGaps(a, "list page", s)
		missing := slices.Contains(gaps, "list page list/n <CR> list.open")
		if missing != (kind == RouteTimeline) {
			t.Fatalf("list.open covered=%v on %v (gaps %v)", !missing, kind, gaps)
		}
	}
}
