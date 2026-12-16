package app

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
)

// Route identifies the page, independent of its cursor, focus or current row order.
type Route struct {
	Kind         RouteKind
	Project      client.ProjectID
	Conversation client.ConvRef
	Decision     client.DecisionRef
	Metric       client.MetricName
	Source       client.MetricSource
	Chart        metricChartKey // a RouteChart's complete cut, not just the metric name
}

type RouteKind uint8

const (
	RouteConnect RouteKind = iota
	RouteStart
	RouteHome
	RouteConversations
	RouteTimeline
	RouteFaults
	RouteProjects
	RouteMetrics
	RouteConversation
	RouteDecision
	RouteProject
	RouteChart
)

type SidebarTarget uint8

const (
	SidebarFind SidebarTarget = iota + 1
	SidebarServer
	SidebarGroup // Project scopes the Open heading, also the stop for a real project item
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
	Pin      metricChartKey // board row, or the chart's original pin
	Fact     chartFact      // a stop on the chart's facts line
}

func (r Route) target() Target {
	switch r.Kind {
	case RouteStart, RouteHome, RouteConversations, RouteTimeline, RouteFaults, RouteProjects, RouteMetrics:
		return Target{Place: r.Kind}
	default:
		return Target{Project: r.Project, Conv: r.Conversation, Decision: r.Decision, Metric: r.Metric, Source: r.Source}
	}
}

// Pages supplies the actual screen slots until the paired session owns them.
// Adding a route means adding a case here, not registering a screen at runtime.
type Pages struct {
	Connect, Start, Home, Conversations, Timeline, Faults, Projects, Metrics Screen
	Conversation, Decision, Project, Chart                                   Screen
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
	}
	return Screen{}
}

func (a *App) Route() Route { return a.page.Get().route }

// Show changes the stage and restores stage focus. Marked commands record
// the jump automatically; native row clicks outside a Chip use Navigate.
func (a *App) Show(to Route) bool {
	return a.land(spot{route: to, target: to.target()}, false)
}

func (a *App) Navigate(to Route) bool {
	from := a.here()
	ok := a.Show(to)
	if ok {
		a.left(from)
	}
	return ok
}

type spot struct {
	route  Route
	target Target
	region Region // Stage unless this is a sidebar cursor jump
}

func (a *App) here() spot {
	p := a.page.Peek()
	return spot{route: p.route, target: p.target.Peek()}
}

func (a *App) jumpHere(region Region) spot {
	if region == SidebarRegion {
		return spot{route: a.Route(), target: a.sidebar.target.Peek(), region: SidebarRegion}
	}
	return a.here()
}

func (a *App) land(to spot, restore bool) bool {
	if to.region == SidebarRegion {
		if a.sidebar.screen.View == nil || !a.land(spot{route: to.route, target: to.route.target()}, false) {
			return false
		}
		a.FocusSidebar()
		if a.workspace != nil {
			a.workspace.restoreSidebarTarget(a, to.target)
		} else {
			a.SetTarget(SidebarRegion, to.target)
		}
		return true
	}
	s := a.pages.screen(to.route.Kind)
	if s.View == nil {
		return false
	}
	a.dismissFloats()
	a.focusSidebar.Set(false)
	a.resetKeys()
	if a.workspace != nil {
		a.workspace.shown(to.route)
		if !restore {
			to.target = a.workspace.cursor(to.route, to.target)
		} else {
			a.workspace.rememberCursor(to.route, to.target)
		}
	}
	if cur := a.page.Peek(); cur.route != to.route {
		a.page.Set(newRegion(StageRegion, to.route, s, to.target))
	} else if restore {
		cur.target.Set(to.target)
	}
	return true
}

const jumpLimit = 100 // keymap.toml [meta].jumplist_size

type jumpHistory struct {
	spots []spot
	next  int // len(spots) is the live end, otherwise the entry being visited
}

func (j *jumpHistory) append(at spot) {
	j.spots = slices.DeleteFunc(j.spots, func(old spot) bool { return old == at })
	j.spots = append(j.spots, at)
	if len(j.spots) > jumpLimit {
		j.spots = j.spots[1:]
	}
	j.next = len(j.spots)
}

func (a *App) left(from spot) {
	if from.route.Kind != RouteConnect && a.jumpHere(from.region) != from {
		a.jumps.append(from)
		if a.workspace != nil {
			a.workspace.saveJumps(a.jumps)
		}
	}
}

func (a *App) jump(r Run, backward bool) {
	j := &a.jumps
	n := int(max(1, r.Count))
	if backward && j.next == len(j.spots) {
		here := a.jumpHere(a.Focus())
		// Keep the live end so forward can return to it. A failed step does
		// not start a walk or rearrange the list.
		room := len(j.spots)
		if slices.Contains(j.spots, here) || room == jumpLimit {
			room--
		}
		if n > room {
			return
		}
		j.append(here)
		j.next--
	}
	if backward {
		n = -n
	}
	if i := j.next + n; i >= 0 && i < len(j.spots) && a.land(j.spots[i], true) {
		j.next = i
		if a.workspace != nil {
			a.workspace.saveJumps(*j)
		}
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
	} {
		if a.pages.screen(kind).View != nil {
			handlers[id] = show(kind)
		}
	}
	return handlers
}
