package app

import (
	"image"
	"image/color"
	imagedraw "image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestAttachmentInspectorPinchDragAndHitRegion(t *testing.T) {
	const name = "Request list, with an off-center detail"
	const zoomed = "Zoomed image: " + name
	const actual = "Full size: " + name
	// Mark the source pixels that lie under the native pointer at Fit. A
	// center-based zoom or a mix-up between window and local coordinates
	// moves the mark away from the pointer.
	mark := color.NRGBA{R: 235, G: 40, B: 235, A: 255}
	img := image.NewRGBA(image.Rect(0, 0, 1000, 400))
	imagedraw.Draw(img, img.Bounds(), image.NewUniform(color.Gray{Y: 100}), image.Point{}, imagedraw.Src)
	for i, c := range inspectorCorners {
		x, y := (i%2)*850, (i/2)*340
		imagedraw.Draw(img, image.Rect(x, y, x+150, y+60), image.NewUniform(c), image.Point{}, imagedraw.Src)
	}
	imagedraw.Draw(img, image.Rect(350, 160, 375, 182), image.NewUniform(mark), image.Point{}, imagedraw.Src)
	p := attachmentPreview{ready: true, bitmap: ui.NewBitmap(img)}
	w := openInspectorTest(t, name, func() attachmentPreview { return p })
	fit := wantInspectorFit(t, w, name)
	at := ui.Point{X: 250, Y: 225}
	assertInspectorPixel(t, w.Image(), 250, 225, mark)
	saveInspectorFrame(t, w, "fit")
	w.Drag(at, ui.Point{X: 285, Y: 247}) // A drag at Fit is not a click, even though nothing pans.
	if got := wantInspectorFit(t, w, name); got != fit {
		t.Fatalf("drag at Fit moved the image: %v", got)
	}
	w.Pinch(at, 2)
	w.Frame()
	assertInspectorPixel(t, w.Image(), 250, 225, mark)
	box, ok := w.Find(zoomed)
	if !ok || !nearDIP(box.W, 1024) || !nearDIP(box.H, 409.6) ||
		!nearDIP(box.Center().X, 390) || !nearDIP(box.Center().Y, 255) {
		t.Fatalf("pinched bitmap bounds = %+v (found %v)", box, ok)
	}
	wantAttachText(t, w, "102%")
	saveInspectorFrame(t, w, "pinch")

	// Move the marker by a mouse drag, not by dispatching a model action.
	w.Drag(ui.Point{X: 320, Y: 240}, ui.Point{X: 365, Y: 243})
	assertInspectorPixel(t, w.Image(), 295, 228, mark)
	if got, _ := w.Find(zoomed); !nearDIP(got.X, box.X+45) || !nearDIP(got.Y, box.Y+3) {
		t.Fatalf("mouse drag panned incorrectly or was treated as a fit click: %v", got)
	}
	w.Scroll(at, 5000, 5000)
	pan, _ := w.Find(zoomed)
	if !nearDIP(pan.X+pan.W, 576) || !nearDIP(pan.Y+pan.H, 424) {
		t.Fatalf("wheel pan missed the bottom/right clamp: %v", pan)
	}
	frame := w.Image()
	assertInspectorPixel(t, frame, 565, 413, inspectorCorners[3])
	assertInspectorPixel(t, frame, 60, 250, color.NRGBAModel.Convert(frame.At(30, 250)).(color.NRGBA))
	assertInspectorPixel(t, frame, 300, 50, color.NRGBAModel.Convert(frame.At(30, 50)).(color.NRGBA))
	saveInspectorFrame(t, w, "panned")

	// The underlying bitmap extends to x < 64; only the clipped area can
	// receive input. In particular a pinch outside it must not zoom.
	outside := ui.Point{X: 55, Y: 250}
	w.Pinch(outside, 2)
	w.Frame()
	w.Scroll(outside, -150, -150)
	if got, _ := w.Find(zoomed); got != pan {
		t.Fatalf("input reached clipped pixels: %v vs %v", got, pan)
	}
	w.ClickAt(outside)
	if !w.Focused("Inspect attachment") {
		t.Fatal("the clipped-away image blocked backdrop dismissal")
	}
	w.Key(0, ui.KeyEnter)
	wantInspectorFit(t, w, name)
	w.ClickAt(at)
	wantAttachText(t, w, "102%")
	assertInspectorPixel(t, w.Image(), 250, 225, mark)
	w.ClickAt(at)
	wantInspectorFit(t, w, name)

	// Fit and Actual also work after gestures, without leaving old offsets.
	w.Pinch(at, 1.3)
	w.Frame()
	if err := w.Click("Actual size"); err != nil {
		t.Fatal(err)
	}
	if got, _ := w.Find(actual); got != (ui.Rect{X: 64, Y: 56, W: 1000, H: 400}) {
		t.Fatalf("Actual size did not start at the top-left: %v", got)
	}
	w.Resize(720, 560)
	if box := wantInspectorFit(t, w, name); !nearDIP(box.W, 576) || !nearDIP(box.Center().Y, 280) {
		t.Fatalf("resize did not refit: %v", box)
	}
	w.Resize(640, 480)
	if got := wantInspectorFit(t, w, name); got != fit {
		t.Fatalf("resizing back resurrected a zoom: %v", got)
	}
}

func TestAttachmentInspectorRepeatedZoomClicksAtFixedPoint(t *testing.T) {
	const name = "Tall.png"
	p := inspectorCornerPreview(300, 520)
	w := openInspectorTest(t, name, func() attachmentPreview { return p })
	wantAttachText(t, w, "71%")

	// The image already reaches the height cap at Fit, so zooming should
	// not move the caption vertically. Leave the pointer where + started.
	labels := [...]string{"Zoom in", "Zoom out", "Close attachment preview"}
	var start [len(labels)]ui.Rect
	for i, label := range labels {
		var ok bool
		if start[i], ok = w.Find(label); !ok {
			t.Fatalf("missing %q", label)
		}
	}
	checkControls := func(scale string) {
		t.Helper()
		wantAttachText(t, w, scale)
		for i, label := range labels {
			if got, ok := w.Find(label); !ok || !nearDIP(got.X, start[i].X) || !nearDIP(got.Y, start[i].Y) {
				t.Errorf("at %s, %q moved from %v to %v (found %v)", scale, label, start[i], got, ok)
			}
		}
	}
	saveInspectorFrame(t, w, "fixed-point-fit")
	at := start[0].Center()
	for _, scale := range []string{"88%", "111%", "138%"} {
		w.ClickAt(at)
		saveInspectorFrame(t, w, "fixed-point-"+strings.TrimSuffix(scale, "%"))
		checkControls(scale)
	}
	click := func(label, scale string) {
		t.Helper()
		if err := w.Click(label); err != nil {
			t.Fatal(err)
		}
		checkControls(scale)
	}
	click("Fit", "71%")
	click("Actual size", "100%")
	saveInspectorFrame(t, w, "fixed-point-actual")
	click("Fit", "71%")
	click("Zoom in", "88%")
	click("Actual size", "100%") // The 1:1 shortcut is available below native size.
}

func TestAttachmentInspectorZoomStepReturnsToFit(t *testing.T) {
	const name = "Wide screenshot"
	p := inspectorCornerPreview(1280, 400)
	w := openInspectorTest(t, name, func() attachmentPreview { return p })
	w.Resize(840, 600)
	fit := wantInspectorFit(t, w, name)
	actual, ok := w.Find("Actual size")
	if !ok {
		t.Fatal("missing primary Actual size at Fit")
	}
	if err := w.Click("Zoom in"); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Find("Fit"); !ok {
		t.Fatal("zoom in did not switch the primary action to Fit")
	}
	if err := w.Click("Zoom out"); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Find("Fit"); ok {
		t.Error("Fit is still the primary action after one step out")
	}
	if got, ok := w.Find("Actual size"); !ok || got != actual {
		t.Errorf("primary Actual size did not return: got %v (found %v), want %v", got, ok, actual)
	}
	if got, ok := w.Find("Fitted image: " + name); !ok || got != fit {
		t.Errorf("fitted image did not return: got %v (found %v), want %v", got, ok, fit)
	}
}

func TestAttachmentInspectorZoomControlsAtNarrowWidth(t *testing.T) {
	const name = "Toolbar screenshot with "
	long := name + strings.Repeat("details that must not push controls offscreen ", 15)
	p := inspectorCornerPreview(300, 100)
	w := openInspectorTest(t, long, func() attachmentPreview { return p })
	w.Resize(274, 600)
	fit := wantInspectorFit(t, w, long)
	closeLabel := "Close attachment preview"
	for _, label := range []string{long, "300 × 100 pixels", "Zoom out", "Zoom in", "Actual size", closeLabel} {
		r, ok := w.Find(label)
		if !ok || r.W <= 0 || r.X < 0 || r.X+r.W > 274 || r.Y < fit.Y+fit.H || r.Y+r.H > 600 {
			t.Errorf("caption item %q outside its available space: %+v (found %v)", label, r, ok)
		}
	}
	closeBox, _ := w.Find(closeLabel)
	focused := w.Image()
	w.Key(0, ui.KeyTab)
	if !w.Focused("Actual size") {
		t.Fatal("Tab from Close did not reach Actual size")
	}
	unfocused := w.Image()
	if inspectorSamePixels(focused, unfocused, closeBox) {
		t.Fatal("keyboard focus was not visible on Close")
	}
	if err := w.Focus("Zoom in"); err != nil {
		t.Fatal(err)
	}
	w.Key(0, ui.KeyEnter)
	wantAttachText(t, w, "91%")
	if r, ok := w.Find("Zoomed image: " + long); !ok || !nearDIP(r.Center().X, 137) || !nearDIP(r.Center().Y, 300) {
		t.Fatalf("keyboard zoom step was not centered: %v", r)
	}
	if err := w.Focus("Zoom out"); err != nil {
		t.Fatal(err)
	}
	w.Key(0, ui.KeySpace)
	wantInspectorFit(t, w, long)
	if err := w.Click("Zoom in"); err != nil {
		t.Fatal(err)
	}
	if err := w.Focus("Fit"); err != nil {
		t.Fatal("Fit must be available even below 100%:", err)
	}
	w.Key(0, ui.KeyEnter)
	wantInspectorFit(t, w, long)
	w.Pinch(ui.Point{X: 137, Y: 300}, 100)
	w.Frame()
	wantAttachText(t, w, "400%")
	zoomLabel := "Zoomed image: " + long
	before, _ := w.Find(zoomLabel)
	w.Scroll(ui.Point{X: 137, Y: 300}, 8000, 8000)
	after, _ := w.Find(zoomLabel)
	if before.Y != after.Y || !nearDIP(after.Y, 100) || !nearDIP(after.X+after.W, 246.6) {
		t.Fatalf("pan did not center the fitting axis and clamp the overflowing axis: before %v, after %v", before, after)
	}
	if err := w.Click("Fit"); err != nil {
		t.Fatal(err)
	}
	wantInspectorFit(t, w, long)
	saveInspectorFrame(t, w, "narrow")
	w.Key(0, ui.KeyEscape)
	if !w.Focused("Inspect attachment") {
		t.Fatal("Escape didn't return focus to Inspect")
	}
}

func TestAttachmentInspectorSmallNativeZoomCentersFittingAxes(t *testing.T) {
	const name = "Small bitmap"
	p := inspectorCornerPreview(96, 48)
	w := openInspectorTest(t, name, func() attachmentPreview { return p })
	wantAttachText(t, w, "100%")
	if _, ok := w.Find("Fit"); ok {
		t.Fatal("Fit should not be offered when the image is already fitted at native size")
	}
	plus, _ := w.Find("Zoom in")
	w.Pinch(ui.Point{X: 302, Y: 225}, 100)
	w.Frame()
	wantAttachText(t, w, "400%")
	if zoomedPlus, _ := w.Find("Zoom in"); !nearDIP(zoomedPlus.X, plus.X) {
		t.Errorf("showing Fit moved Zoom in horizontally: %v to %v", plus, zoomedPlus)
	}
	w.Scroll(ui.Point{X: 320, Y: 240}, 2000, 2000)
	got, _ := w.Find("Zoomed image: " + name)
	if got != (ui.Rect{X: 128, Y: 144, W: 384, H: 192}) {
		t.Fatalf("zoomed small bitmap should stay centered when both axes fit: %v", got)
	}
	for i := range inspectorCorners {
		assertInspectorCorner(t, w.Image(), got, i)
	}
	if err := w.Focus("Fit"); err != nil {
		t.Fatal(err)
	}
	w.Key(0, ui.KeyEnter)
	wantAttachText(t, w, "100%")
	if !w.Focused("Close attachment preview") {
		t.Fatal("returning to native Fit did not move focus from the disappearing button to Close")
	}
}

func TestAttachmentInspectorRetryKeepsLongNameAndFocus(t *testing.T) {
	calls := 0
	load := ui.NewSignal(attachmentPreview{})
	name := "Broken review image " + strings.Repeat("long description ", 30)
	w := openInspectorTest(t, name, load.Get)
	w.Resize(274, 400)
	load.Set(attachmentPreview{status: "Image preview unavailable.", retry: &attachmentRetry{run: func() {
		calls++
		load.Set(attachmentPreview{})
	}}})
	w.Frame()
	wantAttachText(t, w, "Image preview unavailable.")
	wantAttachText(t, w, name)
	if !w.Focused("Close attachment preview") {
		t.Fatal("failure stole Close focus")
	}
	if err := w.Click("Retry attachment preview"); err != nil {
		t.Fatal(err)
	}
	wantAttachText(t, w, "Loading attachment…")
	if calls != 1 || !w.Focused("Close attachment preview") {
		t.Fatal("retry did not invoke the callback once and leave usable focus")
	}
	load.Set(inspectorCornerPreview(1000, 400))
	w.Frame()
	wantInspectorFit(t, w, name)
	if !w.Focused("Close attachment preview") {
		t.Fatal("recovered image stole Close focus")
	}
}

func TestAttachmentInspectorWheelDoesNotReachPassage(t *testing.T) {
	p := inspectorCornerPreview(1000, 400)
	leaks := 0
	w := ui.NewTester(func() {
		open := mountAttachmentInspector()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Scroll)).OnScroll(func(ui.ScrollEvent) bool {
			leaks++
			return false
		}).Children(func() {
			ui.Button("Inspect attachment").OnClick(func() { open("Request list", func() attachmentPreview { return p }) })
			for range 80 {
				ui.Text("Passage")
			}
		})
	}, 640, 480)
	defer w.Close()
	before, _ := w.Find("Inspect attachment")
	if err := w.Click("Inspect attachment"); err != nil {
		t.Fatal(err)
	}
	w.Scroll(ui.Point{X: 320, Y: 240}, 0, 1000) // Clamped at Fit.
	w.Scroll(ui.Point{X: 20, Y: 200}, 0, 1000)  // Backdrop.
	w.Key(0, ui.KeyEscape)
	if leaks != 0 {
		t.Errorf("reader received %d modal wheel events", leaks)
	}
	if after, _ := w.Find("Inspect attachment"); after != before {
		t.Fatalf("modal wheel moved the underlying reader: %v vs %v", after, before)
	}
}

func inspectorSamePixels(a, b *image.RGBA, r ui.Rect) bool {
	for y := int(r.Y) - 4; y < int(r.Y+r.H)+4; y++ {
		for x := int(r.X) - 4; x < int(r.X+r.W)+4; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				return false
			}
		}
	}
	return true
}

func saveInspectorFrame(t *testing.T, w *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("TAU_INSPECTOR_TEST_IMAGES")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, w.Image()); err != nil {
		t.Fatal(err)
	}
}
