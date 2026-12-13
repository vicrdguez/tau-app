package client

import (
	"fmt"
	"strings"
)

// The host validates the whole extension, not just the patch. A custom
// check can mention a secret or opaque value even in another field's error.
// Only a known plain extension can publish the host's free-form detail.
type optionDiagnostics struct {
	fields  map[string]Option
	private bool
}

func optionDiagnosticsFor(options []Option, ext ExtensionID) optionDiagnostics {
	d := optionDiagnostics{fields: make(map[string]Option)}
	for _, field := range options {
		if field.Key.Extension != ext {
			continue
		}
		d.fields[field.Key.Name] = field
		switch field.Type {
		case "string", "boolean", "integer", "number":
			d.private = d.private || field.Format == "secret" || field.ValueJSON != "" || field.DefaultJSON != ""
		default:
			d.private = true
		}
	}
	d.private = d.private || len(d.fields) == 0
	return d
}

func (m *Model) optionDiagnostics(project ProjectID, ext ExtensionID) optionDiagnostics {
	for _, p := range m.Projects {
		if p.ID == project {
			return optionDiagnosticsFor(p.Options, ext)
		}
	}
	return optionDiagnosticsFor(nil, ext)
}

var optionPointerName = strings.NewReplacer("~1", "/", "~0", "~")

func (d optionDiagnostics) problem(p Problem, request bool) Problem {
	if !d.private {
		return p
	}
	path := strings.TrimPrefix(p.Path, "/")
	prefix := "/"
	if request && strings.HasPrefix(path, "patch/") {
		path = strings.TrimPrefix(path, "patch/")
		prefix = "/patch/"
	}
	// Keep the schema property, not an instance's nested keys. For a
	// malformed request the known RPC fields are also safe locations.
	head, _, _ := strings.Cut(path, "/")
	field, known := d.fields[optionPointerName.Replace(head)]
	out := Problem{Message: "option does not fit"}
	if known || request && prefix == "/" && (head == "project" || head == "extension" || head == "patch") {
		out.Path = prefix + head
	}
	switch p.Keyword {
	case "required":
		out.Keyword, out.Message = "required", "required"
	case "format":
		out.Keyword, out.Message = "format", "invalid format"
		if field.Format == "model" {
			out.Message = "expected format model"
		}
	case "enum":
		out.Keyword, out.Message = "enum", "choose one of the listed values"
	case "type":
		out.Keyword, out.Message = "type", "invalid type"
		switch field.Type {
		case "object", "array", "string", "boolean", "integer", "number", "null":
			out.Message = "expected " + field.Type
		}
	case "minLength":
		out.Keyword, out.Message = "minLength", "value is too short"
	case "check":
		out.Keyword = "check"
	}
	if field.Format == "secret" && out.Keyword != "required" {
		out.Message = "The server refused this secret."
	}
	return out
}

// A read refusal has no trustworthy schema; for a write the caller supplies
// only identifiers from its own selection. Keep the code for outcome handling.
func optionRefusal(r Refusal, call string, project ProjectID, ext ExtensionID) Refusal {
	switch r.Code {
	case "unknown_call":
		r.Message = fmt.Sprintf("This server has no call %s; it may be older than this client.", call)
	case "unknown_project":
		r.Message = fmt.Sprintf("%s is gone from the server.", project)
	case "extension_not_loaded":
		r.Message = fmt.Sprintf("The server has no code for %s now.", ext)
	case "bad_options":
		r.Message = fmt.Sprintf("The options of %s do not fit.", ext)
	case "options_invalid":
		r.Message = fmt.Sprintf("%s can't start: its options are not all set or don't fit", ext)
	case "bad_request":
		if r.Message != "The body does not fit the call." {
			r.Message = "option details withheld."
		}
	case "unauthorized":
		switch r.Message {
		case "This Host or Origin is not allowed.", "Send a valid device token.", "The device was revoked.":
		default:
			r.Message = "Authorization was refused."
		}
	default:
		r.Message = "The server refused " + call + "."
	}
	return r
}

// Project before unauthorized notices, Outbox settlement and its detail rows
// can consume the refusal. Neither this projection nor its privacy flag is
// part of the request body, retry policy or receipt matching.
func (m *Model) projectOptionRefusal(call writeCall, refusal *refusalRead) {
	p, ok := pendingByID(m, call.ID)
	if !ok {
		return
	}
	var ext ExtensionID
	switch {
	case call.Kind == "setOptions":
		ext = p.OptionExtension
	case call.Kind == "create" && refusal.Refusal.Code == "options_invalid":
		ext = p.StartWorkflow
	default:
		return
	}
	d := m.optionDiagnostics(p.Conv.Project, ext)
	d.private = d.private || p.optionPrivate
	if d.private || refusal.Refusal.Code == "options_invalid" {
		refusal.Refusal = optionRefusal(refusal.Refusal, call.Kind, p.Conv.Project, ext)
	}
	for i, problem := range refusal.Problems {
		refusal.Problems[i] = d.problem(problem, refusal.Refusal.Code == "bad_request")
	}
}
