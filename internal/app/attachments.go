package app

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

// AttachmentUI is owned by one paired shell. It captures device bytes into
// client-owned draft slots and displays validated reads; it never sends a write.
type AttachmentUI struct {
	Client  *client.Client
	Model   *ui.Store[client.Model]
	ctx     *ui.Context
	inspect func(string, func() attachmentPreview)
	media   map[attachmentMediaKey]*attachmentMedium
}

type attachmentMediaKey struct {
	project client.ProjectID
	id      client.SnapshotID
}

type attachmentMedium struct {
	thumb                               *ui.Signal[*ui.Bitmap]
	view                                *ui.Signal[attachmentPreview]
	waiting, decoding, inspectRequested bool
	data                                string
	kind                                client.AttachmentKind
}

// InstallAttachments mounts the session-local inspect dialog. Call it once in
// the paired assembly, then install the Start, Conversation and Decision seams.
func InstallAttachments(c *client.Client, model *ui.Store[client.Model]) *AttachmentUI {
	return &AttachmentUI{Client: c, Model: model, ctx: ui.Current(),
		inspect: mountAttachmentInspector(), media: make(map[attachmentMediaKey]*attachmentMedium)}
}

func (u *AttachmentUI) medium(project client.ProjectID, id client.SnapshotID) *attachmentMedium {
	k := attachmentMediaKey{project, id}
	if m := u.media[k]; m != nil {
		return m
	}
	m := &attachmentMedium{thumb: ui.NewSignal[*ui.Bitmap](nil), view: ui.NewSignal(attachmentPreview{})}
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
	m.kind, m.data = kind, data
	m.view.Set(attachmentPreview{}) // permits a cached device copy after a read failure
	if kind == client.AttachmentPNG {
		go func() {
			bitmap, _ := ui.DecodeBitmapScaled([]byte(data), 768)
			u.ctx.Post(func() { m.thumb.Set(bitmap) })
		}()
	}
}

func (u *AttachmentUI) remember(files []client.AttachmentSnapshot) {
	for _, f := range files {
		u.saveMedia(u.medium(f.Project(), f.Ref().ID), f.Kind(), f.Bytes())
	}
}

func (u *AttachmentUI) fetch(project client.ProjectID, id client.SnapshotID, m *attachmentMedium) {
	if m.waiting || m.kind != 0 {
		return
	}
	m.waiting = true
	complete := func(data client.AttachmentData, err error) {
		m.waiting = false
		if m.kind != 0 {
			return
		}
		if err != nil {
			m.view.Set(attachmentPreview{status: "Attachment unavailable."})
			return
		}
		u.saveMedia(m, data.Kind(), data.Bytes())
		if m.inspectRequested {
			u.decode(m)
		}
	}
	_, err := u.Client.GetAttachment(project, id, complete)
	if err != nil {
		complete(client.AttachmentData{}, err)
	}
}

func (u *AttachmentUI) open(project client.ProjectID, ref client.SnapshotRef, remote bool) {
	m := u.medium(project, ref.ID)
	u.inspect(ref.Name, m.view.Get)
	m.inspectRequested = true
	if m.kind != 0 {
		u.decode(m)
	} else if remote {
		m.view.Set(attachmentPreview{})
		u.fetch(project, ref.ID, m)
	} else {
		m.view.Set(attachmentPreview{status: "Device copy unavailable."})
	}
}

func (u *AttachmentUI) decode(m *attachmentMedium) {
	if m.decoding || m.view.Peek().ready {
		return
	}
	kind, data := m.kind, m.data
	m.decoding = true
	go func() {
		v := attachmentPreviewFromBytes(kind.MIME(), data)
		u.ctx.Post(func() { m.decoding = false; m.view.Set(v) })
	}()
}

func figureRef(f MarkdownFigure) client.SnapshotRef {
	name := f.Alt
	if strings.TrimSpace(name) == "" {
		name = "Figure"
	}
	return client.SnapshotRef{ID: f.ID, Name: name}
}

func (u *AttachmentUI) figure(project client.ProjectID, f MarkdownFigure) {
	u.remotePreview(project, figureRef(f), 180)
}

func (u *AttachmentUI) remotePreview(project client.ProjectID, ref client.SnapshotRef, height float32) {
	m := u.medium(project, ref.ID)
	mounted := true
	ui.OnCleanup(func() { mounted = false })
	ready := u.Model.Select(func(m *client.Model) bool {
		return m.Capabilities.GetAttachment && m.WriteReady()
	})
	ui.Watch(ready.Get, func(on, _ bool) {
		if on {
			u.ctx.Post(func() {
				if mounted {
					u.fetch(project, ref.ID, m)
				}
			})
		}
	})
	ui.Column().Style(style.Gap(4)).Children(func() {
		ui.DynamicOn(m.thumb.Get, func(b *ui.Bitmap) {
			if b != nil {
				ui.Image(b).Fit(ui.ScaleDown).Label(content.Escape(ref.Name)).
					Style(style.Height(height), style.Width(style.Percent(100)))
			}
		})
		ui.Button("Inspect " + content.Escape(ref.Name)).OnClick(func() { u.open(project, ref, true) })
		ui.Show(func() bool { return m.view.Get().status != "" }, func() { ui.Text(func() string { return m.view.Get().status }) })
	})
}
