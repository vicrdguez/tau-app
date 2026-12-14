package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/content"
)

type noteEdit struct {
	basis   *decisionBasis
	target  noteTarget
	initial string
}

func (p *decisionReader) editNote(b *decisionBasis, target noteTarget, initial string) {
	// A posted refresh can invalidate a drawn control before its tap lands.
	// Never resolve the target against that new source.
	if p.basis.Peek() != b || !p.canEdit() || !b.has(target) {
		return
	}
	p.choosing.Set(false)
	p.editing.Set(&noteEdit{b, target, initial})
}

func (p *decisionReader) noteEditor(e *noteEdit, panel ui.Element) {
	close := func() { p.editing.Set(nil) }
	text, failure := ui.NewSignal(e.initial), ui.NewSignal("")
	save := func(text string) {
		if err := p.drafts.save(e.basis, e.target, text); err != nil {
			failure.Set("Couldn't save this change on your phone. Try again.")
			return
		}
		close()
	}
	name := "Note on block"
	if e.target == (noteTarget{}) {
		name = "Whole document note"
	}
	phoneDecisionSheet(panel, name, 272, close).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Text(name).Role(ui.RoleHeading).Style(style.FontSize(19), style.FontWeight(style.Semibold), style.Grow(1), style.MinWidth(0))
			decisionAction("Cancel", close)
		})
		ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				ui.Dynamic(func() {
					if p.basis.Get() != e.basis || !p.canEdit() {
						noticeText("Saving keeps this draft with the version you opened.")
					} else {
						noticeText("Saved on this phone, not sent.")
					}
				})
				ui.DynamicOn(failure.Get, func(msg string) {
					if msg != "" {
						errorLine(msg)
					}
				})
				field := ui.TextArea(text).Lines(3, 4).Placeholder("Write a note…")
				field.Label("Note text").Style(style.Width(style.Fill), style.MinHeight(72)).AutoFocus()
				field.SetTextSelection(len(e.initial), len(e.initial))
			})
		})
		ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Align(style.Center), style.Gap(8)).Children(func() {
			if e.initial != "" {
				phoneButton("Delete note", func() { save("") }).Style(style.Padding(0, 8)).Children(func() {
					ui.Text("Delete note").Style(style.TextColor(style.Palette.Danger), style.FontSize(14))
				})
			}
			spacer()
			phoneButton("Save note", func() { save(text.Peek()) }).Disabled(func() bool { return strings.TrimSpace(text.Get()) == "" }).
				Style(style.Padding(0, 16), style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText),
					style.Hover(style.Background(style.Palette.AccentHover)), style.Pressed(style.Background(style.Palette.AccentPressed))).
				Children(func() { ui.Text("Save note").Style(style.FontWeight(style.Semibold)) })
		})
	})
}

// Mygo's modal is window-sized, unlike the already-inset phoneScreen. Keep
// its panel (including its buttons) above the keyboard and system gestures.
func phoneDecisionSheet(panel ui.Element, name string, height float32, close func()) ui.Element {
	c := ui.Current()
	safe, size := c.SafeArea(), c.Size()
	return panel.Label(name).OverlayShortcut(0, ui.KeyBack, close).Style(
		style.Position(style.Absolute), style.MinWidth(0), style.MaxWidth(style.Fill),
		style.Radius(18, 18, 0, 0), style.Gap(8), style.Background(style.Palette.Background), style.Padding(8, gutter, 12),
		style.Dynamic(func() style.Attr {
			in := safe.Get()
			return style.Of(style.Left(in.Left), style.Right(in.Right), style.Bottom(in.Bottom),
				style.Height(min(height, max(0, size.Get().Height-in.Top-in.Bottom))))
		}),
	)
}

func (p *decisionReader) savedNote(b *decisionBasis, target noteTarget, n int, text *ui.Memo[string]) {
	ui.Show(func() bool { return text.Get() != "" }, func() {
		name, action := "Your note", fmt.Sprintf("Edit note on block %d", n)
		if target == (noteTarget{}) {
			name, action = "Whole document note", "Edit whole document note"
		}
		ui.Column().Style(style.Width(style.Fill), style.BorderWidth(0, 0, 0, 2), style.BorderColor(style.Palette.Accent),
			style.Padding(0, 10, 6), style.Margin(4, 0, 4, 8)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.MinHeight(32)).Children(func() {
				ui.Text(name).Style(metaText)
				spacer()
				ui.Show(p.canEdit, func() {
					phoneButton(action, func() { p.editNote(b, target, text.Peek()) }).Style(style.Padding(0, 8)).Children(func() {
						ui.Text("Edit").Style(metaText, style.TextColor(style.Palette.Accent))
					})
				})
			})
			ui.Text(func() string { return noteProse(text.Get()) }).Style(style.FontSize(16))
		})
	})
}

func (p *decisionReader) earlierDrafts() {
	open := ui.NewSignal(false)
	earlier := ui.NewMemoFunc(func() []decisionDraft {
		row := p.detail.Get()
		if row.Subject == "" {
			row = p.inbox.Get()
		}
		row.Ref = p.ref
		return p.drafts.earlier(row, p.basis.Get())
	}, nil)
	ui.Show(func() bool { return len(earlier.Get()) != 0 }, func() {
		decisionAction("Earlier drafts", func() { open.Set(!open.Peek()) }).Expanded(open.Get).Style(style.Justify(style.Start))
		ui.Show(open.Get, func() {
			ui.Column().Style(style.Gap(6), style.Width(style.Fill), style.Padding(8), style.Background(style.Palette.Surface), style.Radius(6)).Children(func() {
				noticeText("Kept on this phone. These drafts aren't attached to this version.")
				ui.Dynamic(func() {
					for _, d := range earlier.Get() {
						scope := "Block note"
						if d.Target == (noteTarget{}) {
							scope = "Whole document note"
						}
						ui.Textf("%s · %s · basis #%d", scope, content.Escape(string(d.Key.Ref.ID)), d.Key.Entry).Style(metaText)
						ui.Text(noteProse(d.Text))
					}
				})
			})
		})
	})
}

func noteProse(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = content.Escape(line)
	}
	return strings.Join(lines, "\n")
}
