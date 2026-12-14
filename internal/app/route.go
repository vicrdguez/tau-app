package app

import (
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/metrics"
	"tau/internal/workspace"
)

type Route = workspace.Route
type RouteKind = workspace.RouteKind
type SidebarTarget = workspace.SidebarTarget

const (
	RouteConnect       = workspace.RouteConnect
	RouteStart         = workspace.RouteStart
	RouteHome          = workspace.RouteHome
	RouteConversations = workspace.RouteConversations
	RouteTimeline      = workspace.RouteTimeline
	RouteFaults        = workspace.RouteFaults
	RouteProjects      = workspace.RouteProjects
	RouteMetrics       = workspace.RouteMetrics
	RouteConversation  = workspace.RouteConversation
	RouteDecision      = workspace.RouteDecision
	RouteProject       = workspace.RouteProject
	RouteChart         = workspace.RouteChart
	RouteAssistant     = workspace.RouteAssistant
	SidebarFind        = workspace.SidebarFind
	SidebarServer      = workspace.SidebarServer
	SidebarGroup       = workspace.SidebarGroup
)

// Target is the stable identity of a cursor stop. Entry, Call and Choice can
// refine the object to a stop within it. It is also the anchor in a jump.
type Target struct {
	Place    RouteKind     // for a sidebar place or + New
	Sidebar  SidebarTarget // a sidebar action, not a page
	Project  client.ProjectID
	Conv     client.ConvRef
	Decision client.DecisionRef
	Entry    client.EntryID
	Call     client.CallID
	Stop     ReaderStop // complete stable stop in the conversation transcript
	Task     client.TaskID
	Choice   client.ChoiceID
	Basis    decisionAnchor   `json:",omitzero"`
	Option   client.OptionKey // Project field stop; Project scopes the key
	Write    client.WriteID
	Metric   client.MetricName
	Source   client.MetricSource
	Pin      metrics.Key // board row, or the chart's original pin
	Fact     chartFact   // a stop on the chart's facts line
}

func defaultTarget(r Route) Target {
	switch r.Kind {
	case RouteStart, RouteHome, RouteConversations, RouteTimeline, RouteFaults, RouteProjects, RouteMetrics, RouteAssistant:
		return Target{Place: r.Kind}
	default:
		return Target{Project: r.Project, Conv: r.Conversation, Decision: r.Decision, Metric: r.Metric, Source: r.Source}
	}
}

// Pages supplies the actual screen slots until the paired session owns them.
// Adding a route means adding a case here, not registering a screen at runtime.
type Pages struct {
	Connect, Start, Home, Conversations, Timeline, Faults, Projects, Metrics Screen
	Conversation, Decision, Project, Chart, Assistant                        Screen
}

func (p Pages) screen(k RouteKind) Screen {
	switch k {
	case RouteConnect:
		return p.Connect
	case RouteStart:
		return p.Start
	case RouteHome:
		return p.Home
	case RouteConversations:
		return p.Conversations
	case RouteTimeline:
		return p.Timeline
	case RouteFaults:
		return p.Faults
	case RouteProjects:
		return p.Projects
	case RouteMetrics:
		return p.Metrics
	case RouteConversation:
		return p.Conversation
	case RouteDecision:
		return p.Decision
	case RouteProject:
		return p.Project
	case RouteChart:
		return p.Chart
	case RouteAssistant:
		return p.Assistant
	}
	return Screen{}
}

func (a *App) Route() Route { return a.page.Get().route }

// Show changes the stage and restores stage focus. Marked commands record
// the jump automatically; native row clicks outside a Chip use Navigate.
func (a *App) Show(to Route) bool {
	return a.land(spot{Route: to, Target: defaultTarget(to)}, false)
}

func (a *App) Navigate(to Route) bool {
	from := a.here()
	ok := a.Show(to)
	if ok {
		a.left(from)
	}
	return ok
}

type spot = workspace.Spot[Target]

func (a *App) here() spot {
	p := a.page.Peek()
	return spot{Route: p.route, Target: p.target.Peek()}
}

func (a *App) jumpHere(region Region) spot {
	if region == SidebarRegion {
		return spot{Route: a.Route(), Target: a.sidebar.target.Peek(), Region: workspace.SidebarRegion}
	}
	return a.here()
}

func (a *App) land(to spot, restore bool) bool {
	if to.Region == workspace.SidebarRegion {
		if a.sidebar.screen.View == nil || !a.land(spot{Route: to.Route, Target: defaultTarget(to.Route)}, false) {
			return false
		}
		a.FocusSidebar()
		if a.workspace != nil {
			a.workspace.restoreSidebarTarget(a, to.Target)
		} else {
			a.SetTarget(SidebarRegion, to.Target)
		}
		return true
	}
	s := a.pages.screen(to.Route.Kind)
	if s.View == nil {
		return false
	}
	a.dismissFloats()
	a.focusSidebar.Set(false)
	a.resetKeys()
	if a.workspace != nil {
		a.workspace.shown(to.Route)
		if !restore {
			to.Target = a.workspace.items.Cursor(to.Route, to.Target)
		} else {
			a.workspace.rememberCursor(to.Route, to.Target)
		}
	}
	if cur := a.page.Peek(); cur.route != to.Route {
		a.page.Set(newRegion(StageRegion, to.Route, s, to.Target))
	} else if restore {
		cur.target.Set(to.Target)
	}
	return true
}

// landJump restores a saved stop. History owns the list and visit position;
// the shell decides whether a saved route and region can land natively.
func (a *App) landJump(to spot) bool { return a.land(to, true) }

func (a *App) left(from spot) {
	// Reader motions and History selections in the Assistant belong to
	// that screen, not to the workspace's Back destination.
	if from.Region == workspace.StageRegion && from.Route.Kind == RouteAssistant && a.Route().Kind == RouteAssistant {
		return
	}
	region := StageRegion
	if from.Region == workspace.SidebarRegion {
		region = SidebarRegion
	}
	if a.jumps.Record(from, a.jumpHere(region)) && a.workspace != nil {
		a.workspace.saveJumps(a.jumps)
	}
}

func (a *App) jump(r Run, backward bool) {
	skip := RouteConnect
	if backward && a.Route().Kind == RouteAssistant {
		skip = RouteAssistant
	}
	if a.jumps.Step(a.jumpHere(a.Focus()), int(r.Count), backward, skip, a.landJump) && a.workspace != nil {
		a.workspace.saveJumps(a.jumps)
	}
}

// Reader and field screens may provide a more specific way to leave. A
// plain stage keeps its route/cursor and gives the keys back to the view.
func (a *App) leaveFieldOrSidebar() {
	s := a.active()
	if s.region == SidebarRegion {
		a.FocusStage()
		return
	}
	for _, el := range s.inputs {
		if el.Focused() {
			s.host.Focus(ui.FocusOptions{PreventScroll: true})
			return
		}
	}
}

func (a *App) shellHandlers() map[keys.CommandID]Handler {
	show := func(kind RouteKind) Handler {
		return func(a *App, _ Run) { a.Show(Route{Kind: kind}) }
	}
	handlers := map[keys.CommandID]Handler{
		"hint.pane":      (*App).startHints,
		"hint.select":    (*App).selectHint,
		"jump.back":      func(a *App, r Run) { a.jump(r, true) },
		"jump.forward":   func(a *App, r Run) { a.jump(r, false) },
		"sidebar.focus":  func(a *App, _ Run) { a.FocusSidebar() },
		"sidebar.leave":  func(a *App, _ Run) { a.FocusStage() },
		"sidebar.narrow": func(a *App, _ Run) { a.resizeSidebarBy(-sidebarStep) },
		"sidebar.widen":  func(a *App, _ Run) { a.resizeSidebarBy(sidebarStep) },
		"float.close":    func(a *App, _ Run) { a.leaveFieldOrSidebar() },
		"toggle.sidebar": func(a *App, _ Run) { a.toggleSidebar() },
	}
	for id, kind := range map[keys.CommandID]RouteKind{
		"open.home": RouteHome, "open.conversations": RouteConversations, "open.timeline": RouteTimeline,
		"open.faults": RouteFaults, "open.projects": RouteProjects, "open.metrics": RouteMetrics,
		"open.assistant": RouteAssistant,
	} {
		if a.pages.screen(kind).View != nil {
			handlers[id] = show(kind)
		}
	}
	return handlers
}
