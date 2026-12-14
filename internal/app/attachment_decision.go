package app

import (
	"errors"

	"github.com/egoist/mygo/ui"

	"tau/internal/attachfiles"
	"tau/internal/client"
	"tau/internal/content"
)

func (u *AttachmentUI) InstallDecision(o *DecisionOptions) {
	o.Attachments = u
	o.NoteImages = DecisionNoteImages{
		HasPaste: func(a *App) bool { return hasAttachmentPaste(a.ctx.Clipboard()) },
		Capture:  u.captureNote,
		Known:    u.known,
		Inspect:  func(_ *App, project client.ProjectID, ref client.SnapshotRef) { u.open(project, ref, true) },
	}
}

func decisionAttachmentSlot(ref client.DecisionRef) string { return "decision:" + string(ref.ID) }

func (u *AttachmentUI) noteSlot(ref client.DecisionRef) attachmentDraftSlot {
	return attachmentDraftSlot{u.Client, ref.Project, decisionAttachmentSlot(ref)}
}

func (u *AttachmentUI) captureNote(a *App, ref client.DecisionRef, done func(client.SnapshotRef, error)) {
	model := u.Model.Peek()
	if !model.Capabilities.PutAttachment || !model.Capabilities.GetAttachment {
		done(client.SnapshotRef{}, errors.New("This server does not support annotation screenshots"))
		return
	}
	slot := u.noteSlot(ref)
	var receipt client.SnapshotRef
	clip := a.ctx.Clipboard()
	if !hasAttachmentPaste(clip) {
		done(receipt, errors.New("Copy a PNG to the clipboard first."))
		return
	}
	_, err := pasteAttachment(clip, func(file attachfiles.Snapshot) error {
		old, err := u.Client.LoadCaptures(slot.project, slot.name)
		if err != nil {
			return err
		}
		return slot.add(captureRefs(old), []attachfiles.Snapshot{file}, func(refs []client.SnapshotRef) error {
			receipt = refs[len(refs)-1]
			return nil
		})
	})
	if err == nil {
		u.loadNoteMedia(ref)
	}
	done(receipt, err)
}

func (u *AttachmentUI) loadNoteMedia(ref client.DecisionRef) {
	slot := u.noteSlot(ref)
	if files, err := u.Client.LoadCaptures(slot.project, slot.name); err == nil {
		u.remember(files)
	}
}

func (u *AttachmentUI) noteCaptures(ref client.DecisionRef, refs [][]client.SnapshotRef) ([][]client.AttachmentSnapshot, error) {
	var any bool
	for _, group := range refs {
		any = any || len(group) != 0
	}
	if !any {
		return nil, nil
	}
	slot := u.noteSlot(ref)
	files, err := u.Client.LoadCaptures(slot.project, slot.name)
	if err != nil {
		return nil, err
	}
	result := make([][]client.AttachmentSnapshot, len(refs))
	for i, group := range refs {
		if result[i], err = selectAttachmentCaptures(group, files); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// A recorded answer releases the device's copy, not the hosted reference.
// Newer notes (including a note that shares the same snapshot) keep theirs.
func (u *AttachmentUI) releaseNoteCaptures(ref client.DecisionRef, remaining []noteDraft) {
	var refs []client.SnapshotRef
	for _, n := range remaining {
		refs = append(refs, n.Images...)
	}
	slot := u.noteSlot(ref)
	files, err := slot.read(refs)
	if err == nil {
		_ = u.Client.SaveCaptures(slot.project, slot.name, files)
	}
}

func (p *decisionPage) figureRenderer() func(MarkdownFigure) {
	u := p.opts.Attachments
	if u == nil {
		return nil
	}
	project := p.ref.Project
	return func(f MarkdownFigure) { p.trackImageFocus(u.figure(project, f)) }
}

func (p *decisionPage) recordedImages(project client.ProjectID, refs []client.SnapshotRef) {
	for _, ref := range refs {
		p.trackImageFocus(p.opts.Attachments.remotePreview(project, ref, ref.Name))
	}
}

func (p *decisionPage) trackImageFocus(button ui.Element) {
	button.OnFocus(func(focused bool) {
		if focused && p.basis != nil {
			p.basis.lastImageFocus = button
		}
	})
}

func (p *decisionPage) inspectFigure() bool {
	u := p.opts.Attachments
	if u == nil || p.basis == nil || p.basis.md == nil {
		return false
	}
	if row := p.focusedHistoryRow(); row.Historical {
		if f := p.basis.oldFigures[row.Target]; f.ID != "" {
			u.open(row.Version.Revision.Ref.Project, figureRef(f), true)
			return true
		}
		return false
	}
	for _, b := range p.basis.md.Blocks() {
		if b.Range.Start == p.reader.Peek().blockStart && b.figure.ID != "" {
			u.open(p.ref.Project, figureRef(b.figure), true)
			return true
		}
	}
	return false
}

func (p *decisionPage) noteEditorAttachments(e *decisionNoteEditor) {
	ui.Dynamic(func() {
		refs := e.images.Get()
		for i, ref := range refs {
			p.noteImages([]client.SnapshotRef{ref})
			if p.opts.Attachments != nil {
				ui.Button("Remove " + content.Escape(ref.Name)).KeepFocus().OnClick(func() {
					next := append([]client.SnapshotRef(nil), e.images.Peek()...)
					e.images.Set(append(next[:i], next[i+1:]...))
					p.keepEditor()
					if !p.drafts.bad && p.drafts.err.Peek() == "" {
						p.opts.Attachments.releaseNoteCaptures(p.ref, p.localNotes())
					}
				})
			}
		}
	})
}
