package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func decodeConversations(project ProjectID, data []byte) (page[ConvRow], error) {
	return decodePage(data, func(o object) (ConvRow, error) {
		id := ConversationID(unsigned(o["conversation"]))
		if id == 0 {
			return ConvRow{}, errors.New("expected conversation ID")
		}
		row := ConvRow{Ref: ConvRef{project, id}, Name: str(o["name"])}
		state := RunState(str(o["state"]))
		switch state {
		case Idle, Running, Failed, Stopped:
			row.State = state
		}
		model := str(o["model"])
		if provider, id, _ := strings.Cut(model, "/"); provider != "" && id != "" {
			row.assignedModel = ModelID(model)
		}
		if state == Failed {
			row.runFailureReason = failureReason(str(o["runFailureReason"]))
		}
		x := obj(o["owner"])
		if conv, task := ConversationID(unsigned(x["conversationId"])), TaskID(unsigned(x["taskId"])); conv != 0 && task != 0 {
			row.Owner = Owner{Conv: conv, Task: task, Present: true}
		}
		return row, nil
	})
}

func decodeFaults(project ProjectID, data []byte) (page[Fault], error) {
	return decodePage(data, func(o object) (Fault, error) {
		task, conv := TaskID(unsigned(o["task"])), ConversationID(unsigned(o["conversation"]))
		if task == 0 || conv == 0 {
			return Fault{}, errors.New("expected fault task ID and conversation ID")
		}
		row := Fault{
			Task: task, Conv: ConvRef{project, conv}, Kind: str(o["kind"]),
			Error: str(o["error"]), EndedAt: stamp(o["endedAt"]),
		}
		if id := DecisionID(str(o["decision"])); id != "" {
			row.Decision = DecisionRef{project, id}
		}
		return row, nil
	})
}

func decodeProjects(data []byte) ([]Project, error) {
	p, err := decodePage(data, readProject)
	return p.Items, err
}

func readProject(o object) (Project, error) {
	id := ProjectID(str(o["project"]))
	if id == "" {
		return Project{}, errors.New("expected project ID")
	}
	row := Project{ID: id, Workdir: str(o["workdir"])}
	missing := map[ExtensionID]bool{}
	for _, x := range array(o["missing"]) {
		if name := ExtensionID(str(x)); name != "" {
			missing[name] = true
		}
	}
	seen := map[ExtensionID]bool{}
	for _, nameList := range []string{"extensions", "missing"} {
		for _, x := range array(o[nameList]) {
			if name := ExtensionID(str(x)); name != "" && !seen[name] {
				row.Extensions = append(row.Extensions, ProjectExtension{ID: name, Missing: missing[name]})
				seen[name] = true
			}
		}
	}
	return row, nil
}

func decodeExtensions(data []byte) ([]Extension, error) {
	p, err := decodePage(data, func(o object) (Extension, error) {
		id := ExtensionID(str(o["name"]))
		if id == "" {
			return Extension{}, errors.New("expected extension ID")
		}
		return Extension{ID: id, Workflow: yes(o["workflow"])}, nil
	})
	return p.Items, err
}

func decodeModels(data []byte) ([]ModelInfo, error) {
	p, err := decodePage(data, func(o object) (ModelInfo, error) {
		id := ModelID(str(o["model"]))
		if id == "" {
			return ModelInfo{}, errors.New("expected model ID")
		}
		return ModelInfo{ID: id, Name: str(o["name"]), ImageInput: yes(o["imageInput"])}, nil
	})
	return p.Items, err
}

type optionRead struct {
	Project ProjectID
	Options []Option
	Choices []OptionChoice
	Errors  []OptionError
}

func decodeOptions(project ProjectID, data []byte) (optionRead, error) {
	// Property order is part of the options page. Keep the schema raw until
	// readOptionFields can walk its properties in the order sent.
	var envelope struct {
		Items []struct {
			Extension ExtensionID
			Schema    json.RawMessage
			Value     json.RawMessage
			Errors    json.RawMessage
		}
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return optionRead{}, err
	}
	if envelope.Items == nil {
		return optionRead{}, errors.New("expected items array")
	}
	out := optionRead{Project: project}
	for i, item := range envelope.Items {
		if item.Extension == "" {
			return optionRead{}, fmt.Errorf("item %d: expected extension ID", i)
		}
		value, _ := decodeObject(item.Value)
		var schema map[string]json.RawMessage
		_ = json.Unmarshal(item.Schema, &schema)
		first := len(out.Options)
		if err := readOptionFields(&out, item.Extension, schema, value); err != nil {
			return optionRead{}, fmt.Errorf("options %s: %w", item.Extension, err)
		}
		var problems []any
		if json.Unmarshal(item.Errors, &problems) == nil && len(problems) != 0 {
			diagnostics := optionDiagnosticsFor(out.Options[first:], item.Extension)
			for name := range value {
				_, known := diagnostics.fields[name]
				diagnostics.private = diagnostics.private || !known
			}
			for _, p := range readProblems(problems) {
				out.Errors = append(out.Errors, OptionError{Extension: item.Extension, Problem: diagnostics.problem(p, false)})
			}
		}
	}
	return out, nil
}

// A successful patch contains the complete set of stored values for one
// extension. Missing fields are resets, not the submitted patch or defaults.
func decodeOptionValues(raw []byte) map[string]Scalar {
	result, err := decodeObject(raw)
	if err != nil {
		return nil
	}
	value := obj(result["value"])
	if value == nil {
		return nil
	}
	out := make(map[string]Scalar, len(value))
	for key, v := range value {
		out[key] = scalar(v, true)
	}
	return out
}

// The only visible value of a secret is the server's presence bit.
func optionValue(format string, value Scalar) Scalar {
	if format == "secret" && value.Kind != BoolScalar {
		return Scalar{}
	}
	return value
}

func readOptionFields(out *optionRead, ext ExtensionID, schema map[string]json.RawMessage, value object) error {
	d := json.NewDecoder(bytes.NewReader(schema["properties"]))
	d.UseNumber()
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil // no properties to display
	}
	var names []any
	_ = json.Unmarshal(schema["required"], &names)
	required := map[string]bool{}
	for _, n := range names {
		required[str(n)] = true
	}
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		name := str(tok)
		var field any
		if err := d.Decode(&field); err != nil {
			return err
		}
		f := obj(field)
		row := Option{
			Key: OptionKey{Extension: ext, Name: name}, Type: str(f["type"]), Format: str(f["format"]),
			Title: str(f["title"]), Help: str(f["description"]), Required: required[name], MinLength: unsigned(f["minLength"]),
			Value: optionValue(str(f["format"]), scalarField(value, name)), Default: scalarField(f, "default"),
		}
		if row.Format == "secret" {
			row.Default = Scalar{}
			row.SchemaJSON = optionJSON(map[string]string{"type": row.Type, "format": row.Format})
		} else {
			row.SchemaJSON = optionJSON(field)
			row.ValueJSON = compositeOptionJSON(value[name])
			row.DefaultJSON = compositeOptionJSON(f["default"])
			for i, value := range array(f["enum"]) {
				if v := scalar(value, true); v.Kind != MissingScalar {
					out.Choices = append(out.Choices, OptionChoice{Key: row.Key, Index: i, Value: v})
				}
			}
		}
		out.Options = append(out.Options, row)
	}
	return nil
}

func compositeOptionJSON(v any) string {
	switch v.(type) {
	case map[string]any, []any:
		return optionJSON(v)
	default:
		return ""
	}
}

func optionJSON(v any) string {
	raw, _ := json.Marshal(v) // all values came from the JSON decoder
	return string(raw)
}
