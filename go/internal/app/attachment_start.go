package app

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

func (u *AttachmentUI) installStart(s *startPage) { s.attachmentUI = u }

func (s *startPage) attachmentProject() client.ProjectID {
	if d := s.doc.StartDraft; d != nil {
		return d.AttachmentProject
	}
	return ""
}

func (s *startPage) attachmentSlot(project client.ProjectID) attachmentDraftSlot {
	return attachmentDraftSlot{s.Client, project, startAttachmentSlot}
}

func (s *startPage) keepAttachmentRefs(project client.ProjectID, refs []client.SnapshotRef) error {
	if s.setAttachments(project, refs) {
		return nil
	}
	return errAttachmentDraft
}

func (s *startPage) captureAttachments(project client.ProjectID, files []attachSnapshot) error {
	if project == "" || s.field == nil || s.attempt.Peek().id != "" || project != s.line.Peek().Project {
		return errAttachmentDraft
	}
	if old := s.attachmentProject(); old != "" && old != project {
		return errAttachmentDraft
	}
	return s.attachmentSlot(project).add(s.attachments.Peek(), files, func(refs []client.SnapshotRef) error {
		return s.keepAttachmentRefs(project, refs)
	})
}

func (s *startPage) pasteAttachment(a *App, clip ui.Clipboard) bool {
	taken, err := pasteAttachment(clip, func(f attachSnapshot) error {
		return s.captureAttachments(s.shown().Project, []attachSnapshot{f})
	})
	if err != nil {
		a.Say(err.Error())
	}
	return taken
}

func (s *startPage) attachmentRows(a *App, busy func() bool) {
	canRemove := func() bool { return !busy() }
	s.attachmentUI.draftRows(a, s.attachmentProject, s.attachments.Get, func() ([]client.AttachmentSnapshot, error) {
		return s.attachmentSlot(s.attachmentProject()).read(s.attachments.Peek())
	}, canRemove, func(i int) {
		project := s.attachmentProject()
		if err := s.attachmentSlot(project).remove(s.attachments.Peek(), i, func(refs []client.SnapshotRef) error {
			return s.keepAttachmentRefs(project, refs)
		}); err != nil {
			a.Say(err.Error())
		}
	})
}

func (s *startPage) attachmentPicker(a *App, owner *regionState, busy func() bool) {
	review := mountAttachmentReview(chooseAttachmentPath)
	startAttachmentButtons(a, func() bool {
		return a.active() == owner && !busy() && s.line.Get().Project != ""
	}, func(kind attachFileKind) {
		pinned := s.shown().Project
		review(kind, func(files []attachSnapshot) error {
			if a.page.Peek() != owner {
				return errAttachmentDraft
			}
			return s.captureAttachments(pinned, files)
		})
	})
}

// The Start receipt is only the destination, not proof of input. Keep the
// attachment draft until the exact first input has a host submission receipt.
func (s *startPage) observeAttachmentStart() {
	rows := s.Model.SelectFunc(func(m *client.Model) []client.Pending { return m.Outbox }, slices.Equal)
	ui.WatchFunc(rows.Get, func(rows, _ []client.Pending) {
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
					f.closeGroup()
					f.state.Buffer.Reset("")
					f.state.Select(0, 0)
					f.observeNative()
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
	}, slices.Equal)
}
