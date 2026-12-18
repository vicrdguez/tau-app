package projectopts

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"tau/internal/client"
	"tau/internal/content"
)

func HasChoices(choices []client.OptionChoice, key client.OptionKey) bool {
	return slices.ContainsFunc(choices, func(ch client.OptionChoice) bool { return ch.Key == key })
}

func Editable(op client.Option, choices []client.OptionChoice) bool {
	if op.Format == "model" || op.Format == "secret" || HasChoices(choices, op.Key) {
		return true
	}
	switch op.Type {
	case "boolean", "string", "number", "integer":
		return true
	default:
		return false
	}
}

func (d Drafts) EditBlock(project client.ProjectID, op client.Option) string {
	if d.fields[fieldID{project, op.Key}].secret && op.Format != "secret" {
		return "the option schema changed · reset the hidden draft first"
	}
	return ""
}

type EditKind uint8

const (
	EditText EditKind = iota
	EditSecret
	PickModel
	PickChoice
	ToggleBool
)

type EditPlan struct {
	Kind     EditKind
	Initial  string // plain input text or the selected choice ID
	Model    client.ModelID
	Thinking string
	Choices  []Choice
	Toggled  client.Scalar
}

type Choice struct {
	ID, Label string
	Value     client.Scalar
}

// Editor picks the control and its safe initial state. No secret value is
// returned to a text buffer, including one whose schema used to be secret.
func (d Drafts) Editor(project client.ProjectID, op client.Option, choices []client.OptionChoice) (EditPlan, string) {
	if reason := d.EditBlock(project, op); reason != "" {
		return EditPlan{}, reason
	}
	if op.Format == "secret" {
		return EditPlan{Kind: EditSecret}, ""
	}
	v, _, _ := effectiveValue(op, d.fields[fieldID{project, op.Key}])
	if op.Format == "model" {
		model, level := splitModel(v.Text)
		return EditPlan{Kind: PickModel, Model: model, Thinking: level}, ""
	}
	var options []client.OptionChoice
	for _, ch := range choices {
		if ch.Key == op.Key {
			options = append(options, ch)
		}
	}
	if len(options) != 0 {
		slices.SortStableFunc(options, func(a, b client.OptionChoice) int { return a.Index - b.Index })
		plan := EditPlan{Kind: PickChoice}
		for _, ch := range options {
			id := strconv.Itoa(ch.Index)
			plan.Choices = append(plan.Choices, Choice{id, content.Plain(scalarText(ch.Value)), ch.Value})
			if plan.Initial == "" && ch.Value == v {
				plan.Initial = id
			}
		}
		return plan, ""
	}
	if op.Type == "boolean" {
		return EditPlan{Kind: ToggleBool, Toggled: client.Scalar{Kind: client.BoolScalar, Bool: !v.Bool}}, ""
	}
	return EditPlan{Kind: EditText, Initial: scalarText(v)}, ""
}

func ThinkingLevels() [7]string {
	return [...]string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
}

func splitModel(text string) (client.ModelID, string) {
	levels := ThinkingLevels()
	if i := strings.LastIndexByte(text, ':'); i > 0 && slices.Contains(levels[:], text[i+1:]) {
		return client.ModelID(text[:i]), text[i+1:]
	}
	return client.ModelID(text), "off"
}

func ModelValue(model client.ModelID, level string) client.Scalar {
	text := string(model)
	if level != "off" {
		text += ":" + level
	}
	return client.Scalar{Kind: client.StringScalar, Text: text}
}

func ParseInput(op client.Option, text string) (client.Scalar, string) {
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
