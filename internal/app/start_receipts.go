package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/conversations"
)

func (s *startPage) observeReceipts(app *App) {
	// Observe the whole outbox first. That path may release the attachment
	// draft or end the attempt before the selected create is observed.
	rows := s.Model.SelectFunc(func(m *client.Model) []client.Pending { return m.Outbox }, slices.Equal)
	ui.WatchFunc(rows.Get, func(rows, _ []client.Pending) {
		s.settleAttachmentReceipts(rows)
	}, slices.Equal)

	var restored client.WriteID
	if draft := s.doc.StartDraft; draft != nil {
		restored = draft.Create
	}
	outcome := s.Model.Select(func(m *client.Model) client.Pending {
		id := s.attempt.Get().id
		if id == "" {
			id = restored
		}
		for _, row := range m.Outbox {
			if row.ID == id {
				return row
			}
		}
		return client.Pending{}
	})
	ui.Watch(outcome.Get, func(p, _ client.Pending) {
		if p.ID == "" || p.State == client.WriteSending {
			return
		}
		attempt := s.attempt.Peek()
		if p.ID == restored {
			restored = ""
			if attempt.id == "" && p.State == client.WriteUnknown {
				s.failure.Set(startNoReply(p.Conv.Project))
			}
			return
		}
		if attempt.id != p.ID {
			return
		}
		s.settleCreateReceipt(app, p, attempt)
	})
}

func (s *startPage) settleCreateReceipt(app *App, p client.Pending, attempt startAttempt) {
	current := app.page.Peek() == attempt.owner && app.Focus() == StageRegion
	if len(s.attachments.Peek()) != 0 {
		switch p.State {
		case client.WriteUnknown:
			s.attempt.Set(startAttempt{})
			s.failure.Set(startNoReply(p.Conv.Project))
		case client.WriteRefused:
			s.attempt.Set(startAttempt{})
			s.failure.Set("Start refused · " + p.Refusal.Message)
		}
		return
	}
	s.attempt.Set(startAttempt{})
	switch p.State {
	case client.WriteDone:
		if p.Started.ID == 0 {
			return
		}
		if s.opened != nil {
			s.opened(p.Started)
		}
		s.doc.LastProject = attempt.selection.Project
		if s.doc.LastWorkflow == nil {
			s.doc.LastWorkflow = make(map[client.ProjectID]startWith)
		}
		s.doc.LastWorkflow[s.doc.LastProject] = attempt.selection.startWith
		s.doc.StartDraft = nil
		s.attachments.Set(nil)
		s.save()
		s.reset.Set(s.reset.Peek() + 1)
		if current {
			app.Show(Route{Kind: RouteConversation, Conversation: p.Started})
		}
	case client.WriteUnknown:
		s.failure.Set(startNoReply(attempt.selection.Project))
	case client.WriteRefused:
		if p.Refusal.Code == "options_invalid" {
			s.failure.Set(fmt.Sprintf("%s can't start: its options are not all set or don't fit", attempt.selection.Workflow))
			if current {
				line := s.line.Peek()
				if p.OptionProblem.Extension != "" {
					line.option = startOptionKey(p.OptionProblem)
				}
				s.goToOption(app, line)
			}
		} else {
			s.failure.Set("Start refused · " + p.Refusal.Message)
		}
	}
	if current && p.State != client.WriteDone {
		s.resumeField(app, attempt.field)
	}
}

// A create receipt supplies the destination, not proof of input. Resolve the
// destination before checking inputs, regardless of their order in Outbox.
func (s *startPage) settleAttachmentReceipts(rows []client.Pending) {
	d := s.doc.StartDraft
	if d == nil || d.Create == "" || len(d.Attachments) == 0 {
		return
	}
	for _, p := range rows {
		if p.ID == d.Create && p.Started.ID != 0 && d.AttachmentConversation != p.Started {
			d.AttachmentConversation = p.Started
			s.save()
			if s.opened != nil {
				s.opened(p.Started)
			}
		}
	}
	if d.AttachmentConversation.ID == 0 {
		return
	}
	// Keep applying matching receipts in publication order, including
	// any that follow a match that already cleared the draft.
	for _, p := range rows {
		if p.Kind != "input" || p.Conv != d.AttachmentConversation {
			continue
		}
		in, ok := p.RecoveredDraft()
		if !ok || in.Text != d.Text || !slices.Equal(d.Attachments, captureRefs(in.Snapshots)) {
			continue
		}
		switch {
		case p.State == client.WriteDone && p.Submission != 0:
			if err := s.Client.SaveCaptures(d.AttachmentProject, startAttachmentSlot, nil); err != nil {
				s.failure.Set(err.Error())
				return
			}
			s.failure.Set("First input acknowledged.")
			s.attachments.Set(nil)
			s.doc.LastProject = d.Project
			s.doc.StartDraft = nil
			s.save()
			if f := s.field; f != nil {
				f.clearText()
			}
			s.attempt.Set(startAttempt{})
		case p.State == client.WriteRefused:
			s.attempt.Set(startAttempt{})
			s.failure.Set("First input refused · " + p.Refusal.Message + " · draft kept")
		case p.State == client.WriteUnknown:
			s.attempt.Set(startAttempt{})
			s.failure.Set("First input not acknowledged · check Outbox · draft kept")
		}
	}
}

func startNoReply(project client.ProjectID) string {
	return "? No reply · a conversation may have been created; it would show as “" + conversations.EmptyLabel + "” in " + string(project)
}
