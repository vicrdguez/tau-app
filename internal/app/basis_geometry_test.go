package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDecisionBasisNativeWrappedStyledSelection(t *testing.T) {
	const source = "**Wrapped** words with a 😀 face and [linked text](https://example.invalid)."
	var surface *MarkdownSurface
	tt := ui.NewTester(func() {
		surface = MountMarkdown(func() string { return source }, MarkdownOptions{Kind: MarkdownBasis})
	}, 115, 280)
	defer tt.Close()
	r := convBounds(t, tt, "Wrapped words with a 😀 face and linked text.")
	if r.H <= 2*Type("prose").Line {
		t.Fatalf("fixture did not wrap: %+v", r)
	}
	tt.Drag(ui.Point{X: r.X + 1, Y: r.Y + 6}, ui.Point{X: r.X + r.W - 1, Y: r.Y + r.H - 5})
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != "Wrapped words with a 😀 face and linked text." {
		t.Errorf("native wrapped Copy = %q", got)
	}
	if s, ok := surface.Selection(); !ok || !s.Whole || s.Start != 0 || s.End != len(source) {
		t.Errorf("whole-block note = %+v (%v)", s, ok)
	}
}
