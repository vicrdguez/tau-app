package app

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"tau/internal/edit"
	"tau/internal/keys"
)

// FieldView mounts an existing ModalField in a screen or float. Use this
// instead of View + FocusInput: the field owns IME, Vim and key resolution;
// resolved commands go through the shell's Run/Why tables. This replaces
// OnCommand while mounted. If OnCommit is nil, Connect and standalone
// option fields dispatch connect.submit and field.commit respectively.
// Call AutoFocus on the returned element if it should initially own focus.
// insertOnFocus enters Insert whenever native focus moves into the field.
func (a *App) FieldView(region Region, field *ModalField, insertOnFocus bool) ui.Element {
	s := ui.Untrack(func() *regionState { return a.region(region) })
	if s == nil {
		panic("app.FieldView requires a mounted shell region")
	}
	var target Target
	var repeat bool
	dispatch := func(run keys.Run) {
		if a.active() == s {
			a.dispatch(s, Run{Run: run, Route: a.Route(), Target: target, Repeat: repeat})
		}
	}
	input, cmd, commit := field.state.OnInput, field.opts.OnCommand, field.opts.OnCommit
	field.opts.OnCommand = dispatch
	if commit == nil {
		var id keys.CommandID
		switch field.opts.Context {
		case keys.Connect:
			id = "connect.submit"
		case keys.Field:
			id = "field.commit"
		}
		if id != "" {
			field.opts.OnCommit = func(FieldSnapshot) {
				dispatch(keys.Run{Command: id, Keys: []keys.Key{"<CR>"}})
			}
		}
	}
	field.opts.Keys = a.Keymap()
	field.state.OnInput = func(ev editor.InputEvent) bool {
		if a.active() != s {
			return true
		}
		if s.scope.Peek() == hintScope {
			return a.hintFieldInput(field.mount, ev)
		}
		// Sample just before the field handles an event. A pending command
		// sequence retains the drawn target from its first key.
		if field.resolver.Shown() == "" {
			target = s.drawn
		}
		repeat = ev.Repeat || ev.Kind == editor.InputText && field.mount.key.Repeat
		return input(ev)
	}
	// Connect has its own fixed-width fields and a masked pairing code.
	if field.opts.Context != keys.Connect {
		ui.Watch(a.theme.Get, func(v, _ Variant) {
			field.state.Font.Family = v.font()
			field.state.Theme = fieldTheme(v, field.opts.Context)
			field.state.Refresh()
		})
	}
	el := field.View()
	// rootKey must not resolve a second time. The badge reads the same
	// focused field's snapshot; the resolver still uses one Visual mode.
	s.inputs = append(s.inputs, regionInput{el, func() bool { return field.Snapshot().Mode == edit.VisualLine }})
	ui.OnCleanup(func() {
		s.inputs = slices.DeleteFunc(s.inputs, func(x regionInput) bool { return x.Element == el })
		if s.last == el {
			s.last = ui.Element{}
		}
		field.state.OnInput, field.opts.OnCommand, field.opts.OnCommit = input, cmd, commit
	})
	ui.Watch(el.Focused, func(focused, _ bool) {
		if focused {
			s.last = el
			if insertOnFocus {
				field.BeginInsert()
			}
		}
	})
	type focusMode struct {
		focused bool
		mode    edit.Mode
	}
	ui.Watch(func() focusMode { return focusMode{el.Focused(), field.Snapshot().Mode} }, func(v, _ focusMode) {
		if !v.focused {
			return
		}
		mode := keys.Normal
		switch v.mode {
		case edit.Insert:
			mode = keys.Insert
		case edit.Visual, edit.VisualLine:
			mode = keys.Visual
		}
		a.SetScope(region, field.opts.Context, mode)
	})
	ui.Watch(a.active, func(active, previous *regionState) {
		if active == s && previous != nil && previous != s && s.last == el {
			// The newly active region may still be inert in the shell's
			// focus watcher. Restore after the Disabled binding settles.
			a.ctx.Post(func() {
				if el.Valid() && s.last == el && a.active() == s && !el.Focused() {
					el.Focus(ui.FocusOptions{PreventScroll: true})
				}
			})
		}
	})
	return el
}

// Preserve native focus and let mygo deliver layout-translated text, but give
// Hint the input before either the field grammar or the native editor sees it.
func (a *App) hintFieldInput(m *editorMount, ev editor.InputEvent) bool {
	switch ev.Kind {
	case editor.InputKeyDown:
		m.key = ev
		if key, _ := editorKey(ev.Key, ev.Mods); key != "" {
			a.pressKey(key, ev.Repeat)
		}
	case editor.InputText:
		repeat := m.key.Repeat
		m.key, m.textUnseen = editor.InputEvent{}, false
		if len(ev.Text) == 1 {
			a.pressKey(keys.Key(ev.Text), repeat)
		}
	}
	return true
}
