package projectopts

import (
	"slices"
	"strconv"
	"strings"

	"tau/internal/client"
	"tau/internal/content"
)

func FindField(pr client.Project, key client.OptionKey) (client.Option, bool) {
	for _, op := range pr.Options {
		if op.Key == key {
			return op, true
		}
	}
	return client.Option{}, false
}

func AvailableField(pr client.Project, key client.OptionKey) (client.Option, bool) {
	if extensionMissing(pr, key.Extension) {
		return client.Option{}, false
	}
	return FindField(pr, key)
}

func extensionMissing(pr client.Project, ext client.ExtensionID) bool {
	return slices.ContainsFunc(pr.Extensions, func(e client.ProjectExtension) bool { return e.ID == ext && e.Missing })
}

func OrderedKeys(pr client.Project, catalogue []client.Extension) []client.OptionKey {
	var keys []client.OptionKey
	for _, op := range pr.Options {
		if !extensionMissing(pr, op.Key.Extension) {
			keys = append(keys, op.Key)
		}
	}
	workflow := func(id client.ExtensionID) bool {
		i := slices.IndexFunc(catalogue, func(e client.Extension) bool { return e.ID == id })
		return i >= 0 && catalogue[i].Workflow
	}
	// Workflows come first; within a kind keep the server's property order.
	slices.SortStableFunc(keys, func(a, b client.OptionKey) int {
		x, y := workflow(a.Extension), workflow(b.Extension)
		if x == y {
			return 0
		}
		if x {
			return -1
		}
		return 1
	})
	return keys
}

type FieldView struct {
	Value, Detail, SearchLabel string
	Muted, Edited              bool
}

// Describe separates what may be displayed verbatim (including opaque JSON)
// from what the row may expose to search. A secret-origin draft stays hidden
// even after the current schema stops identifying the field as secret.
func (d Drafts) Describe(project client.ProjectID, key client.OptionKey, op client.Option, models []client.ModelInfo, enum bool) FieldView {
	field := d.fields[fieldID{project, key}]
	view := FieldView{SearchLabel: content.Plain(key.Name), Edited: field.rev != 0}
	if field.secret && op.Format != "secret" {
		view.Value, view.Muted = "hidden", true
		return view
	}
	view.Value, view.Detail, view.Muted = display(op, field, models, enum)
	if op.Format == "secret" || (enum || Editable(op, nil)) && op.ValueJSON == "" && op.DefaultJSON == "" {
		view.SearchLabel += " " + view.Value + " " + view.Detail
	} else {
		view.Detail = ""
	}
	return view
}

func effectiveValue(op client.Option, d draft) (value client.Scalar, opaque string, useDefault bool) {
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

func display(op client.Option, d draft, models []client.ModelInfo, enum bool) (value, detail string, muted bool) {
	v, opaque, useDefault := effectiveValue(op, d)
	if op.Format == "secret" {
		if v.Kind == client.StringScalar && d.secret || v.Kind == client.BoolScalar && v.Bool {
			return "set · hidden", "", false
		}
		return "not set", "", true
	}
	if v.Kind == client.MissingScalar && opaque == "" {
		return "not set", "", true
	}
	text := opaque
	if text == "" {
		text = scalarText(v)
		if !enum && !Editable(op, nil) && v.Kind == client.StringScalar {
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
	if op.Format == "model" && v.Kind == client.StringScalar {
		model, level := splitModel(v.Text)
		detail = "thinking " + level
		for _, m := range models {
			if m.ID == model && m.Name != "" {
				detail = m.Name + " · " + detail
				break
			}
		}
	}
	return content.Escape(text), content.Plain(detail), useDefault
}

func scalarText(v client.Scalar) string {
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

func required(op client.Option) bool {
	if !op.Required {
		return false
	}
	if op.Format == "secret" {
		return op.Value.Kind != client.BoolScalar || !op.Value.Bool
	}
	return op.ValueJSON == "" && op.DefaultJSON == "" && op.Value.Kind == client.MissingScalar && op.Default.Kind == client.MissingScalar
}

func pathKey(path string) string {
	if strings.HasPrefix(path, "/") {
		key, _, _ := strings.Cut(path[1:], "/")
		return strings.NewReplacer("~1", "/", "~0", "~").Replace(key)
	}
	key, _, _ := strings.Cut(path, "/")
	return key
}

// Errors selects the field diagnostics. A correlated refusal replaces the
// extension's read diagnostics, even if that refusal named no fields.
func Errors(pr client.Project, op client.Option, refused []client.Problem, hasRefusal bool) []string {
	var lines []string
	appendProblem := func(e client.Problem) {
		if pathKey(e.Path) != op.Key.Name {
			return
		}
		text := e.Message
		if e.Keyword == "required" && required(op) {
			text = "required"
		}
		if text != "" && !slices.Contains(lines, text) {
			lines = append(lines, text)
		}
	}
	if hasRefusal {
		for _, e := range refused {
			appendProblem(e)
		}
	} else {
		for _, e := range pr.OptionErrors {
			if e.Extension == op.Key.Extension {
				appendProblem(e.Problem)
			}
		}
	}
	if required(op) && !slices.Contains(lines, "required") {
		lines = append(lines, "required")
	}
	return lines
}

func ProblemCounts(pr client.Project, ext client.ExtensionID) (unset, invalid int) {
	missing := map[string]bool{}
	for _, f := range pr.Options {
		if f.Key.Extension == ext && required(f) {
			missing[f.Key.Name] = true
		}
	}
	for _, e := range pr.OptionErrors {
		if e.Extension == ext && (e.Keyword != "required" || !missing[pathKey(e.Path)]) {
			invalid++
		}
	}
	return len(missing), invalid
}
