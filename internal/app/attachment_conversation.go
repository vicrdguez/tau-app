package app

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/attachfiles"
	"tau/internal/client"
)

// InstallConversation connects the existing draft store to client captures.
// Recovery.RestoreInput should continue to use options.Drafts.RestoreInput.
func (u *AttachmentUI) InstallConversation(options *ConversationOptions) {
	options.Attachments = u
	drafts := options.Drafts
	drafts.attachments = u
	outbox := u.Model.Field(func(m *client.Model) *[]client.Pending { return &m.Outbox })
	ui.WatchFunc(outbox.Get, func(rows, _ []client.Pending) {
		for _, p := range rows {
			if p.Kind != "input" || p.State != client.WriteDone && p.State != client.WriteRefused {
				continue
			}
			d := drafts.forRef(p.Conv).Peek()
			if d.Submission != p.ID {
				continue
			}
			if p.State == client.WriteRefused {
				d.Submission = ""
				_ = drafts.replace(p.Conv, d) // retain the draft and its copy
			} else if p.Submission != 0 {
				if err := drafts.replace(p.Conv, ConversationDraft{}); err == nil {
					_ = u.Client.SaveCaptures(p.Conv.Project, conversationAttachmentSlot(p.Conv), nil)
				}
			}
		}
	}, nil)
}

func conversationAttachmentSlot(ref client.ConvRef) string {
	return "conversation:" + strconv.FormatInt(int64(ref.ID), 10)
}

func (v *conversationView) attachmentSlot() attachmentDraftSlot {
	return attachmentDraftSlot{v.slot.opts.Client, v.ref.Project, conversationAttachmentSlot(v.ref)}
}

func (v *conversationView) setAttachmentRefs(refs []client.SnapshotRef) error {
	return v.slot.opts.Drafts.SetAttachments(v.ref, refs)
}

func (v *conversationView) pasteAttachment(clip ui.Clipboard) bool {
	taken, err := pasteAttachment(clip, func(f attachfiles.Snapshot) error {
		if v.draft.Peek().Submission != "" {
			return errAttachmentDraft
		}
		return v.attachmentSlot().add(v.draft.Peek().Attachments, []attachfiles.Snapshot{f}, v.setAttachmentRefs)
	})
	if err != nil {
		v.a.Say(err.Error())
	}
	return taken
}

func (v *conversationView) composerAttachments() {
	u := v.slot.opts.Attachments
	editable := func() bool { return v.draft.Get().Submission == "" }
	refs := ui.NewMemoFunc(func() []client.SnapshotRef { return v.draft.Get().Attachments }, slices.Equal)
	u.draftRows(v.a, func() client.ProjectID { return v.ref.Project }, refs.Get, func() ([]client.AttachmentSnapshot, error) {
		return v.attachmentSlot().read(refs.Peek())
	}, editable, func(i int) {
		if err := v.attachmentSlot().remove(refs.Peek(), i, v.setAttachmentRefs); err != nil {
			v.a.Say(err.Error())
		}
	})
	review := mountAttachmentReview(chooseAttachmentPath)
	ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
		attachmentButtons(editable, func(kind attachfiles.Kind) {
			review(kind, func(files []attachfiles.Snapshot) error {
				if v.a.page.Peek() != v.stage || !ui.Untrack(editable) {
					return errAttachmentDraft
				}
				return v.attachmentSlot().add(refs.Peek(), files, v.setAttachmentRefs)
			})
		})
	})
}
