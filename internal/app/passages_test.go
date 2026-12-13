package app

import (
	"encoding/json"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
)

func TestFA7MarkdownRepeatedRuneAndSubstitutions(t *testing.T) {
	const src = "😀 x\nx\n\n- A &amp; \\* B\n- C"
	var view *MarkdownSurface
	tt := ui.NewTester(func() { view = MountMarkdown(func() string { return src }, MarkdownOptions{Kind: MarkdownBasis}) }, 440, 180)
	defer tt.Close()
	blocks := view.Blocks()
	start := strings.Index(src, "- A")
	if len(blocks) != 2 || blocks[0].Range != (MarkdownRange{0, start - 2}) || blocks[1].Range != (MarkdownRange{start, len(src)}) {
		t.Fatalf("want a paragraph and one whole list at original bounds: %+v", blocks)
	}
	box := convBounds(t, tt, "😀 x\nx")
	y := box.Y + box.H - 7
	tt.Drag(ui.Point{X: box.X + 1, Y: y}, ui.Point{X: box.X + 34, Y: y})
	tt.Key(ui.Cmd, ui.KeyC)
	if tt.Clipboard() != "x" {
		t.Fatalf("second x copy = %q", tt.Clipboard())
	}
	if s, ok := view.Selection(); !ok || !s.Whole || src[s.Start:s.End] != "😀 x\nx" {
		t.Fatalf("second x note = %+v (%v)", s, ok)
	}
}

func TestFA7MarkdownFixtureBasis(t *testing.T) {
	var f struct {
		Calls struct {
			Decision map[string]struct{ Result struct{ Text string } }
		}
	}
	if err := json.Unmarshal(design.Fixture, &f); err != nil {
		t.Fatal(err)
	}
	src := f.Calls.Decision["render-core/w1:3:design#2"].Result.Text
	var view *MarkdownSurface
	tt := ui.NewTester(func() { view = MountMarkdown(func() string { return src }, MarkdownOptions{Kind: MarkdownBasis}) }, 840, 2000)
	defer tt.Close()
	for _, tc := range []struct{ start, end string }{{"```json", "\n\n- Lines end"}, {"| Step |", "\n\n## Partial writes"}} {
		a, z := strings.Index(src, tc.start), strings.Index(src, tc.end)
		if a < 0 || z <= a {
			t.Fatalf("fixture basis missing %q ... %q", tc.start, tc.end)
		}
		if !slices.ContainsFunc(view.Blocks(), func(b MarkdownBlock) bool { return b.Range == (MarkdownRange{a, z}) && b.Element.Valid() }) {
			t.Errorf("fixture block %q not mounted at [%d,%d)", tc.start, a, z)
		}
	}
}

func TestFA7MarkdownDisplacedNoteDrawsLeader(t *testing.T) {
	const src = "😀 a passage"
	notes := []PassageNote{{Range: MarkdownRange{5, len(src)}, Height: 24}, {Range: MarkdownRange{5, len(src)}, Height: 24}}
	var got []PassagePlacement
	tt := ui.NewTester(func() {
		ui.Row().Style(style.Align(style.Start)).Children(func() {
			view := MountMarkdown(func() string { return src }, MarkdownOptions{Kind: MarkdownBasis, Variant: func() Variant { return Ember }})
			view.Element.Style(style.Width(150))
			ui.Box().Style(style.Width(48), style.Height(100)).Draw(func(p *ui.Painter, r ui.Rect) {
				got = view.PlacePassages(notes, 0, true)
				view.DrawPassageLeaders(p, got)
			})
		})
	}, 310, 110)
	defer tt.Close()
	if len(got) != 2 || got[1].AnchorY != 0 || got[1].Top != 36 {
		t.Fatalf("leader input %+v", got)
	}
	im, c := tt.Image(), Ember.Color("rule.note_leader")
	want := color.RGBA{c.R, c.G, c.B, c.A}
	for _, xy := range [][2]int{{150, 0}, {174, 0}, {197, 17}, {197, 35}} {
		if p := im.RGBAAt(xy[0], xy[1]); p != want {
			t.Errorf("missing leader at %v: %v", xy, p)
		}
	}
}

func TestFA7MarkdownFoldedNoteDocksAfterNativeTable(t *testing.T) {
	const src = "| Head |\n| --- |\n| Body |\n\nNext paragraph"
	var fold *ui.Signal[bool]
	tt := ui.NewTester(func() {
		fold = ui.NewSignal(false)
		MountMarkdown(func() string { return src }, MarkdownOptions{Kind: MarkdownBasis, BelowBlock: func(b MarkdownBlock, _ func() []MarkdownBlock) {
			if b.Range.Start == 0 {
				ui.Show(fold.Get, func() { ui.Text("Folded note") })
			}
		}})
	}, 440, 220)
	defer tt.Close()
	before, _ := tt.Find("Next paragraph")
	fold.Set(true)
	tt.Frame()
	body, _ := tt.Find("Body")
	note, found := tt.Find("Folded note")
	after, _ := tt.Find("Next paragraph")
	if !found || note.Y < body.Y+body.H || after.Y < note.Y+note.H || after.Y <= before.Y {
		t.Errorf("folded note did not stay in flow after the table: %v %v %v", body, note, after)
	}
}

func TestFA7MarkdownPassageGeometryAnchorsAtBlockTopAcrossResize(t *testing.T) {
	const prefix = "Some words to wrap the marked passage past the edge and onto the next line "
	const lead = "A preceding paragraph has enough words to wrap onto more lines as the column gets narrower.\n\n"
	const src = lead + prefix + "noted at the end.\n\nThe next paragraph."
	note := MarkdownRange{len(lead) + len(prefix), len(lead) + len(prefix) + len("noted")}
	second := MarkdownRange{note.End, note.End + 3}
	var view *MarkdownSurface
	tt := ui.NewTester(func() {
		view = MountMarkdown(func() string { return src }, MarkdownOptions{
			Kind: MarkdownBasis, Passages: func() []MarkdownPassage {
				return []MarkdownPassage{{Range: note, Active: true}, {Range: second}}
			},
		})
	}, 296, 430)
	defer tt.Close()
	tint := Variant("tau-ink").Color("tint.note_active")
	measurements := []PassageNote{{Range: note, Height: 38}, {Range: second, Height: 40}}
	var last float32 = -1
	for _, w := range []float32{296, 151} {
		tt.Resize(w, 430)
		tt.Frame()
		got := view.PlacePassages(measurements, 0, true)
		if len(got) != 2 {
			t.Fatalf("passages not laid out: %+v", got)
		}
		y := firstMarkdownColor(tt, color.RGBA{tint.R, tint.G, tint.B, tint.A}, 0, int(w))
		bodyTop := view.Element.Bounds().Y
		blocks := view.Blocks()
		if len(blocks) != 3 {
			t.Fatalf("want three blocks: %+v", blocks)
		}
		if y < 0 || math.Abs(float64(float32(y)-bodyTop-got[0].AnchorY)) > 2 ||
			got[0].AnchorY != blocks[1].Element.LayoutBounds().Y-bodyTop || got[0].AnchorY != got[1].AnchorY {
			t.Errorf("width %.0f: first tinted pixel at %d; block top %g; anchors = %v", w, y, blocks[1].Element.LayoutBounds().Y, got)
		}
		if got[0].AnchorY <= last {
			t.Errorf("passage did not move down after narrowing: %v → %v", last, got[0].AnchorY)
		}
		last = got[0].AnchorY
		if got[0].Leader || !got[1].Leader || got[1].Top != got[0].Top+38+12 {
			t.Errorf("wide margin collision: %+v", got)
		}
		inline := view.PlacePassages(measurements, 0, false)
		next, _ := tt.Find("The next paragraph.")
		if len(inline) != 2 || inline[0].BlockStart != len(lead) || inline[0].Top < got[0].AnchorY ||
			inline[0].Top > next.Y-bodyTop+12 || inline[1].Top != inline[0].Top+38+12 || inline[1].Leader {
			t.Errorf("folded margin placement: %+v", inline)
		}
	}
}
