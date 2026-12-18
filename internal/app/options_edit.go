package app

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/edit"
	"tau/internal/keys"
	"tau/internal/projectopts"
)

func (p *ProjectDetail) optionErrors(pr client.Project, op client.Option) []string {
	refused, ok := p.problems.Get()[projectExtension{pr.ID, op.Key.Extension}]
	return projectopts.Errors(pr, op, refused, ok)
}

func heldOption(m client.Model, t Target) (client.Project, client.Option, bool) {
	pr, ok := projectByID(m, t.Project)
	if !ok {
		return pr, client.Option{}, false
	}
	op, ok := projectopts.AvailableField(pr, t.Option)
	return pr, op, ok
}

func (p *ProjectDetail) why(a *App, r Run) string {
	switch r.Command {
	case "list.open", "field.edit", "field.reset", "peek":
		if r.Command == "list.open" && r.Target.Option == (client.OptionKey{}) {
			if r.Target.Project == r.Route.Project {
				if _, ok := projectByID(a.Model.Peek(), r.Target.Project); ok {
					return ""
				}
			}
			return "gone from the server"
		}
		if r.Target.Option == (client.OptionKey{}) {
			return "select an option field"
		}
		pr, op, ok := heldOption(a.Model.Peek(), r.Target)
		if !ok || r.Target.Project != r.Route.Project {
			return "option is no longer available"
		}
		if r.Command != "peek" && !projectopts.Editable(op, pr.OptionChoices) {
			return "this option type is not editable"
		}
	case "options.save":
		if p.DraftCount(a) == 0 {
			return "no option drafts"
		}
		if _, ok := projectByID(a.Model.Peek(), r.Route.Project); !ok {
			return "gone from the server"
		}
		if p.opts.Client == nil || !p.ready.Get() {
			return "offline · write when connected"
		}
	case "recover.retry":
		if p.retryID(a.Model.Peek(), r) == "" {
			return "no project write to retry here"
		}
	}
	return ""
}

func (p *ProjectDetail) resetOption(a *App, r Run) {
	if _, op, ok := heldOption(a.Model.Peek(), r.Target); ok {
		p.draft(a, r.Target.Project, op, client.Scalar{Kind: client.NullScalar})
	}
}

func (p *ProjectDetail) editOption(a *App, r Run) {
	pr, op, ok := heldOption(a.Model.Peek(), r.Target)
	if !ok {
		return
	}
	plan, reason := p.drafts.Peek().Editor(pr.ID, op, pr.OptionChoices)
	if reason != "" {
		a.Say(reason)
		return
	}
	title := op.Title
	if title == "" {
		title = op.Key.Name
	}
	subtitle := "for " + content.Plain(string(op.Key.Extension)+" · "+title)
	set := func(value client.Scalar) {
		_, current, ok := heldOption(a.Model.Peek(), r.Target)
		if !ok || current.Format != op.Format || current.Type != op.Type {
			a.Say("option is no longer available")
			return
		}
		p.draft(a, r.Target.Project, current, value)
	}
	switch plan.Kind {
	case projectopts.PickModel:
		p.pickOptionModel(a, r.Target, subtitle, plan.Model, plan.Thinking, set)
		return
	case projectopts.PickChoice:
		a.Pick(PickerOptions{Title: "Choice", Subtitle: subtitle, Label: "Filter choices", Noun: "choice", Initial: plan.Initial, Keep: r.Target,
			Rows: func(q string) []PickerRow {
				var rows []PickerRow
				for _, ch := range plan.Choices {
					row := PickerRow{ID: ch.ID, Label: ch.Label}
					if row.Matches(q) {
						rows = append(rows, row)
					}
				}
				return rows
			}, Choose: func(row PickerRow) {
				for _, ch := range plan.Choices {
					if row.ID == ch.ID {
						set(ch.Value)
						return
					}
				}
			},
		})
		return
	case projectopts.ToggleBool:
		set(plan.Toggled)
		return
	}
	e := &projectOptionEditor{target: r.Target, label: content.Plain(title), problem: ui.NewSignal("").OwnedWrite()}
	if plan.Kind == projectopts.EditSecret {
		e.secret = ui.NewSignal("").OwnedWrite()
	} else {
		value := plan.Initial
		e.field = NewModalField(ModalFieldOptions{Context: keys.Field, Text: value, Label: e.label,
			Variant: a.theme.Peek(), Selection: edit.Selection{Anchor: len(value), Head: len(value)}})
	}
	p.editing.Set(e)
}

func (p *ProjectDetail) pickOptionModel(a *App, target Target, subtitle string, model client.ModelID, thinking string, set func(client.Scalar)) {
	models := a.Model.SelectFunc(func(m *client.Model) []client.ModelInfo { return m.Models }, slices.Equal)
	if p.opts.Client != nil {
		p.opts.Client.RefreshCatalogue()
	}
	a.Pick(PickerOptions{Title: "Model", Subtitle: subtitle, Label: "Filter models", Noun: "model", Initial: string(model), Keep: target,
		Refresh: p.refreshOptionModels,
		Rows: func(q string) []PickerRow {
			var rows []PickerRow
			for _, m := range models.Get() {
				row := PickerRow{ID: string(m.ID), Label: content.Plain(m.Name), Detail: content.Plain(string(m.ID))}
				if m.ID == model {
					row.Meta = "current"
				}
				if row.Matches(q) {
					rows = append(rows, row)
				}
			}
			return rows
		}, Choose: func(row PickerRow) {
			draft := func(level string) {
				set(projectopts.ModelValue(client.ModelID(row.ID), level))
			}
			draft(thinking)
			a.Pick(PickerOptions{Title: "Thinking", Subtitle: subtitle, Label: "Filter thinking levels", Noun: "level", Initial: thinking, Keep: target,
				Rows: func(q string) []PickerRow {
					var rows []PickerRow
					for _, level := range projectopts.ThinkingLevels() {
						r := PickerRow{ID: level, Label: level}
						if r.Matches(q) {
							rows = append(rows, r)
						}
					}
					return rows
				}, Choose: func(r PickerRow) { draft(r.ID) },
			})
		},
	})
}

func (p *ProjectDetail) refreshOptionModels() {
	if c := p.opts.Client; c != nil {
		c.RefreshCatalogue()
	}
}

type projectOptionEditor struct {
	target  Target
	label   string
	field   *ModalField
	secret  *ui.Signal[string]
	problem *ui.Signal[string]
}

func (e *projectOptionEditor) view(a *App) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
		if e.secret != nil {
			a.SetScope(StageRegion, keys.Field, keys.Insert)
			field := ui.TextInput(e.secret).Password(true).Label(e.label)
			a.FocusInput(StageRegion, field)
		} else {
			e.field.BeginInsert()
			a.FieldView(StageRegion, e.field, false).AutoFocus()
		}
		ui.Show(func() bool { return e.problem.Get() != "" }, func() {
			ui.Text(e.problem).Style(Type("ui.small").Style(), style.TextColor(a.paint("text.failed")))
		})
	})
}

func (p *ProjectDetail) commitOption(a *App, r Run) {
	e := p.editing.Peek()
	if e == nil || r.Click {
		return
	}
	// Hint can move the reader cursor without leaving this editor. Enter
	// commits the field that actually owns the buffer, not the reader stop.
	_, op, ok := heldOption(a.Model.Peek(), e.target)
	if !ok || (op.Format == "secret") != (e.secret != nil) {
		a.Say("option is no longer available")
		p.closeEditor(a, r)
		return
	}
	var text string
	if e.secret != nil {
		text = e.secret.Peek()
	} else {
		text = e.field.Snapshot().Text
	}
	v, problem := projectopts.ParseInput(op, text)
	if problem != "" {
		e.problem.Set(problem)
		return
	}
	p.draft(a, e.target.Project, op, v)
	p.closeEditor(a, r)
}

func (p *ProjectDetail) closeEditor(a *App, _ Run) {
	e := p.editing.Peek()
	if e == nil {
		return
	}
	if e.secret != nil {
		e.secret.Set("")
	}
	p.editing.Set(nil)
	a.SetScope(StageRegion, keys.Project, keys.Normal)
	a.region(StageRegion).host.Focus(ui.FocusOptions{PreventScroll: true})
}

func (p *ProjectDetail) inspectOption(a *App, r Run) {
	_, op, ok := heldOption(a.Model.Peek(), r.Target)
	if !ok {
		return
	}
	a.Float(Float{Ctx: keys.Reply, Title: "Schema · " + content.Plain(op.Key.Name), Keep: r.Target,
		Body: func() {
			ui.Column().Style(style.PaddingX(24), style.PaddingY(8), style.Gap(6)).Children(func() {
				a.text(content.Plain(string(op.Key.Extension)), "ui.small", "fg.alt")
				if op.Help != "" {
					a.text(content.Plain(op.Help), "ui", "fg.default")
				}
				a.text(content.Escape(op.SchemaJSON), "mono.small", "fg.default")
			})
		}, Foot: func() { a.Chip("reply.keys", ChipOptions{Region: FloatRegion, Design: "<Esc>", Label: "closes"}) },
	})
}
