package app

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
)

func (a *App) answerHead(d client.Decision, tag, meta string, solid bool) {
	ui.Row().Style(style.Align(style.Center), style.Gap(9), style.MinHeight(24), style.MinWidth(0)).Children(func() {
		fg, paint := "fg.alt", style.Of(style.BorderWidth(1), style.BorderColor(a.paint("border.hairline")))
		if solid {
			fg, paint = "surface.read", style.Background(a.paint("state.attn"))
		}
		a.text(tag, "badge", fg).Style(style.Shrink(0), style.SingleLine(true), style.Height(20),
			style.PaddingX(8), style.Radius(4), paint)
		title := d.Title
		if title == "" {
			title = string(d.Ref.ID)
		}
		a.text(content.Plain(title), "float.title", "fg.default").Style(style.SingleLine(true), style.MinWidth(0))
		if n := decisionNumber(d.Ref.ID); n != "" && d.Title != "" {
			a.text(n, "mono.small", "kind.literal").Style(style.Shrink(0))
		}
		if d.Ref.Project != "" {
			a.text("·", "ui.small", "fg.muted")
			a.text(content.Plain(string(d.Ref.Project)), "float.title", "kind.worker").Style(style.SingleLine(true), style.MinWidth(0))
		}
		ui.Box().Style(style.Grow(1), style.MinWidth(0))
		a.text(meta, "ui.small", "fg.muted").Style(style.SingleLine(true), style.MinWidth(0))
	})
}

func decisionNumber(id client.DecisionID) string {
	_, suffix, ok := strings.Cut(string(id), "#")
	if !ok || suffix == "" || strings.ContainsFunc(suffix, func(r rune) bool { return r < '0' || r > '9' }) {
		return ""
	}
	return "#" + suffix
}

func recoveryTitle(d client.Decision) string {
	if d.Title == "" {
		return content.Plain(string(d.Ref.ID))
	}
	return strings.TrimSpace(content.Plain(d.Title) + " " + decisionNumber(d.Ref.ID))
}

func decisionMeta(d client.Decision) string {
	if d.Status == "answered" {
		return strings.Join(nonempty("answered "+content.Plain(string(d.Choice)), content.Plain(string(d.By)), recoveryClock(d.AnsweredAt)), " · ")
	}
	if d.Status == "open" && d.RequestedAt.Present {
		return "open · requested " + recoveryClock(d.RequestedAt)
	}
	return content.Plain(d.Status)
}

func (a *App) recoveryFoot(hints func()) {
	ui.Row().Style(style.Justify(style.End), style.Align(style.Center), style.Gap(16), style.MinHeight(24)).Children(hints)
}

// The y hint carries a click echo but is deliberately not a button and never
// dispatches a command. Other hints here are read-only legends; interactive
// command hints use a.Chip and the resolver's binding/availability rules.
func (a *App) recoveryHint(label, sequence, word string, echo func(), color string) ui.Element {
	if color == "" {
		color = "fg.muted"
	}
	el := ui.Row().Style(style.Align(style.Center), style.Gap(6), style.MinHeight(22))
	if label != "" {
		el.Role(ui.RoleGroup).Label(label)
	}
	if echo != nil {
		el.TabStop(false).OnClick(echo)
	}
	return el.Children(func() {
		for _, key := range strings.Fields(sequence) {
			keyCapsule(func() string { return key }, a.paint("kind.literal"), a.paint("surface.cursor.side"))
		}
		a.text(word, "ui.small", color)
	})
}

func (a *App) recoveryRow(width float32, label string, value func()) ui.Element {
	return ui.Row().Style(style.MinHeight(30), style.MinWidth(0), style.Align(style.Start)).Children(func() {
		ui.Row().Style(style.Height(30), style.Width(width), style.Align(style.Center), style.Shrink(0)).Children(func() {
			a.text(label, "ui.small", "kind.you").Style(style.SingleLine(true))
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.PaddingY(5)).Children(value)
	})
}

func (a *App) recoveryValue(width float32, label, value string) ui.Element {
	return a.recoveryRow(width, label, func() { a.text(value, "ui", "fg.default").Style(style.MinWidth(0)) })
}

func (a *App) recoverySelection(selected func() bool) []style.Attr {
	return []style.Attr{style.BorderWidth(0, 0, 0, 2), style.Dynamic(func() style.Attr {
		if selected() {
			return style.Of(style.Background(a.Color("surface.cursor.side")), style.BorderColor(a.Color("state.attn")))
		}
		return style.Attr{}
	})}
}

func (r *Recovery) readbackBody(a *App, f *answerReadback) {
	if f.kind != readbackAnswer {
		r.readbackAgainBody(a, f)
		return
	}
	rv := f.review
	notes := rv.Notes()
	ui.Row().Style(style.MinWidth(0), style.Align(style.Stretch), style.MarginTop(6)).Children(func() {
		leftWidth := func() float32 { return min(300, max(96, a.StageWidth()-370)) }
		ui.Column().Style(style.Width(leftWidth), style.Shrink(0), style.PaddingBottom(4)).Children(func() {
			for i, c := range f.choices {
				picked := func() bool { return f.pick.Get().id == c.ID }
				row := ui.Row().Style(style.MinHeight(30), style.MinWidth(0), style.Align(style.Center), style.PaddingX(22), style.Gap(12)).
					Style(a.recoverySelection(picked)...).Children(func() {
					if len(f.choices) <= 9 {
						a.text(strconv.Itoa(i+1), "mono.small", "fg.alt").Style(style.Width(10), style.Shrink(0))
					}
					a.text(content.Plain(string(c.ID)), "ui", "fg.default").Style(style.MinWidth(0),
						style.FontWeight(func() style.Weight {
							if picked() {
								return Type("ui.strong").Weight
							}
							return Type("ui").Weight
						}))
				})
				row.DrawOver(func(p *ui.Painter, b ui.Rect) { f.paintChoice(c.ID, p, b) })
				ui.Watch(picked, func(on, _ bool) {
					if on {
						row.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				})
			}
			move := "j k"
			if len(f.choices) > 1 && len(f.choices) <= 9 {
				move += fmt.Sprintf(" or 1–%d", len(f.choices))
			}
			a.text(move, "ui.small", "fg.muted").Style(style.PaddingLeft(24), style.PaddingTop(6))
		})
		ui.Box().Style(style.Width(1), style.Shrink(0), style.Background(a.paint("border.hairline")))
		ui.Column().Style(style.PaddingLeft(28), style.PaddingRight(24), style.Grow(1), style.MinWidth(0)).Children(func() {
			a.recoveryRow(72, "notes", func() {
				if len(notes) == 0 {
					a.text("none", "ui", "fg.default")
					return
				}
				count := fmt.Sprintf("%d sent with the answer", len(notes))
				scopes := noteScopes(notes)
				inline := func() bool { return a.StageWidth()-leftWidth()-149 >= 440 }
				ui.Row().Style(style.Align(style.Center), style.Gap(14), style.MinWidth(0)).Children(func() {
					ui.Text(func() string {
						if inline() {
							return count + " · " + scopes
						}
						return count
					}).Style(Type("ui").Style(), style.TextColor(a.paint("fg.default")), style.MinWidth(0))
					a.Chip("readback.details", ChipOptions{Region: FloatRegion, Label: "reads them"})
				})
				ui.Show(func() bool { return !inline() }, func() { a.text(scopes, "ui", "fg.default") })
			}).DrawOver(f.paintSummary)
			ui.Show(f.details.Get, func() { a.readbackNotes(f, rv, 72) })
			ui.Show(func() bool { return !f.details.Get() }, func() {
				for i := range notes {
					a.readbackImages(f, rv.NoteAttachments(i))
				}
			})
			d := rv.Decision()
			shown := "shown to the end"
			if f.options.ShownPercent < 100 {
				shown = fmt.Sprintf("not shown to the end · %d %% shown", max(0, f.options.ShownPercent))
			}
			a.recoveryValue(72, "basis", fmt.Sprintf("entry %d · %s characters · %s", d.Basis, groupedCount(utf8.RuneCountInString(d.Text)), shown))
			if d.Then.Kind != "" {
				a.readbackThen(72, d, false)
			}
			a.recoveryValue(72, "from", r.deviceLabel())
		})
	})
}

func (r *Recovery) readbackAgainBody(a *App, f *answerReadback) {
	rv := f.review
	d := rv.Decision()
	ui.Column().Style(style.PaddingX(24), style.MarginTop(6), style.MinWidth(0)).Children(func() {
		if f.kind == readbackLost {
			a.recoveryValue(96, "last send", "had no reply · it may have been recorded")
		} else {
			a.recoveryValue(96, "its work", strings.Join(nonempty(content.Plain(d.Then.Kind)+" faulted", recoveryMessage(d.Then.Error)), " · "))
		}
		a.recoveryValue(96, "sends", fmt.Sprintf("the same answer: %s, %s, basis entry %d",
			content.Plain(string(rv.Pick())), noteCount(len(rv.Notes())), d.Basis)).DrawOver(f.paintSummary)
		if f.kind == readbackFaulted && d.Then.Kind != "" {
			a.readbackThen(96, d, true)
		}
		a.recoveryValue(96, "from", r.deviceLabel())
		a.readbackNotes(f, rv, 96)
	})
}

func (a *App) readbackThen(width float32, d client.Decision, again bool) {
	a.recoveryRow(width, "then", func() {
		ui.Spans(func() []ui.Span {
			literal := style.Of(Type("mono.small").Style(), style.TextColor(a.Color("kind.literal")))
			word := " runs in "
			var spans []ui.Span
			if again {
				spans = append(spans, ui.Span{Text: "a new "})
				word = " starts in "
			}
			return append(spans,
				ui.Span{Text: content.Plain(d.Then.Kind), Style: literal},
				ui.Span{Text: word},
				ui.Span{Text: fmt.Sprintf("#%d", d.Conv.ID), Style: literal})
		}).Style(Type("ui").Style(), style.TextColor(a.paint("fg.default")), style.MinWidth(0))
	})
}

func (a *App) readbackNotes(f *answerReadback, rv client.Review, labelWidth float32) {
	basis := rv.Decision().Text
	for i, n := range rv.Notes() {
		a.recoveryRow(labelWidth, fmt.Sprintf("note %d", i+1), func() {
			a.text(literalLines(n.Text), "ui", "fg.default")
			where := "on the whole"
			if n.Scope == client.PassageNote && n.Start >= 0 && n.End > n.Start && n.End <= len(basis) {
				where = "on “" + literalLines(basis[n.Start:n.End]) + "”"
			}
			a.text(where, "ui.small", "fg.muted")
			a.readbackImages(f, rv.NoteAttachments(i))
		})
	}
}

func (a *App) readbackImages(f *answerReadback, refs []client.SnapshotRef) {
	for _, ref := range refs {
		if f.options.KnownImage != nil {
			if image := f.options.KnownImage(ref); image != nil {
				ui.Image(image).Label(content.Plain(ref.Name)).Style(style.MaxHeight(100), style.MaxWidth(180), style.AlignSelf(style.Start))
			}
		}
		a.text(content.Plain(ref.Name), "ui.small", "fg.muted")
	}
}

func noteScopes(notes []client.Note) string {
	onPassage := 0
	for _, n := range notes {
		if n.Scope == client.PassageNote {
			onPassage++
		}
	}
	var parts []string
	if onPassage == 1 {
		parts = append(parts, "1 on a passage")
	} else if onPassage > 1 {
		parts = append(parts, fmt.Sprintf("%d on passages", onPassage))
	}
	if whole := len(notes) - onPassage; whole > 0 {
		parts = append(parts, fmt.Sprintf("%d on the whole", whole))
	}
	return strings.Join(parts, " · ")
}

func noteCount(n int) string {
	if n == 1 {
		return "1 note"
	}
	return fmt.Sprintf("%d notes", n)
}

func groupedCount(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return fmt.Sprintf("%s,%03d", groupedCount(n/1000), n%1000)
}

func literalLines(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = content.Escape(lines[i])
	}
	return strings.Join(lines, "\n")
}
