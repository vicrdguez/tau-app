package app

import (
	"fmt"
	"image/png"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/content"
)

type attachmentPreview struct {
	bitmap *ui.Bitmap
	text   string
	status string
	size   int
	ready  bool
}

func attachmentPreviewFromBytes(kind, data string) attachmentPreview {
	p := attachmentPreview{size: len(data), ready: true}
	switch kind {
	case "image/png":
		config, err := png.DecodeConfig(strings.NewReader(data))
		// The transport byte cap does not bound expanded pixel memory.
		// Keep the snapshot intact if it is too large to preview.
		if err != nil || config.Width <= 0 || config.Height > (32<<20)/config.Width {
			p.status = "Image preview unavailable."
			break
		}
		if p.bitmap, err = ui.DecodeBitmap([]byte(data)); err != nil {
			p.status = "Image preview unavailable."
		}
	case "text/plain":
		p.text = decisionProse(strings.ToValidUTF8(data[:min(len(data), 16<<10)], "�"))
		if len(data) > 16<<10 {
			p.text += "\n…"
		}
	}
	return p
}

type attachmentInspect struct {
	name string
	read func() attachmentPreview
}

// The modal activates only on an explicit inspect action. Fetch/decode wakes
// the body, not its header or focus. Mygo returns to the actual opener, even
// when it is in a scrolled reader or underneath another float.
func mountAttachmentInspector() func(string, func() attachmentPreview) {
	active := ui.NewSignal[*attachmentInspect](nil)
	ui.DialogFor(active, func(v *attachmentInspect, panel ui.Element) {
		panel.Label("Attachment preview").Style(style.Width(style.Percent(94)),
			style.MaxWidth(1200), style.Height(style.Percent(90)), style.MinHeight(0))
		ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
			ui.Text(v.name).Style(Type("ui").Style(), style.Grow(1), style.MinWidth(0), style.Ellipsis("…"), style.NoWrap(true))
			ui.Button("Close attachment preview").OnClick(func() { active.Set(nil) }).AutoFocus()
		})
		ui.DynamicOn(v.read, func(p attachmentPreview) {
			switch {
			case p.status != "":
				ui.Text(p.status)
			case !p.ready:
				ui.Text("Loading attachment…")
			case p.bitmap != nil:
				w, h := p.bitmap.Size()
				ui.Text(fmt.Sprintf("%d × %d pixels", w, h)).Style(Type("ui.small").Style())
				ui.Column().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0),
					style.Overflow(style.Scroll), style.Align(style.Start)).Children(func() {
					ui.Image(p.bitmap).Label("Full size: "+v.name).Style(style.Width(float32(w)), style.Height(float32(h)), style.Shrink(0))
				})
			case p.text != "":
				ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Scroll)).Children(func() {
					ui.Text(p.text).Style(Type("mono.small").Style()).Selectable()
				})
			default:
				ui.Text(attachSizeText(int64(p.size)))
			}
		})
	})
	return func(name string, read func() attachmentPreview) {
		if active.Peek() == nil {
			active.Set(&attachmentInspect{name: content.Escape(name), read: read})
		}
	}
}
