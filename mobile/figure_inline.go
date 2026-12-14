package main

import (
	"image/png"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/figure"
)

func (p *decisionReader) inlineFigure(f inlineDecisionFigure, selecting func() bool) {
	read := p.readFigure(f.id)
	column := ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(4))
	size := column.Size()
	width := func() float32 { return size.Get().Width }
	picture := inlinePhonePicture(read, width)
	retry := func() bool { return read.state.Get().unavailable }
	status := func() string {
		switch {
		case retry():
			return "Couldn't load this figure. Retry"
		case picture.Get().failed:
			return "Preview unavailable. Inspect figure"
		default:
			return "Loading published figure…"
		}
	}
	column.Children(func() {
		button := ui.ButtonBase().FocusRingOffset(-3).Label(func() string {
			if retry() {
				return "Retry figure: " + f.label
			}
			return "Inspect figure: " + f.label
		}).Disabled(func() bool { return selecting() || retry() && !p.figureReadReady() }).DimDisabled(false).
			OnClick(func() {
				if ui.Untrack(retry) {
					p.fetchFigure(f.id)
				} else {
					p.figure.Set(f.decisionFigure)
				}
			}).Style(style.MinWidth(0), style.Width(style.Fill), style.Height(func() style.Length {
			v := picture.Get()
			if v.bitmap == nil {
				return style.Auto
			}
			return style.Length(width() * v.original.H / v.original.W)
		})).Draw(func(p *ui.Painter, box ui.Rect) {
			if bitmap := picture.Peek().bitmap; bitmap != nil {
				p.Image(bitmap, box, ui.FillBox)
			}
		})
		ui.Watch(picture.Get, func(_, _ inlinePhoneRendition) { button.Repaint() })
		button.Children(func() {
			ui.Show(func() bool { return picture.Get().bitmap == nil }, func() {
				ui.Text(status).Style(metaText, style.Padding(4, 0), style.MinWidth(0), style.MinHeight(48))
			})
		})
		if f.caption != "" {
			ui.Text(f.caption).Style(metaText, style.Width(style.Fill), style.MinWidth(0))
		}
	})
}

type inlinePhoneRendition struct {
	bitmap   *ui.Bitmap
	original figure.Size
	edge     int
	failed   bool
}

// The reader shares only validated bytes. Keep a single decode in flight per
// mount and the last usable bitmap if rotation asks for more pixels.
func inlinePhonePicture(read *figureRead, width func() float32) *ui.Signal[inlinePhoneRendition] {
	picture := ui.NewSignal(inlinePhoneRendition{})
	c := ui.Current()
	mounted, decoding := true, false
	ui.OnCleanup(func() { mounted = false })
	var render func()
	render = func() {
		data := read.state.Peek().data.Bytes()
		w := ui.Untrack(width)
		prior := picture.Peek()
		if !mounted || decoding || data == "" || w <= 0 || prior.failed {
			return
		}
		// Mygo exposes the measured column in DIPs, not backing scale.
		const density = 3
		physicalWidth := w * density
		if prior.bitmap != nil && figure.InlineRendition(prior.original, physicalWidth) <= prior.edge {
			return
		}
		decoding = true
		original := prior.original
		go func() {
			next := decodeInlinePhoneFigure(data, original, physicalWidth)
			c.Post(func() {
				if mounted {
					decoding = false
					picture.Set(next)
					render() // the column may have grown during decode
				}
			})
		}()
	}
	ui.Watch(func() float32 {
		if read.state.Get().data.ID() != "" {
			return width()
		}
		return 0
	}, func(w, _ float32) {
		if w > 0 {
			render()
		}
	})
	return picture
}

func decodeInlinePhoneFigure(data string, original figure.Size, physicalWidth float32) inlinePhoneRendition {
	if original == (figure.Size{}) {
		// GetAttachment already verified this PNG and capped its expanded size.
		config, err := png.DecodeConfig(strings.NewReader(data))
		if err != nil {
			return inlinePhoneRendition{failed: true}
		}
		original = figure.Size{W: float32(config.Width), H: float32(config.Height)}
	}
	edge := figure.InlineRendition(original, physicalWidth)
	if edge == 0 {
		return inlinePhoneRendition{failed: true}
	}
	bitmap, err := ui.DecodeBitmapScaled([]byte(data), edge)
	return inlinePhoneRendition{bitmap: bitmap, original: original, edge: edge, failed: err != nil}
}
