package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"tau/internal/client"
	"tau/internal/edit"
	"tau/internal/keys"
)

const startPlaceholder = "What do you want to work on?"

func (s *startPage) view(a *App, _ Route) {
	owner := a.page.Peek()
	ui.OnCleanup(func() { s.pickerCaret = nil })
	ui.Watch(a.active, func(active, _ *regionState) {
		if active == owner && s.pickerCaret != nil {
			s.resumeField(a, *s.pickerCaret)
		}
	})
	a.ctx.Post(func() {
		if a.page.Peek() == owner {
			s.Client.RefreshCatalogue()
		}
	})
	ui.Watch(func() client.ProjectID { return s.line.Get().Project }, func(p, _ client.ProjectID) {
		if p != "" {
			s.Client.ReadOptions(p)
		}
	})
	s.drawn = startLine{block: startLoading}
	frame := ui.OnFrame(func(ui.Frame) bool { s.drawn = s.line.Peek(); return false })
	ui.Watch(s.line.Get, func(_, _ startLine) { frame.Start() })
	frozen := func() bool { return s.attempt.Get().id != "" }
	viewport := owner.host.Size()
	ui.Column().Style(style.Size(style.Percent(100)), style.Overflow(style.Scroll), style.Align(style.Center), style.PaddingX(16)).Children(func() {
		content := ui.Column().Style(style.Width(style.Percent(100)), style.MaxWidth(640), style.Shrink(0))
		size := content.Size()
		content.Style(style.MarginTop(func() float32 {
			preferred := .325*(a.width.Get().Height-headerHeight-bottomHeight) - 80
			return max(12, min(preferred, viewport.Get().Height-size.Get().Height-8))
		})).Children(func() {
			a.wordmark().Style(style.AlignSelf(style.Center), style.MarginBottom(36))
			// mygo includes the 1 DIP border in layout. Insets here give the
			// reference's 19/11 DIP vertical and 15 DIP right insets.
			ui.Column().Style(style.MinHeight(112), style.Padding(18, 14, 10, 7), style.Gap(6),
				style.Background(a.paint("surface.raised")), style.Radius(themeTokens.surfaceRadius), style.BorderWidth(1),
				style.BorderColor(func() style.Color {
					if !frozen() && a.Focus() == StageRegion && owner.scope.Get().mode == keys.Insert {
						return a.Color("state.attn")
					}
					return a.Color("border.hairline")
				})).Children(func() {
				ui.DynamicOn(s.reset.Get, func(_ uint64) { s.editor(a, owner, frozen) })
				if s.attachmentUI != nil {
					s.attachmentRows(a, frozen)
				}
				ui.Row().Style(style.MinHeight(22), style.MarginLeft(7), style.Align(style.Center), style.Wrap(true)).Children(func() {
					if s.attachmentUI != nil {
						s.attachmentPicker(a, owner, frozen)
					}
					ui.Row().Style(style.Grow(1), style.Justify(style.End), style.Align(style.Center), style.Gap(6)).Children(func() {
						s.sendHint(a, owner, frozen)
					})
				})
			})
			s.drawLine(a)
			for _, message := range []func() string{s.failure.Get, s.saveError.Get} {
				ui.Show(func() bool { return message() != "" }, func() {
					ui.Text(message).Style(Type("ui.small").Style(), style.TextColor(a.paint("state.blocked")), style.MarginTop(8))
				})
			}
		})
	})
}

func (s *startPage) editor(a *App, owner *regionState, frozen func() bool) {
	var text string
	if d := s.doc.StartDraft; d != nil {
		text = d.Text
	}
	f := NewModalField(ModalFieldOptions{Context: keys.Start, Variant: a.theme.Peek(),
		Text: text, Selection: edit.Selection{Anchor: len(text), Head: len(text)}, Label: startPlaceholder, Placeholder: startPlaceholder,
	})
	if s.attachmentUI != nil {
		f.opts.OnPaste = func(clip ui.Clipboard) bool { return s.pasteAttachment(a, clip) }
	}
	f.state.LineNumbers = editor.LineNumbersOff
	input := f.state.OnInput
	var pin startLine
	f.state.OnInput = func(ev editor.InputEvent) bool {
		// In Insert Tab still indents. In Normal let an unbound Tab travel
		// to the native tab order instead of being swallowed by the editor.
		if ev.Kind == editor.InputKeyDown && ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0 &&
			f.grammar.Mode() == edit.Normal && !f.grammar.Pending() && f.resolver.Shown() == "" {
			key, _ := editorKey(ev.Key, ev.Mods)
			if !slices.ContainsFunc(f.opts.Keys.ActiveBindings(keys.Start, keys.Normal), func(b keys.Binding) bool {
				return b.Sequence[0] == key
			}) {
				return false
			}
		}
		if f.resolver.Shown() == "" {
			pin = s.drawn
		}
		s.keyLine = &pin
		defer func() { s.keyLine = nil }()
		return input(ev)
	}
	s.field = f
	const minHeight = 60
	lineHeight := Type("prose").Line
	// FitContent needs its natural height. Cap the text viewport, not
	// the editor or the controls below it.
	viewport := ui.ScrollView().KeepScrollbars(true).Style(style.MinWidth(0), style.MaxHeight(func() float32 {
		lines := min(18, int(a.width.Get().Height/2/lineHeight))
		return max(minHeight, float32(lines)*lineHeight)
	}))
	var el ui.Element
	viewport.Children(func() {
		el = a.FieldView(StageRegion, f, true).Style(style.MinHeight(minHeight), style.Width(style.Percent(100)), style.Shrink(0)).
			Disabled(frozen).DimDisabled(false).ReadOnly(frozen)
	})
	reveal := func() {
		if r, ok := f.state.Rect(f.state.Cursor()); ok {
			el.Reveal(r)
		}
	}
	// A caret move, reflow or resize can hide the caret. Scrolling alone
	// must not undo the user's scroll.
	ui.Watch(f.state.Selection, func(_, _ editor.Selection) { reveal() })
	ui.Watch(el.Size().Get, func(_, _ ui.Size) { reveal() })
	ui.Watch(viewport.Size().Get, func(_, _ ui.Size) { reveal() })
	ui.OnCleanup(func() { s.field = nil })
	if ui.Untrack(a.active) == owner && !ui.Untrack(frozen) {
		el.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	ui.Watch(func() string { return f.Snapshot().Text }, func(next, _ string) {
		if next != text && s.field == f && !frozen() {
			text = next
			reveal() // An edit can leave the caret at the same offset.
			s.keep(s.line.Peek().startSelection, next)
		}
	})
}

// ModalField closes its Insert group on blur. Reopen it at the same directed
// selection, only if this page still owns the keys when the float is gone.
func (s *startPage) resumeField(a *App, before FieldSnapshot) {
	field, owner := s.field, a.page.Peek()
	a.ctx.Post(func() {
		if s.field != field || field == nil || a.active() != owner || s.attempt.Peek().id != "" {
			return
		}
		field.Focus()
		// The native focus callback enters Insert. Restore the snapshot
		// after that callback, not in the transaction requesting focus.
		a.ctx.Post(func() {
			if s.field != field || a.active() != owner || s.attempt.Peek().id != "" {
				return
			}
			s.pickerCaret = nil
			if before.Mode == edit.Insert {
				field.state.Select(before.Selection.Anchor, before.Selection.Head)
				field.BeginInsert()
			} else {
				field.Cancel()
				field.state.Select(before.Selection.Anchor, before.Selection.Head)
				field.observeNative()
			}
		})
	})
}

var startFolder = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path fill="currentColor" d="M14 4H8L6 2H2a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V5a1 1 0 0 0-1-1Zm0 9H2V3h3.59l2 2H14Z"/></svg>`))

func (s *startPage) drawLine(a *App) {
	ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Wrap(true), style.MarginTop(12), style.PaddingX(4)).Children(func() {
		ui.DynamicOn(s.line.Get, func(v startLine) {
			switch v.block {
			case startNoProjects:
				a.text("No projects yet", "ui.small", "fg.alt")
				return
			case startChooseProject:
				startChoice(a, "start.project", "Choose a project", func() {
					a.text("choose a project", "ui.small", "fg.alt")
				})
				return
			}
			if v.Project == "" {
				a.text("Nothing received yet", "ui.small", "fg.muted")
				return
			}
			startChoice(a, "start.project", "Project: "+string(v.Project), func() {
				ui.Icon(startFolder).Style(style.Size(13), style.TextColor(a.paint("fg.muted")))
				a.text(string(v.Project), "ui.small", "kind.project")
			})
			a.text("·", "ui.small", "fg.muted")
			label := "bare agent"
			model := string(v.Model)
			if i := strings.LastIndexByte(model, '/'); i >= 0 {
				model = model[i+1:]
			}
			switch {
			case v.Workflow != "":
				label = string(v.Workflow) + " workflow"
			case model != "":
				label += ", " + model
			case v.block == startNoModels:
				label += ", no models on the server"
			}
			startChoice(a, "start.workflow", label, func() {
				switch {
				case v.Workflow != "":
					a.text(string(v.Workflow), "mono.small", "fg.default")
					a.text("workflow", "ui.small", "fg.alt")
				case model != "":
					a.text("bare agent ·", "ui.small", "fg.alt")
					a.text(model, "mono.small", "fg.default")
					if v.Thinking != "off" {
						a.text("· thinking "+v.Thinking, "ui.small", "fg.alt")
					}
				default:
					a.text(strings.Replace(label, ", ", " · ", 1), "ui.small", "fg.alt")
				}
				if v.diagnostic != "" {
					a.text("· "+v.diagnostic, "ui.small", "state.blocked")
				}
			})
		})
	})
}

func (s *startPage) sendHint(a *App, owner *regionState, frozen func() bool) {
	ui.DynamicOn(func() string {
		if frozen() {
			return "starting…"
		}
		switch s.line.Get().block {
		case startNoProjects:
			return "bind a project"
		case startOptions:
			return "set its options"
		default:
			return "start"
		}
	}, func(label string) {
		if label == "starting…" {
			a.text(label, "ui.small", "fg.alt")
			return
		}
		button, hint := startControl(a, "start.send", label)
		button.Style(style.Height(22), style.Gap(6)).Children(func() {
			hint("fg.alt")
			a.text(label, "ui.small", "fg.muted").AccessHidden(true)
		})
	})
	ui.Show(func() bool { return !frozen() && owner.scope.Get().mode == keys.Normal }, func() {
		a.text("· i writes", "hint", "fg.muted")
	})
}

func startChoice(a *App, id keys.CommandID, label string, content func()) {
	button, hint := startControl(a, id, label)
	button.Style(style.Gap(7), style.MinHeight(22), style.NoShrink(false), style.Wrap(true)).Children(func() {
		content()
		hint("fg.muted")
	})
}

// Start's unfilled controls consult the same command and effective binding as
// a shell Chip. The project/workflow keys follow their contents; Send's leads.
func startControl(a *App, id keys.CommandID, label string) (ui.Element, func(string)) {
	owner := a.page.Peek()
	resolve := func() (Run, keys.Binding, bool) {
		scope, c := owner.scope.Get(), a.catalog
		b, live := chipBinding(c.entries[id], c.keymap.ActiveBindings(scope.ctx, scope.mode), scope, nil)
		return Run{Run: keys.Run{Command: id, Keys: b.Design}, Route: owner.route, Target: owner.drawn, Click: true}, b, live
	}
	off := func() bool {
		r, _, live := resolve()
		h, why := a.available(owner, r)
		return !live || h == nil || why != "" || a.active() != owner || a.pending.Get() != ""
	}
	button := startButton(label, off, func() {
		r, _, _ := resolve()
		a.dispatch(owner, r)
	}).Description(func() string {
		r, b, _ := resolve()
		if _, why := a.available(owner, r); why != "" {
			return why
		}
		return keys.Spoken(b.Sequence)
	})
	return button, func(lit string) {
		ui.Text(func() string {
			_, b, _ := resolve()
			return keys.Display(b.Sequence)
		}).Style(Type("hint").Style(), style.TextColor(func() style.Color {
			if off() {
				return a.Color("fg.muted")
			}
			return a.Color(lit)
		})).AccessHidden(true)
	}
}

func startButton(label string, off func() bool, action func()) ui.Element {
	press := func() {
		if !off() {
			action()
		}
	}
	// Keep pointer focus at the editor, but allow keyboard activation when
	// tabbed onto the button, before the shell sees Space as a Vim prefix.
	return ui.ButtonBase().Label(label).KeepFocus().Disabled(off).DimDisabled(false).
		OnClick(press).OnKey(func(ev ui.KeyEvent) bool {
		if ev.Mods != 0 || (ev.Key != ui.KeyEnter && ev.Key != ui.KeySpace) {
			return false
		}
		if !ev.Repeat {
			press()
		}
		return true
	})
}
