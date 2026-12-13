package app

import (
	"image/color"
	"testing"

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
