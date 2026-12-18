package app

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
)

type sidebarRow struct {
	target Target
	group  int
	label  string // fixed caption outside Open
	route  Route
	actual bool
}

// One projection follows workspace changes and the poll (not each live
// transcript frame). Its visible rows are also the command destinations.
type sidebarOpen struct {
	tree    openTree
	visible []openTreeRow
}

func (o *sidebarOpen) row(t Target) openTreeRow {
	if i := slices.IndexFunc(o.visible, func(r openTreeRow) bool { return r.Target == t }); i >= 0 {
		return o.visible[i]
	}
	return openTreeRow{}
}

func (w *WorkspaceState) mountSidebar(a *App) {
	if a.pages.Assistant.View != nil {
		w.sidebarActions = append(w.sidebarActions, sidebarAction{Target{Place: RouteAssistant}, "open.assistant", assistantTitle, ""})
	}
	w.sidebarActions = append(w.sidebarActions,
		sidebarAction{Target{Place: RouteStart}, "conv.new", "New", "add"},
		sidebarAction{Target{Sidebar: SidebarFind}, "find.object", "Find", "search"},
	)
	poll := a.Model.SelectFunc(func(m *client.Model) []client.ConvRow { return m.Conversations }, slices.Equal)
	w.sidebarOpen = ui.NewMemo(func() *sidebarOpen {
		tree := w.openTree(&client.Model{Conversations: poll.Get()})
		return &sidebarOpen{tree: tree, visible: tree.VisibleRows()}
	})
	w.sidebarPage = ui.NewMemo(func() Target { return w.sidebarCurrent(a.Route()) })
	// Metadata can regroup the selected row without a key or pointer event.
	ui.Watch(w.sidebarOpen.Get, func(_, _ *sidebarOpen) {
		if t := a.sidebar.target.Peek(); t != (Target{}) {
			w.restoreSidebarTarget(a, t)
		}
	})
}

type sidebarAction struct {
	target Target
	id     keys.CommandID
	name   string
	icon   string
}

const (
	sidebarRowHeight    = 28
	sidebarRowPadding   = 10
	sidebarRailWidth    = 2
	sidebarIconSize     = 16
	sidebarCaptionGap   = 10
	sidebarItemIconSize = 14
	sidebarItemGap      = 6
	sidebarCaptionInset = sidebarRowPadding + sidebarIconSize + sidebarCaptionGap
)

var sidebarPlaces = [...]struct {
	place RouteKind
	label string
	icon  string
}{
	{RouteHome, "Home", "home"},
	{RouteConversations, "Conversations", "chat"},
	{RouteTimeline, "Timeline", "time"},
	{RouteProjects, "Projects", "folder"},
	{RouteMetrics, "Metrics", "chart"},
}

func groupHeading(project client.ProjectID) Target {
	return Target{Sidebar: SidebarGroup, Project: project}
}

func (w *WorkspaceState) visibleSidebarItem(t Target) Route {
	if row := w.sidebarOpen.Get().row(t); row.Actual {
		return row.Route
	}
	return Route{}
}

func (w *WorkspaceState) rows() []sidebarRow {
	open := w.sidebarOpen.Get()
	rows := make([]sidebarRow, 0, len(w.sidebarActions)+len(sidebarPlaces)+len(open.visible)+1)
	for _, action := range w.sidebarActions {
		rows = append(rows, sidebarRow{target: action.target, group: 0, label: action.name})
	}
	for _, p := range sidebarPlaces {
		rows = append(rows, sidebarRow{target: Target{Place: p.place}, group: 1, label: p.label})
	}
	group := 1
	for _, row := range open.visible {
		if row.Route.Kind == RouteProject {
			group++
		}
		rows = append(rows, sidebarRow{target: row.Target, group: group, route: row.Route, actual: row.Actual})
	}
	return append(rows, sidebarRow{target: Target{Sidebar: SidebarServer}, group: group + 1, label: "Server"})
}

func (w *WorkspaceState) sidebarScreen() Screen {
	p := w.opts.Places
	commands := map[keys.CommandID]Handler{
		"list.open":           w.activateSidebar,
		"fold.toggle":         w.toggleSidebarFold,
		"list.filter_project": func(a *App, r Run) { p.filterPicker(a, r.Target.Place, r.Target) },
		"toggle.hidden":       func(a *App, r Run) { p.togglePlaceHidden(a, r.Target.Place) },
		"row.hide": func(a *App, r Run) {
			if t := ui.Untrack(func() Target { return w.sidebarFailure(a, r.Target) }); t != (Target{}) {
				p.toggleFailure(a, t)
			}
		},
		"group.next": func(a *App, r Run) {
			rows := ui.Untrack(w.rows)
			i := sidebarIndex(rows, r.Target)
			a.SetTarget(SidebarRegion, rows[sidebarGroupMove(rows, i, workspaceDirection(r), sidebarKeyCount(r))].target)
		},
	}
	return Screen{Ctx: keys.Sidebar, View: w.sidebarView, Run: commands, Builtin: func(a *App, r Run) bool {
		if len(r.Keys) == 1 && w.sidebarSearch.key(a, r, "Sidebar", func() []rowSearchStop { return w.sidebarStops }, func(t Target) bool {
			if !slices.ContainsFunc(ui.Untrack(w.rows), func(row sidebarRow) bool { return row.target == t }) {
				return false
			}
			a.SetTarget(SidebarRegion, t)
			return true
		}) {
			return true
		}
		rows := ui.Untrack(w.rows)
		i, n := sidebarIndex(rows, r.Target), sidebarKeyCount(r)
		switch strings.Join(keyStrings(r.Keys), "") {
		case "j":
			i += n
		case "k":
			i -= n
		case "<C-d>":
			i += 6 * n
		case "<C-u>":
			i -= 6 * n
		case "gg":
			i = n - 1
		case "G":
			i = len(rows) - 1
			if r.Count != 0 {
				i = n - 1
			}
		default:
			return false
		}
		a.SetTarget(SidebarRegion, rows[min(len(rows)-1, max(0, i))].target)
		return true
	}}
}

func (w *WorkspaceState) sidebarSearchStops(m *client.Model) []rowSearchStop {
	rows := w.rows()
	stops := make([]rowSearchStop, 0, len(rows))
	for _, row := range rows {
		label := row.label
		if label == "" {
			label = sidebarItemName(w.itemLabel(row.route, workspaceFace(m, row.route)), row.route)
		}
		stops = append(stops, rowSearchStop{row.target, label})
	}
	return stops
}

func (w *WorkspaceState) sidebarWhy(a *App, r Run) string {
	switch r.Command {
	case "fold.toggle":
		if w.sidebarOpen.Get().tree.FoldTarget(r.Target) == (Target{}) {
			return "no items to fold here"
		}
	case "list.filter_project":
		switch r.Target.Place {
		case RouteConversations, RouteTimeline, RouteMetrics:
			if w.opts.Places != nil && w.opts.Places.places[r.Target.Place] != nil {
				return ""
			}
			return "this place's filter is unavailable"
		}
		return "select a place with a project filter"
	case "toggle.hidden":
		if r.Target.Place != RouteConversations {
			return "select Conversations to show hidden runs"
		}
		if w.opts.Places == nil {
			return "hidden runs are unavailable"
		}
	case "row.hide":
		if w.opts.Places == nil {
			return "local failure preferences are unavailable"
		}
		if w.sidebarFailure(a, r.Target) == (Target{}) {
			return "only failures can be hidden"
		}
	}
	return ""
}

func (w *WorkspaceState) sidebarFailure(a *App, t Target) Target {
	r := w.visibleSidebarItem(t)
	if r.Kind == RouteConnect {
		return Target{}
	}
	face := a.Model.Select(func(m *client.Model) itemFace { return workspaceFace(m, r) }).Get()
	if face.mark != sidebarFailed {
		return Target{}
	}
	return failureTarget(r, face)
}

func keyStrings(k []keys.Key) []string {
	s := make([]string, len(k))
	for i, v := range k {
		s[i] = string(v)
	}
	return s
}

func sidebarIndex(rows []sidebarRow, target Target) int {
	return max(0, slices.IndexFunc(rows, func(r sidebarRow) bool { return r.target == target }))
}

func (w *WorkspaceState) toggleSidebarFold(a *App, r Run) {
	open := w.sidebarOpen.Get()
	row := open.row(open.tree.FoldTarget(r.Target))
	if w.items.ToggleFold(row) {
		w.saveItems()
	}
}

// Keep a visible stop, including an expanded heading. Old jumps may carry
// a project page target, or a child target now represented by its ancestor.
func (w *WorkspaceState) restoreSidebarTarget(a *App, t Target) {
	open := w.sidebarOpen.Get()
	switch {
	case t.Place != 0, t.Sidebar == SidebarFind, t.Sidebar == SidebarServer:
		// Static stops do not depend on Open.
	default:
		next := nearestSidebarTarget(open.tree, t)
		if next == (Target{}) {
			project := t.Project
			if project == "" {
				project = workspaceItem(t).ProjectID()
			}
			next = open.tree.Nearest(groupHeading(project))
		}
		if next == (Target{}) {
			next = w.sidebarPage.Get()
		}
		t = next
	}
	a.SetTarget(SidebarRegion, t)
}

func (w *WorkspaceState) activateSidebar(a *App, r Run) {
	var command keys.CommandID
	switch {
	case r.Target.Sidebar == SidebarFind:
		command = "find.object"
	case r.Target.Sidebar == SidebarServer:
		command = "open.server"
	case r.Target.Place == RouteStart:
		command = "conv.new"
	default:
		if r.Target.Place != 0 {
			a.Show(Route{Kind: r.Target.Place})
		} else if row := w.sidebarOpen.Get().row(r.Target); row.Route.Kind != RouteConnect {
			a.Show(row.Route)
		}
		return
	}
	a.activateSidebarAction(r, command)
}

func (w *WorkspaceState) sidebarView(a *App, _ Route) {
	// Snapshot the names in the frame, like the shell's pinned stop.
	stops := a.Model.SelectFunc(w.sidebarSearchStops, slices.Equal)
	frame := ui.OnFrame(func(ui.Frame) bool {
		w.sidebarStops = stops.Peek()
		return false
	})
	ui.WatchFunc(stops.Get, func(_, _ []rowSearchStop) { frame.Start() }, slices.Equal)
	ui.Column().Style(style.Grow(1), style.PaddingX(14), style.PaddingBottom(8), style.MinHeight(0)).Children(func() {
		ui.Row().Style(style.PaddingLeft(8), style.PaddingRight(4), style.MarginBottom(18), style.Align(style.Center), style.Gap(9), style.Shrink(0)).Children(func() {
			ui.Icon(sidebarGlyph()).Style(style.Size(24), style.Shrink(0), style.TextColor(a.paint("fg.default"))).AccessHidden(true)
			ui.Column().Style(style.MinWidth(0), style.Grow(1), style.Gap(1)).Children(func() {
				a.text("tau", "sidebar.brand", "fg.default")
				ui.Show(a.sidebarDrawn, func() { w.serverLineButton(a, true) })
			})
		})
		for _, action := range w.sidebarActions {
			band := w.sidebarBand(a, action.target)
			a.hintTargetAt(SidebarRegion, action.target, band, sidebarCaptionInset)
			band.Children(func() {
				a.chip(action.id, ChipOptions{Region: SidebarRegion, Label: action.name}, &action).
					Style(style.Height(sidebarRowHeight), style.Grow(1), style.MinWidth(0), style.Gap(sidebarCaptionGap))
			})
		}
		ui.Box().Style(style.Height(12), style.Shrink(0))
		for _, p := range sidebarPlaces {
			t := Target{Place: p.place}
			band := w.sidebarBand(a, t)
			a.hintTargetAt(SidebarRegion, t, band, sidebarCaptionInset)
			band.Children(func() {
				w.sidebarButton(a, t, func() string { return p.label }).Style(style.Gap(sidebarCaptionGap)).Children(func() {
					sidebarIcon(a, p.icon, sidebarIconSize)
					ui.Text(p.label).Style(Type("sidebar.caption").Style(), style.TextColor(func() style.Color { return a.Color(sidebarTextToken(a, t)) }), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				})
				if p.place == RouteHome {
					ui.Show(a.sidebarDrawn, func() { w.countTags(a) })
				}
			})
		}
		ui.Show(func() bool { return len(w.sidebarOpen.Get().tree) != 0 }, func() {
			a.text("Open", "sidebar.section", "fg.muted").Style(style.MarginTop(24), style.PaddingX(sidebarRowPadding), style.Shrink(0))
		})
		ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Scroll)).Children(func() {
			w.sidebarOpenView(a, func() []openTreeRow { return w.sidebarOpen.Get().tree }, 0)
		})
		t := Target{Sidebar: SidebarServer}
		band := w.sidebarBand(a, t)
		a.hintTargetAt(SidebarRegion, t, band, sidebarCaptionInset)
		band.Children(func() {
			w.sidebarButton(a, t, func() string { return "Server" }).Style(style.Gap(sidebarCaptionGap)).Children(func() {
				sidebarIcon(a, "server", sidebarIconSize)
				a.text("Server", "sidebar.caption", "fg.alt")
			})
		})
	})
}

func sidebarOn(a *App, t Target) bool {
	return a.workspace.sidebarPage.Get() == t || a.Target(SidebarRegion) == t && a.focusSidebar.Get()
}

func (w *WorkspaceState) sidebarBand(a *App, t Target) ui.Element {
	return w.sidebarBandAt(a, t, ui.Row().Style(style.Height(sidebarRowHeight), style.Align(style.Center)))
}

func (w *WorkspaceState) sidebarBandAt(a *App, t Target, band ui.Element) ui.Element {
	selected := func() bool { return a.Target(SidebarRegion) == t }
	row := band.Style(style.Shrink(0), style.MinWidth(0),
		style.PaddingLeft(sidebarRowPadding-sidebarRailWidth), style.PaddingRight(sidebarRowPadding), style.Radius(4),
		style.Background(func() style.Color {
			if sidebarOn(a, t) {
				return a.Color("surface.current")
			}
			return style.Transparent
		}), style.BorderWidth(0, 0, 0, sidebarRailWidth), style.BorderColor(func() style.Color {
			if selected() && a.CursorActive(SidebarRegion) {
				return a.Color("state.attn")
			}
			return style.Transparent
		}))
	ui.Watch(func() bool { return selected() && a.CursorActive(SidebarRegion) }, func(on, _ bool) {
		if on {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	return row
}

func sidebarTextToken(a *App, t Target) string {
	if a.workspace.sidebarPage.Get() == t {
		return "fg.default"
	}
	return "fg.alt"
}

func (w *WorkspaceState) sidebarButton(a *App, t Target, name func() string) ui.Element {
	return w.sidebarOpenButton(a, t, name).
		Style(style.Grow(1), style.MinWidth(0), style.Height(sidebarRowHeight), style.Align(style.Center), style.Gap(sidebarItemGap))
}

func (w *WorkspaceState) sidebarOpenButton(a *App, t Target, name func() string) ui.Element {
	return ui.Row().Role(ui.RoleButton).Label(name).Focusable().OnClick(func() {
		a.clickSidebarRow("list.open", t)
	})
}

func (w *WorkspaceState) countTags(a *App) {
	if w.opts.Counts == nil {
		return
	}
	counts := ui.NewMemo(func() PlaceCounts { return w.opts.Counts(a) })
	ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Shrink(0)).Children(func() {
		w.countTag(a, "◆", "state.attn", "open decision", "open decisions", func() int {
			if c := counts.Get(); c.NeedsKnown {
				return c.Needs
			}
			return 0
		}, nil, func() bool { return a.workspaceCommand("next.decision", false) }, func() { a.workspaceCommand("next.decision", true) })
		w.countTag(a, "×", "state.blocked", "failure", "failures", func() int { return counts.Get().Failed }, func() bool {
			c := counts.Get()
			return c.FailedReceived && !c.FailedKnown
		}, func() bool { return counts.Get().Failed > 0 && w.opts.ShowFailed != nil && a.top.Get() == nil }, func() { w.opts.ShowFailed(a) })
		w.countTag(a, "?", "state.unknown", "write without a reply", "writes without a reply", func() int { return counts.Get().Unknown },
			nil, func() bool { return a.workspaceCommand("recover.outbox", false) }, func() { a.workspaceCommand("recover.outbox", true) })
	})
}

func (w *WorkspaceState) countTag(a *App, mark, token, singular, plural string, count func() int, stale, enabled func() bool, click func()) {
	outdated := func() bool { return stale != nil && stale() }
	ui.Show(func() bool { return count() > 0 || outdated() }, func() {
		ui.Row().Role(ui.RoleButton).Label(func() string {
			n := count()
			if n == 0 {
				return plural + " not yet current"
			}
			if n == 1 {
				return "1 " + singular
			}
			return fmt.Sprintf("%d %s", n, plural)
		}).Description(func() string {
			if outdated() {
				return "Count " + activityStale
			}
			return ""
		}).Focusable().Disabled(func() bool { return !enabled() }).DimDisabled(false).OnClick(click).
			Style(style.Height(16), style.MinWidth(30), style.Shrink(0), style.PaddingX(4), style.Radius(themeTokens.pillRadius), style.Background(a.paint(token)),
				style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ink := style.TextColor(a.paint("surface.read"))
			ui.Text(func() string {
				if n := count(); n > 0 {
					return fmt.Sprintf("%s %d", mark, n)
				}
				return ""
			}).Style(Type("key").Style(), ink).AccessHidden(true)
			ui.Show(outdated, func() { ui.Text("◷").Style(Type("key").Style(), ink).AccessHidden(true) })
		})
	})
}

var sidebarIcons = sync.OnceValue(func() map[string]*ui.SVG {
	paths := map[string]string{
		"sun":           `M11.25 8a3.25 3.25 0 1 1-6.5 0 3.25 3.25 0 1 1 6.5 0ZM8 0v2.5M8 13.5V16M0 8h2.5M13.5 8H16M2.4 2.4l1.7 1.7m7.8 7.8 1.7 1.7M2.4 13.6l1.7-1.7m7.8-7.8 1.7-1.7`,
		"moon":          `M6.3 1.9A6.3 6.3 0 1 0 14.1 9.7a6.3 6.3 0 0 1-7.8-7.8Z`,
		"home":          `M2 7 8 2l6 5v7h-4v-4H6v4H2z`,
		"chat":          `M2 2h12v9H7l-3 3v-3H2z`,
		"time":          `M14 8a6 6 0 1 1-12 0 6 6 0 1 1 12 0ZM8 4v4l3 2`,
		"folder":        `M1.5 4h5l1.5 2h6.5v7h-13z`,
		"chart":         `M2 2v12h12M5 12V8h2v4zm4 0V4h2v8z`,
		"server":        `M2 4h12M2 8h12M2 12h12M5 2v4m6 0v4M7 10v4`,
		"decision":      `M8 2l6 6-6 6-6-6z`,
		"back":          `M7 3 2 8l5 5M2 8h12`,
		"shared-chat":   `M7 12H2V3h11v4M8 8h6v6H8z`,
		"info":          `M14 8a6 6 0 1 1-12 0 6 6 0 1 1 12 0ZM8 7v4M8 5v1`,
		"chevron-down":  `M4 6l4 4 4-4`,
		"chevron-right": `M6 4l4 4-4 4`,
	}
	icons := make(map[string]*ui.SVG, len(paths))
	for k, path := range paths {
		icons[k] = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.1" d="` + path + `"/></svg>`))
	}
	for name, glyph := range map[string]struct{ view, path string }{
		"side-panel--open":  {"32", `M28,4H4C2.9,4,2,4.9,2,6v20c0,1.1,0.9,2,2,2h24c1.1,0,2-0.9,2-2V6C30,4.9,29.1,4,28,4z M10,26H4V6h6V26z M28,26H12v-9h10.2 l-3.6,3.6L20,22l6-6l-6-6l-1.4,1.4l3.6,3.6H12V6h16V26z`},
		"side-panel--close": {"32", `M28,4H4C2.9,4,2,4.9,2,6v20c0,1.1,0.9,2,2,2h24c1.1,0,2-0.9,2-2V6C30,4.9,29.1,4,28,4z M10,26H4V6h6V26z M28,15H17.8 l3.6-3.6L20,10l-6,6l6,6l1.4-1.4L17.8,17H28v9H12V6h16V15z`},
		"add":               {"32", `M17 15 17 8 15 8 15 15 8 15 8 17 15 17 15 24 17 24 17 17 24 17 24 15z`},
		"search":            {"32", `M29,27.5859l-7.5521-7.5521a11.0177,11.0177,0,1,0-1.4141,1.4141L27.5859,29ZM4,13a9,9,0,1,1,9,9A9.01,9.01,0,0,1,4,13Z`},
		"␣":                 {"16", `M1 8h2v3h10V8h2v5H1z`},
		"⏎":                 {"16", `M13 3h2v7H5.4l2.3 2.3-1.4 1.4L1.6 9l4.7-4.7 1.4 1.4L5.4 8H13z`},
	} {
		icons[name] = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ` + glyph.view + ` ` + glyph.view + `"><path d="` + glyph.path + `"/></svg>`))
	}
	return icons
})

func sidebarIcon(a *App, name string, size float32) ui.Element {
	return ui.Icon(sidebarIcons()[name]).Style(style.Size(size), style.Shrink(0), style.TextColor(a.paint("fg.muted"))).AccessHidden(true)
}
