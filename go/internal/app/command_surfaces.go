package app

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/keys"
	"tau/go/internal/local"
)

// InstallCommands installs just the shared surfaces. Screen-specific commands
// still come from the actual Screen.Run or ShellOptions.Global handlers.
func InstallCommands(o *ShellOptions, profile local.Profile) {
	s := loadCommandSettings(profile)
	o.settings = &s
	o.Global = maps.Clone(o.Global)
	if o.Global == nil {
		o.Global = make(map[keys.CommandID]Handler)
	}
	o.Global["palette"] = func(a *App, r Run) { a.commands.open(a, r, false) }
	o.Global["cmdline.open"] = func(a *App, r Run) { a.commands.open(a, r, true) }
	o.Global["find.object"] = (*App).openFind
	o.Global["help.keys"] = (*App).openKeyHelp
	o.Global["help.settings"] = (*App).openSettings
	o.Global["help.theme"] = (*App).cycleTheme
	o.Global["open.messages"] = (*App).openMessages
	o.Global["open.jumps"] = (*App).openJumps

	// This keyless ex command documents the grammar of the mounted reader.
	// It is not the handler for a motion or annotation itself.
	for _, screen := range []*Screen{&o.Pages.Conversation, &o.Pages.Decision, &o.Pages.Project} {
		if screen.View == nil || screen.Ctx == keys.Project && screen.Run["yank.clipboard"] == nil {
			continue
		}
		screen.Run = maps.Clone(screen.Run)
		if screen.Run == nil {
			screen.Run = make(map[keys.CommandID]Handler)
		}
		screen.Run["textobject.tau"] = (*App).openTextObjectHelp
	}
}

type commandSession struct {
	settings *commandSettings
	width    *ui.Signal[int]
	history  []string // validated ex names only; never user text or arguments
	messages messageHistory
}

func newCommandSession(s *commandSettings) commandSession {
	w := readingWidths.Measure
	if s != nil {
		w = s.prefs.width
	}
	return commandSession{settings: s, width: ui.NewSignal(w)}
}

// ReadingWidth is the session's live prose measure, in pixels.
func (a *App) ReadingWidth() float32 { return float32(a.commands.width.Get()) }

type commandOrigin struct {
	owner *regionState
	scope keyScope
	run   Run
}

func (o commandOrigin) reason(a *App, id keys.CommandID) string {
	e := a.catalog.Get().entries[id]
	if o.scope != o.owner.scope.Get() || o.run.Route != a.Route() ||
		o.owner != a.region(o.owner.region) {
		return "the opening view changed"
	}
	if !a.Keymap().Applies(id, o.scope.ctx) {
		return commandContextReason(e.Contexts)
	}
	if e.Tier == keys.Decide && o.scope.mode != keys.Normal {
		return "return to Normal in the decision first"
	}
	r := o.invocation(id)
	h, why := a.available(o.owner, r)
	if why != "" {
		return why
	}
	if h == nil {
		return "not available here"
	}
	return ""
}

func (o commandOrigin) invocation(id keys.CommandID) Run {
	// Not a physical press. In particular, a catalogue invocation never
	// carries the design 'y' of any binding. It may only open a readback.
	return Run{Run: keys.Run{Command: id}, Route: o.run.Route, Target: o.run.Target, Click: true}
}

func (s *commandSession) open(a *App, r Run, line bool) {
	owner := a.active()
	o := commandOrigin{owner, owner.scope.Peek(), r}
	title, label, place := "Commands", "Filter commands", "type to filter"
	if line {
		title, label, place = "Command line", "Command line", "type a command"
	}
	status := ui.NewSignal("")
	rows := func(query string) []PickerRow {
		var out []PickerRow
		for _, e := range a.Keymap().EntriesFor(o.scope.ctx) {
			if e.Ex == "" || strings.HasPrefix(e.Ex, "-") {
				continue
			}
			row := PickerRow{ID: string(e.ID), Label: e.Desc, Detail: ":" + e.Ex, Keys: commandBindings(a.Keymap(), e, o.scope)}
			if line {
				fields := strings.Fields(query)
				if len(fields) > 0 && !strings.HasPrefix(e.Ex, fields[0]) {
					continue
				}
			} else if !row.Matches(query) {
				continue
			}
			row.Why = o.reason(a, e.ID)
			out = append(out, row)
		}
		return out
	}
	var historyAt int
	var draft string
	recall := func(p *picker, k keys.Key) bool {
		if k != "<Up>" && k != "<Down>" {
			return false
		}
		if historyAt == len(s.history) {
			draft = p.query.Peek()
		}
		by := -1
		if k == "<Down>" {
			by = 1
		}
		historyAt = max(0, min(len(s.history), historyAt+by))
		if historyAt == len(s.history) {
			p.changeQuery(draft)
		} else {
			p.changeQuery(s.history[historyAt])
		}
		return true
	}
	controls := pickerControls{verb: "run", status: status.Get}
	if line {
		historyAt = len(s.history)
		controls.prefix = ":"
		controls.handle = func(p *picker, k keys.Key, repeat bool) bool {
			switch k {
			case "<Up>", "<Down>":
				return recall(p, k)
			case "<Tab>":
				if !repeat {
					rows := p.visible()
					if i := p.current(rows); i >= 0 {
						p.changeQuery(strings.TrimPrefix(rows[i].Detail, ":"))
						status.Set("")
					}
				}
				return true
			}
			return false
		}
	}
	controls.choose = func(p *picker, row PickerRow, click bool) {
		id := keys.CommandID(row.ID)
		if line && !click {
			words := strings.Fields(p.query.Peek())
			switch len(words) {
			case 0:
				return
			case 1:
				id = ""
				for _, e := range a.Keymap().EntriesFor(o.scope.ctx) {
					if !strings.HasPrefix(e.Ex, "-") && e.Ex == words[0] {
						id = e.ID
						break
					}
				}
				if id == "" {
					status.Set("not a command · Tab completes")
					return
				}
			default:
				status.Set("commands do not take arguments")
				return
			}
		}
		if id == "" {
			return
		}
		if why := o.reason(a, id); why != "" {
			status.Set(why)
			return
		}
		if line {
			s.remember(a.catalog.Peek().entries[id].Ex)
		}
		a.CloseFloat()
		if a.active() == o.owner {
			a.dispatch(o.owner, o.invocation(id))
		}
	}
	a.openPicker(PickerOptions{Title: title, Label: label, Placeholder: place, Noun: "command", Keep: r.Target, Rows: rows}, controls)
}

func (s *commandSession) remember(ex string) {
	if len(s.history) > 0 && s.history[len(s.history)-1] == ex {
		return
	}
	s.history = append(s.history, ex)
	if len(s.history) > 100 {
		s.history = s.history[1:]
	}
}

func commandBindings(m *keys.Map, e keys.Entry, scope keyScope) []keys.Binding {
	var out []keys.Binding
	add := func(b keys.Binding) {
		if !slices.ContainsFunc(out, func(old keys.Binding) bool { return slices.Equal(old.Sequence, b.Sequence) }) {
			out = append(out, b)
		}
	}
	for _, b := range m.ActiveBindings(scope.ctx, scope.mode) {
		if b.Command == e.ID {
			add(b)
		}
	}
	if len(out) == 0 {
		for _, b := range e.Bindings {
			add(b)
		}
	}
	return out
}
