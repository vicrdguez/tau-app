package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/keys"
	"tau/go/internal/local"
)

func TestChartAdvertisedKeyCoverage(t *testing.T) {
	witnessed := make(map[string]bool)
	t.Run("painted reader", func(t *testing.T) { chartPaintedReaderKeys(t, witnessed) })
	t.Run("data shadows and viewport", func(t *testing.T) { chartShadowAndViewportKeys(t, witnessed) })
	for _, seq := range declaredBuiltins(t)["reader_motions"] {
		if !witnessed[seq] {
			t.Errorf("Chart reader_motions %s was not driven by a painted behavior probe", seq)
		}
	}
}

func chartPaintedReaderKeys(t *testing.T, witnessed map[string]bool) {
	a, tt := coverageWorkspace(t, 1280, nil)
	c := keyAudit{t: t, a: a, tt: tt}
	press := func(seq string) { t.Helper(); c.press(seq); witnessed[seq] = true }
	press("<Esc><leader>omgg2j<CR>")
	tt.Advance(100 * time.Millisecond)
	if a.Route().Kind != RouteChart || !tt.HasText("297 measurements") || !tt.HasText("so far 9 measurements") {
		t.Fatalf("expected the recorded histogram and its real readout: %q", tt.Texts())
	}
	data := a.Target(StageRegion)
	press("K")
	if a.Focus() != StageRegion || !tt.HasText("It can't show percentiles, a median") {
		t.Fatal("Chart K did not paint the histogram's limits in place of the inherited Peek")
	}
	search := func(key, query string) {
		t.Helper()
		press(key)
		if a.active().scope.Peek().ctx != keys.Picker {
			t.Fatalf("%s did not open native Chart search", key)
		}
		c.audit("Chart " + key + " search")
		tt.Type(query)
		press("<CR>")
	}
	mark := func() ui.Rect {
		t.Helper()
		b := chartPaintedSelection(t, a, tt)
		if b.W == 0 {
			t.Fatalf("no Chart text selection was painted (scope %+v)", a.active().scope.Peek())
		}
		return b
	}
	inside := func(text string, mark ui.Rect) {
		t.Helper()
		var box ui.Rect
		var ok bool
		for _, painted := range tt.Texts() {
			if strings.Contains(painted, text) {
				box, ok = tt.Find(painted)
				if ok {
					break
				}
			}
		}
		if !ok || mark.X < box.X-1 || mark.X+mark.W > box.X+box.W+1 || mark.Y < box.Y-1 || mark.Y+mark.H > box.Y+box.H+1 {
			t.Fatalf("mark %+v did not land inside %q at %+v", mark, text, box)
		}
	}
	search("/", "where")
	where := mark()
	inside("297 measurements", where)
	press("w")
	word := mark()
	press("e")
	end := mark()
	press("b")
	if got := mark(); word.X <= where.X || end.X <= word.X || got != word {
		t.Fatalf("w/e/b did not traverse the neighboring summary word: where=%+v w=%+v e=%+v b=%+v", where, word, end, got)
	}
	press("0")
	left := mark()
	press("$")
	right := mark()
	inside("297 measurements", left)
	inside("297 measurements", right)
	if left.X >= where.X || right.X <= end.X || left.Y != right.Y {
		t.Fatalf("0/$ did not span the painted summary line: %+v .. %+v", left, right)
	}

	search("/", "mean")
	first := mark()
	press("n")
	next := mark()
	press("N")
	if next == first || mark() != first {
		t.Fatal("n/N did not traverse successive painted occurrences of mean")
	}
	press("*")
	if mark() != next {
		t.Fatal("* did not find the next occurrence of the word at the cursor")
	}
	press("#")
	if mark() != first {
		t.Fatal("# did not find the previous occurrence of the word at the cursor")
	}
	press("*")
	search("?", "mean")
	if mark() != first {
		t.Fatal("? did not search back to the preceding painted mean")
	}
	press("n")
	wrapped := mark()
	press("N")
	if wrapped == first || mark() != first {
		t.Fatal("n did not retain the reverse search direction at the document boundary")
	}

	press("gg")
	top := mark()
	press("G")
	bottom := mark()
	press("(")
	if got := mark(); bottom.Y <= top.Y || got.Y >= bottom.Y {
		t.Fatalf("gg/G/( did not reach painted document neighbors: %+v %+v %+v", top, bottom, got)
	}
	press(")")
	if mark() != bottom {
		t.Fatal(") did not return to the last painted text block")
	}
	press("gg")
	press("}")
	if mark().Y <= top.Y {
		t.Fatal("} did not land on the next painted block")
	}
	press("{")
	if mark() != top {
		t.Fatal("{ did not return to the preceding painted block")
	}
	press("L")
	last := mark()
	press("H")
	firstLine := mark()
	press("M")
	if mid := mark(); firstLine != top || last != bottom || mid.Y <= firstLine.Y || mid.Y >= last.Y {
		t.Fatalf("H/M/L did not reach the top/middle/bottom viewport lines: %+v %+v %+v", firstLine, mid, last)
	}

	tt.Resize(720, 800)
	search("/", "where")
	press("v")
	char := mark()
	checkCoverageBadge(t, a, tt, "VISUAL", keys.Chart, keys.Visual)
	press("l")
	if two := mark(); two.Y != char.Y || two.W <= char.W {
		t.Fatalf("Visual l did not extend by a neighboring character: %+v -> %+v", char, two)
	}
	press("h")
	if mark() != char {
		t.Fatal("Visual h did not return to the charwise anchor")
	}
	press("V")
	line := mark()
	checkCoverageBadge(t, a, tt, "V-LINE", keys.Chart, keys.Visual)
	if line.Y != char.Y || line.W <= char.W*2 {
		t.Fatalf("V did not select the whole drawn line: char=%+v line=%+v", char, line)
	}
	press("j")
	twoLines := mark()
	if twoLines.H <= line.H {
		t.Fatalf("Visual j did not select the adjacent wrapped summary line: %+v -> %+v", line, twoLines)
	}
	press("k")
	if mark() != line {
		t.Fatal("Visual k did not move back across the wrapped summary")
	}
	if a.Focus() != StageRegion || !tt.HasText("so far 9 measurements") || a.Target(StageRegion) != data {
		t.Fatal("reading the Chart took focus from the stage or moved the data cursor")
	}
	// Neither yank binding applies to Chart. Do not use clipboard changes as
	// a Chart motion oracle; a real reader yank is tested on Conversation.
	tt.SetClipboard("keep my clipboard")
	press("y<leader>y")
	if tt.Clipboard() != "keep my clipboard" || mark() != line {
		t.Fatal("Chart acquired a yank binding or lost its selection")
	}
	a.FocusSidebar()
	tt.Frame()
	checkCoverageBadge(t, a, tt, "NORMAL", keys.Sidebar, keys.Normal)
	press("q")
	checkCoverageBadge(t, a, tt, "V-LINE", keys.Chart, keys.Visual)
	if mark() != line {
		t.Fatal("leaving and returning to the Chart changed its selection")
	}
	press("<Esc>")
	checkCoverageBadge(t, a, tt, "NORMAL", keys.Chart, keys.Normal)
	if collapsed := mark(); collapsed.H >= twoLines.H || collapsed.W >= line.W {
		t.Fatalf("Escape did not collapse the Chart selection to its caret: %+v", collapsed)
	}
	c.finish()
}

func chartPaintedSelection(t *testing.T, a *App, tt *ui.Tester) ui.Rect {
	t.Helper()
	stage, ok := tt.Find("Stage")
	plot, hasPlot := tt.Find("Metric plot")
	if !ok || !hasPlot {
		t.Fatal("real Chart stage/plot not painted")
	}
	ink := a.Color("surface.selection")
	frame := tt.Image()
	loX, loY, hiX, hiY := frame.Bounds().Max.X, frame.Bounds().Max.Y, -1, -1
	for y := int(stage.Y); y < min(int(stage.Y+stage.H), frame.Bounds().Max.Y); y++ {
		if y >= int(plot.Y) && y < int(plot.Y+plot.H) {
			continue // the selected bucket also uses this color
		}
		for x := int(stage.X); x < min(int(stage.X+stage.W), frame.Bounds().Max.X); x++ {
			c := frame.RGBAAt(x, y)
			if c.R == ink.R && c.G == ink.G && c.B == ink.B {
				loX, hiX = min(loX, x), max(hiX, x)
				loY, hiY = min(loY, y), max(hiY, y)
			}
		}
	}
	if hiX < loX {
		return ui.Rect{}
	}
	return ui.Rect{X: float32(loX), Y: float32(loY), W: float32(hiX - loX + 1), H: float32(hiY - loY + 1)}
}

func chartShadowAndViewportKeys(t *testing.T, witnessed map[string]bool) {
	a, tt := coverageWorkspace(t, 1100, func(p local.Profile, _ *RootOptions) {
		if err := p.EditSetting([]string{"keys", "chart.split", "<leader>mg"}, "<leader>mz"); err != nil {
			t.Fatal(err)
		}
	})
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq); witnessed[seq] = true }
	press("<Esc><leader>omgg<CR>")
	tt.Advance(100 * time.Millisecond)
	if route := a.Route(); route.Kind != RouteChart || route.Metric != "pi.ai.tokens" {
		t.Fatalf("expected fixture's first pin, got %+v", route)
	}
	press("<leader>mg")
	if a.Focus() == FloatRegion {
		t.Fatal("superseded Split binding still acted")
	}
	bindings := a.Keymap().ActiveBindings(keys.Chart, keys.Normal)
	if !hasEffectiveBinding(bindings, "<leader>mz", "chart.split") {
		t.Fatal("profile override did not reach the chart")
	}
	press("<leader>mz")
	if a.Focus() != FloatRegion || !tt.HasExactText("Split") {
		t.Fatal("effective Split binding did not open its picker")
	}
	// Splitting by kind clears the pin's kind=output filter. Use the real
	// recorded input/output/cache strips, not a fabricated multi-strip chart.
	tt.Type("kind")
	press("<CR>")
	tt.Advance(100 * time.Millisecond)

	type bucketReadout struct{ time, strip, line string }
	read := func() bucketReadout {
		t.Helper()
		for _, line := range tt.Texts() {
			body, _, ok := strings.Cut(line, " · every kind ")
			if !ok {
				continue
			}
			bucket, strip, ok := strings.Cut(body, " · ")
			if !ok || !strings.Contains(bucket, " to ") {
				continue
			}
			fields := strings.Fields(strings.TrimPrefix(strip, "so far "))
			if len(fields) != 0 {
				return bucketReadout{bucket, fields[0], line}
			}
		}
		t.Fatalf("chart did not paint the split bucket readout: %q", tt.Texts())
		return bucketReadout{}
	}
	last := read()
	press("h")
	prior := read()
	press("h")
	twoEarlier := read()
	latestStart, latestEnd, _ := strings.Cut(last.time, " to ")
	priorStart := strings.Fields(prior.time)
	if latestEnd != "now" || len(priorStart) < 3 ||
		!strings.HasSuffix(prior.time, " to "+latestStart) ||
		!strings.HasSuffix(twoEarlier.time, " to "+priorStart[len(priorStart)-3]) ||
		last.strip != "input" || prior.strip != "input" || twoEarlier.strip != "input" ||
		!strings.Contains(twoEarlier.line, "input no measurements") {
		t.Fatalf("h did not reach the preceding recorded buckets within the input strip: %v %v %v", last, prior, twoEarlier)
	}
	press("2l")
	if got := read(); got != last {
		t.Fatalf("counted l = %v, want latest bucket in the same strip %v", got, last)
	}
	press("j")
	next := read()
	press("j")
	second := read()
	if next.strip != "cache_read" || second.strip != "output" || next.time != last.time || second.time != last.time {
		t.Fatalf("j did not reach the recorded cache-read and output strips at fixed time: %v %v %v", last, next, second)
	}
	press("2k")
	if got := read(); got != last {
		t.Fatalf("counted k = %v, want first strip at the same time %v", got, last)
	}
	// A fitted chart has no horizontal overflow. zh/zl must not alter the
	// selected bucket/strip or pan a metric label.
	bounds, found := tt.Find(last.line)
	if !found {
		t.Fatal("chart readout missing")
	}
	for _, seq := range []string{"zl", "zh"} {
		press(seq)
		if got, ok := tt.Find(last.line); !ok || got != bounds || read() != last {
			t.Fatalf("%s changed a fitted chart", seq)
		}
	}

	// Make the multi-strip plot overflow vertically. The wheel proves the
	// chosen painted anchor can scroll before judging a viewport binding.
	c := keyAudit{t: t, a: a, tt: tt}
	tt.Resize(1100, 420)
	point := ui.Point{X: 680, Y: 235}
	position := func() float32 {
		t.Helper()
		r, ok := tt.Find(last.line)
		if !ok {
			t.Fatal("the plot's readout was not mounted")
		}
		return r.Y
	}
	tt.Scroll(point, 0, -10_000)
	top := position()
	tt.Scroll(point, 0, 10_000)
	bottom := position()
	if top == bottom {
		t.Fatal("wheel could not scroll the multi-strip fixture; viewport probe has no overflow")
	}
	for _, seq := range []string{"<C-d>", "<C-u>", "<C-f>", "<C-b>", "<C-e>", "<C-y>", "zt", "zz", "zb"} {
		moved := false
		for _, start := range []float32{-10_000, 10_000} {
			tt.Scroll(point, 0, start)
			from := position()
			press(seq)
			if position() != from {
				moved = true
				break
			}
		}
		if !moved {
			c.gap("Chart [builtin] reader_motions %s did not scroll the overflowing chart", seq)
		}
	}
	c.finish()
}
