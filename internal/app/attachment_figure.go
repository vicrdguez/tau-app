package app

import (
	"image/png"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/figure"
)

func figureRef(f MarkdownFigure) client.SnapshotRef {
	name := f.Alt
	if strings.TrimSpace(name) == "" {
		name = "Figure"
	}
	return client.SnapshotRef{ID: f.ID, Name: name}
}

func (u *AttachmentUI) figure(project client.ProjectID, f MarkdownFigure) ui.Element {
	return u.remotePreview(project, figureRef(f), f.Alt)
}

func (u *AttachmentUI) remotePreview(project client.ProjectID, ref client.SnapshotRef, alt string) ui.Element {
	key := attachmentMediaKey{project, ref.ID}
	m := u.medium(project, ref.ID)
	m.inlineUsers++
	mounted := true
	ui.OnCleanup(func() {
		mounted = false
		m.inlineUsers--
		if m.inlineUsers == 0 && !m.inspectRequested && m.cancelRead != nil {
			m.cancelRead()
			m.cancelRead = nil
			m.read.Set(attachmentUnread)
		}
	})
	ui.Watch(u.access, func(access, _ attachmentAccess) {
		if access == attachmentOnline {
			u.ctx.Post(func() {
				if mounted && ui.Untrack(u.access) == attachmentOnline && m.read.Peek() == attachmentUnread {
					u.fetch(key, m)
				}
			})
		}
	})

	name, caption := content.Escape(ref.Name), content.Escape(alt)
	retry := func() bool { return m.read.Get() == attachmentReadFailed && u.access() == attachmentOnline }
	column := ui.Column().Style(style.MinWidth(0), style.Width(style.Percent(100)), style.Gap(4))
	measured := column.Size()
	width := func() float32 { return measured.Get().Width }
	picture := ui.NewSignal(inlineAttachment{})
	decoding := false
	var render func()
	render = func() {
		w := ui.Untrack(width)
		prior := picture.Peek()
		if !mounted || decoding || m.read.Peek() != attachmentCached || w <= 0 || prior.failed {
			return
		}
		// The desktop context exposes layout DIPs, not backing scale. Target
		// 2x. Keep the last usable pixels while a wider column needs more.
		const density = 2
		physicalWidth := w * density
		if prior.bitmap != nil && figure.InlineRendition(prior.original, physicalWidth) <= prior.edge {
			return
		}
		decoding = true
		data := m.data
		go func() {
			next := decodeInlineAttachment(data, prior.original, physicalWidth)
			u.ctx.Post(func() {
				if mounted {
					decoding = false
					picture.Set(next)
					render() // use the latest width if the column grew during decode
				}
			})
		}()
	}
	ui.Watch(func() float32 {
		if m.read.Get() == attachmentCached {
			return width()
		}
		return 0
	}, func(w, _ float32) {
		if w > 0 {
			render()
		}
	})

	var button ui.Element
	column.Children(func() {
		hasImage := func() bool { return picture.Get().bitmap != nil }
		press := func() {
			if ui.Untrack(retry) {
				u.fetch(key, m)
			} else {
				u.open(project, ref, true)
			}
		}
		// Keep this exact element through loading, failure, resizing and
		// inspection. Only the pixels (and the status before them) change.
		button = ui.Box().Role(ui.RoleButton).Focusable().FocusRingOffset(-3).Label(func() string {
			if retry() {
				return "Retry " + name
			}
			return "Inspect " + name
		}).OnClick(press).OnKey(func(ev ui.KeyEvent) bool {
			// Take Enter before the reader handles it. Space is still its leader.
			if ev.Mods != 0 || ev.Key != ui.KeyEnter {
				return false
			}
			if !ev.Repeat {
				press()
			}
			return true
		}).Style(style.MinWidth(0), style.Width(style.Percent(100)), style.NoShrink(true),
			style.Height(func() style.Length {
				v := picture.Get()
				if v.bitmap == nil {
					return style.Auto
				}
				return style.Length(width() * v.original.H / v.original.W)
			})).Draw(func(p *ui.Painter, box ui.Rect) {
			if b := picture.Peek().bitmap; b != nil {
				p.Image(b, box, ui.FillBox)
			}
		})
		ui.Watch(picture.Get, func(_, _ inlineAttachment) { button.Repaint() })
		button.Children(func() {
			ui.Show(func() bool { return !hasImage() }, func() {
				ui.Text(func() string {
					switch {
					case picture.Get().failed:
						return "Image preview unavailable."
					case m.read.Get() == attachmentCached:
						return "Rendering image…"
					case retry():
						return "Attachment unavailable. Retry"
					case u.access() == attachmentUnsupported:
						return "This server does not support attachment previews."
					case u.access() == attachmentOffline:
						return "Waiting for connection…"
					default:
						return "Loading image…"
					}
				}).Style(Type("ui.small").Style(), style.TextColor(style.Palette.TextMuted), style.Padding(4, 0), style.MinWidth(0))
			})
		})
		if strings.TrimSpace(caption) != "" {
			ui.Text(caption).Style(Type("ui.small").Style(), style.TextColor(style.Palette.TextMuted),
				style.MinWidth(0), style.Width(style.Percent(100)))
		}
	})
	return button
}

// Only the mounted column retains its bounded rendition. The paired session
// caches the verified bytes, not a collection of bitmaps for past widths.
type inlineAttachment struct {
	bitmap   *ui.Bitmap
	original figure.Size
	edge     int
	failed   bool
}

func decodeInlineAttachment(data string, original figure.Size, physicalWidth float32) inlineAttachment {
	if original == (figure.Size{}) {
		config, err := png.DecodeConfig(strings.NewReader(data))
		// Keep the viewer's expanded-memory guard before decoding pixels.
		if err != nil || config.Width <= 0 || config.Height > (32<<20)/config.Width {
			return inlineAttachment{failed: true}
		}
		original = figure.Size{W: float32(config.Width), H: float32(config.Height)}
	}
	edge := figure.InlineRendition(original, physicalWidth)
	if edge == 0 {
		return inlineAttachment{failed: true}
	}
	bitmap, err := ui.DecodeBitmapScaled([]byte(data), edge)
	return inlineAttachment{bitmap: bitmap, original: original, edge: edge, failed: err != nil}
}
