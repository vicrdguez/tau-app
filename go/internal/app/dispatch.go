package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/keys"
)

// Run carries design keys (also after a rebind), the resolver's count, and
// the route and target pinned at the first key. Click is never a fresh press.
// For a Builtin, Command is empty and Keys are the physical sequence.
type Run struct {
	keys.Run
	Route  Route
	Target Target
	Repeat bool
	Click  bool
}

type Handler func(*App, Run)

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

// SetKeymap swaps in a newly loaded override batch and drops any old prefix.
func (a *App) SetKeymap(m *keys.Map) {
	a.resetKeys()
	a.catalog.Set(indexEntries(m))
}

func (a *App) Keymap() *keys.Map { return a.catalog.Get().keymap }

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
	rr := a.resolver.Press(a.catalog.Peek().keymap, scope.ctx, scope.mode, key, repeat, a.ctx.Now())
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
		a.dispatch(s, r)
	case keys.Builtin, keys.Unbound:
		if scope == hintScope {
			return true // no tab, scroll, editor, or underlying command
		}
		r.Run = keys.Run{Keys: rr.Keys, Count: rr.Count}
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

func (a *App) dispatch(s *regionState, r Run) {
	if h, why := a.available(s, r); h != nil && why == "" {
		from := a.here()
		entry := a.catalog.Peek().entries[r.Command]
		h(a, r)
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
	r := Run{Run: keys.Run{Command: id}, Route: a.Route(), Target: t, Click: true}
	h, why := a.available(s, r)
	if h == nil || why != "" {
		return false
	}
	if click {
		a.dispatch(s, r)
	}
	return true
}

func (a *App) available(s *regionState, r Run) (Handler, string) {
	if a.hints.Get() != nil && (r.Click || r.Command != "hint.select") {
		return nil, ""
	}
	catalog := a.catalog.Get()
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
	h := s.screen.Run[r.Command]
	if h == nil {
		switch {
		case s.region == FloatRegion:
			if cancelBinding(r) {
				h = func(a *App, _ Run) { a.CloseFloat() }
			}
		default:
			h = a.global[r.Command]
		}
	}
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
