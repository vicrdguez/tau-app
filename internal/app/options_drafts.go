package app

import (
	"fmt"
	"maps"
	"slices"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/projectopts"
)

type projectExtension struct {
	project client.ProjectID
	ext     client.ExtensionID
}

func (p *ProjectDetail) restoreDrafts() {
	file := p.opts.Drafts
	if !file.Bound() {
		return
	}
	raw, err := file.Read()
	if err == nil {
		if raw == nil {
			return
		}
		if drafts, err := projectopts.Decode(raw); err == nil {
			p.drafts.Set(drafts)
			return
		}
	}
	p.draftErr = "Option drafts on this device couldn't be read."
}

func (p *ProjectDetail) persistDrafts(a *App) {
	file := p.opts.Drafts
	if !file.Bound() || p.draftErr != "" {
		return
	}
	raw := p.drafts.Peek().Encode(a.Model.Peek().Projects)
	if err := file.Write(raw); err != nil {
		a.Say("Could not keep option drafts on this device.")
	}
}

func (p *ProjectDetail) draft(a *App, id client.ProjectID, op client.Option, v client.Scalar) {
	drafts, persist := p.drafts.Peek().WithEdit(id, op, v)
	p.drafts.Set(drafts)
	if persist {
		p.persistDrafts(a)
	}
}

// DraftCount is the reactive count for the displayed Project route; other
// routes don't borrow that project's save command or status.
func (p *ProjectDetail) DraftCount(a *App) int {
	if r := a.Route(); r.Kind == RouteProject {
		return p.drafts.Get().Count(r.Project, "")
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
	receipt projectopts.Receipt
	state   string
}

func (p *ProjectDetail) sendProject(a *App, w client.Write, attempt projectAttempt) bool {
	if p.opts.Client == nil {
		a.Say("offline · write when connected")
		return false
	}
	id, err := p.opts.Client.Send(w)
	if err != nil || id == "" {
		if err != nil {
			a.Say(content.Plain(err.Error()))
		}
		return false
	}
	attempts := maps.Clone(p.attempts.Peek())
	attempt.state = client.WriteSending
	attempt.receipt = attempt.receipt.Sent(id)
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
	patches, unavailable := p.drafts.Peek().Patches(pr, func(ext client.ExtensionID) bool {
		return p.extensionWriteState(id, ext) != ""
	})
	if unavailable {
		a.Say("Some drafted options are no longer available. Their drafts are kept.")
	}
	for _, patch := range patches {
		p.sendProject(a, patch.Write, projectAttempt{project: id, ext: patch.Write.Extension, kind: "setOptions", receipt: patch.Receipt})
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
				if drafts, ok := p.drafts.Peek().Acknowledge(attempt.receipt, r); ok {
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
	if id == "" || p.opts.Client == nil {
		return
	}
	if err := p.opts.Client.Retry(id); err != nil {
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
