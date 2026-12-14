package app

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

func TestSidebarUsesMonochromeMark(t *testing.T) {
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[]}`)
	tt, a, _ := workspaceTest(t, 1512, server, Route{Kind: RouteStart}, ui.NewStore(client.Model{}), WorkspaceOptions{}, nil)
	for _, width := range []float32{1512, 1000, 800} {
		tt.Resize(width, 600)
		if width == 800 {
			tt.Key(ui.Ctrl, ui.KeyH)
		}
		for _, theme := range []Variant{Ink, Paper, Ember, EmberSoft, EmberLight} {
			a.SetVariant(theme)
			tt.Frame()
			img := tt.Image()
			slot := image.Rect(22, 44, 46, 80)
			if glyph := markdownInk(img, slot, theme, "fg.default"); glyph < 25 {
				t.Errorf("width %g, %s: Sidebar mark has only %d foreground pixels", width, theme, glyph)
			}
			if fill := markdownInk(img, slot, theme, "surface.side"); fill < 600 {
				t.Errorf("width %g, %s: Sidebar mark has a tile instead of an unfilled background (%d background pixels)", width, theme, fill)
			}
		}
	}
}
