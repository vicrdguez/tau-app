package app

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

func TestSidebarAvatarPreservesBrandColors(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[]}`)
	tt, a, _ := workspaceTest(t, 1512, server, Route{Kind: RouteStart}, ui.NewStore(client.Model{}), WorkspaceOptions{}, nil)
	coral := color.RGBA{R: 0xe0, G: 0x80, B: 0x60, A: 255}
	ink := color.RGBA{R: 0x15, G: 0x14, B: 0x12, A: 255}
	for _, width := range []float32{1512, 1000, 800} {
		tt.Resize(width, 600)
		if width == 800 {
			tt.Key(ui.Ctrl, ui.KeyH)
		}
		for _, theme := range []Variant{Ember, EmberSoft, EmberLight} {
			a.SetVariant(theme)
			tt.Frame()
			img := tt.Image()
			var fill, glyph int
			for y := 44; y < 96; y++ {
				for x := 10; x < 42; x++ {
					switch img.RGBAAt(x, y) {
					case coral:
						fill++
					case ink:
						glyph++
					}
				}
			}
			if fill < 100 || glyph < 35 {
				t.Errorf("width %g, %s: avatar has %d coral and %d dark pixels; want both SVG fills", width, theme, fill, glyph)
			}
		}
	}
}
