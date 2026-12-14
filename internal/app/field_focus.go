package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"tau/internal/edit"
	"tau/internal/keys"
)

// FieldView mounts an existing ModalField in a screen or float. Use this
// instead of View + FocusInput: the field owns IME, Vim and key resolution;
// resolved commands use the shell's Run/Why tables while mounted. Without an
// explicit OnCommit, Connect and option fields dispatch their shell command.
// Call AutoFocus on the returned element if it should initially own focus.
// insertOnFocus enters Insert whenever native focus moves into the field.
func (a *App) FieldView(region Region, field *ModalField, insertOnFocus bool) ui.Element {
	s := ui.Untrack(func() *regionState { return a.region(region) })
	if s == nil {
		panic("app.FieldView requires a mounted shell region")
	}
	command := fieldCommandKeys{owner: s}
	intercept := func(ev editor.InputEvent) bool {
		if a.active() != s {
			return true
		}
		if s.scope.Peek() == hintScope {
			field.hintInput(ev, a.pressKey)
			return true
		}
		command.sample(field, ev)
		return false
	}
	// Connect retains the colors from when it opened.
	if field.opts.Context != keys.Connect {
		ui.Watch(a.theme.Get, func(v, _ Variant) { field.setVariant(v) })
	}
	el := field.view(&fieldBinding{
		keymap: a.Keymap(), intercept: intercept,
		dispatch: func(r keys.Run) { command.resolved(a, r) },
		commit:   func(id keys.CommandID) { command.commit(a, id) },
	})
	// rootKey must not resolve a second time. The badge reads the same
	// focused field's snapshot; the resolver still uses one Visual mode.
	s.trackInput(regionInput{el, func() bool { return field.Snapshot().Mode == edit.VisualLine }})
	if insertOnFocus {
		ui.Watch(el.Focused, func(focused, _ bool) {
			if focused {
				field.BeginInsert()
			}
		})
	}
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
	a.restoreFieldFocus(s, el)
	return el
}
