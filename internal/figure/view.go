// Package figure lays out a zoomable bitmap within a caller-provided viewport.
package figure

// Size is a width and height, in source pixels for a bitmap and display units
// for a viewport or a rendered size.
type Size struct{ W, H float32 }

// Point is in display units, relative to the center of the viewport for a
// zoom anchor, or relative to the previous position for a pan delta.
type Point struct{ X, Y float32 }

// Rect locates the rendered bitmap relative to the center of the viewport.
type Rect struct{ X, Y, W, H float32 }

// View is the value of one inspection session. Its operations return a new
// value; callers own the viewport, input events and lifetime of the value.
// A zero View has no visible bitmap.
type View struct {
	pixels, viewport Size
	fit, scale       float32
	offset           Point
}

const (
	maxScale = 4
	zoomStep = 1.25
)

// NewView starts fitted, without upscaling. Supply a new viewport to refit
// after a resize; neither the model nor the bitmap holds a scroll position.
func NewView(pixels, viewport Size) View {
	if !(pixels.W > 0 && pixels.H > 0 && viewport.W > 0 && viewport.H > 0) {
		return View{}
	}
	fit := min(1, viewport.W/pixels.W, viewport.H/pixels.H)
	return View{pixels: pixels, viewport: viewport, fit: fit, scale: fit}
}

func (v View) Scale() float32 { return v.scale }
func (v View) AtFit() bool    { return v.scale == v.fit }

func (v View) Fit() View {
	v.scale, v.offset = v.fit, Point{}
	return v
}

// Actual shows one display unit per source pixel, starting at the top/left
// of each overflowing axis. Axes that fit stay centered.
func (v View) Actual() View {
	if v.scale != 0 {
		v.scale = 1
		v.offset = v.travel()
	}
	return v
}

// ZoomIn takes one step around the center of the viewport.
func (v View) ZoomIn() View {
	return v.ZoomBy(zoomStep, Point{})
}

// ZoomOut takes one centered step, returning exactly to Fit at the last step.
func (v View) ZoomOut() View {
	// Compare at the scale ZoomIn produces: multiplying back can round above Fit.
	if v.scale <= v.fit*zoomStep {
		return v.Fit()
	}
	return v.ZoomBy(1/zoomStep, Point{})
}

// ZoomBy preserves the pixel at anchor unless the viewport edges constrain
// the translation. Zoom ranges from Fit to 400% of original size.
func (v View) ZoomBy(factor float32, anchor Point) View {
	if v.scale == 0 || !(factor > 0) {
		return v
	}
	next := min(maxScale, max(v.fit, v.scale*factor))
	if next == v.fit {
		return v.Fit()
	}
	ratio := next / v.scale
	v.scale = next
	v.offset = Point{
		X: anchor.X + (v.offset.X-anchor.X)*ratio,
		Y: anchor.Y + (v.offset.Y-anchor.Y)*ratio,
	}
	return v.clamped()
}

func (v View) PanBy(delta Point) View {
	if v.AtFit() {
		return v
	}
	v.offset.X += delta.X
	v.offset.Y += delta.Y
	return v.clamped()
}

func (v View) Bitmap() Rect {
	w, h := v.pixels.W*v.scale, v.pixels.H*v.scale
	return Rect{X: v.offset.X - w/2, Y: v.offset.Y - h/2, W: w, H: h}
}

// VisibleSize is the centered clip for a surface that hugs the visible
// pixels, rather than filling the entire available viewport.
func (v View) VisibleSize() Size {
	return Size{W: min(v.viewport.W, v.pixels.W*v.scale), H: min(v.viewport.H, v.pixels.H*v.scale)}
}

func (v View) travel() Point {
	return Point{X: max(0, (v.pixels.W*v.scale-v.viewport.W)/2), Y: max(0, (v.pixels.H*v.scale-v.viewport.H)/2)}
}

func (v View) clamped() View {
	span := v.travel()
	v.offset = Point{X: min(span.X, max(-span.X, v.offset.X)), Y: min(span.Y, max(-span.Y, v.offset.Y))}
	return v
}
