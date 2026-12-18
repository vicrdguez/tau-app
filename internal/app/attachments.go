package app

import (
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

// AttachmentUI is owned by one paired shell. It captures device bytes into
// client-owned draft slots and displays validated reads; it never sends a write.
type AttachmentUI struct {
	Client  *client.Client
	Model   *ui.Store[client.Model]
	ctx     *ui.Context
	inspect func(string, func() attachmentPreview)
	access  func() attachmentAccess
	media   map[attachmentMediaKey]*attachmentMedium
}

type attachmentMediaKey struct {
	project client.ProjectID
	id      client.SnapshotID
}

type attachmentMedium struct {
	thumb            *ui.Signal[*ui.Bitmap]
	view             *ui.Signal[attachmentPreview]
	read             *ui.Signal[attachmentRead]
	cancelRead       func()
	inlineUsers      int
	inspectRequested bool // a viewer is waiting on the read
	decoding         bool // full-size viewer only
	data             string
	kind             client.AttachmentKind
}

type attachmentRead uint8

const (
	attachmentUnread attachmentRead = iota
	attachmentReading
	attachmentReadFailed
	attachmentCached
)

type attachmentAccess uint8

const (
	attachmentOffline attachmentAccess = iota
	attachmentUnsupported
	attachmentOnline
)

// InstallAttachments mounts the session-local inspect dialog. Call it once in
// the paired assembly, then install the Start, Conversation and Decision seams.
func InstallAttachments(c *client.Client, model *ui.Store[client.Model]) *AttachmentUI {
	u := &AttachmentUI{Client: c, Model: model, ctx: ui.Current(),
		inspect: mountAttachmentInspector(), media: make(map[attachmentMediaKey]*attachmentMedium)}
	u.access = model.Select(func(m *client.Model) attachmentAccess {
		switch {
		case m.HandshakeAt.Present && !m.Capabilities.GetAttachment:
			return attachmentUnsupported
		case m.Capabilities.GetAttachment && m.WriteReady():
			return attachmentOnline
		default:
			return attachmentOffline
		}
	}).Get
	ui.Watch(u.access, func(access, prev attachmentAccess) {
		if prev == attachmentOnline && access != attachmentOnline {
			// The client can drop callbacks on disconnect or reauthorization.
			// Release those reads so an inline mount or viewer can try again.
			for k, m := range u.media {
				if m.cancelRead != nil {
					m.cancelRead()
					u.readFailed(k, m, attachmentUnread)
				}
			}
		}
	})
	return u
}

func (u *AttachmentUI) medium(project client.ProjectID, id client.SnapshotID) *attachmentMedium {
	k := attachmentMediaKey{project, id}
	if m := u.media[k]; m != nil {
		return m
	}
	m := &attachmentMedium{thumb: ui.NewSignal[*ui.Bitmap](nil), view: ui.NewSignal(attachmentPreview{}),
		read: ui.NewSignal(attachmentUnread)}
	u.media[k] = m
	return m
}

func (u *AttachmentUI) known(project client.ProjectID, ref client.SnapshotRef) *ui.Bitmap {
	if m := u.media[attachmentMediaKey{project, ref.ID}]; m != nil {
		return m.thumb.Get()
	}
	return nil
}

func (u *AttachmentUI) saveMedia(m *attachmentMedium, kind client.AttachmentKind, data string) {
	if m.kind != 0 {
		return
	}
	if m.cancelRead != nil {
		m.cancelRead()
		m.cancelRead = nil
	}
	m.kind, m.data = kind, data
	m.read.Set(attachmentCached)
	// Draft and readback controls use the existing compact cache, not the
	// column's rendition or the full-size viewer bitmap.
	if kind == client.AttachmentPNG {
		go func() {
			bitmap, _ := ui.DecodeBitmapScaled([]byte(data), 768)
			u.ctx.Post(func() { m.thumb.Set(bitmap) })
		}()
	}
	if m.inspectRequested {
		m.inspectRequested = false
		u.decode(m)
	}
}

func (u *AttachmentUI) remember(files []client.AttachmentSnapshot) {
	for _, f := range files {
		u.saveMedia(u.medium(f.Project(), f.Ref().ID), f.Kind(), f.Bytes())
	}
}

func (u *AttachmentUI) readFailed(k attachmentMediaKey, m *attachmentMedium, read attachmentRead) {
	m.cancelRead = nil
	m.read.Set(read)
	if m.inspectRequested {
		m.inspectRequested = false
		m.view.Set(attachmentPreview{status: "Attachment unavailable.", retry: &attachmentRetry{run: func() {
			u.inspectMedia(k, m)
		}}})
	}
}

func (u *AttachmentUI) fetch(k attachmentMediaKey, m *attachmentMedium) {
	if m.cancelRead != nil || m.kind != 0 {
		return
	}
	cancel, err := u.Client.GetAttachment(k.project, k.id, func(data client.AttachmentData, err error) {
		m.cancelRead = nil
		if err != nil {
			u.readFailed(k, m, attachmentReadFailed)
			return
		}
		u.saveMedia(m, data.Kind(), data.Bytes())
	})
	if err != nil {
		u.readFailed(k, m, attachmentReadFailed)
		return
	}
	m.cancelRead = cancel
	m.read.Set(attachmentReading)
}

func (u *AttachmentUI) open(project client.ProjectID, ref client.SnapshotRef, remote bool) {
	m := u.medium(project, ref.ID)
	u.inspect(ref.Name, m.view.Get)
	if remote {
		u.inspectMedia(attachmentMediaKey{project, ref.ID}, m)
	} else if m.kind != 0 {
		u.decode(m)
	} else {
		m.view.Set(attachmentPreview{status: "Device copy unavailable."})
	}
}

func (u *AttachmentUI) inspectMedia(k attachmentMediaKey, m *attachmentMedium) {
	if m.kind != 0 {
		u.decode(m)
		return
	}
	m.inspectRequested = true
	m.view.Set(attachmentPreview{})
	u.fetch(k, m)
}

func (u *AttachmentUI) decode(m *attachmentMedium) {
	if m.decoding || m.view.Peek().ready {
		return
	}
	kind, data := m.kind, m.data
	m.decoding = true
	m.view.Set(attachmentPreview{})
	go func() {
		v := attachmentPreviewFromBytes(kind.MIME(), data)
		u.ctx.Post(func() { m.decoding = false; m.view.Set(v) })
	}()
}
