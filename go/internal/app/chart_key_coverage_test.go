package app

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/keys"
)

func TestChartAdvertisedKeyCoverage(t *testing.T) {
	a, tt := coverageWorkspace(t, 1100, nil)
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
	press("<Esc><leader>omgg<CR>")
	tt.Advance(100 * time.Millisecond)
	if route := a.Route(); route.Kind != RouteChart || route.Metric != "pi.ai.tokens" {
		t.Fatalf("expected fixture's first pin, got %+v", route)
	}
	bindings := a.Keymap().ActiveBindings(keys.Chart, keys.Normal)
	if !hasEffectiveBinding(bindings, "<leader>mg", "chart.split") {
		t.Fatal("keymap did not declare the chart Split key")
	}
	press("<leader>mg")
	if a.Focus() != FloatRegion || !tt.HasExactText("Split") {
		t.Fatal("default Split binding did not open its picker")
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
	// Force the selected strips offscreen with the native wheel. A strip
	// motion must both change the bucket readout's strip and reveal that row.
	tt.Resize(1100, 330)
	stage, _ := tt.Find("Stage")
	point := ui.Point{X: stage.X + stage.W/2, Y: stage.Y + stage.H/2}
	visible := func(text string) bool {
		b, ok := tt.Find(text)
		return ok && b.Y >= stage.Y && b.Y+b.H <= stage.Y+stage.H
	}
	tt.Scroll(point, 0, -10_000)
	if visible("output") {
		t.Fatal("output strip already visible; reveal probe needs overflow")
	}
	press("2j")
	if read() != second || !visible("output") {
		t.Fatal("counted j did not select and reveal the output strip")
	}
	press("2k")
	if read() != last || !visible("input") {
		t.Fatal("counted k did not select and reveal the input strip")
	}

	// Start the inert probe between the ends so either direction of
	// keyboard paging would show up. The wheel still moves the chart.
	position := func() float32 {
		t.Helper()
		b, ok := tt.Find(last.line)
		if !ok {
			t.Fatal("the plot's readout was not mounted")
		}
		return b.Y
	}
	tt.Scroll(point, 0, -10_000)
	top := position()
	tt.Scroll(point, 0, 10_000)
	bottom := position()
	tt.Scroll(point, 0, (bottom-top)/2)
	if middle := position(); middle <= bottom || middle >= top {
		t.Fatalf("wheel did not reach an interior scroll position: %g, %g, %g", top, middle, bottom)
	}
	checkRetiredReaderKeys(t, a, tt, "gg", "G", "<C-d>", "<C-u>", "/", "?", "n", "N", "z")

	// z no longer starts a prefix, so the following h/l still move time.
	// Neither physical sequence pans the chart as the old reader tried to.
	anchor, _ := tt.Find("pi.ai.tokens")
	for _, step := range []struct {
		seq  string
		want bucketReadout
	}{{"zh", prior}, {"zl", last}} {
		press(step.seq)
		if bounds, ok := tt.Find("pi.ai.tokens"); !ok || bounds != anchor || read() != step.want {
			t.Fatalf("%s did not behave like the standalone time command", step.seq)
		}
	}
}

func checkRetiredReaderKeys(t *testing.T, a *App, tt *ui.Tester, extra ...string) {
	t.Helper()
	// Normal h/l and j/k still move Chart data. Project also keeps row
	// search and half pages. The remaining former reader keys are inert
	// in both contexts, including when physically pressed while unbound.
	common := []string{"w", "b", "e", "0", "$", "{", "}", "(", ")", "H", "M", "L", "<C-f>", "<C-b>",
		"<C-e>", "<C-y>", "zz", "zt", "zb", "*", "#", "v", "V", "y", "yy", "<leader>y", "<leader>yy"}
	route, target := a.Route(), a.Target(StageRegion)
	scope := a.active().scope.Peek()
	tt.SetClipboard("untouched")
	before := tt.Image()
	stage, ok := tt.Find("Stage")
	if !ok {
		t.Fatal("no painted stage")
	}
	unchanged := func() bool {
		after := tt.Image()
		for y := int(stage.Y); y < int(stage.Y+stage.H); y++ {
			lo, hi := before.PixOffset(int(stage.X), y), before.PixOffset(int(stage.X+stage.W), y)
			if !bytes.Equal(before.Pix[lo:hi], after.Pix[lo:hi]) {
				return false
			}
		}
		return true
	}
	for _, seq := range append(extra, common...) {
		coveragePress(t, tt, seq)
		if a.Route() != route || a.Target(StageRegion) != target || a.Focus() != StageRegion ||
			a.active().scope.Peek() != scope || a.top.Peek() != nil || a.pending.Peek() != "" || a.echo.Peek() != "" ||
			tt.Clipboard() != "untouched" || !unchanged() {
			t.Fatalf("retired %s key %q changed the drawn view, cursor, mode, focus, or clipboard (focus %v, scope %+v, pending %q, status %q, target changed %t)",
				scope.ctx, seq, a.Focus(), a.active().scope.Peek(), a.pending.Peek(), a.echo.Peek(), a.Target(StageRegion) != target)
		}
	}
}
