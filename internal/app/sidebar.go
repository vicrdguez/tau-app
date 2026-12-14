package app

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
)

type sidebarRow struct {
	target Target
	group  int
	label  string
}

type sidebarAction struct {
	target Target
	id     keys.CommandID
	name   string
	icon   string
}

var sidebarActions = [...]sidebarAction{
	{Target{Place: RouteStart}, "conv.new", "New", "add"},
	{Target{Sidebar: SidebarFind}, "find.object", "Find", "search"},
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

func (g *openGroup) visibleItems() []openItem {
	if g == nil || g.folded {
		return nil
	}
	return g.items
}

func groupHeading(project client.ProjectID) Target {
	return Target{Sidebar: SidebarGroup, Project: project}
}

func (w *WorkspaceState) visibleSidebarItem(t Target) Route {
	w.changed.Get()
	r := workspaceItem(t)
	g := w.group(workspaceProject(r))
	if len(g.visibleItems()) != 0 && g.find(r) != nil {
		return r
	}
	return Route{}
}

func (w *WorkspaceState) rows() []sidebarRow {
	w.changed.Get()
	var rows []sidebarRow
	for _, action := range sidebarActions {
		rows = append(rows, sidebarRow{action.target, 0, action.name})
	}
	for _, p := range sidebarPlaces {
		rows = append(rows, sidebarRow{Target{Place: p.place}, 1, p.label})
	}
	for i := range w.groups {
		g := &w.groups[i]
		items := g.visibleItems()
		if len(items) == 0 {
			rows = append(rows, sidebarRow{groupHeading(g.project), i + 2, content.Plain(string(g.project))})
		}
		for _, item := range items {
			rows = append(rows, sidebarRow{item.route.target(), i + 2, ""})
		}
	}
	return append(rows, sidebarRow{Target{Sidebar: SidebarServer}, len(w.groups) + 2, "Server"})
}

func (w *WorkspaceState) sidebarScreen() Screen {
	p := w.opts.Places
	commands := map[keys.CommandID]Handler{
		"list.open":           w.activateSidebar,
		"fold.toggle":         w.toggleGroup,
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
			r := workspaceItem(row.target)
			label = strings.TrimSpace(w.itemLabel(r, workspaceFace(m, r)) + " " + itemSuffix(r))
		}
		stops = append(stops, rowSearchStop{row.target, label})
	}
	return stops
}

func (w *WorkspaceState) sidebarWhy(a *App, r Run) string {
	switch r.Command {
	case "fold.toggle":
		if w.foldGroup(r.Target) == nil {
			return "select an open item or project heading"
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
	if r.Kind == RouteDecision {
		return Target{Project: r.Decision.Project, Task: face.task}
	}
	return Target{Conv: r.Conversation}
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

func (w *WorkspaceState) foldGroup(t Target) *openGroup {
	if t.Sidebar == SidebarGroup {
		w.changed.Get()
		return w.group(t.Project)
	}
	return w.group(workspaceProject(w.visibleSidebarItem(t)))
}

func (w *WorkspaceState) toggleGroup(a *App, r Run) {
	if g := w.foldGroup(r.Target); g != nil {
		g.folded = !g.folded
		w.changed.Set(w.changed.Peek() + 1)
		w.restoreSidebarTarget(a, a.sidebar.target.Peek())
		w.saveWorkspace()
	}
}

// Restore a cursor even if its old stop is now hidden, expanded or closed.
func (w *WorkspaceState) restoreSidebarTarget(a *App, t Target) {
	switch r := workspaceItem(t); {
	case t.Sidebar == SidebarGroup:
		if g := w.group(t.Project); g != nil {
			if items := g.visibleItems(); len(items) != 0 {
				if current, ok := workspaceRoute(a.Route()); ok && g.find(current) != nil {
					t = current.target()
				} else {
					t = items[0].route.target()
				}
			}
		} else {
			t = w.sidebarCurrent(a.Route())
		}
	case r.Kind != RouteConnect:
		if w.find(r) != nil {
			t = w.sidebarCurrent(r)
		} else {
			t = w.sidebarCurrent(a.Route())
		}
	case t == (Target{}):
		t = w.sidebarCurrent(a.Route())
	}
	a.SetTarget(SidebarRegion, t)
}

func (w *WorkspaceState) activateSidebar(a *App, r Run) {
	var command keys.CommandID
	switch {
	case r.Target.Sidebar == SidebarGroup:
		if g := w.group(r.Target.Project); g != nil && g.folded {
			w.toggleGroup(a, r)
		}
		return
	case r.Target.Sidebar == SidebarFind:
		command = "find.object"
	case r.Target.Sidebar == SidebarServer:
		command = "open.server"
	case r.Target.Place == RouteStart:
		command = "conv.new"
	default:
		if to, ok := workspaceTargetRoute(r.Target); ok && (r.Target.Place != 0 || to == w.visibleSidebarItem(r.Target)) {
			a.Show(to)
		}
		return
	}
	// Enter/l delegates to the same command as the advertised shortcut.
	r.Command, r.Keys = command, nil
	a.dispatch(a.sidebar, r)
}

func (w *WorkspaceState) sidebarView(a *App, _ Route) {
	// Snapshot the names in the frame, like the shell's pinned stop.
	stops := a.Model.SelectFunc(w.sidebarSearchStops, slices.Equal)
	frame := ui.OnFrame(func(ui.Frame) bool {
		w.sidebarStops = stops.Peek()
		return false
	})
	ui.WatchFunc(stops.Get, func(_, _ []rowSearchStop) { frame.Start() }, slices.Equal)
	ui.Column().Style(style.Grow(1), style.PaddingX(8), a.inkPaperStyle(style.PaddingX(14)), style.PaddingBottom(8), style.MinHeight(0)).Children(func() {
		ui.Row().Style(style.PaddingLeft(8), style.PaddingRight(4), style.MarginBottom(18), style.Align(style.Center), style.Gap(9), style.Shrink(0)).Children(func() {
			ui.DynamicOn(a.inkPaper, func(mono bool) {
				if mono {
					ui.Icon(sidebarGlyph()).Style(style.Size(24), style.Shrink(0), style.TextColor(a.paint("fg.default"))).AccessHidden(true)
				} else {
					ui.Image(sidebarAvatar()).Style(style.Size(24), style.Shrink(0)).AccessHidden(true)
				}
			})
			ui.Column().Style(style.MinWidth(0), style.Grow(1), style.Gap(1)).Children(func() {
				a.text("tau", "sidebar.brand", "fg.default")
				ui.Show(a.sidebarDrawn, func() { w.serverLineButton(a, true) })
			})
		})
		for _, action := range sidebarActions {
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
					ui.Text(p.label).Style(Type("ui").Style(), a.inkPaperStyle(style.FontSize(15)), style.TextColor(func() style.Color { return a.Color(sidebarTextToken(a, t)) }), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				})
				if p.place == RouteHome {
					ui.Show(a.sidebarDrawn, func() { w.countTags(a) })
				}
			})
		}
		ui.Show(func() bool { w.changed.Get(); return len(w.groups) != 0 }, func() {
			ui.Text(func() string {
				if a.inkPaper() {
					return "Open"
				}
				return "OPEN"
			}).Style(Type("sidebar.section").Style(), style.TextColor(a.paint("fg.muted")), style.MarginTop(24), style.PaddingX(sidebarRowPadding), style.Shrink(0),
				a.inkPaperStyle(style.FontWeight(400), style.FontSize(13)))
		})
		ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Scroll)).Children(func() {
			ui.For(func() []client.ProjectID {
				w.changed.Get()
				ids := make([]client.ProjectID, 0, len(w.groups))
				for _, g := range w.groups {
					ids = append(ids, g.project)
				}
				return ids
			}, func(id client.ProjectID) client.ProjectID { return id }, func(project client.ProjectID) {
				w.sidebarHeading(a, project)
				ui.Column().Style(style.Shrink(0), a.inkPaperStyle(style.PaddingLeft(24))).Draw(a.drawBranches).Children(func() {
					ui.For(func() []Route {
						w.changed.Get()
						var routes []Route
						for _, i := range w.group(project).visibleItems() {
							routes = append(routes, i.route)
						}
						return routes
					}, func(r Route) Route { return r }, func(r Route) { w.sidebarItem(a, r) })
				})
			})
		})
		t := Target{Sidebar: SidebarServer}
		band := w.sidebarBand(a, t)
		a.hintTargetAt(SidebarRegion, t, band, sidebarCaptionInset)
		band.Children(func() {
			w.sidebarButton(a, t, func() string { return "Server" }).Style(style.Gap(sidebarCaptionGap)).Children(func() {
				sidebarIcon(a, "server", sidebarIconSize)
				a.text("Server", "ui", "fg.alt").Style(a.inkPaperStyle(style.FontSize(15)))
			})
		})
	})
}

func (w *WorkspaceState) sidebarHeading(a *App, project client.ProjectID) {
	t := groupHeading(project)
	title := content.Plain(string(project))
	folded := func() bool {
		w.changed.Get()
		g := w.group(project)
		return g != nil && g.folded
	}
	// mygo's Expanded doesn't mark the button as expandable, so describe both states.
	heading := w.sidebarBand(a, t).Style(style.Height(22), style.MarginTop(10), style.Gap(sidebarItemGap)).
		Role(ui.RoleButton).Label("Open items for " + title).Focusable().KeepFocus().Expanded(func() bool { return !folded() }).
		Description(func() string {
			if folded() {
				return "Collapsed"
			}
			return "Expanded"
		}).
		OnClick(func() {
			a.dispatch(a.sidebar, Run{Run: keys.Run{Command: "fold.toggle"}, Route: a.Route(), Target: t, Click: true})
		})
	ui.Show(folded, func() {
		a.hintTargetAt(SidebarRegion, t, heading, sidebarRowPadding+sidebarItemIconSize+sidebarItemGap)
	})
	heading.Children(func() {
		ui.Icon(func() *ui.SVG {
			if folded() {
				return sidebarIcons()["chevron-right"]
			}
			return sidebarIcons()["chevron-down"]
		}).Style(style.Size(sidebarItemIconSize), style.Shrink(0), style.TextColor(a.paint("fg.muted"))).AccessHidden(true)
		a.text(title, "sidebar.group", "kind.worker").Style(a.inkPaperStyle(style.FontSize(14)), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
	})
}

// The group owns the whole guide, ending at the middle of its last visible row.
func (a *App) drawBranches(p *ui.Painter, box ui.Rect) {
	if !a.theme.Peek().inkPaper() || box.H < sidebarRowHeight {
		return
	}
	line := p.Theme().Border
	x := box.X + sidebarRowPadding + sidebarItemIconSize/2 + .5
	last := box.Y + box.H - sidebarRowHeight/2
	p.Line(x, box.Y, x, last, 1, line)
	for y := box.Y + sidebarRowHeight/2; y <= last; y += sidebarRowHeight {
		p.Line(x, y+.5, x+7, y+.5, 1, line)
	}
}

func sidebarOn(a *App, t Target) bool {
	return a.workspace.sidebarCurrent(a.Route()) == t || a.Target(SidebarRegion) == t && a.focusSidebar.Get()
}

func (w *WorkspaceState) sidebarBand(a *App, t Target) ui.Element {
	selected := func() bool { return a.Target(SidebarRegion) == t }
	row := ui.Row().Style(style.Height(sidebarRowHeight), style.Shrink(0), style.Align(style.Center), style.MinWidth(0),
		style.PaddingLeft(sidebarRowPadding-sidebarRailWidth), style.PaddingRight(sidebarRowPadding), a.inkPaperStyle(style.Radius(4)),
		style.Background(func() style.Color {
			if sidebarOn(a, t) {
				if a.inkPaper() {
					return a.Color("surface.current")
				}
				return a.Color("surface.cursor.side")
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
	if a.workspace.sidebarCurrent(a.Route()) == t {
		return "fg.default"
	}
	return "fg.alt"
}

func (w *WorkspaceState) sidebarButton(a *App, t Target, name func() string) ui.Element {
	return ui.Row().Role(ui.RoleButton).Label(name).Focusable().Style(style.Grow(1), style.MinWidth(0), style.Height(sidebarRowHeight), style.Align(style.Center), style.Gap(sidebarItemGap)).
		OnClick(func() {
			a.dispatch(a.sidebar, Run{Run: keys.Run{Command: "list.open"}, Target: t, Route: a.Route(), Click: true})
		})
}

func (w *WorkspaceState) sidebarItem(a *App, r Route) {
	face := ui.NewMemo(func() itemFace { return w.face(a, r) })
	name := func() string { return w.itemLabel(r, face.Get()) }
	suffix := itemSuffix(r)
	mark := func() (string, string, string) {
		switch face.Get().mark {
		case sidebarNeeds:
			return "◆", "state.attn", "open decision"
		case sidebarFailed:
			return "×", "state.blocked", "failed"
		case sidebarRunning:
			return "▸", "state.stale", "running"
		default:
			return "", "fg.muted", ""
		}
	}
	t := r.target()
	band := w.sidebarBand(a, t)
	a.hintTargetAt(SidebarRegion, t, band, sidebarRowPadding+sidebarItemIconSize+sidebarItemGap)
	band.Children(func() {
		w.sidebarButton(a, t, func() string { return strings.TrimSpace(name() + " " + suffix) }).
			Description(func() string {
				if face.Get().gone {
					return "gone from the server"
				}
				_, _, desc := mark()
				return desc
			}).Children(func() {
			switch r.Kind {
			case RouteConversation:
				sidebarIcon(a, "chat", sidebarItemIconSize)
			case RouteDecision:
				sidebarIcon(a, "decision", sidebarItemIconSize)
			case RouteProject:
				sidebarIcon(a, "folder", sidebarItemIconSize)
			}
			id := func() {
				ui.Text(suffix).Style(Type("mono.small").Style(), style.Shrink(0), style.TextColor(func() style.Color {
					if face.Get().gone {
						return a.Color("fg.muted")
					}
					return a.Color("kind.literal")
				}))
			}
			if suffix != "" && r.Kind == RouteConversation {
				id()
			}
			ui.Text(name).Style(Type("ui").Style(), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(func() style.Color {
				if face.Get().muted {
					return a.Color("fg.muted")
				}
				return a.Color(sidebarTextToken(a, t))
			}))
			if suffix != "" && r.Kind == RouteDecision {
				id()
			}
			ui.Box().Style(style.Grow(1), style.MinWidth(0))
			ui.Show(func() bool { return face.Get().mark != noSidebarMark }, func() {
				ui.Text(func() string { text, _, _ := mark(); return text }).Style(Type("mono.small").Style(), style.Shrink(0),
					style.TextColor(func() style.Color { _, token, _ := mark(); return a.Color(token) })).AccessHidden(true)
			})
		})
	})
	if r.Kind == RouteConversation && w.client != nil {
		ui.Watch(func() bool { return face.Get().lookup }, func(need, _ bool) {
			if need && !face.Get().gone {
				w.client.WantLabel(r.Conversation)
			}
		})
	}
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
		}, func() bool { return a.workspaceCommand("next.decision", false) }, func() { a.workspaceCommand("next.decision", true) })
		w.countTag(a, "×", "state.blocked", "failure", "failures", func() int {
			if c := counts.Get(); c.FailedKnown {
				return c.Failed
			}
			return 0
		}, func() bool { return w.opts.ShowFailed != nil && a.top.Get() == nil }, func() { w.opts.ShowFailed(a) })
		w.countTag(a, "?", "state.unknown", "write without a reply", "writes without a reply", func() int { return counts.Get().Unknown },
			func() bool { return a.workspaceCommand("recover.outbox", false) }, func() { a.workspaceCommand("recover.outbox", true) })
	})
}

func (w *WorkspaceState) countTag(a *App, mark, token, singular, plural string, count func() int, enabled func() bool, click func()) {
	ui.Show(func() bool { return count() > 0 }, func() {
		ui.Row().Role(ui.RoleButton).Label(func() string {
			n := count()
			if n == 1 {
				return "1 " + singular
			}
			return fmt.Sprintf("%d %s", n, plural)
		}).Focusable().Disabled(func() bool { return !enabled() }).DimDisabled(false).OnClick(click).
			Style(style.Height(16), style.MinWidth(30), style.Shrink(0), style.PaddingX(4), style.Radius(themeTokens.pillRadius), style.Background(a.paint(token)),
				style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text(func() string { return fmt.Sprintf("%s %d", mark, count()) }).Style(Type("key").Style(), style.TextColor(a.paint("surface.read"))).AccessHidden(true)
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
