package app

import (
	"fmt"
	"image"
	"image/color"
	imagedraw "image/draw"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestAttachmentCachedInspectKeepsPassageFocus(t *testing.T) {
	var load *ui.Signal[attachmentPreview]
	var callbacks int
	w := ui.NewTester(func() {
		open := mountAttachmentInspector()
		load = ui.NewSignal(attachmentPreview{})
		inspect := func() {
			callbacks++
			open("Toolbar screenshot", load.Get)
		}
		ui.Button("Inspect Toolbar screenshot").OnClick(inspect)
		ui.Text("Compare the clipped toolbar.")
	}, 660, 480)
	defer w.Close()
	if err := w.Focus("Inspect Toolbar screenshot"); err != nil {
		t.Fatal(err)
	}
	w.Key(0, ui.KeyEnter)
	wantAttachText(t, w, "Loading attachment…")
	if !w.Focused("Close attachment preview") {
		t.Fatal("preview didn't receive focus on open")
	}
	load.Set(attachmentPreviewFromBytes("image/png", string(testAttachmentPNG(t))))
	w.Frame()
	wantAttachText(t, w, "96 × 48 pixels")
	if !w.Focused("Close attachment preview") || callbacks != 1 {
		t.Fatal("image completion moved focus or opened a second preview")
	}
	box, ok := w.Find("Full size: Toolbar screenshot")
	if !ok || box.W != 96 || box.H != 48 {
		t.Fatalf("full size image bounds = %+v, found %v", box, ok)
	}
	if c := box.Center(); !nearDIP(c.X, 330) || !nearDIP(c.Y, 240) || w.HasExactText("Actual size") {
		t.Errorf("small preview must be centered at native size without a toggle: %+v", box)
	}
	img := w.Image()
	for x, expected := range []color.NRGBA{{255, 0, 255, 255}, {0, 255, 0, 255}} {
		actual := color.NRGBAModel.Convert(img.At(int(box.X)+24+x*48, int(box.Y)+24)).(color.NRGBA)
		if actual != expected {
			t.Errorf("rendered pixel %d = %v, want %v", x, actual, expected)
		}
	}
	w.Key(0, ui.KeyEscape)
	if !w.Focused("Inspect Toolbar screenshot") {
		t.Fatal("Escape didn't restore the focus of the same passage")
	}
	w.Key(0, ui.KeyEnter)
	wantAttachText(t, w, "96 × 48 pixels")
	if callbacks != 2 {
		t.Fatalf("expected to reopen the cached preview, got %d clicks", callbacks)
	}
}

func TestAttachmentInspectorFitsAndRefitsVisiblePixels(t *testing.T) {
	for _, tc := range []struct {
		name           string
		imageW, imageH int
		windowW        float32
	}{
		{"Wide screenshot", 1800, 720, 1000},
		{"Tall screenshot\u202e" + strings.Repeat(" long filename", 20) + ".png", 420, 1800, 760},
	} {
		t.Run(strings.Fields(tc.name)[0], func(t *testing.T) {
			p := inspectorCornerPreview(tc.imageW, tc.imageH)
			w := openInspectorTest(t, tc.name, func() attachmentPreview { return p })
			name := strings.ReplaceAll(tc.name, "\u202e", "U+202E")
			check := func(winW, winH float32) {
				box := wantInspectorFit(t, w, name)
				if c := box.Center(); !nearDIP(c.X, winW/2) || !nearDIP(c.Y, winH/2) {
					t.Errorf("image center = %v, want (%v, %v)", c, winW/2, winH/2)
				}
				if !nearDIP(box.W, box.H*float32(tc.imageW)/float32(tc.imageH)) {
					t.Errorf("image bounds %+v distort %d × %d", box, tc.imageW, tc.imageH)
				}
				if tc.imageW > tc.imageH && !nearDIP(box.W, .8*winW) ||
					tc.imageH > tc.imageW && (box.H > .8*winH+1 || box.H < .75*winH) {
					t.Errorf("image bounds %+v don't use the expected window space at %v × %v", box, winW, winH)
				}
				for _, label := range []string{name, fmt.Sprintf("%d × %d pixels", tc.imageW, tc.imageH), "Actual size", "Close attachment preview"} {
					r, ok := w.Find(label)
					if !ok || r.Y < box.Y+box.H || r.Y > box.Y+box.H+30 ||
						r.X < 0 || r.X+r.W > winW || r.Y+r.H > winH {
						t.Errorf("caption item %q is not just below the image and inside the window: %+v (found %v)", label, r, ok)
					}
				}
			}
			check(640, 480)
			w.ClickAt(ui.Point{X: 320, Y: 240}) // A press on the pixels is not a backdrop press.
			if !w.HasExactText("Close attachment preview") {
				t.Fatal("click on the image dismissed the preview")
			}
			w.Resize(tc.windowW, 700)
			check(tc.windowW, 700)
			w.ClickAt(ui.Point{X: 30, Y: 350})
			if w.HasExactText("Close attachment preview") || !w.Focused("Inspect attachment") {
				t.Fatal("backdrop didn't dismiss and return focus to Inspect")
			}
		})
	}
}

func TestAttachmentInspectorActualSizeScrollsAndReopensFit(t *testing.T) {
	const name = "Large screenshot"
	p := inspectorCornerPreview(1400, 900)
	w := openInspectorTest(t, name, func() attachmentPreview { return p })
	fitted := wantInspectorFit(t, w, name)
	activateActual := func() ui.Rect {
		t.Helper()
		w.Key(0, ui.KeyTab)
		if !w.Focused("Actual size") {
			t.Fatal("Tab from Close didn't reach Actual size")
		}
		w.Key(0, ui.KeyEnter)
		box, ok := w.Find("Full size: " + name)
		if !ok || box.W != 1400 || box.H != 900 || !w.Focused("Fit") {
			t.Fatalf("Actual size must render native pixels and keep the toggle focused: %+v (found %v)", box, ok)
		}
		return box
	}
	actual := activateActual()
	assertInspectorPixel(t, w.Image(), int(actual.X)+10, int(actual.Y)+10, inspectorCorners[0])
	middle := ui.Point{X: 320, Y: 240}
	for i, delta := range []ui.Point{{X: 2000}, {X: -2000, Y: 2000}, {X: 2000}} {
		w.Scroll(middle, delta.X, delta.Y)
		box, _ := w.Find("Full size: " + name)
		assertInspectorCorner(t, w.Image(), box, i+1)
	}
	w.Key(0, ui.KeyEnter)
	if got := wantInspectorFit(t, w, name); got != fitted || !w.Focused("Actual size") {
		t.Fatalf("Fit after scrolling should show the original fit and retain keyboard focus: %+v", got)
	}
	// Close from a scrolled actual-size view, then reopen the same bitmap.
	w.Key(0, ui.KeyEnter)
	if reset, _ := w.Find("Full size: " + name); reset != actual {
		t.Errorf("Actual size retained its old scroll offset: %+v vs %+v", reset, actual)
	}
	w.Scroll(middle, 2000, 2000)
	if err := w.Click("Close attachment preview"); err != nil {
		t.Fatal(err)
	}
	if !w.Focused("Inspect attachment") {
		t.Fatal("Close didn't return focus to Inspect")
	}
	w.Key(0, ui.KeyEnter)
	if got := wantInspectorFit(t, w, name); got != fitted {
		t.Errorf("cached reopen didn't reset to Fit: %+v vs %+v", got, fitted)
	}
	if reset := activateActual(); reset != actual {
		t.Errorf("cached reopen retained the old scroll offset: %+v vs %+v", reset, actual)
	}
}

func TestAttachmentInspectorNonImageContent(t *testing.T) {
	load := ui.NewSignal(attachmentPreview{})
	w := openInspectorTest(t, "Notes.txt", load.Get)
	wantAttachText(t, w, "Loading attachment…")
	loading := w.Image()
	scrim := color.NRGBAModel.Convert(loading.At(20, 100)).(color.NRGBA)
	if scrim.R > 60 || scrim.G > 60 || scrim.B > 60 {
		t.Errorf("loading backdrop didn't dim the light window: %v", scrim)
	}
	assertInspectorPixel(t, loading, 90, 100, scrim) // Inside the old empty panel.
	for _, p := range []attachmentPreview{{status: "Image preview unavailable."}, {ready: true, size: 36}} {
		load.Set(p)
		w.Frame()
		if p.status != "" {
			wantAttachText(t, w, "Image preview unavailable.")
		} else {
			wantAttachText(t, w, "36 B")
		}
		if !w.Focused("Close attachment preview") || w.HasExactText("Actual size") {
			t.Error("status update changed focus or offered image controls")
		}
	}
	text := "First line\n" + strings.Repeat("More notes\n", 70) + "Last line"
	load.Set(attachmentPreview{ready: true, text: text})
	w.Frame()
	box, ok := w.Find(text)
	if !ok {
		t.Fatal("missing text preview")
	}
	w.ClickCount(ui.Point{X: box.X + 12, Y: box.Y + 7}, 3)
	w.Key(ui.Cmd, ui.KeyC)
	if !strings.HasPrefix(w.Clipboard(), "First line") {
		t.Errorf("couldn't select and copy preview text: %q", w.Clipboard())
	}
	w.Scroll(ui.Point{X: 320, Y: 240}, 0, 2000)
	if scrolled, _ := w.Find(text); scrolled.Y >= box.Y {
		t.Errorf("long preview didn't scroll: %+v vs %+v", scrolled, box)
	}
	w.Key(0, ui.KeyEscape)
	if !w.Focused("Inspect attachment") {
		t.Error("Escape from text selection didn't restore Inspect focus")
	}
}

func openInspectorTest(t *testing.T, name string, read func() attachmentPreview) *ui.Tester {
	t.Helper()
	w := ui.NewTester(func() {
		open := mountAttachmentInspector()
		ui.Column().Style(style.Width(style.Percent(100)), style.Height(style.Percent(100)),
			style.Background(style.RGB(255, 255, 255))).Children(func() {
			ui.Button("Inspect attachment").OnClick(func() { open(name, read) })
		})
	}, 640, 480)
	t.Cleanup(w.Close)
	if err := w.Focus("Inspect attachment"); err != nil {
		t.Fatal(err)
	}
	w.Key(0, ui.KeyEnter)
	return w
}

var inspectorCorners = [...]color.NRGBA{{255, 20, 20, 255}, {20, 230, 20, 255}, {25, 25, 255, 255}, {255, 220, 20, 255}}

func inspectorCornerPreview(w, h int) attachmentPreview {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	imagedraw.Draw(img, img.Bounds(), image.NewUniform(color.Gray{Y: 100}), image.Point{}, imagedraw.Src)
	for i, c := range inspectorCorners {
		x, y := (i%2)*(w-w/6), (i/2)*(h-h/6)
		imagedraw.Draw(img, image.Rect(x, y, x+w/6, y+h/6), image.NewUniform(c), image.Point{}, imagedraw.Src)
	}
	return attachmentPreview{ready: true, bitmap: ui.NewBitmap(img)}
}

func wantInspectorFit(t *testing.T, w *ui.Tester, name string) ui.Rect {
	t.Helper()
	box, ok := w.Find("Fitted image: " + name)
	if !ok {
		t.Fatal("missing fitted image label")
	}
	img := w.Image()
	for i := range inspectorCorners {
		assertInspectorCorner(t, img, box, i)
	}
	return box
}

func assertInspectorCorner(t *testing.T, img *image.RGBA, box ui.Rect, i int) {
	t.Helper()
	x, y := box.X+10, box.Y+10
	if i%2 == 1 {
		x = box.X + box.W - 10
	}
	if i/2 == 1 {
		y = box.Y + box.H - 10
	}
	assertInspectorPixel(t, img, int(x), int(y), inspectorCorners[i])
}

func assertInspectorPixel(t *testing.T, img *image.RGBA, x, y int, want color.NRGBA) {
	t.Helper()
	if got := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA); got != want {
		t.Errorf("pixel at (%d, %d) = %v, want %v (window %v)", x, y, got, want, img.Bounds().Size())
	}
}
