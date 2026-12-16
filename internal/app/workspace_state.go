package app

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

// WorkspaceOptions joins the sidebar to the other production screens. Counts
// is ListPlaces.Counts. FailureHidden uses the same per-device hide rule as
// that projection (a conversation or a project-scoped fault task).
type WorkspaceOptions struct {
	// Now must use the same epoch as client.Env.Now. Nil uses the UI clock.
	Now           func() time.Time
	Places        *ListPlaces // shared per-place filters and device-local failure preferences
	Counts        func(*App) PlaceCounts
	ShowFailed    func(*App)
	FailureHidden func(*App, Target) bool
	Outbox        func(*App)
	// Peek is the same read-only content used by ListPlaces. The workspace
	// supplies its float, settled target and keys.
	Peek func(*App, func() PlacePeek)
}

// WorkspaceState owns device-local navigation, independent of the server
// snapshot. A Model update can change what an item says, not where it is.
type WorkspaceState struct {
	server local.Server
	client *client.Client
	opts   WorkspaceOptions

	sidebarSearch rowSearch
	sidebarStops  []rowSearchStop
	sidebarOpen   *ui.Memo[*sidebarOpen]
	sidebarPage   *ui.Memo[Target]

	groups         []openGroup
	changed        *ui.Signal[uint64]
	details        *ui.Signal[bool]
	last           Route
	sidebarVisible bool
	sidebarWidth   float32
	workspaceBad   bool
	jumpsBad       bool
	problem        *ui.Signal[string]
}

type openGroup struct {
	project       client.ProjectID
	items         []openItem
	folded        bool
	expandedRoots []client.ConversationID
}

type openItem struct {
	route  Route
	cursor Target
	label  string // last label, for objects that are gone
}

// InstallWorkspace decorates ShellOptions before Mount. Install the shared
// command table (including find.object) before mounting as usual.
func InstallWorkspace(o *ShellOptions, s PairedSession, opts WorkspaceOptions) *WorkspaceState {
	w := &WorkspaceState{server: s.Server, client: s.Client, opts: opts, sidebarVisible: true, sidebarWidth: sidebarDefault,
		changed: ui.NewSignal(uint64(0))}
	details, problem := w.readWorkspace()
	w.details, w.problem = ui.NewSignal(details), ui.NewSignal(problem)
	o.Model = s.Model
	o.Workspace = w
	o.Sidebar = w.sidebarScreen()
	o.Sidebar.Why = w.sidebarWhy
	o.SidebarVisible = w.sidebarVisible
	o.SaveSidebar = func(on bool) {
		w.sidebarVisible = on
		w.saveWorkspace()
	}
	o.HiddenStatus = w.hiddenStatus
	o.Global = maps.Clone(o.Global)
	if o.Global == nil {
		o.Global = make(map[keys.CommandID]Handler)
	}
	for id, h := range map[keys.CommandID]Handler{
		"conv.new":       func(a *App, _ Run) { a.Show(Route{Kind: RouteStart}) },
		"next.decision":  nextPlaceDecision,
		"decision.next":  cycleInboxDecision,
		"goto.linked":    followWorkspaceLink,
		"item.next":      w.cycle,
		"view.close":     w.close,
		"open.server":    w.openServer,
		"toggle.details": func(_ *App, _ Run) { w.details.Set(!w.details.Peek()); w.saveWorkspace() },
	} {
		if h != nil && o.Global[id] == nil {
			o.Global[id] = h
		}
	}
	// A single fallback covers actual open sidebar items and typed object
	// stops in Start; screens with their own K handler still take precedence.
	if opts.Peek != nil && o.Global["peek"] == nil {
		o.Global["peek"] = w.openItemPeek
	}
	if opts.Outbox != nil && o.Global["recover.outbox"] == nil {
		o.Global["recover.outbox"] = func(a *App, _ Run) { opts.Outbox(a) }
	}
	if w.client != nil && o.Global["recover.reconnect"] == nil {
		o.Global["recover.reconnect"] = func(a *App, _ Run) {
			if a.Model.Peek().Link.State != client.Revoked {
				w.client.Reconnect()
			} else {
				a.Say("This device was revoked; pair it again")
			}
		}
	}
	return w
}

func (w *WorkspaceState) rememberSidebarWidth(width float32) {
	w.sidebarWidth = width
	w.saveWorkspace()
}

// DetailsVisible is the shared reactive reader for each page's details panel.
func (w *WorkspaceState) DetailsVisible() bool { return w.details.Get() }

// Track records a receipt from Start (or any explicit open) without touching
// focus, the active view, or the cycle anchor. Showing it later won't reorder it.
func (w *WorkspaceState) Track(r Route) {
	r, ok := workspaceRoute(r)
	if !ok || w.find(r) != nil {
		return
	}
	project := workspaceProject(r)
	i := w.groupIndex(project)
	if i < 0 {
		i = len(w.groups)
		w.groups = append(w.groups, openGroup{project: project})
	}
	w.groups[i].items = append(w.groups[i].items, openItem{route: r})
	w.changed.Set(w.changed.Peek() + 1)
	w.saveWorkspace()
}

func (w *WorkspaceState) shown(r Route) {
	if item, ok := workspaceRoute(r); ok {
		w.Track(item)
		w.last = item
	}
}

func (w *WorkspaceState) cursor(r Route, fallback Target) Target {
	if item := w.find(r); item != nil && item.cursor != (Target{}) {
		return item.cursor
	}
	return fallback
}

func (w *WorkspaceState) rememberCursor(r Route, t Target) {
	if item := w.find(r); item != nil && t != (Target{}) && item.cursor != t {
		item.cursor = t
		w.saveWorkspace()
	}
}

func (w *WorkspaceState) groupIndex(project client.ProjectID) int {
	return slices.IndexFunc(w.groups, func(g openGroup) bool { return g.project == project })
}

func (w *WorkspaceState) group(project client.ProjectID) *openGroup {
	if i := w.groupIndex(project); i >= 0 {
		return &w.groups[i]
	}
	return nil
}

func (w *WorkspaceState) find(r Route) *openItem {
	if r, ok := workspaceRoute(r); ok {
		if g := w.group(workspaceProject(r)); g != nil {
			return g.find(r)
		}
	}
	return nil
}

func (g *openGroup) find(r Route) *openItem {
	for i := range g.items {
		if g.items[i].route == r {
			return &g.items[i]
		}
	}
	return nil
}

func workspaceRoute(r Route) (Route, bool) {
	switch r.Kind {
	case RouteConversation:
		return Route{Kind: r.Kind, Conversation: r.Conversation}, r.Conversation.Project != "" && r.Conversation.ID != 0
	case RouteDecision:
		return Route{Kind: r.Kind, Decision: r.Decision}, r.Decision.Project != "" && r.Decision.ID != ""
	case RouteProject:
		return Route{Kind: r.Kind, Project: r.Project}, r.Project != ""
	}
	return Route{}, false
}

func workspaceProject(r Route) client.ProjectID {
	switch r.Kind {
	case RouteConversation:
		return r.Conversation.Project
	case RouteDecision:
		return r.Decision.Project
	default:
		return r.Project
	}
}

// setConversationExpanded records a choice for a branch, not an open item.
// Keep it for the life of the project group: a poll can temporarily lose a
// root, and closing an actual root need not close its descendants.
func (w *WorkspaceState) setConversationExpanded(root client.ConvRef, expanded bool) {
	g := w.group(root.Project)
	if g == nil || root.ID == 0 {
		return
	}
	i := slices.Index(g.expandedRoots, root.ID)
	switch {
	case expanded && i < 0:
		g.expandedRoots = append(g.expandedRoots, root.ID)
	case !expanded && i >= 0:
		g.expandedRoots = slices.Delete(g.expandedRoots, i, i+1)
	default:
		return
	}
	w.changed.Set(w.changed.Peek() + 1)
	w.saveWorkspace()
}

// Older workspaces omit expansion choices, folded, cursor and last label.
type workspaceSnapshot struct {
	SidebarVisible bool            `json:"sidebarVisible"`
	SidebarWidth   float32         `json:"sidebarWidth"`
	DetailsVisible bool            `json:"detailsVisible"`
	Groups         []groupSnapshot `json:"groups"`
}
type groupSnapshot struct {
	Project       client.ProjectID        `json:"project"`
	Items         []itemSnapshot          `json:"items"`
	Folded        bool                    `json:"folded,omitempty"`
	ExpandedRoots []client.ConversationID `json:"expandedRoots,omitempty"`
}
type itemSnapshot struct {
	Kind   string          `json:"kind"`
	ID     json.RawMessage `json:"id,omitempty"`
	Cursor *Target         `json:"cursor,omitempty"`
	Label  string          `json:"label,omitempty"`
}

func (w *WorkspaceState) readWorkspace() (details bool, problem string) {
	if w.server.URL() == "" {
		return false, ""
	}
	raw, err := w.server.Read(local.Workspace)
	if err == nil {
		if raw == nil {
			return false, ""
		}
		if details, ok := w.decodeWorkspace(raw); ok {
			return details, ""
		}
	}
	w.workspaceBad = true
	return false, "Could not read this device’s workspace. The original file was kept."
}

func (w *WorkspaceState) decodeWorkspace(raw []byte) (details, ok bool) {
	state := workspaceSnapshot{SidebarVisible: true, SidebarWidth: sidebarDefault}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&state) != nil {
		return false, false
	}
	var groups []openGroup
	seenProjects := map[client.ProjectID]bool{}
	seenItems := map[Route]bool{}
	for _, g := range state.Groups {
		if g.Project == "" || seenProjects[g.Project] || len(g.Items) == 0 {
			return false, false
		}
		seenProjects[g.Project] = true
		seenRoots := make(map[client.ConversationID]bool, len(g.ExpandedRoots))
		for _, id := range g.ExpandedRoots {
			if id == 0 || seenRoots[id] {
				return false, false
			}
			seenRoots[id] = true
		}
		group := openGroup{project: g.Project, folded: g.Folded, expandedRoots: g.ExpandedRoots}
		for _, item := range g.Items {
			var r Route
			switch item.Kind {
			case "conversation":
				ref := client.ConvRef{Project: g.Project}
				if json.Unmarshal(item.ID, &ref.ID) != nil {
					return false, false
				}
				r = Route{Kind: RouteConversation, Conversation: ref}
			case "decision":
				ref := client.DecisionRef{Project: g.Project}
				if json.Unmarshal(item.ID, &ref.ID) != nil {
					return false, false
				}
				r = Route{Kind: RouteDecision, Decision: ref}
			case "project":
				if len(item.ID) != 0 {
					return false, false
				}
				r = Route{Kind: RouteProject, Project: g.Project}
			default:
				return false, false
			}
			if _, ok := workspaceRoute(r); !ok || seenItems[r] {
				return false, false
			}
			seenItems[r] = true
			label := fullLabel(item.Label)
			if r.Kind != RouteConversation {
				label = shortLabel(label)
			}
			i := openItem{route: r, label: label}
			if item.Cursor != nil {
				i.cursor = *item.Cursor
			}
			group.items = append(group.items, i)
		}
		groups = append(groups, group)
	}
	w.groups, w.sidebarVisible, w.sidebarWidth = groups, state.SidebarVisible, clampSidebarWidth(state.SidebarWidth)
	return state.DetailsVisible, true
}

func (w *WorkspaceState) saveWorkspace() {
	if w.workspaceBad || w.server.URL() == "" {
		return
	}
	s := workspaceSnapshot{SidebarVisible: w.sidebarVisible, SidebarWidth: w.sidebarWidth,
		DetailsVisible: w.details.Peek(), Groups: make([]groupSnapshot, 0, len(w.groups))}
	for _, g := range w.groups {
		group := groupSnapshot{Project: g.project, Folded: g.folded, ExpandedRoots: g.expandedRoots}
		for _, i := range g.items {
			item := itemSnapshot{Label: i.label}
			switch i.route.Kind {
			case RouteConversation:
				item.Kind = "conversation"
				item.ID, _ = json.Marshal(i.route.Conversation.ID)
			case RouteDecision:
				item.Kind = "decision"
				item.ID, _ = json.Marshal(i.route.Decision.ID)
			case RouteProject:
				item.Kind = "project"
			}
			if i.cursor != (Target{}) {
				item.Cursor = &i.cursor
			}
			group.Items = append(group.Items, item)
		}
		s.Groups = append(s.Groups, group)
	}
	w.save(local.Workspace, s)
}

type jumpSnapshot struct {
	Entries []jumpEntry `json:"entries"`
	Next    int         `json:"next"`
}
type jumpEntry struct {
	Route  Route  `json:"route"`
	Target Target `json:"target"`
	Region Region `json:"region,omitempty"`
}

func (w *WorkspaceState) readJumps() jumpHistory {
	if w.server.URL() == "" {
		return jumpHistory{}
	}
	raw, err := w.server.Read(local.Jumps)
	if err == nil && raw == nil {
		return jumpHistory{}
	}
	var s jumpSnapshot
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err == nil && d.Decode(&s) == nil && len(s.Entries) <= jumpLimit && s.Next >= 0 && s.Next <= len(s.Entries) {
		j := jumpHistory{next: s.Next}
		for _, e := range s.Entries {
			if e.Route.Kind <= RouteConnect || e.Route.Kind > RouteChart || e.Region > SidebarRegion {
				w.jumpsBad = true
				break
			}
			j.spots = append(j.spots, spot{e.Route, e.Target, e.Region})
		}
		if !w.jumpsBad {
			return j
		}
	}
	w.jumpsBad = true
	w.problem.Set("Could not read this device’s jumplist. The original file was kept.")
	return jumpHistory{}
}

func (w *WorkspaceState) saveJumps(j jumpHistory) {
	if w.jumpsBad || w.server.URL() == "" {
		return
	}
	s := jumpSnapshot{Next: j.next}
	for _, e := range j.spots {
		s.Entries = append(s.Entries, jumpEntry{e.route, e.target, e.region})
	}
	w.save(local.Jumps, s)
}

func (w *WorkspaceState) save(doc local.Document, value any) {
	data, err := json.Marshal(value)
	if err == nil {
		err = w.server.Write(doc, data)
	}
	if err != nil {
		w.problem.Set("Could not save this device’s " + string(doc) + ".")
	}
}
