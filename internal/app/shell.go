package app

import (
	"maps"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/workspace"
)

// Screen is a native view plus its command table. Why must be a reactive
// read when used by a Chip, and may veto a pinned target that has gone stale.
// Builtin handles editor/list grammar and unbound input, not app commands.
type Screen struct {
	Ctx        keys.Context
	Mode       keys.Mode // zero means Normal
	View       func(*App, Route)
	Breadcrumb func(*App, Route) // optional custom left-side path
	Header     func(*App, Route) // right side of the stage header
	Run        map[keys.CommandID]Handler
	Why        func(*App, Run) string
	Builtin    func(*App, Run) bool
	Reveal     func(*App, Target, float32) // reserved stage space includes 12 px clearance
	readerFoot func(*App, Route)           // optional stage-reader key cues
}

// Float is a stage-local panel. Its own context must be a root in the keymap.
// Keep names the acted-on stage stop. Keep any state needed on return from
// a nested float in the slot closures, outside the remounted view bodies.
type Float struct {
	Ctx        keys.Context
	Mode       keys.Mode // zero selects the badge for Ctx
	Title      string
	Head       func() // optional richer header, instead of Title
	Body       func()
	Foot       func()
	Run        map[keys.CommandID]Handler
	Why        func(*App, Run) string
	Builtin    func(*App, Run) bool
	Keep       Target
	SolidBadge bool // answer/send-again readback only
}

type Region uint8

const (
	StageRegion Region = iota
	SidebarRegion
	FloatRegion
)

type ShellOptions struct {
	Model          *ui.Store[client.Model] // paired store; only the client writes it
	Keys           *keys.Map
	Pages          Pages
	Initial        Route
	Target         Target // initial cursor; zero uses the route's object
	Sidebar        Screen // sidebar view, cursor commands and builtins
	SidebarVisible bool
	SaveSidebar    func(bool)      // device-local preference, never a Model update
	HiddenStatus   func(*App)      // count tags and server line, only when sidebar is not drawn
	BottomRight    func(*App)      // draft/save state, regardless of sidebar visibility
	Workspace      *WorkspaceState // installed by InstallWorkspace for a paired shell
	Variant        Variant
	ReduceMotion   bool // device preference; platform Reduce Motion also applies
	Global         map[keys.CommandID]Handler
	settings       *commandSettings
	updates        *desktopUpdates
}

type App struct {
	Model *ui.Store[client.Model]
	ctx   *ui.Context

	pages        Pages
	page         *ui.Signal[*regionState]
	sidebar      *regionState
	focusSidebar *ui.Signal[bool]
	showSidebar  *ui.Signal[bool]
	sidebarWidth *ui.Signal[float32]
	sidebarDrag  *ui.Signal[sidebarDrag]
	theme        *ui.Signal[Variant]
	reduceMotion *ui.Signal[bool]
	width        ui.Reader[ui.Size]
	stageWidth   func() float32
	root         ui.Element
	saveSidebar  func(bool)
	jumps        workspace.History[Target]
	hints        *ui.Signal[*hintSession]
	hintStops    map[ui.Element]*hintStop
	workspace    *WorkspaceState
	commands     commandSession
	updates      *desktopUpdates

	modals []*modal
	top    *ui.Signal[*modal]
	panel  *ui.Signal[panelContent] // persists while floatStage animates out
	which  *ui.Signal[bool]

	catalog  *keyCatalog
	global   map[keys.CommandID]Handler
	resolver keys.Resolver
	pin      Target
	pending  *ui.Signal[string]
	cancel   func()
	echo     *ui.Signal[string]
}

type keyScope struct {
	ctx  keys.Context
	mode keys.Mode
}

type regionState struct {
	region         Region
	route          Route
	screen         Screen
	scope          *ui.Signal[keyScope]
	target         *ui.Signal[Target]
	drawn          Target
	host           ui.Element
	inputs         []regionInput
	lastFocus      ui.Element
	readerLinewise func() bool // reads the mounted reader's selection, if any
}

type regionInput struct {
	ui.Element
	linewise func() bool // optional, for ModalField
}

func newRegion(region Region, route Route, screen Screen, target Target) *regionState {
	mode := screen.Mode
	if mode == "" {
		mode = keys.Normal
	}
	return &regionState{
		region: region, route: route, screen: screen, drawn: target,
		scope: ui.NewSignal(keyScope{screen.Ctx, mode}), target: ui.NewSignal(target),
	}
}

// Mount draws the shell in the current native UI scope. Mount one per session;
// disposing the scope tears down its input, pending timer and mounted views.
func Mount(o ShellOptions) *App {
	if s := o.settings; s != nil {
		// MountRoot supplies fallback options after the paired constructor.
		// A profile installed by that constructor owns this session's values.
		o.Variant, o.ReduceMotion = s.prefs.variant, !s.prefs.motion
		if o.Keys == nil {
			o.Keys = defaultEditorKeys()
		}
	}
	if o.Keys == nil || o.Pages.screen(o.Initial.Kind).View == nil {
		panic("app.Mount requires a keymap and an initial page")
	}
	ctx := ui.Current()
	if o.Target == (Target{}) {
		o.Target = defaultTarget(o.Initial)
		if o.Workspace != nil {
			o.Target = o.Workspace.items.Cursor(o.Initial, o.Target)
		}
	}
	o.Sidebar.Ctx, o.Sidebar.Mode = keys.Sidebar, keys.Normal
	width := float32(sidebarDefault)
	if o.Workspace != nil {
		width = o.Workspace.sidebarWidth
	}
	a := &App{
		Model: o.Model, ctx: ctx, pages: o.Pages,
		page:         ui.NewSignal(newRegion(StageRegion, o.Initial, o.Pages.screen(o.Initial.Kind), o.Target)),
		sidebar:      newRegion(SidebarRegion, Route{}, o.Sidebar, Target{}),
		focusSidebar: ui.NewSignal(false), showSidebar: ui.NewSignal(o.SidebarVisible),
		sidebarWidth: ui.NewSignal(width), sidebarDrag: ui.NewSignal(sidebarDrag{}),
		theme: ui.NewSignal(o.Variant), reduceMotion: ui.NewSignal(o.ReduceMotion),
		width: ctx.Size(), saveSidebar: o.SaveSidebar,
		top: ui.NewSignal[*modal](nil), panel: ui.NewSignal(panelContent{}), which: ui.NewSignal(false),
		catalog: indexEntries(o.Keys),
		pending: ui.NewSignal(""), echo: ui.NewSignal(""),
		commands: newCommandSession(o.settings), updates: o.updates,
		hints: ui.NewSignal[*hintSession](nil), hintStops: make(map[ui.Element]*hintStop),
	}
	a.global = a.shellHandlers()
	maps.Copy(a.global, o.Global)
	a.workspace = o.Workspace
	if a.workspace != nil {
		a.jumps = a.workspace.readJumps()
		a.workspace.shown(o.Initial)
		a.workspace.mountSidebar(a)
		a.workspace.keepLabels(a)
	}
	ctx.SetTheme(o.Variant.UITheme())
	a.frame(o)
	a.commands.reportSettings(a)
	ui.OnCleanup(a.stopWhichTimer)
	return a
}

func (a *App) region(r Region) *regionState {
	switch r {
	case SidebarRegion:
		return a.sidebar
	case FloatRegion:
		if m := a.top.Get(); m != nil {
			return m.region
		}
		return nil
	default:
		return a.page.Get()
	}
}

func (a *App) active() *regionState {
	if m := a.top.Get(); m != nil {
		return m.region
	}
	if a.focusSidebar.Get() {
		return a.sidebar
	}
	return a.page.Get()
}

// Focus reports who owns keys, not the native tab stop or shown route.
func (a *App) Focus() Region { return a.active().region }

// CursorActive controls the coral cursor. Peek borrows its opener's
// selection without giving that region command authority.
func (a *App) CursorActive(r Region) bool {
	if m := a.top.Get(); m != nil && m.view.Ctx == keys.Peek {
		if a.focusSidebar.Get() {
			return r == SidebarRegion
		}
		return r == StageRegion
	}
	return a.Focus() == r
}

func (a *App) FocusStage() {
	if a.top.Peek() == nil && a.focusSidebar.Peek() {
		a.resetKeys()
		a.focusSidebar.Set(false)
	}
}

func (a *App) FocusSidebar() {
	if a.top.Peek() == nil && a.sidebar.screen.View != nil && a.Route().Kind != RouteConnect && !a.focusSidebar.Peek() {
		a.resetKeys()
		a.focusSidebar.Set(true)
		if a.workspace != nil {
			a.sidebar.target.Set(a.workspace.sidebarPage.Get())
		} else {
			a.sidebar.target.Set(defaultTarget(a.Route()))
		}
	}
}

// SetScope is called when a region enters a different editor/reader mode.
// The change abandons pending keys even if both modes have the same prefix.
func (a *App) SetScope(r Region, ctx keys.Context, mode keys.Mode) {
	s := a.region(r)
	if r == FloatRegion {
		floatMode(ctx) // validate the context stays isolated from global
	}
	if s != nil {
		if a.active() == s {
			a.resetKeys()
		}
		s.scope.Set(keyScope{ctx, mode})
	}
}

func (a *App) Target(r Region) Target {
	if s := a.region(r); s != nil {
		return s.target.Get()
	}
	return Target{}
}

func (a *App) SetTarget(r Region, t Target) {
	if s := a.region(r); s != nil {
		s.target.Set(t)
		if r == StageRegion && a.workspace != nil {
			a.workspace.rememberCursor(s.route, t)
		}
	}
}

func (a *App) Say(message string) {
	if message != "" {
		a.commands.messages.add(message)
	}
	a.echo.Set(message)
}

// StageWidth is the page's width, excluding a docked (not overlay) sidebar.
func (a *App) StageWidth() float32 { return a.stageWidth() }

func (a *App) SetVariant(v Variant) {
	a.theme.Set(v)
	a.ctx.SetTheme(v.UITheme())
}

func (a *App) SetReduceMotion(on bool) { a.reduceMotion.Set(on) }

func (a *App) motion() bool { return MotionEnabled(!a.reduceMotion.Get(), a.ctx.Preferences()) }

func (a *App) Color(token string) style.Color { return a.theme.Get().Color(token) }

// Keep the command target synchronized with frames, not with arbitrary model
// changes between an event and its presentation. This loop wakes once per
// changed target, not on every idle frame.
func (s *regionState) trackTarget() {
	frame := ui.OnFrame(func(ui.Frame) bool {
		s.drawn = s.target.Peek()
		return false
	})
	ui.Watch(s.target.Get, func(_, _ Target) { frame.Start() })
}

func (s *regionState) focus() {
	// The old region can still be disabled in this reactive update. Restore
	// native focus once the focus-dependent styles have caught up to it.
	target := s.host
	if s.lastFocus.Valid() {
		target = s.lastFocus
	} else if len(s.inputs) != 0 {
		target = s.inputs[0].Element
	}
	target.AutoFocus(ui.FocusOptions{PreventScroll: true})
}

// preferFocus records an explicit landing, including the region host for
// readers and checklists that should not fall back to the first input.
func (s *regionState) preferFocus(el ui.Element) { s.lastFocus = el }

func (s *regionState) preferHostAfterBlur(el ui.Element) {
	if s.lastFocus == el {
		s.preferFocus(s.host)
	}
}

func (s *regionState) trackInput(input regionInput) {
	s.inputs = append(s.inputs, input)
	el := input.Element
	ui.Watch(el.Focused, func(focused, _ bool) {
		if focused {
			s.preferFocus(el)
		}
	})
	ui.OnCleanup(func() {
		s.inputs = slices.DeleteFunc(s.inputs, func(x regionInput) bool { return x.Element == el })
		if s.lastFocus == el {
			s.preferFocus(ui.Element{})
		}
	})
}

func (a *App) restoreFieldFocus(s *regionState, el ui.Element) {
	ui.Watch(a.active, func(active, previous *regionState) {
		if active == s && previous != nil && previous != s && s.lastFocus == el {
			// The region can still be inert in the shell's focus watcher.
			// Retry after the Disabled binding settles, if it still owns focus.
			a.ctx.Post(func() {
				if el.Valid() && s.lastFocus == el && a.active() == s && !el.Focused() {
					el.Focus(ui.FocusOptions{PreventScroll: true})
				}
			})
		}
	})
}

// FocusInput gives the shell first refusal on an editable native element's
// key events, leaving text and IME to the widget. The first registered input
// is the default focus; returning to a region restores its last input.
func (a *App) FocusInput(r Region, el ui.Element) {
	s := ui.Untrack(func() *regionState { return a.region(r) })
	if s == nil {
		return
	}
	el.OnKey(func(e ui.KeyEvent) bool {
		if a.active() != s {
			return true
		}
		return a.onKey(e)
	})
	s.trackInput(regionInput{Element: el})
	if ui.Untrack(a.active) == s && len(s.inputs) == 1 {
		el.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
}

type modal struct {
	view   Float
	region *regionState
}

func (a *App) Float(f Float) {
	if f.Body == nil {
		panic("app.Float requires a body")
	}
	mode := floatMode(f.Ctx)
	if f.Mode != "" {
		mode = f.Mode
	}
	s := Screen{Ctx: f.Ctx, Mode: mode, Run: f.Run, Why: f.Why, Builtin: f.Builtin}
	a.resetKeys()
	p := a.page.Peek()
	m := &modal{view: f, region: newRegion(FloatRegion, p.route, s, f.Keep)}
	a.modals = append(a.modals, m)
	a.showModal(m)
}

func (a *App) CloseFloat() {
	if n := len(a.modals); n > 0 {
		a.resetKeys()
		a.modals = slices.Delete(a.modals, n-1, n)
		if n > 1 {
			a.showModal(a.modals[n-2])
		} else {
			a.top.Set(nil)
		}
	}
}

func (a *App) showModal(m *modal) {
	a.panel.Set(panelContent{modal: m, page: a.page.Peek(), keep: m.view.Keep})
	a.top.Set(m)
}

func (a *App) dismissFloats() {
	a.modals = nil
	a.top.Set(nil)
}

func floatMode(ctx keys.Context) keys.Mode {
	switch ctx {
	case keys.Readback, keys.Confirm, keys.Reply:
		return keys.ReadbackMode
	case keys.Peek:
		return keys.PeekMode
	case keys.Server:
		return keys.ServerMode
	case keys.Outbox:
		return keys.OutboxMode
	case keys.Picker, keys.Bind, keys.Settings:
		return keys.CommandMode
	default:
		panic("app.Float requires a root float context")
	}
}
