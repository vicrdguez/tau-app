package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/edit"
	"tau/go/internal/keys"
)

type decisionNoteEditor struct {
	note    noteDraft
	field   *ModalField
	images  *ui.Signal[[]client.SnapshotRef]
	failure *ui.Signal[string]
	slot    ui.Element
	measure ui.Element
	rect    *ui.Signal[ui.Rect]
	height  *ui.Signal[float32]
}

func (p *decisionPage) startNote(sel MarkdownSelection) {
	if sel.End > sel.Start && !sel.Whole {
		// Source-mode selection is literal for Copy, but new notes cover
		// the original top-level Markdown blocks in either mode.
		var touched MarkdownRange
		for _, b := range markdownBlocks(p.basis.sourceText()) {
			if !b.Range.touches(sel.MarkdownRange) {
				continue
			}
			if touched.Start == touched.End {
				touched.Start = b.Range.Start
			}
			touched.End = b.Range.End
		}
		if touched.Start == touched.End {
			p.a.Say("move to a passage first")
			return
		}
		sel = MarkdownSelection{touched, true}
	}
	n := noteDraft{Widened: sel.Whole}
	if sel.End > sel.Start {
		r := sel.MarkdownRange
		n.Range = &r
	}
	if i := slices.IndexFunc(p.localNotes(), func(d noteDraft) bool { return draftNoteKey(d) == draftNoteKey(n) }); i >= 0 {
		n = p.localNotes()[i]
	}
	p.openNoteEditor(n)
}

func (p *decisionPage) openNoteEditor(n noteDraft) {
	if p.editing.Peek() != nil {
		return
	}
	p.clearVisual()
	e := &decisionNoteEditor{note: n, images: ui.NewSignalFunc(slices.Clone(n.Images), slices.Equal), failure: ui.NewSignal(""),
		rect: ui.NewSignal(ui.Rect{}), height: ui.NewSignal(float32(82))}
	e.field = NewModalField(ModalFieldOptions{
		Context: keys.Note, Keys: p.a.Keymap(), Variant: p.a.theme.Get(), Label: "Note", Text: n.Text,
		Selection: edit.Selection{Anchor: len(n.Text), Head: len(n.Text)},
		OnCommit:  func(FieldSnapshot) { p.finishNote() },
		OnSearch:  func(d edit.Direction) { p.promptSearch(d < 0, e.field.SubmitSearch) },
	})
	if hasPaste := p.opts.NoteImages.HasPaste; hasPaste != nil {
		e.field.opts.OnPaste = func(clip ui.Clipboard) bool {
			if !hasPaste(p.a) {
				return false
			}
			p.captureNoteImage(e)
			return clip.Text() == ""
		}
	}
	e.field.state.LineNumbers = editor.LineNumbersOff
	e.field.BeginInsert()
	p.a.SetScope(StageRegion, keys.Note, keys.Insert)
	p.editing.Set(e)
}

// Move an empty slot between margin and body, not the native editor.
// Moving the actual element destroys its marked text, caret and undo group.
func (p *decisionPage) mountNoteSlot(e *decisionNoteEditor) {
	slot := ui.Box().Style(style.Height(e.height), style.Shrink(0)).AccessHidden(true)
	e.slot = slot
	ui.OnCleanup(func() {
		if e.slot == slot {
			e.slot = ui.Element{}
		}
	})
}

func (p *decisionPage) mountNoteEditor(page ui.Element, e *decisionNoteEditor) {
	a := p.a
	inserting := func() bool { return e.field.Snapshot().Mode == edit.Insert && a.Focus() == StageRegion }
	// Derive the slot's final layout, including wrapping and note stacking.
	// The overlay fills the scroll content so it sees relayout even for a
	// slot pushed below the bottom of the viewport by preceding notes.
	var posted bool
	e.measure = ui.Box().AccessHidden(true).PassThrough(true).Style(style.Position(style.Absolute),
		style.Top(0), style.Bottom(0), style.Left(0), style.Right(0)).Draw(func(_ *ui.Painter, _ ui.Rect) {
		if !e.slot.Valid() || posted {
			return
		}
		r, origin := e.slot.LayoutBounds(), page.LayoutBounds()
		r.X, r.Y = r.X-origin.X, r.Y-origin.Y
		if r.W > 0 && r != e.rect.Peek() {
			posted = true
			a.ctx.Post(func() { posted = false; e.rect.Set(r) })
		}
	})
	card := ui.Column().Style(style.Position(style.Absolute), style.ZIndex(4), style.Shrink(0),
		style.Opacity(func() float32 {
			if r := e.rect.Get(); r.W == 0 || p.wide() && e.note.Range != nil && r.Y == 0 {
				return 0
			}
			return 1
		}),
		style.Top(func() float32 { return e.rect.Get().Y }),
		style.Left(func() float32 {
			if !p.wide() {
				return 0
			}
			return e.rect.Get().X
		}),
		style.Width(func() float32 {
			// A folded slot supplies the vertical position, but its list or
			// quote indentation doesn't indent the editor in the reading column.
			if !p.wide() {
				return p.textWidth()
			}
			if w := e.rect.Get().W; w > 0 {
				return w
			}
			return min(p.textWidth(), MarkdownMarginWidth)
		}),
		style.Gap(6), style.PaddingX(14), style.PaddingY(10), style.MinWidth(0), style.BorderWidth(1),
		style.Radius(emberTokens.surfaceRadius), style.Background(a.paint("surface.read")), style.BorderColor(func() style.Color {
			if inserting() {
				return a.Color("state.attn")
			}
			return a.Color("border.hairline")
		}))
	card.Children(func() {
		head := "note on the whole"
		if e.note.Range != nil {
			head = "note on the selection"
			if e.note.Widened {
				head = "note on the whole paragraph"
			}
		}
		decisionLabel(a, "ui.small", "fg.muted", "✎  "+head+" · not sent")
		field := a.FieldView(StageRegion, e.field, false).Style(style.MinWidth(0), style.MaxHeight(216))
		if ui.Untrack(a.Focus) == StageRegion {
			field.AutoFocus(ui.FocusOptions{PreventScroll: true})
		}
		p.noteEditorAttachments(e)
		ui.Show(func() bool { return e.failure.Get() != "" }, func() {
			decisionLabel(a, "ui.small", "text.failed", e.failure.Get)
		})
		ui.Show(p.canCaptureSnapshot, func() {
			decisionLabel(a, "ui.small", "fg.alt", "Attach screenshot").Role(ui.RoleButton).Focusable().KeepFocus().OnClick(func() { p.captureNoteImage(e) })
		})
		decisionLabel(a, "hint", "fg.muted", func() string {
			if inserting() {
				return "Esc  jk  leave Insert"
			}
			if m := e.field.Snapshot().Mode; m == edit.Visual || m == edit.VisualLine {
				return "Esc  leave Visual"
			}
			return "Esc  keep draft"
		}).Style(style.AlignSelf(style.End))
	})
	ui.Watch(card.Size().Get, func(size, prev ui.Size) {
		if size.Height > 0 {
			e.height.Set(size.Height)
		}
		// When the focused editor grows, reveal the whole card (including
		// the mode hint), not just the field. ScrollIntoView waits for the
		// slot's relayout and does nothing if the card already fits.
		if prev.Height > 0 && size.Height > prev.Height && card.FocusWithin() {
			card.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	ui.Watch(a.StageWidth, func(_, _ float32) { e.measure.Repaint() })
	ui.Watch(e.rect.Get, func(pos, prev ui.Rect) {
		if prev.W == 0 && pos.W > 0 {
			a.ctx.Post(func() {
				if !p.dead && p.editing.Peek() == e && a.Focus() == StageRegion {
					e.field.Focus()
					card.ScrollIntoView(ui.ScrollIntoViewOptions{})
				}
			})
		}
	})
}

func (p *decisionPage) canCaptureSnapshot() bool {
	row := p.facts().row
	return p.opts.NoteImages.Capture != nil && row.Status == "open" && row.AnnotationImages && p.a.Model.Select(func(m *client.Model) bool {
		return m.Capabilities.PutAttachment
	}).Get()
}

func (p *decisionPage) captureNoteImage(e *decisionNoteEditor) {
	if !p.canCaptureSnapshot() {
		e.failure.Set("This server does not support annotation screenshots")
		return
	}
	p.opts.NoteImages.Capture(p.a, p.ref, func(ref client.SnapshotRef, err error) {
		if err != nil || ref.ID == "" {
			words := "Screenshot could not be attached to this note"
			if err != nil {
				words += " · " + content.Plain(err.Error())
			}
			e.failure.Set(words)
			return
		}
		e.failure.Set("")
		e.images.Set(append(slices.Clone(e.images.Peek()), ref))
		if p.editing.Peek() != e || p.dead {
			// Capture may finish after an explicit route change. Keep the
			// snapshot with the original note, not the new page or editor.
			n := e.note
			notice := p.localNotes()
			if i := slices.IndexFunc(notice, func(d noteDraft) bool { return draftNoteKey(d) == draftNoteKey(n) }); i >= 0 {
				n = notice[i]
			}
			n.Images = append(slices.Clone(n.Images), ref)
			p.saveNote(n)
		} else {
			p.keepEditor()
		}
	})
}

func (p *decisionPage) saveNote(n noteDraft) {
	all := p.localNotes()
	i := slices.IndexFunc(all, func(d noteDraft) bool { return draftNoteKey(d) == draftNoteKey(n) })
	keep := n.nonempty()
	if i < 0 && !keep {
		return
	}
	if i >= 0 {
		all = slices.Delete(all, i, i+1)
	}
	if keep {
		all = append(all, n)
	}
	p.drafts.replace(p.ref, orderedDecisionNotes(all), keep && i < 0)
}

func (e *decisionNoteEditor) draft() noteDraft {
	n := e.note
	n.Text, n.Images = strings.TrimRight(e.field.Snapshot().Text, " \n\r\t"), e.images.Get()
	return n
}

func (p *decisionPage) keepEditor() {
	if e := p.editing.Peek(); e != nil {
		p.saveNote(e.draft())
	}
}

func (p *decisionPage) finishNote() {
	if p.editing.Peek() != nil {
		p.keepEditor()
		p.editing.Set(nil)
		p.a.SetScope(StageRegion, keys.Decision, keys.Normal)
		p.a.region(StageRegion).host.Focus(ui.FocusOptions{PreventScroll: true})
		p.reveal()
	}
}

func (p *decisionPage) editNote(discard bool) {
	if p.basis == nil {
		return
	}
	if reader := p.reader.Peek(); reader.operator == "c" && !discard {
		reader.operator = "ci"
		p.reader.Set(reader)
		return
	}
	all := p.localNotes()
	i := p.basis.noteUnderCursor(all)
	if p.reader.Peek().whole {
		i = slices.IndexFunc(all, func(n noteDraft) bool { return n.Range == nil })
	}
	if i < 0 {
		p.a.Say("no note here")
		return
	}
	if discard {
		p.drafts.replace(p.ref, slices.Delete(all, i, i+1), false)
	} else {
		p.openNoteEditor(all[i])
	}
}

func (p *decisionPage) promptSearch(backward bool, submit func(string)) {
	if p.a.Focus() != StageRegion {
		return
	}
	label := "Find"
	if backward {
		label += " backward"
	}
	if p.editing.Peek() != nil {
		label += " in note"
	} else {
		label += " in basis"
	}
	p.a.Pick(PickerOptions{
		Title: label, Label: label, Placeholder: "type text to find", Noun: "search",
		Keep: p.a.Target(StageRegion),
		Rows: func(query string) []PickerRow {
			if query == "" {
				return nil
			}
			return []PickerRow{{ID: query, Label: "Find " + content.Escape(query)}}
		},
		Choose: func(row PickerRow) { submit(row.ID) },
	})
}
