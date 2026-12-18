package main

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/figure"
)

const (
	figureTouchSize  = 48
	figurePercentW   = 44
	figureModeW      = 80
	figureControlGap = 3
	figureZoomW      = 2*figureTouchSize + figurePercentW + figureModeW + 3*figureControlGap
)

var (
	figureCanvas = style.Hex("#0e1013")
	figureInk    = style.Hex("#eff2f7")
	figureMuted  = style.Hex("#b3bdc9")
)

func (p *decisionReader) figureView(f decisionFigure, panel ui.Element) {
	const captionHeight, footerBottom = 28, 8
	close := func() { p.figure.Set(decisionFigure{}) }
	read := p.readFigure(f.id)
	decoded := decodePhoneFigure(read)
	bitmap := ui.NewMemo(func() *ui.Bitmap { return decoded.Get().bitmap })
	window, safe := ui.Current().Size(), ui.Current().SafeArea()
	view := ui.NewSignal(figure.View{})
	ui.Watch(func() figure.View {
		if img := bitmap.Get(); img != nil {
			w, h := img.Size()
			s, in := window.Get(), safe.Get()
			return figure.NewView(figure.Size{W: float32(w), H: float32(h)}, figure.Size{
				W: s.Width - in.Left - in.Right,
				H: s.Height - in.Top - in.Bottom - captionHeight - figureTouchSize - footerBottom,
			})
		}
		return figure.View{}
	}, func(next, _ figure.View) { view.Set(next) })

	panel.Label("Published figure").Description(f.label).OverlayShortcut(0, ui.KeyBack, close).Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0),
		style.MinWidth(0), style.MaxWidth(style.Fill), style.Gap(0), style.BorderWidth(0), style.Radius(0),
		style.Background(figureCanvas), style.TextColor(figureInk), style.Overflow(style.Clip),
		style.Dynamic(func() style.Attr {
			in := safe.Get()
			return style.Padding(in.Top, in.Right, in.Bottom, in.Left)
		}),
	).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0),
			style.Align(style.Center), style.Justify(style.Center), style.Overflow(style.Clip)).Children(func() {
			ui.DynamicOn(bitmap.Get, func(img *ui.Bitmap) {
				if img != nil {
					phoneFigureSurface(img, f.label, view)
					return
				}
				ui.Dynamic(func() {
					text := style.Of(style.Padding(12), style.TextColor(figureMuted), style.TextAlign(style.Center))
					if read.state.Get().unavailable || decoded.Get().failed {
						ui.Text("Couldn't load this figure from " + string(p.ref.Project) + ".").Style(text).Role(ui.RoleAlert)
					} else {
						ui.Text("Loading published figure…").Style(text)
					}
				})
			})
		})
		ui.Column().Style(style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 0, footerBottom),
			style.Background(style.Hex("#181b20")), style.Align(style.Center)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(captionHeight), style.Padding(0, 8),
				style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text(f.label).Role(ui.RoleHeading).Style(style.FontSize(14), style.Grow(1), style.MinWidth(0),
					style.SingleLine(true), style.Ellipsis("…"))
				ui.DynamicOn(bitmap.Get, func(img *ui.Bitmap) {
					if img != nil {
						w, h := img.Size()
						ui.Text(fmt.Sprintf("%d × %d pixels", w, h)).Style(style.NoShrink(true), style.SingleLine(true),
							style.FontSize(12), style.TextColor(figureMuted))
					}
				})
			})
			ui.Row().Style(style.Height(figureTouchSize), style.Align(style.Center), style.Gap(figureControlGap)).Children(func() {
				var closeButton ui.Element
				ui.Row().Style(style.Width(figureZoomW), style.Align(style.Center), style.Justify(style.Center), style.Gap(figureControlGap)).Children(func() {
					ui.Show(func() bool { return bitmap.Get() != nil }, func() {
						phoneFigureZoomControls(view, func() { closeButton.Focus() })
					})
					ui.Show(func() bool { return read.state.Get().unavailable }, func() {
						phoneFigureButton("Retry", "Retry", figureModeW, 14, func() {
							closeButton.Focus()
							p.fetchFigure(f.id)
						}).Disabled(func() bool { return !p.figureReadReady() })
					})
				})
				closeButton = phoneFigureButton("Close", "×", figureTouchSize, 24, close).AutoFocus()
			})
		})
	})
}

func phoneFigureButton[N, T ui.StringValue](name N, text T, width, fontSize float32, action func()) ui.Element {
	return ui.ButtonBase().Label(name).Style(style.Width(width), style.Height(figureTouchSize), style.NoShrink(true), style.Radius(6),
		style.TextColor(figureInk), style.Background(style.Hex("#282e36")),
		style.Hover(style.Background(style.Hex("#333c47"))), style.Pressed(style.Background(style.Hex("#465365"))),
	).OnClick(action).Children(func() { ui.Text(text).Style(style.FontSize(fontSize), style.SingleLine(true)) })
}

func phoneFigureZoomControls(view *ui.Signal[figure.View], focusClose func()) {
	phoneFigureButton("Zoom out", "−", figureTouchSize, 22, func() { view.Set(view.Peek().ZoomOut()) })
	ui.Text(func() string { return fmt.Sprintf("%.0f%%", 100*view.Get().Scale()) }).Style(style.Width(figurePercentW),
		style.NoShrink(true), style.TextAlign(style.Center), style.TextColor(figureMuted), style.FontSize(13))
	phoneFigureButton("Zoom in", "+", figureTouchSize, 22, func() { view.Set(view.Peek().ZoomIn()) })
	ui.Box().Style(style.Width(figureModeW), style.NoShrink(true)).Children(func() {
		ui.Show(func() bool {
			v := view.Get()
			return v.Scale() > 0 && (!v.AtFit() || v.Scale() < 1)
		}, func() {
			label := func() string {
				if view.Get().AtFit() {
					return "Actual size"
				}
				return "Fit"
			}
			phoneFigureButton(label, label, figureModeW, 13, func() {
				v := view.Peek()
				if v.AtFit() {
					view.Set(v.Actual())
				} else {
					fit := v.Fit()
					if fit.Scale() == 1 {
						focusClose()
					}
					view.Set(fit)
				}
			})
		})
	})
}

func phoneFigureSurface(bitmap *ui.Bitmap, name string, view *ui.Signal[figure.View]) {
	visible := ui.NewMemo(func() figure.Size { return view.Get().VisibleSize() })
	bounds := ui.NewMemo(func() figure.Rect { return view.Get().Bitmap() })
	var pressed bool
	var last ui.Point
	ui.Box().Style(style.Width(func() float32 { return visible.Get().W }), style.Height(func() float32 { return visible.Get().H }),
		style.NoShrink(true), style.Overflow(style.Clip)).KeepFocus().OnPinch(func(p ui.Pinch) {
		pressed = false
		s := visible.Peek()
		view.Set(view.Peek().ZoomBy(p.Scale, figure.Point{X: p.X - s.W/2, Y: p.Y - s.H/2}))
	}).OnPointer(func(e ui.PointerEvent) {
		if e.Button != 0 {
			return
		}
		switch e.Kind {
		case ui.PointerPress:
			pressed, last = true, e.Window
		case ui.PointerMove:
			if pressed {
				view.Set(view.Peek().PanBy(figure.Point{X: e.Window.X - last.X, Y: e.Window.Y - last.Y}))
				last = e.Window
			}
		case ui.PointerRelease, ui.PointerCancel:
			pressed = false
		}
	}).Children(func() {
		ui.Image(bitmap).Label("Published image: "+name).Style(style.Position(style.Absolute),
			style.Left(func() float32 { return visible.Get().W/2 + bounds.Get().X }),
			style.Top(func() float32 { return visible.Get().H/2 + bounds.Get().Y }),
			style.Width(func() float32 { return bounds.Get().W }), style.Height(func() float32 { return bounds.Get().H }))
	})
}
