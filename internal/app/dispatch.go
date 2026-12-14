package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"tau/internal/keys"
	"tau/internal/metrics"
)

// Run is the handler's view of a command, not a dispatch entry point.
// Keys may describe a click's advertised binding; Click is never a fresh
// press. For a Builtin, Command is empty and Keys are the physical sequence.
type Run struct {
	keys.Run
	Route  Route
	Target Target
	Repeat bool
	Click  bool
}

type Handler func(*App, Run)

// Only the source adapters here bind a Run to the region that will handle it.
// In particular an advertised binding is not evidence of a physical key.
type commandCall struct {
	owner *regionState
	run   Run
}

func clickCommand(owner *regionState, route Route, target Target, id keys.CommandID, design []keys.Key) commandCall {
	return commandCall{owner, Run{Run: keys.Run{Command: id, Keys: design}, Route: route, Target: target, Click: true}}
}

type keyCatalog struct {
	keymap  *keys.Map
	entries map[keys.CommandID]keys.Entry
}

func indexEntries(m *keys.Map) *keyCatalog {
	entries := make(map[keys.CommandID]keys.Entry)
	for _, entry := range m.Entries() {
		entries[entry.ID] = entry
	}
	return &keyCatalog{m, entries}
}

func (a *App) Keymap() *keys.Map { return a.catalog.keymap }

func (a *App) rootKey(ev ui.KeyEvent) bool {
	for _, el := range a.active().inputs {
		if el.Focused() {
			return false // this key already went through FocusInput
		}
	}
	return a.onKey(ev)
}

func (a *App) onKey(ev ui.KeyEvent) bool {
	key, ok := nativeKey(ev)
	if !ok {
		return a.active().scope.Peek() == hintScope
	}
	if a.active().scope.Peek().ctx == keys.Conversation {
		// mygo owns precise selection, including extensions of an existing
		// mouse selection. These chords are not reader commands.
		if ev.Mods == ui.Cmd && ev.Key == ui.KeyC {
			return false
		}
		if ev.Mods&ui.Shift != 0 {
			switch ev.Key {
			case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd:
				return false
			}
		}
	}
	return a.pressKey(key, ev.Repeat)
}

func (a *App) pressKey(key keys.Key, repeat bool) bool {
	s := a.active()
	scope := s.scope.Peek()
	r := Run{Route: a.page.Peek().route, Repeat: repeat}
	if a.pending.Peek() == "" {
		a.Say("")
		// Unbound single keys do not set Started. They still name this stop.
		a.pin = s.drawn
	}
	// A native text input's Insert adapter owns typed jk, including its
	// timeout and IME distinctions. Don't turn j into a resolver prefix.
	if scope.mode == keys.Insert && (key == "j" || key == "k") {
		return false
	}
	rr := a.resolver.Press(a.catalog.keymap, scope.ctx, scope.mode, key, repeat, a.ctx.Now())
	if rr.Started {
		a.pin = s.drawn
	}
	r.Target = a.pin
	a.pending.Set(a.resolver.Shown())
	a.refreshWhich(s)
	if rr.Kind != keys.Pending {
		a.pin = Target{}
	}
	switch rr.Kind {
	case keys.Command, keys.Blocked:
		r.Run = rr.Run
		commandCall{s, r}.dispatch(a)
	case keys.Builtin, keys.Unbound:
		if scope == hintScope {
			return true // no tab, scroll, editor, or underlying command
		}
		r.Run = keys.Run{Keys: rr.Keys, Count: rr.Count}
		// Decision history uses only an unbound, standalone physical arrow
		// in Normal; never reinterpret a failed sequence or another mode.
		if scope.ctx == keys.Decision && (key == "<Left>" || key == "<Right>") &&
			(scope.mode != keys.Normal || rr.Kind != keys.Unbound || len(rr.Keys) != 1 || rr.Count != 0) {
			return scope.mode != keys.Insert
		}
		if s.region == FloatRegion && scope.mode == keys.Normal && (key == "q" || key == "<Esc>") && len(rr.Keys) == 1 {
			a.CloseFloat()
			return true
		}
		if s.screen.Builtin != nil {
			from := a.here()
			taken := s.screen.Builtin(a, r)
			if taken && s.region == StageRegion && scope.mode == keys.Normal && isJumpBuiltin(r.Keys) {
				a.left(from)
			}
			if taken {
				return true
			}
		}
		// Never replay the last key of a failed sequence as standalone input.
		if len(rr.Keys) > 1 || rr.Count > 0 {
			return true
		}
		return scope.mode != keys.Insert && scope.mode != keys.CommandMode && key != "<Tab>" && key != "<S-Tab>"
	}
	return true
}

func isJumpBuiltin(seq []keys.Key) bool {
	return slices.Equal(seq, []keys.Key{"g", "g"}) || slices.Equal(seq, []keys.Key{"G"})
}

func (c commandCall) dispatch(a *App) {
	if h, why := c.available(a); h != nil && why == "" {
		from := a.here()
		entry := a.catalog.entries[c.run.Command]
		h(a, c.run)
		if entry.Jump {
			a.left(from)
		}
	} else if why != "" {
		a.Say(why)
	}
}

// workspaceCommand connects a native workspace control to its key handler.
// Unlike a chip, a count or status button is not advertising a key binding.
func (a *App) workspaceCommand(id keys.CommandID, click bool) bool {
	s := a.active()
	if s.region == FloatRegion || a.pending.Get() != "" {
		return false
	}
	t := s.target.Get()
	if click {
		t = s.drawn
	}
	c := clickCommand(s, a.Route(), t, id, nil)
	h, why := c.available(a)
	if h == nil || why != "" {
		return false
	}
	if click {
		c.dispatch(a)
	}
	return true
}

func (c commandCall) available(a *App) (Handler, string) {
	s, r := c.owner, c.run
	if a.hints.Get() != nil && (r.Click || r.Command != "hint.select") {
		return nil, ""
	}
	catalog := a.catalog
	entry := catalog.entries[r.Command]
	if !catalog.keymap.Applies(r.Command, s.scope.Get().ctx) {
		switch r.Command {
		case "auth.answer", "auth.again":
			return nil, "open a decision first"
		default:
			return nil, "not in this view"
		}
	}
	if (r.Command == "sidebar.focus" || r.Command == "toggle.sidebar") && (r.Route.Kind == RouteConnect || a.sidebar.screen.View == nil) {
		return nil, "not available here"
	}
	if r.Repeat && !entry.Repeatable || r.Click && keyboardOnly(r) {
		return nil, ""
	}
	h := a.commandHandler(s, r)
	if h == nil {
		return nil, "not available here"
	}
	if s.screen.Why != nil {
		return h, s.screen.Why(a, r)
	}
	return h, ""
}

func keyboardOnly(r Run) bool {
	return r.Command == "readback.confirm" || r.Command == "confirm.keys" && slices.Equal(r.Keys, []keys.Key{"y"})
}

func (a *App) commandHandler(s *regionState, r Run) Handler {
	if h := s.screen.Run[r.Command]; h != nil {
		return h
	}
	if s.region != FloatRegion {
		return a.global[r.Command]
	}
	if cancelBinding(r) {
		return func(a *App, _ Run) { a.CloseFloat() }
	}
	return nil
}

// The root modal contexts name their exit in the keymap. A float's table
// can handle its own transitions first (e.g. Bind's first Escape).
func cancelBinding(r Run) bool {
	if len(r.Keys) != 1 {
		return false
	}
	switch r.Command {
	case "readback.cancel":
		return true
	case "picker.keys", "settings.keys", "bind.keys":
		return r.Keys[0] == "<Esc>" || r.Keys[0] == "<C-c>"
	case "confirm.keys", "reply.keys", "outbox.keys", "server.keys", "peek.keys":
		return r.Keys[0] == "<Esc>" || r.Keys[0] == "q" || (r.Keys[0] == "n" && r.Command == "confirm.keys") || (r.Keys[0] == "K" && r.Command == "peek.keys")
	}
	return false
}

// fieldCommandKeys samples before the native field handles input. Its resolver
// can keep a prefix while the drawn cursor changes, independently of root keys.
type fieldCommandKeys struct {
	owner  *regionState
	target Target
	repeat bool
}

func (f *fieldCommandKeys) sample(field *ModalField, ev editor.InputEvent) {
	if field.resolver.Shown() == "" {
		f.target = f.owner.drawn
	}
	f.repeat = ev.Repeat || ev.Kind == editor.InputText && field.mount.key.Repeat
}

func (f *fieldCommandKeys) resolved(a *App, run keys.Run) {
	if a.active() == f.owner {
		commandCall{f.owner, Run{Run: run, Route: a.Route(), Target: f.target, Repeat: f.repeat}}.dispatch(a)
	}
}

func (f *fieldCommandKeys) commit(a *App, id keys.CommandID) {
	f.resolved(a, keys.Run{Command: id, Keys: []keys.Key{"<CR>"}})
}

type commandOrigin struct {
	owner  *regionState
	scope  keyScope
	route  Route
	target Target
}

func (a *App) commandOpener(r Run) commandOrigin {
	owner := a.active()
	return commandOrigin{owner: owner, scope: owner.scope.Peek(), route: r.Route, target: r.Target}
}

func (o commandOrigin) reason(a *App, id keys.CommandID) string {
	e := a.catalog.entries[id]
	if o.scope != o.owner.scope.Get() || o.route != a.Route() ||
		o.owner != a.region(o.owner.region) {
		return "the opening view changed"
	}
	if !a.Keymap().Applies(id, o.scope.ctx) {
		return commandContextReason(e.Contexts)
	}
	if e.Tier == keys.Decide && o.scope.mode != keys.Normal {
		return "return to Normal in the decision first"
	}
	h, why := o.selection(id).available(a)
	if why != "" {
		return why
	}
	if h == nil {
		return "not available here"
	}
	return ""
}

func (o commandOrigin) selection(id keys.CommandID) commandCall {
	// Not a physical press. In particular, a catalogue invocation never
	// carries the design 'y' of any binding. It may only open a readback.
	return clickCommand(o.owner, o.route, o.target, id, nil)
}

func (o commandOrigin) choose(a *App, id keys.CommandID, accept func()) string {
	if why := o.reason(a, id); why != "" {
		return why
	}
	accept()
	a.CloseFloat()
	if a.active() == o.owner {
		o.selection(id).dispatch(a)
	}
	return ""
}

// Chips paint against the live cursor and recheck the drawn stop at click
// time. The preflight describes the key; only actual dispatch is a click.
func (a *App) chipCommand(id keys.CommandID, o ChipOptions) (read func() chipState, click func()) {
	var design []keys.Key
	if o.Design != "" {
		var err error
		design, err = keys.Parse(o.Design)
		if err != nil {
			panic(err)
		}
	}
	owner := ui.Untrack(func() *regionState {
		if o.Region == FloatRegion {
			// A leaving panel still paints, but will no longer own the keys.
			if m := a.panel.Peek().modal; m != nil {
				return m.region
			}
		}
		return a.region(o.Region)
	})
	resolve := func(drawn bool) (commandCall, chipState) {
		catalog := a.catalog
		e := catalog.entries[id]
		c := chipState{label: e.Desc}
		if o.Label != "" {
			c.label = o.Label
		}
		if owner == nil {
			return commandCall{}, c
		}
		s, active := owner, a.active()
		// Sidebar actions advertise global keys even while the stage owns
		// them. They never advertise another region's local keys.
		if s.region == SidebarRegion && active.region == StageRegion && slices.Contains(e.Contexts, keys.Global) {
			s = active
		}
		scope := s.scope.Get()
		if o.Region == SidebarRegion && id == "open.assistant" && scope.mode == keys.Insert {
			// The native entry is clickable while an editor has focus. Its
			// advertised shortcut still belongs to Normal, not Insert.
			scope.mode = keys.Normal
		}
		activeBindings := catalog.keymap.ActiveBindings(scope.ctx, scope.mode)
		binding, live := chipBinding(e, activeBindings, scope, design)
		target := s.target.Get()
		if drawn {
			target = s.drawn
		}
		r := Run{Run: keys.Run{Command: id, Keys: binding.Design}, Route: a.page.Get().route, Target: target}
		call := commandCall{s, r}
		h, why := call.available(a)
		c.key, c.spoken, c.why = keys.Display(binding.Sequence), keys.Spoken(binding.Sequence), why
		c.off = h != nil && why != ""
		c.onlyKey = keyboardOnly(r)
		c.lit = s == active && live && a.pending.Get() == "" && h != nil && why == ""
		c.solid = id == "auth.answer" && c.lit && scope.mode == keys.Normal
		return call, c
	}
	read = func() chipState {
		_, state := resolve(false)
		return state
	}
	click = func() {
		call, state := resolve(true)
		if state.lit && !state.onlyKey {
			call.run.Click = true
			call.dispatch(a)
		}
	}
	return read, click
}

func chipBinding(e keys.Entry, active []keys.Binding, scope keyScope, design []keys.Key) (keys.Binding, bool) {
	matches := func(b keys.Binding) bool {
		return b.Command == e.ID && (len(design) == 0 || slices.Equal(b.Design, design))
	}
	for _, b := range active {
		if matches(b) {
			return b, true
		}
	}
	for _, b := range e.Bindings {
		if b.Mode == scope.mode && matches(b) {
			return b, false
		}
	}
	for _, b := range e.Bindings {
		if matches(b) {
			return b, false
		}
	}
	return keys.Binding{}, false
}

type startCommandFace struct {
	key, description string
	disabled         bool
}

// Start previews the click itself, on the mounted page's drawn target. The
// native button checks disabled immediately before invoking the click.
func (a *App) startCommand(id keys.CommandID) (read func() startCommandFace, click func()) {
	owner := a.page.Peek()
	resolve := func() (commandCall, keys.Binding, bool) {
		scope, catalog := owner.scope.Get(), a.catalog
		b, live := chipBinding(catalog.entries[id], catalog.keymap.ActiveBindings(scope.ctx, scope.mode), scope, nil)
		return clickCommand(owner, owner.route, owner.drawn, id, b.Design), b, live
	}
	read = func() startCommandFace {
		c, b, live := resolve()
		h, why := c.available(a)
		off := !live || h == nil || why != "" || a.active() != owner || a.pending.Get() != ""
		if why == "" {
			why = keys.Spoken(b.Sequence)
		}
		return startCommandFace{key: keys.Display(b.Sequence), description: why, disabled: off}
	}
	click = func() {
		c, _, _ := resolve()
		c.dispatch(a)
	}
	return read, click
}

func (a *App) whichReason(p panelContent, e keys.WhichEntry) string {
	if e.Group {
		return ""
	}
	seq := append(append([]keys.Key(nil), p.which.Prefix...), e.Key)
	scope := p.owner.scope.Get()
	for _, b := range a.Keymap().ActiveBindings(scope.ctx, scope.mode) {
		if b.Command == e.Command && slices.Equal(b.Sequence, seq) {
			seq = b.Design
			break
		}
	}
	c := commandCall{p.owner, Run{Run: keys.Run{Command: e.Command, Keys: seq}, Route: p.page.route, Target: p.keep}}
	_, why := c.available(a)
	return why
}

// A sidebar pointer names its own row, even when the stage owns the keys.
func (a *App) clickSidebarRow(id keys.CommandID, t Target) {
	clickCommand(a.sidebar, a.Route(), t, id, nil).dispatch(a)
}

// Enter/l (or an explicit row click) opened a sidebar stop. Its action
// receives the same target and provenance, but not the list-motion keys.
func (a *App) activateSidebarAction(r Run, id keys.CommandID) {
	r.Command, r.Keys = id, nil
	commandCall{a.sidebar, r}.dispatch(a)
}

// A pin row names itself, not the previous cursor. The screen checks
// whether that row is still visible and selects it before dispatch.
func (a *App) metricClick(owner *regionState, selectPin func(metrics.Key) bool) func(keys.CommandID, metrics.Key) {
	return func(id keys.CommandID, pin metrics.Key) {
		if a.active() != owner || a.pending.Peek() != "" {
			return
		}
		t := owner.drawn
		if pin != "" {
			if !selectPin(pin) {
				return
			}
			t = metricPinTarget(pin)
		}
		clickCommand(owner, owner.route, t, id, nil).dispatch(a)
	}
}

func (a *App) openMetricPeekPin() {
	a.CloseFloat()
	// Peek can move the board selection. Enter opens that live pin rather
	// than the float's drawn opener; it does not replay the float's keys.
	owner := a.page.Peek()
	commandCall{owner, Run{Run: keys.Run{Command: "list.open"}, Route: owner.route, Target: owner.target.Peek()}}.dispatch(a)
}

func (a *App) activateChartFact(r Run) bool {
	// A hint only selects the fact; a separate Enter invokes its command.
	id := r.Target.Fact.command()
	if len(r.Keys) != 1 || r.Keys[0] != "<CR>" || a.active().scope.Peek().mode != keys.Normal || id == "" {
		return false
	}
	r.Command = id
	commandCall{a.page.Peek(), r}.dispatch(a)
	return true
}

// Start's screen override decorates the shared Peek handler with caret
// restoration. It has already passed dispatch and must not reenter itself.
func (a *App) runGlobalPeek(r Run) bool {
	if h := a.global["peek"]; h != nil {
		h(a, r)
		return true
	}
	a.Say("No item to peek")
	return false
}

func (a *App) resetKeys() {
	a.stopHints()
	a.resolver.Reset()
	a.pending.Set("")
	a.pin = Target{}
	a.which.Set(false)
	a.stopWhichTimer()
}

func nativeKey(e ui.KeyEvent) (keys.Key, bool) {
	var base string
	var shifted rune
	switch k := e.Key; {
	case k >= ui.KeyA && k <= ui.KeyZ:
		base, shifted = string(rune('a'+k-ui.KeyA)), rune('A'+k-ui.KeyA)
	case k >= ui.Key0 && k <= ui.Key9:
		base, shifted = string(rune('0'+k-ui.Key0)), rune(")!@#$%^&*("[k-ui.Key0])
	default:
		if p, ok := punctKeys[e.Key]; ok {
			base, shifted = string(p[0]), rune(p[1])
		} else {
			base = namedKeys[e.Key]
		}
	}
	if base == "" {
		return "", false
	}
	if e.Mods == ui.Shift && shifted != 0 {
		return keys.Key(shifted), true
	}
	if e.Mods == 0 && base == "Space" {
		return " ", true
	}
	if e.Mods == 0 && shifted != 0 {
		return keys.Key(base), true
	}
	var b strings.Builder
	b.WriteByte('<')
	for _, mod := range [...]struct {
		flag ui.Modifiers
		name string
	}{{ui.Ctrl, "C-"}, {ui.Alt, "M-"}, {ui.Cmd, "D-"}, {ui.Shift, "S-"}} {
		if e.Mods&mod.flag != 0 {
			b.WriteString(mod.name)
		}
	}
	b.WriteString(base)
	b.WriteByte('>')
	return keys.Key(b.String()), true
}

var namedKeys = map[ui.Key]string{
	ui.KeySpace: "Space", ui.KeyEnter: "CR", ui.KeyEscape: "Esc", ui.KeyTab: "Tab",
	ui.KeyBackspace: "BS", ui.KeyDelete: "Del", ui.KeyHome: "Home", ui.KeyEnd: "End",
	ui.KeyUp: "Up", ui.KeyDown: "Down", ui.KeyLeft: "Left", ui.KeyRight: "Right",
	ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown",
}

var punctKeys = map[ui.Key]string{
	ui.KeyMinus: "-_", ui.KeyEqual: "=+", ui.KeyComma: ",<", ui.KeyPeriod: ".>",
	ui.KeySlash: "/?", ui.KeySemicolon: ";:", ui.KeyQuote: "'\"", ui.KeyBracketLeft: "[{",
	ui.KeyBracketRight: "]}", ui.KeyBackslash: "\\|", ui.KeyBackquote: "`~",
}
