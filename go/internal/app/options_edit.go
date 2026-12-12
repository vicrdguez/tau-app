package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/edit"
	"tau/go/internal/keys"
)

func optionRequired(op client.Option) bool {
	if !op.Required {
		return false
	}
	if op.Format == "secret" {
		return op.Value.Kind != client.BoolScalar || !op.Value.Bool
	}
	return op.ValueJSON == "" && op.DefaultJSON == "" && op.Value.Kind == client.MissingScalar && op.Default.Kind == client.MissingScalar
}

func optionPath(path string) string {
	if strings.HasPrefix(path, "/") {
		key, _, _ := strings.Cut(path[1:], "/")
		return strings.NewReplacer("~1", "/", "~0", "~").Replace(key)
	}
	key, _, _ := strings.Cut(path, "/")
	return key
}

func (p *ProjectDetail) optionErrors(pr client.Project, op client.Option) []string {
	var lines []string
	appendProblem := func(e client.Problem) {
		if optionPath(e.Path) != op.Key.Name {
			return
		}
		text := e.Message
		if e.Keyword == "required" && optionRequired(op) {
			text = "required"
		}
		if text != "" && !slices.Contains(lines, text) {
			lines = append(lines, text)
		}
	}
	if problems, ok := p.problems.Get()[projectExtension{pr.ID, op.Key.Extension}]; ok {
		for _, e := range problems {
			appendProblem(e)
		}
	} else {
		for _, e := range pr.OptionErrors {
			if e.Extension == op.Key.Extension {
				appendProblem(e.Problem)
			}
		}
	}
	if optionRequired(op) && !slices.Contains(lines, "required") {
		lines = append(lines, "required")
	}
	return lines
}

func editAllowed(op client.Option, choices []client.OptionChoice) bool {
	if op.Format == "model" || op.Format == "secret" {
		return true
	}
	if slices.ContainsFunc(choices, func(ch client.OptionChoice) bool { return ch.Key == op.Key }) {
		return true
	}
	switch op.Type {
	case "boolean", "string", "number", "integer":
		return true
	default:
		return false
	}
}

func heldOption(m client.Model, t Target) (client.Project, client.Option, bool) {
	pr, ok := projectByID(m, t.Project)
	if !ok || slices.ContainsFunc(pr.Extensions, func(e client.ProjectExtension) bool { return e.ID == t.Option.Extension && e.Missing }) {
		return pr, client.Option{}, false
	}
	op, ok := projectOption(pr, t.Option)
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
		if r.Command != "peek" && !editAllowed(op, pr.OptionChoices) {
			return "this option type is not editable"
		}
	case "options.save":
		if p.DraftCount(a) == 0 {
			return "no option drafts"
		}
		if _, ok := projectByID(a.Model.Peek(), r.Route.Project); !ok {
			return "gone from the server"
		}
		if p.opts.Session.Client == nil || !p.ready.Get() {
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
		p.draft(a, r.Target, op, client.Scalar{Kind: client.NullScalar})
	}
}

func optionValue(op client.Option, d optionDraft) (value client.Scalar, opaque string, useDefault bool) {
	value, opaque = op.Value, op.ValueJSON
	if d.rev != 0 {
		value, opaque = d.value, ""
	}
	if (value.Kind == client.MissingScalar || d.rev != 0 && value.Kind == client.NullScalar) && opaque == "" {
		if op.Default.Kind != client.MissingScalar || op.DefaultJSON != "" {
			return op.Default, op.DefaultJSON, true
		}
		return client.Scalar{}, "", false
	}
	return value, opaque, false
}

type displayedOption struct {
	value, detail string
	muted         bool
}

func optionDisplay(op client.Option, d optionDraft, models []client.ModelInfo, enum bool) displayedOption {
	v, opaque, useDefault := optionValue(op, d)
	if op.Format == "secret" {
		if v.Kind == client.StringScalar && d.secret || v.Kind == client.BoolScalar && v.Bool {
			return displayedOption{value: "set · hidden"}
		}
		return displayedOption{value: "not set", muted: true}
	}
	if v.Kind == client.MissingScalar && opaque == "" {
		return displayedOption{value: "not set", muted: true}
	}
	text := opaque
	if text == "" {
		text = optionScalarText(v)
		if !enum && !editAllowed(op, nil) && v.Kind == client.StringScalar {
			text = strconv.Quote(v.Text)
		}
	}
	if !enum && op.Type == "boolean" && v.Kind == client.BoolScalar {
		text = "off"
		if v.Bool {
			text = "on"
		}
	}
	if useDefault {
		text = "default " + text
	}
	var detail string
	if op.Format == "model" && v.Kind == client.StringScalar {
		model, level := projectModelChoice(v.Text)
		detail = "thinking " + level
		for _, m := range models {
			if m.ID == model && m.Name != "" {
				detail = m.Name + " · " + detail
				break
			}
		}
	}
	return displayedOption{content.Escape(text), content.Plain(detail), useDefault}
}

func optionScalarText(v client.Scalar) string {
	switch v.Kind {
	case client.StringScalar:
		return v.Text
	case client.NumberScalar:
		return v.Number
	case client.BoolScalar:
		return strconv.FormatBool(v.Bool)
	case client.NullScalar:
		return "null"
	default:
		return ""
	}
}

var projectThinking = [...]string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

func projectModelChoice(text string) (client.ModelID, string) {
	if i := strings.LastIndexByte(text, ':'); i > 0 && slices.Contains(projectThinking[:], text[i+1:]) {
		return client.ModelID(text[:i]), text[i+1:]
	}
	return client.ModelID(text), "off"
}

func (p *ProjectDetail) editOption(a *App, r Run) {
	pr, op, ok := heldOption(a.Model.Peek(), r.Target)
	if !ok {
		return
	}
	v, _, _ := optionValue(op, p.drafts.Peek()[projectField{r.Target.Project, r.Target.Option}])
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
		p.draft(a, r.Target, current, value)
	}
	if op.Format == "model" {
		p.pickOptionModel(a, r.Target, subtitle, v, set)
		return
	}
	if op.Format != "secret" {
		var choices []client.OptionChoice
		for _, ch := range pr.OptionChoices {
			if ch.Key == op.Key {
				choices = append(choices, ch)
			}
		}
		if len(choices) != 0 {
			slices.SortStableFunc(choices, func(a, b client.OptionChoice) int { return a.Index - b.Index })
			var initial string
			for _, ch := range choices {
				if ch.Value == v {
					initial = strconv.Itoa(ch.Index)
					break
				}
			}
			a.Pick(PickerOptions{Title: "Choice", Subtitle: subtitle, Label: "Filter choices", Noun: "choice", Initial: initial, Keep: r.Target,
				Rows: func(q string) []PickerRow {
					var rows []PickerRow
					for _, ch := range choices {
						row := PickerRow{ID: strconv.Itoa(ch.Index), Label: content.Plain(optionScalarText(ch.Value))}
						if row.Matches(q) {
							rows = append(rows, row)
						}
					}
					return rows
				}, Choose: func(row PickerRow) {
					for _, ch := range choices {
						if row.ID == strconv.Itoa(ch.Index) {
							set(ch.Value)
							return
						}
					}
				},
			})
			return
		}
		if op.Type == "boolean" {
			set(client.Scalar{Kind: client.BoolScalar, Bool: !v.Bool})
			return
		}
	}
	e := &projectOptionEditor{target: r.Target, label: content.Plain(title), problem: ui.NewSignal("").OwnedWrite()}
	if op.Format == "secret" {
		e.secret = ui.NewSignal("").OwnedWrite()
	} else {
		value := optionScalarText(v)
		e.field = NewModalField(ModalFieldOptions{Context: keys.Field, Text: value, Label: e.label,
			Variant: a.theme.Peek(), Selection: edit.Selection{Anchor: len(value), Head: len(value)}})
	}
	p.editing.Set(e)
}

func (p *ProjectDetail) pickOptionModel(a *App, target Target, subtitle string, value client.Scalar, set func(client.Scalar)) {
	model, thinking := projectModelChoice(value.Text)
	models := a.Model.SelectFunc(func(m *client.Model) []client.ModelInfo { return m.Models }, slices.Equal)
	if p.opts.Session.Client != nil {
		p.opts.Session.Client.RefreshCatalogue()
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
				text := row.ID
				if level != "off" {
					text += ":" + level
				}
				set(client.Scalar{Kind: client.StringScalar, Text: text})
			}
			draft(thinking)
			a.Pick(PickerOptions{Title: "Thinking", Subtitle: subtitle, Label: "Filter thinking levels", Noun: "level", Initial: thinking, Keep: target,
				Rows: func(q string) []PickerRow {
					var rows []PickerRow
					for _, level := range projectThinking {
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
	if c := p.opts.Session.Client; c != nil {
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
	v, problem := parseProjectOption(op, text)
	if problem != "" {
		e.problem.Set(problem)
		return
	}
	p.draft(a, e.target, op, v)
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

func parseProjectOption(op client.Option, text string) (client.Scalar, string) {
	if op.Format == "secret" && text == "" {
		return client.Scalar{}, "Enter a new secret, or reset the field to clear it."
	}
	if op.Type == "integer" || op.Type == "number" {
		text = strings.TrimSpace(text)
		_, err := strconv.ParseFloat(text, 64)
		valid := len(text) != 0 && (text[0] == '-' || text[0] >= '0' && text[0] <= '9') && json.Valid([]byte(text)) && err == nil
		if op.Type == "integer" && (!valid || strings.ContainsAny(text, ".eE")) {
			return client.Scalar{}, "Enter an integer."
		}
		if !valid {
			return client.Scalar{}, "Enter a finite number."
		}
		return client.Scalar{Kind: client.NumberScalar, Number: text}, ""
	}
	if op.MinLength > uint64(utf8.RuneCountInString(text)) {
		return client.Scalar{}, fmt.Sprintf("Use at least %d characters.", op.MinLength)
	}
	return client.Scalar{Kind: client.StringScalar, Text: text}, ""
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
