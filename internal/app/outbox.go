package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
)

// OpenOutbox can be used by the global command, palette and count tag. Its
// only route transition is the user's explicit Open command, never a reply.
func (r *Recovery) OpenOutbox(a *App) {
	if a.top.Peek() != nil || a.Route().Kind == RouteConnect {
		return
	}
	m := a.Model.Peek()
	var selected client.WriteID
	if len(m.Outbox) != 0 {
		selected = m.Outbox[0].ID
		if i := slices.IndexFunc(m.Outbox, func(p client.Pending) bool { return p.State == client.WriteUnknown }); i >= 0 {
			selected = m.Outbox[i].ID
		}
	}
	details := ui.NewSignal(false)
	a.Float(Float{
		Ctx: keys.Outbox, Title: "Outbox", Keep: Target{Write: selected},
		Head: func() { a.outboxHead() },
		Body: func() { a.outboxBody(details) },
		Foot: func() { r.outboxFoot(a) },
		Run: map[keys.CommandID]Handler{
			"outbox.keys": func(a *App, run Run) {
				if len(run.Keys) != 1 {
					return
				}
				switch run.Keys[0] {
				case "q", "<Esc>":
					a.CloseFloat()
				case "K":
					details.Set(!details.Peek())
				case "<CR>":
					r.openOutboxRow(a, run.Target.Write)
				case "j", "k":
					a.moveOutbox(run.Keys[0], run.Target.Write)
				}
			},
			"row.hide":      func(a *App, run Run) { r.forgetOutboxRow(a, run.Target.Write) },
			"recover.retry": func(a *App, run Run) { r.RetryWrite(a, run.Target.Write) },
		},
		Why: func(a *App, run Run) string {
			switch run.Command {
			case "recover.retry":
				return r.RetryWhy(a, run.Target.Write)
			case "row.hide":
				return r.outboxRowWhy(a, run.Target.Write, false)
			case "outbox.keys":
				if len(run.Keys) == 1 && run.Keys[0] == "<CR>" {
					return r.outboxRowWhy(a, run.Target.Write, true)
				}
			}
			return ""
		},
	})
}

func (r *Recovery) outboxRowWhy(a *App, id client.WriteID, open bool) string {
	return a.Model.Select(func(m *client.Model) string {
		p, ok := pendingWrite(m.Outbox, id)
		if !ok {
			return "no write selected"
		}
		if open {
			to := outboxRoute(p)
			if to.Kind == RouteConnect || a.pages.screen(to.Kind).View == nil {
				return "nothing to open"
			}
			if p.CanOpenDraft && r.RestoreInput == nil {
				return "the draft editor is not available"
			}
		}
		return ""
	}).Get()
}

func outboxRoute(p client.Pending) Route {
	switch {
	case p.Decision.ID != "":
		return Route{Kind: RouteDecision, Decision: p.Decision}
	case p.Conv.IsServerChat():
		return Route{Kind: RouteAssistant}
	case p.Kind == "create":
		if p.Started.ID != 0 {
			return Route{Kind: RouteConversation, Conversation: p.Started}
		}
		return Route{Kind: RouteStart, Project: p.Conv.Project}
	case p.Conv.ID != 0:
		return Route{Kind: RouteConversation, Conversation: p.Conv}
	case p.Conv.Project != "":
		return Route{Kind: RouteProject, Project: p.Conv.Project}
	}
	return Route{}
}

func (r *Recovery) openOutboxRow(a *App, id client.WriteID) {
	m := a.Model.Peek()
	p, ok := pendingWrite(m.Outbox, id)
	if !ok {
		a.Say("no write selected")
		return
	}
	to := outboxRoute(p)
	if to.Kind == RouteConnect || a.pages.screen(to.Kind).View == nil {
		a.Say("nothing to open")
		return
	}
	if p.CanOpenDraft {
		if saved, err := r.client.Restore(client.RefusedOnly(p), r.RestoreInput); err != nil {
			if saved {
				a.Say("draft saved · could not remove the outbox entry")
			} else {
				a.Say("could not restore the input · the current draft and outbox entry were kept")
			}
			return
		}
	}
	a.Navigate(to)
	if p.State == client.WriteRefused && !p.CanOpenDraft {
		if err := r.client.Forget(id); err != nil {
			a.Say("the outbox entry could not be cleared on this device")
		}
	}
}

func (r *Recovery) forgetOutboxRow(a *App, id client.WriteID) {
	m := a.Model.Peek()
	at := slices.IndexFunc(m.Outbox, func(p client.Pending) bool { return p.ID == id })
	if at < 0 {
		return
	}
	if err := r.client.Forget(id); err != nil {
		a.Say("the outbox entry could not be forgotten on this device")
		return
	}
	delete(r.sent, id)
	m = a.Model.Peek()
	next := Target{}
	if len(m.Outbox) != 0 {
		next.Write = m.Outbox[min(at, len(m.Outbox)-1)].ID
	}
	a.SetTarget(FloatRegion, next)
	a.Say("forgotten on this device · nothing was sent")
}

func (a *App) moveOutbox(key keys.Key, from client.WriteID) {
	m := a.Model.Peek()
	if len(m.Outbox) == 0 {
		return
	}
	i := slices.IndexFunc(m.Outbox, func(p client.Pending) bool { return p.ID == from })
	if key == "j" {
		i = min(i+1, len(m.Outbox)-1)
	} else {
		i = max(0, i-1)
	}
	a.SetTarget(FloatRegion, Target{Write: m.Outbox[i].ID})
}

// OutboxUnknown is the count used both here and by the sidebar/bottom '?'
// tag. A still-open verdict is no longer an unknown outcome.
func (a *App) OutboxUnknown() int {
	return a.Model.Select(func(m *client.Model) int {
		count := 0
		for _, p := range m.Outbox {
			if p.State == client.WriteUnknown {
				count++
			}
		}
		return count
	}).Get()
}

func (a *App) outboxHead() {
	ui.Row().Style(style.Align(style.Center), style.MinHeight(24), style.Gap(10)).Children(func() {
		a.text("Outbox", "float.title", "fg.default")
		a.text("every write, kept until done", "ui.small", "fg.muted").Style(style.MinWidth(0), style.SingleLine(true))
		ui.Box().Style(style.Grow(1), style.MinWidth(0))
		ui.Text(func() string { return fmt.Sprintf("%d without a reply", a.OutboxUnknown()) }).
			Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.muted")), style.Shrink(0))
	})
}

func (a *App) outboxBody(details *ui.Signal[bool]) {
	s := a.panel.Peek().modal.region
	rows := a.Model.Field(func(m *client.Model) *[]client.Pending { return &m.Outbox })
	ui.Column().Style(style.PaddingTop(5)).Children(func() {
		ui.ForStore(rows, func(p client.Pending) client.WriteID { return p.ID }, func(row *ui.Store[client.Pending]) {
			a.outboxRow(s, row)
		})
		ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
			a.text("No writes in the outbox.", "ui", "fg.alt").Style(style.Height(30), style.PaddingX(24))
		})
		ui.Show(details.Get, func() {
			ui.Text(func() string {
				p, _ := pendingWrite(rows.Get(), s.target.Get().Write)
				if p.ID == "" {
					return ""
				}
				return a.outboxDetails(p)
			}).Style(Type("mono.small").Style(), style.TextColor(a.paint("fg.alt")), style.PaddingX(24), style.PaddingY(6))
		})
	})
}

func (a *App) outboxRow(s *regionState, row *ui.Store[client.Pending]) {
	id := row.Get().ID
	selected := func() bool { return s.target.Get().Write == id }
	destination := func(p client.Pending) (string, client.ConversationID) {
		if p.Conv.IsServerChat() {
			return assistantTitle, 0
		}
		project, id := p.Conv.Project, p.Conv.ID
		if p.Decision.Project != "" {
			project = p.Decision.Project
		}
		if p.Decision.ID != "" {
			id = 0
		}
		return content.Plain(string(project)), id
	}
	name := func() string {
		p := row.Get()
		label, id := destination(p)
		name := strings.Join(nonempty(p.Kind, label), " · ")
		if id != 0 {
			name += fmt.Sprintf(" #%d", id)
		}
		return name
	}
	el := ui.Row().Role(ui.RoleButton).Label(name).TabStop(false).
		OnClick(func() {
			if a.active() == s {
				s.target.Set(Target{Write: id})
			}
		}).Style(style.MinHeight(30), style.PaddingX(22), style.Align(style.Center), style.Gap(12)).
		Style(a.recoverySelection(selected)...).Children(func() {
		ui.Row().Style(style.Width(14), style.Shrink(0), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool { return row.Get().State == client.WriteUnknown }, func() {
				ui.Row().Style(style.Size(11), style.Align(style.Center), style.Justify(style.Center),
					style.Radius(6), style.BorderWidth(1), style.BorderColor(a.paint("state.unknown"))).Children(func() {
					a.text("?", "mono.small", "state.unknown").Style(style.FontSize(8)).AccessHidden(true)
				})
			})
		})
		ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Text(func() string { return row.Get().Kind }).Style(Type("ui").Style(), style.TextColor(a.paint("fg.default")))
			ui.Show(func() bool { label, _ := destination(row.Get()); return label != "" }, func() {
				a.text("·", "ui", "fg.muted")
				ui.Text(func() string { label, _ := destination(row.Get()); return label }).
					Style(Type("ui").Style(), style.TextColor(a.paint("kind.worker")), style.MinWidth(0), style.SingleLine(true))
			})
			ui.Show(func() bool { _, id := destination(row.Get()); return id != 0 }, func() {
				ui.Text(func() string { _, id := destination(row.Get()); return fmt.Sprintf("#%d", id) }).
					Style(Type("mono.small").Style(), style.TextColor(a.paint("kind.literal")), style.Shrink(0))
			})
			a.outboxSubject(row)
		})
		ui.Text(func() string { return a.outboxState(row.Get()) }).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")),
			style.Width(func() float32 { return min(340, a.StageWidth()*0.46) }), style.Shrink(0))
		ui.Text(func() string { return recoveryClock(row.Get().At) }).Style(Type("mono.small").Style(),
			style.TextColor(a.paint("fg.muted")), style.Width(44), style.Shrink(0), style.SingleLine(true))
	})
	ui.Watch(selected, func(on, _ bool) {
		if on {
			el.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
}

func (a *App) outboxSubject(row *ui.Store[client.Pending]) {
	ref := row.Get().Decision
	if ref.ID != "" {
		title := func() string {
			return a.Model.Select(func(m *client.Model) string {
				for _, d := range m.Inbox {
					if d.Ref == ref && d.Title != "" {
						return content.Plain(d.Title)
					}
				}
				return content.Plain(recoveryDecision(m, ref).Title)
			}).Get()
		}
		a.text("·", "ui", "fg.muted")
		ui.Show(func() bool { return title() != "" }, func() {
			ui.Text(title).Style(Type("ui").Style(), style.TextColor(a.paint("fg.default")), style.SingleLine(true), style.MinWidth(0))
		})
		ui.Text(func() string {
			if n := decisionNumber(ref.ID); title() != "" && n != "" {
				return n
			}
			return content.Plain(string(ref.ID))
		}).Style(Type("mono.small").Style(), style.TextColor(a.paint("kind.literal")), style.Shrink(0))
	} else if draft, ok := row.Get().InputDraft(); ok && draft.Text != "" {
		a.text("·", "ui", "fg.muted")
		a.text(content.Plain(strings.SplitN(draft.Text, "\n", 2)[0]), "ui", "fg.default").Style(style.SingleLine(true), style.MinWidth(0))
	}
}

func (r *Recovery) outboxFoot(a *App) {
	a.recoveryFoot(func() {
		a.Chip("outbox.keys", ChipOptions{Region: FloatRegion, Design: "<CR>", Label: "open"})
		ui.Show(func() bool {
			id := a.Target(FloatRegion).Write
			return r.RetryWhy(a, id) == ""
		}, func() { a.Chip("recover.retry", ChipOptions{Region: FloatRegion, Label: "retry"}) })
		a.Chip("row.hide", ChipOptions{Region: FloatRegion, Label: "forget"})
		a.Chip("outbox.keys", ChipOptions{Region: FloatRegion, Design: "<Esc>", Label: "closes"})
	})
}

func (a *App) outboxDetails(p client.Pending) string {
	line := a.outboxState(p)
	parts := nonempty(line)
	if in, ok := p.InputDraft(); ok {
		switch in.Mode {
		case client.Steer:
			parts = append(parts, "steer")
		case client.FollowUp:
			parts = append(parts, "follow-up")
		}
		parts = append(parts, literalLines(in.Text))
		for _, ref := range in.Attachments {
			parts = append(parts, content.Plain(ref.Name))
		}
	}
	if p.State == client.WriteRefused {
		problems := a.Model.Select(func(m *client.Model) string {
			var lines []string
			for _, issue := range m.WriteProblems {
				if issue.ID == p.ID {
					lines = append(lines, strings.Join(nonempty(recoveryMessage(issue.Path), recoveryMessage(issue.Message)), ": "))
				}
			}
			return strings.Join(lines, "\n")
		}).Get()
		parts = append(parts, nonempty(problems)...)
	}
	return strings.Join(parts, "\n")
}

func (a *App) manualRetryCopy() string {
	for _, b := range a.Keymap().ActiveBindings(keys.Outbox, keys.OutboxMode) {
		if b.Command == "recover.retry" {
			return "not sent automatically · " + keys.Display(b.Sequence) + " retries"
		}
	}
	return "not sent automatically"
}

func (a *App) outboxState(p client.Pending) string {
	switch p.State {
	case client.WriteWaiting:
		if p.RetryMode == client.RetryManual {
			return a.manualRetryCopy()
		}
		return "waiting for the server"
	case client.WriteSending:
		return "sending…"
	case client.WriteDone:
		return "done"
	case client.WriteRefused:
		switch p.Refusal.Code {
		case "conflict":
			if p.Kind == "answer" {
				return "not recorded · answered with other fields"
			}
		case "not_open":
			return "not recorded · this request is no longer open"
		case "too_large":
			return "Over 1 MiB · the server refused it · nothing was done"
		case "bad_request":
			return "The server did not accept the request: " + recoveryMessage(p.Refusal.Message)
		}
		if p.Refusal.Message != "" {
			return recoveryMessage(p.Refusal.Message)
		}
		return "refused"
	case client.WriteNotRecorded:
		return "not recorded · this request is still open"
	case client.WriteUnknown:
		switch p.Kind {
		case "answer":
			return "no reply · open the decision to send it again"
		case "create":
			return "No reply · a conversation may have been created · try again from the start page"
		case "stop":
			return "No reply · the run may have stopped"
		}
		switch p.RetryMode {
		case client.RetrySetAgain:
			return "may not have been applied · set it again"
		case client.RetryManual:
			return "no reply · " + a.manualRetryCopy()
		}
		return "no reply"
	}
	return ""
}
