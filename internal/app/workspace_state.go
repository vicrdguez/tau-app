package app

import (
	"maps"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
	"tau/internal/workspace"
)

// WorkspaceOptions joins the sidebar to the other production screens. Counts
// is ListPlaces.Counts. FailureHidden uses the same per-device hide rule as
// that projection (a conversation or a project-scoped fault task).
type WorkspaceOptions struct {
	WorkspaceFile local.WorkspaceFile
	JumpsFile     local.JumpsFile
	Client        *client.Client
	ServerURL     string
	Device        string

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

// WorkspaceState binds workspace navigation to the desktop shell, its
// reactive sidebar, and the device documents.
type WorkspaceState struct {
	opts WorkspaceOptions

	sidebarActions []sidebarAction
	sidebarSearch  rowSearch
	sidebarStops   []rowSearchStop
	sidebarOpen    *ui.Memo[*sidebarOpen]
	sidebarPage    *ui.Memo[Target]

	items          workspace.State[Target]
	changed        *ui.Signal[uint64]
	details        *ui.Signal[bool]
	sidebarVisible bool
	sidebarWidth   float32
	workspaceBad   bool
	jumpsBad       bool
	problem        *ui.Signal[string]
}

// InstallWorkspace decorates ShellOptions before Mount. Install the shared
// command table (including find.object) before mounting as usual.
func InstallWorkspace(o *ShellOptions, opts WorkspaceOptions) *WorkspaceState {
	w := &WorkspaceState{opts: opts, sidebarVisible: true, sidebarWidth: sidebarDefault,
		changed: ui.NewSignal(uint64(0))}
	details, problem := w.readWorkspace()
	w.details, w.problem = ui.NewSignal(details), ui.NewSignal(problem)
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
	if opts.Client != nil && o.Global["recover.reconnect"] == nil {
		o.Global["recover.reconnect"] = func(a *App, _ Run) {
			if a.Model.Peek().Link.State != client.Revoked {
				opts.Client.Reconnect()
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
// focus, the active view, or the cycle anchor.
func (w *WorkspaceState) Track(r Route) {
	if w.items.Track(r) {
		w.saveItems()
	}
}

func (w *WorkspaceState) shown(r Route) {
	if w.items.Show(r) {
		w.saveItems()
	}
}

func (w *WorkspaceState) rememberCursor(r Route, t Target) {
	if w.items.RememberCursor(r, t) {
		w.saveWorkspace()
	}
}

func (w *WorkspaceState) saveItems() {
	w.changed.Set(w.changed.Peek() + 1)
	w.saveWorkspace()
}

func (w *WorkspaceState) readWorkspace() (details bool, problem string) {
	if !w.opts.WorkspaceFile.Bound() {
		return false, ""
	}
	raw, err := w.opts.WorkspaceFile.Read()
	if err == nil {
		if raw == nil {
			return false, ""
		}
		if items, prefs, ok := workspace.DecodeState[Target](raw, sidebarDefault); ok {
			w.items, w.sidebarVisible = items, prefs.SidebarVisible
			w.sidebarWidth = clampSidebarWidth(prefs.SidebarWidth)
			return prefs.DetailsVisible, ""
		}
	}
	w.workspaceBad = true
	return false, "Could not read this device’s workspace. The original file was kept."
}

func (w *WorkspaceState) saveWorkspace() {
	if w.workspaceBad || !w.opts.WorkspaceFile.Bound() {
		return
	}
	data, err := w.items.Encode(workspace.Preferences{SidebarVisible: w.sidebarVisible, SidebarWidth: w.sidebarWidth, DetailsVisible: w.details.Peek()})
	if err == nil {
		err = w.opts.WorkspaceFile.Write(data)
	}
	if err != nil {
		w.problem.Set("Could not save this device’s workspace.json.")
	}
}

func (w *WorkspaceState) readJumps() workspace.History[Target] {
	if !w.opts.JumpsFile.Bound() {
		return workspace.History[Target]{}
	}
	raw, err := w.opts.JumpsFile.Read()
	if err == nil {
		if raw == nil {
			return workspace.History[Target]{}
		}
		if j, ok := workspace.DecodeHistory[Target](raw); ok {
			return j
		}
	}
	w.jumpsBad = true
	w.problem.Set("Could not read this device’s jumplist. The original file was kept.")
	return workspace.History[Target]{}
}

func (w *WorkspaceState) saveJumps(j workspace.History[Target]) {
	if w.jumpsBad || !w.opts.JumpsFile.Bound() {
		return
	}
	data, err := j.Encode()
	if err == nil {
		err = w.opts.JumpsFile.Write(data)
	}
	if err != nil {
		w.problem.Set("Could not save this device’s jumps.json.")
	}
}
