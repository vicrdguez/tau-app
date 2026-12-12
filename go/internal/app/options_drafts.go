package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/local"
)

type projectField struct {
	project client.ProjectID
	key     client.OptionKey
}

type projectExtension struct {
	project client.ProjectID
	ext     client.ExtensionID
}

type optionDraft struct {
	value  client.Scalar
	rev    uint64 // distinguish a new edit made while the earlier patch was in flight
	secret bool
}

type projectDraftDocument struct {
	Drafts []keptOptionDraft `json:"drafts"`
}

// Store only values known to be non-secret (a secret reset is also kept in
// memory). The client separately owns the private exact-body write outbox.
// Use an explicit record rather than serializing the in-memory draft map.
type keptOptionDraft struct {
	Project client.ProjectID   `json:"project"`
	Ext     client.ExtensionID `json:"extension"`
	Name    string             `json:"key"`
	Value   client.Scalar      `json:"value"`
}

func (p *ProjectDetail) restoreDrafts() {
	s := p.opts.Session.Server
	if s.URL() == "" {
		return
	}
	raw, err := s.Read(local.ProjectOptions)
	if err != nil {
		p.draftErr = "Option drafts on this device couldn't be read."
		return
	}
	if raw == nil {
		return
	}
	var saved projectDraftDocument
	if json.Unmarshal(raw, &saved) != nil {
		p.draftErr = "Option drafts on this device couldn't be read."
		return
	}
	drafts := make(map[projectField]optionDraft, len(saved.Drafts))
	for _, ds := range saved.Drafts {
		if ds.Project == "" || ds.Ext == "" || ds.Name == "" || ds.Value.Kind < client.NullScalar || ds.Value.Kind > client.NumberScalar {
			continue
		}
		p.serial++
		drafts[projectField{ds.Project, client.OptionKey{Extension: ds.Ext, Name: ds.Name}}] = optionDraft{ds.Value, p.serial, false}
	}
	p.drafts.Set(drafts)
}

func (p *ProjectDetail) persistDrafts(a *App) {
	s := p.opts.Session.Server
	if s.URL() == "" || p.draftErr != "" {
		return
	}
	var keep []keptOptionDraft
	for id, d := range p.drafts.Peek() {
		if d.secret {
			continue
		}
		// A refreshed schema may newly identify a previously non-secret field.
		if pr, ok := projectByID(a.Model.Peek(), id.project); ok {
			if field, ok := projectOption(pr, id.key); ok && field.Format == "secret" {
				continue
			}
		}
		keep = append(keep, keptOptionDraft{id.project, id.key.Extension, id.key.Name, d.value})
	}
	slices.SortFunc(keep, func(a, b keptOptionDraft) int {
		if a.Project != b.Project {
			return strings.Compare(string(a.Project), string(b.Project))
		}
		if a.Ext != b.Ext {
			return strings.Compare(string(a.Ext), string(b.Ext))
		}
		return strings.Compare(a.Name, b.Name)
	})
	raw, _ := json.Marshal(projectDraftDocument{Drafts: keep})
	if err := s.Write(local.ProjectOptions, raw); err != nil {
		a.Say("Could not keep option drafts on this device.")
	}
}

func (p *ProjectDetail) draft(a *App, t Target, op client.Option, v client.Scalar) {
	p.serial++
	drafts := maps.Clone(p.drafts.Peek())
	drafts[projectField{t.Project, t.Option}] = optionDraft{v, p.serial, op.Format == "secret"}
	p.drafts.Set(drafts)
	if op.Format != "secret" {
		p.persistDrafts(a)
	}
}

func (p *ProjectDetail) count(id client.ProjectID, ext client.ExtensionID) int {
	n := 0
	for key := range p.drafts.Get() {
		if key.project == id && (ext == "" || key.key.Extension == ext) {
			n++
		}
	}
	return n
}

// DraftCount is the reactive count for the displayed Project route; other
// routes don't borrow that project's save command or status.
func (p *ProjectDetail) DraftCount(a *App) int {
	if r := a.Route(); r.Kind == RouteProject {
		return p.count(r.Project, "")
	}
	return 0
}

func (p *ProjectDetail) BottomDrafts(a *App) {
	outcomes := a.Model.SelectFunc(func(m *client.Model) []client.Pending { return m.Outbox }, slices.Equal)
	ui.WatchFunc(outcomes.Get, func(rows, _ []client.Pending) { p.receiveProjectWrites(a, rows) }, slices.Equal)
	p.draftIndicator(a, func() int { return p.DraftCount(a) })
}

type projectAttempt struct {
	project client.ProjectID
	ext     client.ExtensionID
	kind    string
	fields  map[string]uint64 // versions, not another copy of the patch
	state   string
}

func (p *ProjectDetail) sendProject(a *App, w client.Write, attempt projectAttempt) bool {
	if p.opts.Session.Client == nil {
		a.Say("offline · write when connected")
		return false
	}
	id, err := p.opts.Session.Client.Send(w)
	if err != nil || id == "" {
		if err != nil {
			a.Say(content.Plain(err.Error()))
		}
		return false
	}
	attempts := maps.Clone(p.attempts.Peek())
	attempt.state = client.WriteSending
	attempts[id] = attempt
	p.attempts.Set(attempts)
	a.Say("sending…")
	return true
}

func (p *ProjectDetail) saveOptions(a *App, run Run) {
	id := run.Route.Project
	pr, present := projectByID(a.Model.Peek(), id)
	if !present {
		a.Say("gone from the server")
		return
	}
	patches := make(map[client.ExtensionID]map[string]client.Scalar)
	versions := make(map[client.ExtensionID]map[string]uint64)
	unavailable := false
	for field, draft := range p.drafts.Peek() {
		if field.project != id {
			continue
		}
		ext := field.key.Extension
		if p.extensionWriteState(id, ext) != "" {
			continue
		}
		option, found := projectOption(pr, field.key)
		if !found || slices.ContainsFunc(pr.Extensions, func(x client.ProjectExtension) bool { return x.ID == ext && x.Missing }) ||
			(option.Format == "secret") != draft.secret {
			unavailable = true
			continue
		}
		if patches[ext] == nil {
			patches[ext] = make(map[string]client.Scalar)
			versions[ext] = make(map[string]uint64)
		}
		patches[ext][field.key.Name] = draft.value
		versions[ext][field.key.Name] = draft.rev
	}
	if unavailable {
		a.Say("Some drafted options are no longer available. Their drafts are kept.")
	}
	for _, ext := range slices.Sorted(maps.Keys(patches)) {
		p.sendProject(a, client.SetOptions{Project: id, Extension: ext, Patch: patches[ext]},
			projectAttempt{project: id, ext: ext, kind: "setOptions", fields: versions[ext]})
	}
}

func (p *ProjectDetail) extensionWriteState(id client.ProjectID, ext client.ExtensionID) string {
	for _, attempt := range p.attempts.Get() {
		if attempt.project != id || attempt.ext != ext {
			continue
		}
		if attempt.state == client.WriteUnknown {
			return "no reply"
		}
		return "saving…"
	}
	return ""
}

func (p *ProjectDetail) receiveProjectWrites(a *App, rows []client.Pending) {
	if len(p.attempts.Peek()) == 0 {
		return
	}
	attempts := maps.Clone(p.attempts.Peek())
	changed := false
	for id, attempt := range attempts {
		i := slices.IndexFunc(rows, func(r client.Pending) bool { return r.ID == id })
		if i < 0 {
			// An explicitly forgotten write can't clear a draft.
			delete(attempts, id)
			changed = true
			continue
		}
		r := rows[i]
		if r.State == attempt.state {
			continue
		}
		changed = true
		attempt.state = r.State
		attempts[id] = attempt
		switch r.State {
		case client.WriteUnknown:
			a.Say("? " + attempt.kind + " · no reply")
		case client.WriteDone, client.WriteRefused:
			delete(attempts, id)
			scope := projectExtension{attempt.project, attempt.ext}
			if r.State == client.WriteDone {
				if len(attempt.fields) != 0 {
					drafts := maps.Clone(p.drafts.Peek())
					for name, savedRev := range attempt.fields {
						key := projectField{attempt.project, client.OptionKey{Extension: attempt.ext, Name: name}}
						if drafts[key].rev == savedRev {
							delete(drafts, key)
						}
					}
					p.drafts.Set(drafts)
					problems := maps.Clone(p.problems.Peek())
					delete(problems, scope)
					p.problems.Set(problems)
					p.persistDrafts(a)
				}
				if a.echo.Peek() == "sending…" {
					a.Say("")
				}
				continue
			}
			if r.Refusal.Code == "bad_options" && attempt.kind == "setOptions" {
				var fields []client.Problem
				for _, row := range a.Model.Peek().WriteProblems {
					if row.ID == id {
						fields = append(fields, row.Problem)
					}
				}
				problems := maps.Clone(p.problems.Peek())
				problems[scope] = fields
				p.problems.Set(problems)
			}
			m := a.Model.Peek()
			if binding, ok := m.BindConflict(id); ok {
				line := content.Plain(binding.Workdir) + " · a path on the server"
				if names := projectExtensionNames(binding.Extensions); names != "" {
					line += " · " + content.Plain(names)
				} else {
					line += " · no extensions"
				}
				a.Say(fmt.Sprintf("%s is already bound with other fields: %s", binding.Project, line))
			} else {
				a.Say(projectFailure(attempt.kind, attempt.project, attempt.ext, r.Refusal))
			}
		}
	}
	if changed {
		p.attempts.Set(attempts)
	}
}

func (p *ProjectDetail) retryProject(a *App, r Run) {
	id := p.retryID(a.Model.Peek(), r)
	if id == "" || p.opts.Session.Client == nil {
		return
	}
	if err := p.opts.Session.Client.Retry(id); err != nil {
		a.Say(content.Plain(err.Error()))
	}
}

func (p *ProjectDetail) retryID(m client.Model, r Run) client.WriteID {
	for i := len(m.Outbox) - 1; i >= 0; i-- {
		row := m.Outbox[i]
		if row.Conv.Project != r.Route.Project || !row.CanRetry {
			continue
		}
		switch row.Kind {
		case "setOptions":
			if r.Target.Option.Extension == "" || r.Target.Option.Extension == row.OptionExtension {
				return row.ID
			}
		case "bind", "addExtensions", "removeExtensions":
			return row.ID
		}
	}
	return ""
}

func projectFailure(kind string, project client.ProjectID, ext client.ExtensionID, refusal client.Refusal) string {
	message := content.Plain(refusal.Message)
	switch refusal.Code {
	case "unknown_call":
		return fmt.Sprintf("This server has no call %s; it may be older than this client.", kind)
	case "bad_request":
		return "The server did not accept the request: " + message
	case "extension_not_loaded":
		return fmt.Sprintf("The server has no code for %s now.", ext)
	case "bad_options":
		return fmt.Sprintf("The options of %s do not fit.", ext)
	case "conflict":
		if kind == "bind" {
			return fmt.Sprintf("%s is already bound with other fields: %s", project, message)
		}
	}
	if message != "" {
		return message
	}
	return "The server refused " + kind + "."
}
