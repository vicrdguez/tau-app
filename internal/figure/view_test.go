package figure_test

import (
	"math"
	"testing"

	"tau/internal/figure"
)

func TestViewFitAndActual(t *testing.T) {
	for _, tc := range []struct {
		name             string
		pixels, viewport figure.Size
		fit, actual      figure.Rect
	}{
		{"wide", figure.Size{W: 1000, H: 400}, figure.Size{W: 500, H: 300},
			figure.Rect{X: -250, Y: -100, W: 500, H: 200}, figure.Rect{X: -250, Y: -150, W: 1000, H: 400}},
		{"tall", figure.Size{W: 400, H: 1000}, figure.Size{W: 500, H: 300},
			figure.Rect{X: -60, Y: -150, W: 120, H: 300}, figure.Rect{X: -200, Y: -150, W: 400, H: 1000}},
		{"small", figure.Size{W: 96, H: 48}, figure.Size{W: 500, H: 300},
			figure.Rect{X: -48, Y: -24, W: 96, H: 48}, figure.Rect{X: -48, Y: -24, W: 96, H: 48}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fit := figure.NewView(tc.pixels, tc.viewport)
			wantRect(t, fit.Bitmap(), tc.fit)
			actual := fit.Actual()
			wantRect(t, actual.Bitmap(), tc.actual)
			if actual.Scale() != 1 || !fit.AtFit() || actual.Fit() != fit {
				t.Fatalf("wrong scale or Fit reset: fit=%v actual=%v", fit, actual)
			}
			wantRect(t, actual.PanBy(figure.Point{X: -9999, Y: -9999}).Fit().Bitmap(), tc.fit)
		})
	}
}

func TestViewZoomAnchorAndPanClamp(t *testing.T) {
	fit := figure.NewView(figure.Size{W: 1000, H: 400}, figure.Size{W: 500, H: 300})
	zoom := fit.ZoomBy(2, figure.Point{X: -80, Y: -25})
	wantRect(t, zoom.Bitmap(), figure.Rect{X: -420, Y: -175, W: 1000, H: 400})
	if got := zoom.VisibleSize(); got != (figure.Size{W: 500, H: 300}) {
		t.Fatalf("visible size = %v", got)
	}
	wantRect(t, zoom.PanBy(figure.Point{X: 10, Y: -15}).Bitmap(), figure.Rect{X: -410, Y: -190, W: 1000, H: 400})
	wantRect(t, zoom.PanBy(figure.Point{X: 900, Y: -900}).Bitmap(), figure.Rect{X: -250, Y: -250, W: 1000, H: 400})
	if got := zoom.ZoomBy(.01, figure.Point{X: 50, Y: 20}); got != fit {
		t.Errorf("zooming below fit did not return to fit: %v", got)
	}
	capped := zoom.ZoomBy(100, figure.Point{X: 80, Y: 25})
	if capped.Scale() != 4 {
		t.Fatalf("maximum scale = %v", capped.Scale())
	}
	wantRect(t, capped.Bitmap(), figure.Rect{X: -1920, Y: -775, W: 4000, H: 1600})
}

func TestViewZoomSteps(t *testing.T) {
	fit := figure.NewView(figure.Size{W: 1280, H: 400}, figure.Size{W: 672, H: 480})
	panned := fit.ZoomIn().PanBy(figure.Point{X: 40})
	wantRect(t, panned.Bitmap(), figure.Rect{X: -380, Y: -131.25, W: 840, H: 262.5})
	zoomed := panned.ZoomIn()
	wantRect(t, zoomed.Bitmap(), figure.Rect{X: -475, Y: -164.0625, W: 1050, H: 328.125})
	out := zoomed.ZoomOut()
	wantRect(t, out.Bitmap(), figure.Rect{X: -380, Y: -131.25, W: 840, H: 262.5})
	if got := out.ZoomOut(); got != fit || !got.AtFit() {
		t.Errorf("one step out from the first zoom level did not restore exact Fit: %v, want %v", got, fit)
	}
	if got := fit.ZoomOut(); got != fit {
		t.Errorf("zooming out at Fit changed the view: %v", got)
	}
	if got := fit.Actual().ZoomBy(3.5, figure.Point{}).ZoomIn().Scale(); got != 4 {
		t.Errorf("zoom in should cap at 400%%, got scale %v", got)
	}
}

func TestViewCentersAnyAxisThatFits(t *testing.T) {
	for _, tc := range []struct {
		pixels  figure.Size
		want    figure.Rect
		visible figure.Size
	}{
		{figure.Size{W: 200, H: 80}, figure.Rect{X: -250, Y: -80, W: 400, H: 160}, figure.Size{W: 300, H: 160}},
		{figure.Size{W: 80, H: 200}, figure.Rect{X: -80, Y: -100, W: 160, H: 400}, figure.Size{W: 160, H: 200}},
		{figure.Size{W: 60, H: 50}, figure.Rect{X: -60, Y: -50, W: 120, H: 100}, figure.Size{W: 120, H: 100}},
	} {
		v := figure.NewView(tc.pixels, figure.Size{W: 300, H: 200}).ZoomBy(2, figure.Point{X: 20, Y: -20})
		wantRect(t, v.PanBy(figure.Point{X: -999, Y: 999}).Bitmap(), tc.want)
		if got := v.VisibleSize(); got != tc.visible {
			t.Errorf("visible size = %v, want %v", got, tc.visible)
		}
	}
}

func TestViewEmptyViewport(t *testing.T) {
	v := figure.NewView(figure.Size{W: 200, H: 80}, figure.Size{W: 300})
	if v.VisibleSize() != (figure.Size{}) || v.Bitmap() != (figure.Rect{}) || v.Actual() != v ||
		v.ZoomBy(2, figure.Point{}) != v || v.ZoomIn() != v || v.ZoomOut() != v {
		t.Errorf("unavailable viewport should not render or zoom: %v", v)
	}
}

func wantRect(t *testing.T, got, want figure.Rect) {
	t.Helper()
	for _, d := range []float32{got.X - want.X, got.Y - want.Y, got.W - want.W, got.H - want.H} {
		if !(math.Abs(float64(d)) < .001) {
			t.Fatalf("bitmap = %+v, want %+v", got, want)
		}
	}
}
