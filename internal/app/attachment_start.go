package app

import (
	"github.com/egoist/mygo/ui"

	"tau/internal/attachfiles"
	"tau/internal/client"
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

func (s *startPage) captureAttachments(project client.ProjectID, files []attachfiles.Snapshot) error {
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
	taken, err := pasteAttachment(clip, func(f attachfiles.Snapshot) error {
		return s.captureAttachments(s.shown().Project, []attachfiles.Snapshot{f})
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
	}, func(kind attachfiles.Kind) {
		pinned := s.shown().Project
		review(kind, func(files []attachfiles.Snapshot) error {
			if a.page.Peek() != owner {
				return errAttachmentDraft
			}
			return s.captureAttachments(pinned, files)
		})
	})
}
