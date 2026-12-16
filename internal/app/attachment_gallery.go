package app

import (
	"fmt"
	"image/png"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/content"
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

// The modal activates only on an explicit inspect action. Async results fill
// the same modal without taking focus. Mygo returns to the actual opener,
// even when it is in a scrolled reader or underneath another float.
func mountAttachmentInspector() func(string, func() attachmentPreview) {
	open := ui.NewSignal(false)
	var inspect attachmentInspect
	ui.DialogBase(open, func(back, panel ui.Element) {
		inspect.mount(back, panel, func() { open.Set(false) })
	})
	return func(name string, read func() attachmentPreview) {
		if !open.Peek() {
			inspect = attachmentInspect{name: content.Escape(name), read: read}
			open.Set(true)
		}
	}
}

func (v attachmentInspect) mount(back, panel ui.Element, close func()) {
	const captionGap, buttonHeight, bottomInset = 12, 30, 14
	window := ui.Current().Size()
	limitW := func() float32 { return .8 * window.Get().Width }
	limitH := func() float32 {
		h := window.Get().Height
		// The image is centered on its own; half the spare height is below it.
		return max(0, min(.8*h, h-2*(captionGap+buttonHeight+bottomInset)))
	}
	preview := ui.NewMemo(v.read)
	textPanel := ui.NewMemo(func() bool { return preview.Get().text != "" })
	frameless := func() bool { return !textPanel.Get() }
	// Text keeps the former dialog surface and header. Restyle the same
	// modal and Close button when the bytes arrive, without moving focus.
	back.Style(style.Background(style.RGBA(0, 0, 0, .86)),
		style.When(textPanel, style.Padding(24), style.Background(style.RGBA(0, 0, 0, .4))))
	panel.Label("Attachment preview").Style(
		style.When(frameless, Type("ui").Style(), style.TextColor(Ink.Color("fg.default"))),
		style.When(textPanel, style.Width(style.Percent(94)), style.MaxWidth(1200), style.Height(style.Percent(90)),
			style.MinHeight(0), style.Padding(20), style.Gap(12), style.Radius(12),
			style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border),
			style.Shadow(style.BoxShadow{Y: 12, Blur: 40, Color: style.RGBA(0, 0, 0, .25)})))
	scale := ui.NewMemo(func() float32 {
		if b := preview.Get().bitmap; b != nil {
			w, h := b.Size()
			return min(1, limitW()/float32(w), limitH()/float32(h))
		}
		return 1
	})
	actual := ui.NewSignal(false)

	// The frameless caption doesn't participate in centering the preview.
	button := style.Of(style.Height(buttonHeight), style.Padding(0, 10),
		style.Background(Ink.Color("surface.bar")), style.BorderColor(Ink.Color("border.strong")),
		style.Hover(style.Background(Ink.Color("surface.cursor.read"))),
		style.Pressed(style.Background(Ink.Color("surface.selection"))))
	ui.Row().Style(style.Align(style.Center), style.Gap(12), style.MaxWidth(func() float32 { return window.Get().Width - 32 }),
		style.When(textPanel, style.Gap(10)),
		style.When(frameless, style.Position(style.Absolute), style.Top(style.Percent(100)), style.Left(style.Percent(50)),
			style.TranslatePercent(-50, 0), style.MarginTop(captionGap))).Children(func() {
		ui.Text(v.name).Style(Type("ui").Style(), style.MaxLines(1), style.MinWidth(0),
			style.When(frameless, style.Width(style.MaxContent)), style.When(textPanel, style.Grow(1)))
		ui.DynamicOn(func() *ui.Bitmap { return preview.Get().bitmap }, func(b *ui.Bitmap) {
			if b != nil {
				w, h := b.Size()
				ui.Text(fmt.Sprintf("%d × %d pixels", w, h)).Style(Type("ui.small").Style(),
					style.TextColor(Ink.Color("fg.alt")), style.NoShrink(true), style.NoWrap(true))
			}
		})
		ui.Show(func() bool { return scale.Get() < 1 }, func() {
			ui.Button(func() string {
				if actual.Get() {
					return "Fit"
				}
				return "Actual size"
			}).Style(button, style.Width(90)).OnClick(func() { actual.Set(!actual.Peek()) })
		})
		const closeLabel = "Close attachment preview"
		ui.Button(func() string {
			if textPanel.Get() {
				return closeLabel
			}
			return "×"
		}).Label(closeLabel).Style(style.When(frameless, button, style.Width(buttonHeight), style.Padding(0))).OnClick(close).AutoFocus()
	})
	ui.DynamicOn(preview.Get, func(p attachmentPreview) {
		switch {
		case p.status != "":
			ui.Text(p.status)
		case !p.ready:
			ui.Text("Loading attachment…")
		case p.bitmap != nil:
			w, h := p.bitmap.Size()
			width, height := float32(w), float32(h)
			// Only Actual size has a scroll container. Its offsets can't move Fit.
			ui.Show(func() bool { return actual.Get() && scale.Get() < 1 }, func() {
				ui.Column().Style(style.Width(func() float32 { return min(width, limitW()) }),
					style.Height(func() float32 { return min(height, limitH()) }),
					style.Overflow(style.ScrollBoth), style.Align(style.Start)).Children(func() {
					ui.Image(p.bitmap).Label("Full size: "+v.name).Style(style.Width(width), style.Height(height), style.NoShrink(true))
				})
			}, func() {
				ui.Image(p.bitmap).Label(func() string {
					if scale.Get() < 1 {
						return "Fitted image: " + v.name
					}
					return "Full size: " + v.name
				}).Style(style.Width(func() float32 { return width * scale.Get() }),
					style.Height(func() float32 { return height * scale.Get() }))
			})
		case p.text != "":
			ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Scroll)).Children(func() {
				ui.Text(p.text).Style(Type("mono.small").Style()).Selectable()
			})
		default:
			ui.Text(attachSizeText(int64(p.size)))
		}
	})
}
