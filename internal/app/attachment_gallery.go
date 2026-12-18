package app

import (
	"fmt"
	"image/png"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/content"
	"tau/internal/figure"
)

type attachmentPreview struct {
	bitmap *ui.Bitmap
	text   string
	status string
	size   int
	ready  bool
	retry  *attachmentRetry
}

// A loader may attach a retry to a recoverable status. Keep the preview
// comparable for the signals that hold it.
type attachmentRetry struct{ run func() }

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
	const nameHeight, rowGap = 20, 6
	window := ui.Current().Size()
	narrow := func() bool { return window.Get().Width < 480 }
	preview := ui.NewMemo(v.read)
	bitmap := ui.NewMemo(func() *ui.Bitmap { return preview.Get().bitmap })
	view := ui.NewSignal(figure.View{})
	type layout struct {
		bitmap   *ui.Bitmap
		viewport figure.Size
	}
	ui.Watch(func() layout {
		win := window.Get()
		captionHeight := float32(buttonHeight)
		if narrow() {
			captionHeight += nameHeight + rowGap
		}
		// The bitmap is centered without the caption; only half the spare
		// height is below it. Leave room for the whole caption when zoomed too.
		return layout{bitmap.Get(), figure.Size{W: .8 * win.Width,
			H: max(0, min(.8*win.Height, win.Height-2*(captionGap+captionHeight+bottomInset)))}}
	}, func(l, _ layout) {
		var next figure.View
		if l.bitmap != nil {
			w, h := l.bitmap.Size()
			next = figure.NewView(figure.Size{W: float32(w), H: float32(h)}, l.viewport)
		}
		view.Set(next)
	})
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
	// The frameless caption doesn't participate in centering the preview.
	button := style.Of(style.Height(buttonHeight), style.Padding(0), style.NoShrink(true),
		style.Background(Ink.Color("surface.bar")), style.BorderColor(Ink.Color("border.strong")),
		style.Hover(style.Background(Ink.Color("surface.cursor.read"))),
		style.Pressed(style.Background(Ink.Color("surface.selection"))))
	stacked := func() bool { return frameless() && narrow() }
	var closeButton ui.Element
	ui.Row().Style(style.Align(style.Center), style.Gap(10), style.MaxWidth(func() float32 { return max(0, window.Get().Width-32) }),
		style.When(stacked, style.Direction(style.Vertical), style.Gap(rowGap)),
		style.When(frameless, style.Position(style.Absolute), style.Top(style.Percent(100)), style.Left(style.Percent(50)),
			style.TranslatePercent(-50, 0), style.MarginTop(captionGap))).Children(func() {
		ui.Row().Style(style.MinWidth(0), style.Align(style.Center), style.Gap(8),
			style.When(textPanel, style.Grow(1)),
			style.When(stacked, style.Height(nameHeight), style.MaxWidth(style.Percent(100)))).Children(func() {
			ui.Text(v.name).Style(Type("ui").Style(), style.Width(style.MaxContent), style.MinWidth(0),
				style.SingleLine(true), style.Ellipsis("…"))
			ui.DynamicOn(bitmap.Get, func(b *ui.Bitmap) {
				if b != nil {
					w, h := b.Size()
					ui.Text(fmt.Sprintf("%d × %d pixels", w, h)).Style(Type("ui.small").Style(),
						style.TextColor(Ink.Color("fg.alt")), style.NoShrink(true), style.NoWrap(true))
				}
			})
		})
		ui.Row().Style(style.NoShrink(true), style.Align(style.Center), style.Gap(4)).Children(func() {
			ui.Show(func() bool { return bitmap.Get() != nil }, func() {
				mountAttachmentZoomControls(view, button, func() { closeButton.Focus() })
			})
			ui.DynamicOn(func() *attachmentRetry {
				p := preview.Get()
				if p.status != "" {
					return p.retry
				}
				return nil
			}, func(retry *attachmentRetry) {
				if retry != nil {
					ui.Button("Retry").Label("Retry attachment preview").Style(button, style.Width(64)).OnClick(func() {
						closeButton.Focus()
						retry.run()
					})
				}
			})
			const closeLabel = "Close attachment preview"
			closeButton = ui.Button(func() string {
				if textPanel.Get() {
					return closeLabel
				}
				return "×"
			}).Label(closeLabel).Style(style.When(frameless, button, style.Width(buttonHeight))).OnClick(close).AutoFocus()
		})
	})
	ui.DynamicOn(preview.Get, func(p attachmentPreview) {
		switch {
		case p.status != "":
			ui.Text(p.status)
		case !p.ready:
			ui.Text("Loading attachment…")
		case p.bitmap != nil:
			mountAttachmentZoomSurface(p.bitmap, v.name, view)
		case p.text != "":
			ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Scroll)).Children(func() {
				ui.Text(p.text).Style(Type("mono.small").Style()).Selectable()
			})
		default:
			ui.Text(attachSizeText(int64(p.size)))
		}
	})
}
