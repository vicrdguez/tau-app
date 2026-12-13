package app

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDecisionNativeTablePan(t *testing.T) {
	const intro = "Decision intro paragraph."
	const second = "Second substantial column"
	const neighbor = "Second neighboring column"
	const between = "Prose between tables keeps its own layout."
	const table = "| First substantial column | " + second +
		" | Third substantial column | Fourth substantial column | Fifth substantial column | Sixth substantial column | Seventh substantial column |\n" +
		"|---|---|---|---|---|---|---|\n| one | two | three | four | five | six | seven |"
	const fitted = "| Left heading | Right heading |\n|---|---|\n| left | right |"

	t.Run("overflowing mixed basis at 640x480", func(t *testing.T) {
		otherTable := strings.ReplaceAll(table, "substantial", "neighboring")
		source := intro + "\n\n" + table + "\n\n" + between + "\n\n" + otherTable
		tt, a := mountNativeDecisionRoot(t, decisionTestFixture(t, source), 640, Ember, false)
		tt.Resize(640, 480)
		decisionKeys(tt, "ggj")
		route, target := a.Route(), a.Target(StageRegion)
		outbox := slices.Clone(a.Model.Peek().Outbox)
		answerState := slices.Clone(a.Model.Peek().Decisions)
		checkAuthority := func(want Target) {
			t.Helper()
			if a.Route() != route || a.Target(StageRegion) != want || a.Focus() != StageRegion || !a.region(StageRegion).host.FocusWithin() {
				t.Error("pan changed the Decision route, target, or native focus")
			}
			if a.top.Peek() != nil || !slices.Equal(a.Model.Peek().Outbox, outbox) || !slices.Equal(a.Model.Peek().Decisions, answerState) {
				t.Error("pan opened a float or changed answer state")
			}
		}
		copyHere := func(want string) {
			t.Helper()
			tt.SetClipboard("")
			decisionKeys(tt, "y")
			if got := tt.Clipboard(); got != want {
				t.Errorf("pan changed the mapped passage or selection: copied %q, want %q", got, want)
			}
		}
		copyHere(table) // ggj selects the first native table, not either prose row
		start, ink := decisionTableHeader(t, tt, second)
		otherStart, otherInk := decisionTableHeader(t, tt, neighbor)
		introStart, betweenStart := decisionNativeBounds(t, tt, intro), decisionNativeBounds(t, tt, between)
		decisionNativeCapture(t, tt, "table-640-start")
		checkOther := func() {
			t.Helper()
			if r, x := decisionTableHeader(t, tt, neighbor); r != otherStart || x != otherInk {
				t.Errorf("pan moved the unselected neighboring table: %+v → %+v, ink X %d → %d", otherStart, r, otherInk, x)
			}
			if decisionNativeBounds(t, tt, intro) != introStart || decisionNativeBounds(t, tt, between) != betweenStart {
				t.Error("pan moved adjacent prose")
			}
		}
		checkMotion := func(label, input string, before ui.Rect, beforeInk int, dx float32) (ui.Rect, int) {
			t.Helper()
			after, afterInk := decisionTableHeader(t, tt, label)
			t.Logf("%s on %q: header X %.1f → %.1f, painted ink X %d → %d, Y %.1f → %.1f", input, label, before.X, after.X, beforeInk, afterInk, before.Y, after.Y)
			if math.Abs(float64(after.X-before.X-dx)) > 0.1 || math.Abs(float64(afterInk-beforeInk)-float64(dx)) > 1 || after.Y != before.Y {
				t.Errorf("%s: want %.1f DIP of painted horizontal motion only", input, dx)
			}
			return after, afterInk
		}
		checkPan := func(input string, before ui.Rect, beforeInk int, dx float32) (ui.Rect, int) {
			t.Helper()
			after, afterInk := checkMotion(second, input, before, beforeInk, dx)
			checkOther()
			checkAuthority(target)
			return after, afterInk
		}

		wheel := ui.Point{X: start.X + 8, Y: start.Y + start.H/2}
		tt.Scroll(wheel, 75, 0)
		wheeled, wheeledInk := checkPan("wheel +75", start, ink, -75)
		decisionNativeCapture(t, tt, "table-640-wheel")
		decisionKeys(tt, "zh")
		back, backInk := checkPan("zh", wheeled, wheeledInk, 0)
		decisionKeys(tt, "2zh")
		checkPan("2zh", back, backInk, 0)
		decisionNativeCapture(t, tt, "table-640-zh")
		copyHere(table)

		tt.Scroll(wheel, -1000, 0)
		if r, x := decisionTableHeader(t, tt, second); r != start || x != ink {
			t.Fatalf("wheel did not restore the first table: %+v, ink X %d", r, x)
		}
		decisionKeys(tt, "zl")
		checkPan("zl", start, ink, 0)
		decisionKeys(tt, "ggVj") // a linewise selection from the prose through the table
		forward, forwardInk := decisionTableHeader(t, tt, second)
		decisionKeys(tt, "2zl")
		checkPan("2zl in Visual line mode", forward, forwardInk, 0)
		decisionNativeCapture(t, tt, "table-640-zl")
		copyHere(intro + "\n\n" + table) // not just the table at the active stop

		decisionKeys(tt, "gg") // prose selected; wheel can still pan the unselected table
		proseTarget := a.Target(StageRegion)
		copyHere(intro)
		tt.Scroll(wheel, -1000, 0)
		tt.Scroll(wheel, 75, 0)
		before, beforeInk := decisionTableHeader(t, tt, second)
		if before.X != wheeled.X {
			t.Fatalf("wheel did not pan the unselected table: %+v", before)
		}
		for _, seq := range []string{"2zh", "2zl"} {
			decisionKeys(tt, seq)
			checkMotion(second, seq+" with prose selected", before, beforeInk, 0)
			checkOther()
			checkAuthority(proseTarget)
		}
		copyHere(intro)

		decisionKeys(tt, "3j") // switch to the other table while the first stays panned
		otherTarget := a.Target(StageRegion)
		copyHere(otherTable)
		otherBefore, otherBeforeInk := decisionTableHeader(t, tt, neighbor)
		before, beforeInk = decisionTableHeader(t, tt, second)
		decisionKeys(tt, "2zl")
		checkMotion(neighbor, "2zl with second table selected", otherBefore, otherBeforeInk, 0)
		checkMotion(second, "2zl with second table selected", before, beforeInk, 0)
		tt.Scroll(ui.Point{X: otherBefore.X + 8, Y: otherBefore.Y + otherBefore.H/2}, 75, 0)
		checkMotion(neighbor, "wheel on second table", otherBefore, otherBeforeInk, -75)
		checkMotion(second, "wheel on second table", before, beforeInk, 0)
		if decisionNativeBounds(t, tt, intro) != introStart || decisionNativeBounds(t, tt, between) != betweenStart {
			t.Error("wheel on second table moved adjacent prose")
		}
		copyHere(otherTable)
		tt.Advance(500 * time.Millisecond)
		checkAuthority(otherTarget)

		// Native Copy uses only the text selected in the moved cell.
		// Reader yank above still copies the original source of the table.
		cell := decisionNativeBounds(t, tt, neighbor)
		y := cell.Y + cell.H/2
		tt.Drag(ui.Point{X: cell.X + 14, Y: y}, ui.Point{X: cell.X + 120, Y: y})
		tt.SetClipboard("")
		tt.Key(ui.Cmd, ui.KeyC)
		if got := tt.Clipboard(); len(got) < len("Second") || !strings.Contains(neighbor, got) {
			t.Errorf("native Copy on the panned cell = %q, want a selection within %q", got, neighbor)
		}
	})

	for _, width := range []int{640, 1280} {
		t.Run(fmt.Sprintf("fitted table at %d", width), func(t *testing.T) {
			tt, a := mountNativeDecisionRoot(t, decisionTestFixture(t, intro+"\n\n"+fitted+"\n\n"+between), width, Ember, false)
			tt.Resize(float32(width), 480)
			decisionKeys(tt, "ggj")
			before, ink := decisionTableHeader(t, tt, "Right heading")
			prose := decisionNativeBounds(t, tt, intro)
			tt.Scroll(before.Center(), 75, 0)
			if r, x := decisionTableHeader(t, tt, "Right heading"); r != before || x != ink {
				t.Fatal("the fitted control unexpectedly overflows")
			}
			for _, seq := range []string{"2zl", "2zh"} {
				decisionKeys(tt, seq)
				if r, x := decisionTableHeader(t, tt, "Right heading"); r != before || x != ink || decisionNativeBounds(t, tt, intro) != prose {
					t.Errorf("%s moved a fitted table or its surrounding prose", seq)
				}
			}
			decisionKeys(tt, "y")
			if tt.Clipboard() != fitted || a.Focus() != StageRegion {
				t.Error("fitted-table pan changed the mapped passage or focus")
			}
			decisionNativeCapture(t, tt, fmt.Sprintf("table-%d-fitted", width))
		})
	}
}

// Require both the real semantic header and its painted glyphs. Find alone
// can return layout boxes outside a scroll clip, even for text never painted.
func decisionTableHeader(t *testing.T, tt *ui.Tester, label string) (ui.Rect, int) {
	t.Helper()
	r := decisionNativeBounds(t, tt, label)
	if a, ok := tt.AccessByRole(ui.RoleColumnHeader, label); !ok || a.Offscreen {
		t.Fatalf("missing visible native column header %q: %+v", label, a)
	}
	img := tt.Image()
	// Sample the empty left padding as the background, including any
	// Visual selection tint. Find the first contrasting pixel inside it.
	clip := img.Bounds().Intersect(image.Rect(int(r.X)+6, int(r.Y)+7, int(r.X+r.W/2), int(r.Y+r.H)-7))
	for x := clip.Min.X + 1; x < clip.Max.X; x++ {
		for y := clip.Min.Y; y < clip.Max.Y; y++ {
			bg, c := img.RGBAAt(clip.Min.X, y), img.RGBAAt(x, y)
			if int(c.G)-int(bg.G) > 60 {
				return r, x
			}
		}
	}
	t.Fatalf("no painted header glyphs for %q in %+v", label, r)
	return ui.Rect{}, 0
}
