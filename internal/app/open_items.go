package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
)

func (w *WorkspaceState) itemRoutes() []Route {
	w.changed.Get()
	var routes []Route
	for _, g := range w.groups {
		for _, item := range g.items {
			routes = append(routes, item.route)
		}
	}
	return routes
}

func workspaceItem(t Target) Route {
	switch {
	case t.Sidebar != 0:
		return Route{}
	case t.Conv.ID != 0 && t.Conv.Project != "":
		return Route{Kind: RouteConversation, Conversation: t.Conv}
	case t.Decision.ID != "" && t.Decision.Project != "":
		return Route{Kind: RouteDecision, Decision: t.Decision}
	case t.Project != "" && t.Metric == "":
		return Route{Kind: RouteProject, Project: t.Project}
	}
	return Route{}
}

func (w *WorkspaceState) sidebarCurrent(r Route) Target {
	if item, ok := workspaceRoute(r); ok {
		return w.sidebarOpen.Get().tree.nearest(item.target())
	}
	switch r.Kind {
	case RouteFaults:
		return Target{Place: RouteHome}
	case RouteChart:
		return Target{Place: RouteMetrics}
	default:
		return r.target()
	}
}

func workspaceDirection(r Run) int {
	if len(r.Keys) != 0 && r.Keys[0] == "[" {
		return -1
	}
	return 1
}

func (w *WorkspaceState) cycle(a *App, r Run) {
	routes := w.itemRoutes()
	if len(routes) == 0 {
		a.Say("No open items")
		return
	}
	dir := workspaceDirection(r)
	i := slices.Index(routes, w.last)
	count := int(max(1, r.Count)) % len(routes)
	if i < 0 && dir < 0 {
		i = 0 // an initial [b starts at the bottom
	}
	i = (i + len(routes) + dir*count) % len(routes)
	a.Show(routes[i])
}

func (w *WorkspaceState) close(a *App, r Run) {
	toClose, _ := workspaceRoute(a.Route())
	fromSidebar := a.Focus() == SidebarRegion && len(r.Keys) == 1 && r.Keys[0] == "x"
	if fromSidebar {
		toClose = w.visibleSidebarItem(r.Target)
	}
	routes := w.itemRoutes()
	i := slices.Index(routes, toClose)
	if i < 0 {
		a.Say("Only open items can be closed")
		return
	}
	// Find the neighbour in the old order before removing the item/group.
	next := Route{Kind: RouteHome}
	if i+1 < len(routes) {
		next = routes[i+1]
	} else if i > 0 {
		next = routes[i-1]
	}
	gi := w.groupIndex(workspaceProject(toClose))
	g := &w.groups[gi]
	j := slices.IndexFunc(g.items, func(item openItem) bool { return item.route == toClose })
	g.items = slices.Delete(g.items, j, j+1)
	if len(g.items) == 0 {
		w.groups = slices.Delete(w.groups, gi, gi+1)
	}
	w.changed.Set(w.changed.Peek() + 1)
	w.saveWorkspace()
	if w.last == toClose {
		w.last = next
	}
	if shown, _ := workspaceRoute(a.Route()); shown == toClose {
		a.Show(next)
	}
	if fromSidebar {
		w.restoreSidebarTarget(a, next.target())
	} else {
		w.restoreSidebarTarget(a, a.sidebar.target.Peek())
	}
}

// ShowFailed lands on the first visible stop in Home's actual Failed group.
// The history records where the user was, including a stop on the same page.
func (p *ListPlaces) ShowFailed(a *App) {
	t := a.Model.Select(func(m *client.Model) Target {
		h := p.home.Peek()
		for _, row := range homeRows(m, h, p.PlaceOptions, placeCounts(m, h)) {
			if row.stop() && row.key.group == failedSection {
				return row.key.target
			}
		}
		return Target{}
	}).Peek()
	if t == (Target{}) {
		a.Say("No visible failures")
		return
	}
	from := a.here()
	pref := p.places[RouteHome].Peek()
	pref.Cursor = t
	p.update(a, RouteHome, pref)
	if a.land(spot{route: Route{Kind: RouteHome}, target: t}, true) {
		a.left(from)
	}
}

// FailureHidden exposes the existing Home hide rule for an item mark.
func (p *ListPlaces) FailureHidden(_ *App, t Target) bool {
	h := p.home.Get()
	if t.Task != 0 {
		return slices.Contains(h.Faults, hiddenTask{t.Project, t.Task})
	}
	return slices.Contains(h.Runs, t.Conv)
}

type sidebarMark uint8

const (
	noSidebarMark sidebarMark = iota
	sidebarRunning
	sidebarFailed
	sidebarNeeds
)

type itemFace struct {
	text   string
	muted  bool
	gone   bool
	mark   sidebarMark
	task   client.TaskID
	lookup bool
}

func workspaceFace(m *client.Model, r Route) itemFace {
	if m.ProjectsAt.Present && !slices.ContainsFunc(m.Projects, func(p client.Project) bool { return p.ID == workspaceProject(r) }) {
		return itemFace{gone: true, muted: true}
	}
	switch r.Kind {
	case RouteConversation:
		return workspaceFullConvFace(m, r.Conversation)
	case RouteDecision:
		return workspaceDecisionFace(m, r.Decision)
	case RouteProject:
		return itemFace{text: content.Plain(string(r.Project)), muted: !m.ProjectsAt.Present}
	}
	return itemFace{}
}

// Find and the conversation Peek use the bounded face, not Open's wrapped title.
func workspaceConvFace(m *client.Model, ref client.ConvRef) itemFace {
	f := workspaceFullConvFace(m, ref)
	f.text = shortLabel(f.text)
	return f
}

func workspaceFullConvFace(m *client.Model, ref client.ConvRef) itemFace {
	state := client.UnknownRunState
	if i := slices.IndexFunc(m.Conversations, func(c client.ConvRow) bool { return c.Ref == ref }); i >= 0 {
		state = m.Conversations[i].State
	}
	facts := labelFacts{}
	if i := slices.IndexFunc(m.Open, func(c client.Conv) bool { return c.Ref == ref }); i >= 0 {
		c := &m.Open[i]
		if workspaceMissing(c.StreamRefusal.Code) {
			return itemFace{gone: true, muted: true}
		}
		if c.StreamLive {
			facts.StreamLive = true
			state = c.Live.State
		}
	}
	facts.FirstInput, facts.FirstInputKnown = m.FirstInput(ref)
	// Only the create receipt identifies a first input. An ordinary unsent
	// input, even in a conversation without a name, is not a label.
	if !facts.FirstInputKnown {
		for _, p := range m.Outbox {
			if p.Started == ref {
				if input, ok := p.StartedDraft(); ok && !slices.ContainsFunc(m.Outbox, func(p client.Pending) bool {
					return p.Kind == "input" && p.Conv == ref && p.State == "refused"
				}) {
					facts.StartText = input.Text
				}
				break
			}
		}
	}
	label := conversationTitleOf(m, ref, facts)
	face := itemFace{text: label.Text, muted: label.Muted, lookup: label.NeedsFirstInput}
	switch state {
	case client.Failed:
		face.mark = sidebarFailed
	case client.Running:
		face.mark = sidebarRunning
	}
	return face
}

func workspaceDecisionFace(m *client.Model, ref client.DecisionRef) itemFace {
	face := itemFace{muted: true}
	if i := slices.IndexFunc(m.Decisions, func(d client.Decision) bool { return d.Ref == ref }); i >= 0 {
		d := m.Decisions[i]
		if workspaceMissing(d.Refusal.Code) {
			return itemFace{gone: true, muted: true}
		}
		face.text = plainLabel(d.Title)
	}
	if i := slices.IndexFunc(m.Inbox, func(d client.Decision) bool { return d.Ref == ref }); i >= 0 {
		d := m.Inbox[i]
		face.text = cmp.Or(plainLabel(d.Title), face.text)
		face.muted = false
		if m.InboxAt.Present && (d.Status == "open" || d.Status == "") {
			face.mark = sidebarNeeds
			return face
		}
	}
	for _, p := range m.Projects {
		if p.ID == ref.Project {
			for _, f := range p.Faults {
				if f.Decision == ref {
					face.mark, face.task = sidebarFailed, f.Task
					break
				}
			}
			break
		}
	}
	face.muted = face.text == ""
	return face
}

func workspaceMissing(code string) bool {
	return code == "unknown_project" || code == "unknown_conversation" || code == "unknown_decision"
}

func itemSuffix(r Route) string {
	if r.Kind == RouteConversation {
		return fmt.Sprintf("#%d", r.Conversation.ID)
	}
	if r.Kind == RouteDecision {
		if i := strings.LastIndexByte(string(r.Decision.ID), '#'); i >= 0 {
			return content.Plain(string(r.Decision.ID)[i:])
		}
	}
	return ""
}

func (w *WorkspaceState) face(a *App, route Route) itemFace {
	f := a.Model.Select(func(m *client.Model) itemFace { return workspaceFace(m, route) }).Get()
	f.mark = w.visibleMark(a, route, f)
	return f
}

func (w *WorkspaceState) visibleMark(a *App, r Route, f itemFace) sidebarMark {
	if f.mark == sidebarFailed && w.opts.FailureHidden != nil && w.opts.FailureHidden(a, failureTarget(r, f)) {
		return noSidebarMark
	}
	return f.mark
}

func failureTarget(r Route, f itemFace) Target {
	if r.Kind == RouteDecision {
		return Target{Project: r.Decision.Project, Task: f.task}
	}
	return Target{Conv: r.Conversation}
}

// Only labels are cached, not freshness or the object's decisions/run state.
// This is mounted outside the sidebar so hiding it does not lose a rename.
func (w *WorkspaceState) keepLabels(a *App) {
	type named struct {
		route Route
		label string
	}
	// The projection must outlive each watch apply, which disposes its
	// children. Keep it in the shell scope so later inbox frames reach it.
	namedItems := a.Model.SelectFunc(func(m *client.Model) []named {
		var labels []named
		for _, r := range w.itemRoutes() {
			f := workspaceFace(m, r)
			if !f.gone && !f.muted && f.text != "" && r.Kind != RouteProject {
				labels = append(labels, named{r, f.text})
			}
		}
		return labels
	}, slices.Equal)
	ui.WatchFunc(namedItems.Get, func(labels, _ []named) {
		dirty := false
		for _, l := range labels {
			if item := w.find(l.route); item != nil && l.label != item.label {
				item.label, dirty = l.label, true
			}
		}
		if dirty {
			w.saveWorkspace()
		}
	}, slices.Equal)
}

func (w *WorkspaceState) itemLabel(r Route, f itemFace) string {
	if f.text != "" && !f.muted {
		return f.text
	}
	if i := w.find(r); i != nil && i.label != "" {
		return i.label
	}
	if f.text != "" {
		return f.text
	}
	if r.Kind == RouteDecision {
		id, _, _ := strings.Cut(string(r.Decision.ID), "#")
		return content.Plain(id)
	}
	if r.Kind == RouteProject {
		return content.Plain(string(r.Project))
	}
	return "empty conversation"
}

func sidebarKeyCount(r Run) int { return int(max(1, r.Count)) }

func sidebarGroupMove(rows []sidebarRow, start, dir, count int) int {
	for range count {
		for i := start + dir; i >= 0 && i < len(rows); i += dir {
			if rows[i].group != rows[start].group {
				start = i
				// Group motions always land on the group's first item.
				for start > 0 && rows[start-1].group == rows[start].group {
					start--
				}
				break
			}
		}
	}
	return start
}

func (w *WorkspaceState) openItemPeek(a *App, r Run) {
	from := a.Focus()
	if from != SidebarRegion && r.Route.Kind != RouteStart {
		a.Say("No item to peek")
		return
	}
	item := func(t Target) (Route, bool) {
		if from == SidebarRegion {
			to := w.visibleSidebarItem(t)
			return to, to.Kind != RouteConnect
		}
		to := workspaceItem(t)
		return to, to.Kind != RouteConnect && t == to.target()
	}
	if _, ok := item(r.Target); !ok {
		a.Say("No item to peek")
		return
	}
	settled := ui.NewSignal(r.Target)
	read := ui.NewMemo(func() PlacePeek {
		t := settled.Get()
		if t == (Target{}) || t != a.Target(from) {
			return PlacePeek{}
		}
		r, ok := item(t)
		if !ok {
			return PlacePeek{}
		}
		f := w.face(a, r)
		if f.gone {
			return PlacePeek{}
		}
		return PlacePeek{Target: r.target(), Conversation: r.Conversation, Decision: r.Decision, Title: shortLabel(w.itemLabel(r, f))}
	})
	a.Float(Float{Ctx: keys.Peek, Title: "Peek", Keep: a.Target(StageRegion),
		Body: func() {
			ui.Show(func() bool { m := a.top.Get(); return m != nil && m.view.Ctx == keys.Peek }, func() {
				ui.Watch(func() Target { return a.Target(from) }, func(t, _ Target) {
					if t != settled.Peek() {
						settled.Set(Target{})
						ui.OnCleanup(a.ctx.After(300*time.Millisecond, func() { settled.Set(t) }))
					}
				})
				ui.Watch(func() Target {
					if read.Get().Target == (Target{}) {
						return Target{}
					}
					return settled.Get()
				}, func(t, _ Target) { a.SetTarget(FloatRegion, t) })
				ui.Column().Style(style.PaddingX(24)).Children(func() { w.opts.Peek(a, read.Get) })
			})
		},
		Foot: func() { peekFloatFoot(a) },
		Run: map[keys.CommandID]Handler{"peek.keys": func(a *App, r Run) {
			if cancelBinding(r) {
				a.CloseFloat()
				return
			}
			if len(r.Keys) != 1 {
				return
			}
			if r.Keys[0] == "<CR>" {
				if to, ok := item(r.Target); ok {
					a.Navigate(to)
				}
				return
			}
			if from != SidebarRegion {
				return // a standalone Start stop has no neighbours
			}
			dir := 1
			switch r.Keys[0] {
			case "j":
			case "k":
				dir = -1
			default:
				return
			}
			rows := w.rows()
			i := slices.IndexFunc(rows, func(row sidebarRow) bool { return row.target == a.sidebar.drawn })
			if i < 0 {
				return
			}
			for i += dir; i >= 0 && i < len(rows); i += dir {
				if rows[i].actual {
					a.SetTarget(SidebarRegion, rows[i].target)
					break
				}
			}
		}},
	})
}
