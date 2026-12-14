package app

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/figure"
)

func mountAttachmentZoomControls(view *ui.Signal[figure.View], button style.Attr, focusClose func()) {
	// Reserve one slot for Actual/Fit and 1:1 so showing or hiding a
	// button cannot slide the centered caption under the pointer.
	ui.Row().Style(style.Gap(4), style.NoShrink(true), style.Width(func() float32 {
		if view.Get().Fit().Scale() == 1 {
			return 40 // Only Fit is ever needed for an image that fits at native size.
		}
		return 82
	})).Children(func() {
		var primary ui.Element
		// Keep the toggle first in tab order and focused as its action changes.
		ui.Show(func() bool {
			v := view.Get()
			return v.Scale() > 0 && (!v.AtFit() || v.Scale() < 1)
		}, func() {
			primary = ui.Button(func() string {
				if view.Get().AtFit() {
					return "Actual size"
				}
				return "Fit"
			}).Style(button, style.Width(0), style.Grow(1)).OnClick(func() {
				v := view.Peek()
				if v.AtFit() {
					view.Set(v.Actual())
				} else {
					if v.Fit().Scale() == 1 {
						focusClose() // The toggle isn't needed at native Fit.
					}
					view.Set(v.Fit())
				}
			})
		})
		// Still offer a direct route to native pixels while the image is reduced.
		ui.Show(func() bool {
			v := view.Get()
			return !v.AtFit() && v.Scale() < 1
		}, func() {
			ui.Button("1:1").Label("Actual size").Style(button, style.Width(34)).OnClick(func() {
				primary.Focus()
				view.Set(view.Peek().Actual())
			})
		})
	})
	ui.Button("−").Label("Zoom out").Style(button, style.Width(28)).OnClick(func() {
		view.Set(view.Peek().ZoomOut())
	})
	ui.Text(func() string { return fmt.Sprintf("%.0f%%", 100*view.Get().Scale()) }).Style(Type("ui.small").Style(),
		style.Width(38), style.NoShrink(true), style.TextAlign(style.Center))
	ui.Button("+").Label("Zoom in").Style(button, style.Width(28)).OnClick(func() {
		view.Set(view.Peek().ZoomIn())
	})
}

func mountAttachmentZoomSurface(bitmap *ui.Bitmap, name string, view *ui.Signal[figure.View]) {
	visible := ui.NewMemo(func() figure.Size { return view.Get().VisibleSize() })
	bounds := ui.NewMemo(func() figure.Rect { return view.Get().Bitmap() })
	centered := func(x, y float32) figure.Point {
		s := visible.Peek()
		return figure.Point{X: x - s.W/2, Y: y - s.H/2}
	}
	var pressed, dragging bool
	var last ui.Point
	ui.Box().Style(style.Width(func() float32 { return visible.Get().W }), style.Height(func() float32 { return visible.Get().H }),
		style.Overflow(style.Clip), style.Cursor(func() style.CursorShape {
			if view.Get().AtFit() {
				return style.CursorZoomIn
			}
			return style.CursorZoomOut
		})).KeepFocus().OnPinch(func(p ui.Pinch) {
		pressed = false
		view.Set(view.Peek().ZoomBy(p.Scale, centered(p.X, p.Y)))
	}).OnScroll(func(e ui.ScrollEvent) bool {
		view.Set(view.Peek().PanBy(figure.Point{X: -e.DX, Y: -e.DY}))
		return true // Consume the wheel even at Fit or against a clamp.
	}).OnPointer(func(e ui.PointerEvent) {
		if e.Button != 0 {
			return
		}
		switch e.Kind {
		case ui.PointerPress:
			pressed, dragging, last = true, false, e.Window
		case ui.PointerMove:
			if !pressed {
				return
			}
			dx, dy := e.Window.X-last.X, e.Window.Y-last.Y
			if !dragging && dx*dx+dy*dy < 9 {
				return
			}
			dragging, last = true, e.Window
			view.Set(view.Peek().PanBy(figure.Point{X: dx, Y: dy}))
		case ui.PointerRelease:
			s := visible.Peek()
			if pressed && !dragging && e.X >= 0 && e.X < s.W && e.Y >= 0 && e.Y < s.H {
				v := view.Peek()
				if v.AtFit() && v.Scale() > 0 {
					view.Set(v.ZoomBy(max(2, 1/v.Scale()), centered(e.X, e.Y)))
				} else {
					view.Set(v.Fit())
				}
			}
			pressed = false
		case ui.PointerCancel:
			pressed = false
		}
	}).Children(func() {
		ui.Image(bitmap).Label(func() string {
			v := view.Get()
			switch {
			case v.Scale() == 1:
				return "Full size: " + name
			case v.AtFit():
				return "Fitted image: " + name
			default:
				return "Zoomed image: " + name
			}
		}).Style(style.Position(style.Absolute), style.NoShrink(true),
			style.Left(func() float32 { return visible.Get().W/2 + bounds.Get().X }),
			style.Top(func() float32 { return visible.Get().H/2 + bounds.Get().Y }),
			style.Width(func() float32 { return bounds.Get().W }),
			style.Height(func() float32 { return bounds.Get().H }))
	})
}
