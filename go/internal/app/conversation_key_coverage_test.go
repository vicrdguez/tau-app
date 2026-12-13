package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
)

func TestWorkspaceConversationBlockKeyCoverage(t *testing.T) {
	const lead = "é🙂 The first reader block has a hard break."
	const continuation = "Its continuation has enough text to wrap naturally through several painted lines at the narrow reading width."
	const first = lead + "\n" + continuation
	const second = "The second reader block."
	const thirdTail = "The final line of the third reader block."
	const third = "The third reader block.\n" + thirdTail
	const fourth = "Outside the selected blocks."
	const span = first + "\n\n" + second + "\n\n\n" + third
	a, tt := coverageConversationText(t, span+"\n\n"+fourth)
	if box := convBounds(t, tt, first); box.H <= 2*Type("prose").Line+1 {
		t.Fatalf("fixture must paint more than the two explicit lines in the first block: %+v", box)
	}
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
	land := func(phrase string) {
		t.Helper()
		press("/")
		tt.Type(phrase)
		press("<CR>")
	}
	yank := func(seq, want string) {
		t.Helper()
		tt.SetClipboard("unchanged")
		press(seq)
		if got := tt.Clipboard(); got != want {
			t.Errorf("%s copied %q, want %q", seq, got, want)
		}
	}
	for _, tc := range []struct{ from, move, want string }{
		{continuation, "j", second}, {thirdTail, "k", second}, {lead, "2j", third}, {thirdTail, "2k", first},
		{continuation, "<Down>", second}, {thirdTail, "<Up>", second}, {lead, "2<Down>", third}, {thirdTail, "2<Up>", first},
		{lead, "}", second}, {thirdTail, "{", second}, {lead, "2}", third}, {thirdTail, "2{", first},
	} {
		land(tc.from)
		yank(tc.move+"yy", tc.want)
	}

	// The bands show exactly the blocks that y copies, even in reverse.
	for _, tc := range []struct{ from, seq string }{
		{continuation, "v2j"}, {thirdTail, "v2k"}, {continuation, "V2<Down>"}, {thirdTail, "V2<Up>"},
	} {
		land(tc.from)
		press(tc.seq)
		if scope := a.active().scope.Peek(); scope != (keyScope{keys.Conversation, keys.Visual}) {
			t.Errorf("%s entered %+v, want Conversation Visual", tc.seq, scope)
		}
		selection := a.Color("surface.selection")
		frame := tt.Image()
		for _, label := range []string{first, second, third, fourth} {
			box := convBounds(t, tt, label)
			pad := Type("prose").Line / 2
			for _, y := range []float32{box.Y + pad, box.Y + box.H - pad} {
				pixel := frame.RGBAAt(int(box.X)-6, int(y))
				if painted := pixel.R == selection.R && pixel.G == selection.G && pixel.B == selection.B; painted != (label != fourth) {
					t.Errorf("%s highlight for %q at y=%.1f = %v (pixel %+v)", tc.seq, label, y, painted, pixel)
				}
			}
		}
		stop := a.Target(StageRegion)
		yank("y", span)
		checkCoverageBadge(t, a, tt, "NORMAL", keys.Conversation, keys.Normal)
		if !a.region(StageRegion).host.FocusWithin() || a.Target(StageRegion) != stop {
			t.Errorf("%s followed by y moved the cursor or lost physical reader focus", tc.seq)
		}
	}
	land(continuation)
	yank("vy", first)
	// Resize changes painted line wraps, not which stop a key reaches.
	tt.Resize(1280, 800)
	land(continuation)
	yank("jyy", second)
}

func TestWorkspaceConversationHalfPageKeyCoverage(t *testing.T) {
	var blocks []string
	for i := 1; i <= 27; i++ {
		blocks = append(blocks, fmt.Sprintf("Stop %02d, first line.\nA second line in this very same stop.", i))
	}
	a, tt := coverageConversationText(t, strings.Join(blocks, "\n\n"))
	tt.Resize(640, 480)
	for _, tc := range []struct {
		from int
		key  string
		want int
	}{
		{3, "<C-d>", 13}, {25, "<C-u>", 15}, {3, "2<C-d>", 23}, {25, "2<C-u>", 5},
	} {
		coveragePress(t, tt, "/")
		tt.Type(fmt.Sprintf("Stop %02d,", tc.from))
		coveragePress(t, tt, "<CR>")
		before := a.Target(StageRegion)
		tt.SetClipboard("untouched")
		coveragePress(t, tt, tc.key+"yy")
		if got := tt.Clipboard(); got != blocks[tc.want-1] {
			t.Errorf("%s from stop %d copied %q, want stop %d", tc.key, tc.from, got, tc.want)
			continue
		}
		if a.Target(StageRegion) == before || !a.region(StageRegion).host.FocusWithin() {
			t.Errorf("%s copied the right stop without moving the reader cursor and retaining focus", tc.key)
		}
		box := convBounds(t, tt, blocks[tc.want-1])
		if view := convBounds(t, tt, "Conversation transcript"); !view.Contains(box.Center()) {
			t.Errorf("%s did not reveal stop %d: stop %+v transcript %+v", tc.key, tc.want, box, view)
		}
	}
}

func TestWorkspaceConversationYankObjectKeyCoverage(t *testing.T) {
	const first = "Café starts here. Later **source** has markup."
	const message = first + "\n\nAnother paragraph in the same message."
	const display = "Café starts here. Later source has markup."
	a, tt := coverageConversationText(t, message)
	coveragePress(t, tt, "/")
	tt.Type("Later") // Search lands on the block containing the match.
	coveragePress(t, tt, "<CR>")
	stop, box := a.Target(StageRegion), convBounds(t, tt, display)
	for _, tc := range []struct{ seq, want string }{
		{"yiw", "untouched"}, {"yaw", "untouched"}, {"yis", "untouched"}, {"yas", "untouched"},
		{"yy", first}, {"yip", first}, {"yap", first + "\n\n"}, {"yim", message}, {"yam", message},
		{":yank", first}, {":yank-clip", first},
	} {
		tt.SetClipboard("untouched")
		if ex, ok := strings.CutPrefix(tc.seq, ":"); ok {
			coveragePress(t, tt, ":")
			tt.Type(ex)
			coveragePress(t, tt, "<CR>")
		} else {
			coveragePress(t, tt, tc.seq)
		}
		if got := tt.Clipboard(); got != tc.want {
			t.Errorf("%s copied %q, want %q", tc.seq, got, tc.want)
		}
		if a.Target(StageRegion) != stop || convBounds(t, tt, display) != box ||
			a.active().scope.Peek() != (keyScope{keys.Conversation, keys.Normal}) || !a.region(StageRegion).host.FocusWithin() ||
			a.top.Peek() != nil || a.pending.Peek() != "" {
			t.Errorf("%s altered the reader's stop, viewport, mode, focus or command state", tc.seq)
		}
	}
}

func TestWorkspaceConversationYankHelpKeyCoverage(t *testing.T) {
	const text = "Café starts here. Another sentence."
	a, tt := coverageConversationText(t, text)
	for _, prefix := range []string{"yi", "ya"} {
		tt.SetClipboard("untouched")
		coveragePress(t, tt, prefix)
		tt.Advance(time.Second)
		if a.active().scope.Peek() != (keyScope{keys.Conversation, keys.Normal}) || tt.Clipboard() != "untouched" {
			t.Fatalf("%s must wait for an object in the reader without copying or entering Compose", prefix)
		}
		for _, label := range []string{"copy block", "copy message"} {
			if !tt.HasExactText(label) {
				t.Errorf("%s prefix help did not paint %q: %q", prefix, label, tt.Texts())
			}
		}
		for _, label := range []string{"copy first word", "copy first sentence"} {
			if tt.HasExactText(label) {
				t.Errorf("%s advertised retired object %q", prefix, label)
			}
		}
		coveragePress(t, tt, "<Esc>")
		if a.pending.Peek() != "" || a.active().scope.Peek() != (keyScope{keys.Conversation, keys.Normal}) {
			t.Error("canceling yank help did not restore normal reader keys")
		}
	}
}

func TestWorkspaceConversationLinkAndHintKeyCoverage(t *testing.T) {
	const hintText = "A distinct stop for the pane hint."
	const url = "https://example.test/first"
	const linkBlock = "Leading prose before [first](" + url + ") and [second](https://example.test/second)."
	a, tt := coverageConversationText(t, hintText+"\n\n"+linkBlock)
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
	route := a.Route()
	press("G")
	last := a.Target(StageRegion)
	press("gs")
	if !tt.HasExactText("HINT") {
		t.Fatal("Conversation gs did not paint pane hints")
	}
	press(hintAt(t, tt, a, hintText))
	tt.SetClipboard("untouched")
	press("yy")
	if a.Route() != route || a.Target(StageRegion) == last || tt.Clipboard() != hintText || len(tt.OpenedURLs()) != 0 {
		t.Fatalf("pane hint did not just move to %q: route %+v, clipboard %q, opened %v", hintText, a.Route(), tt.Clipboard(), tt.OpenedURLs())
	}
	press("Ggx")
	if a.active().scope.Peek().ctx != keys.Confirm || !tt.HasExactText(url) || len(tt.OpenedURLs()) != 0 {
		t.Errorf("gx did not ask for confirmation of the first link after leading prose: %q; opened %v", tt.Texts(), tt.OpenedURLs())
	} else {
		press("<CR>")
		if len(tt.OpenedURLs()) != 0 {
			t.Error("Enter opened a link without confirmation")
		}
		press("y")
		if got := tt.OpenedURLs(); !slices.Equal(got, []string{url}) {
			t.Errorf("gx then y opened %v, want only the first link", got)
		}
	}
	// The demo conversation is owned by render-core #3. gd goes to that
	// object, not to the external link; C-o restores this precise stop.
	press("gd")
	owner := Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "render-core", ID: 3}}
	if a.Route() != owner {
		t.Fatalf("gd went to %+v, want linked conversation %+v", a.Route(), owner)
	}
	press("<C-o>")
	tt.Advance(75 * time.Millisecond)
	if a.Route() != route || a.Target(StageRegion).Stop != last.Stop || !a.region(StageRegion).host.FocusWithin() {
		t.Errorf("C-o did not restore the prior link stop: route %+v, target %+v", a.Route(), a.Target(StageRegion))
	}
}

func TestWorkspaceConversationGroupKeyCoverage(t *testing.T) {
	a, tt := coverageWorkspace(t, 1280, nil)
	if !a.Show(coverageRoute(RouteConversation)) {
		t.Fatal("real Conversation screen unavailable")
	}
	tt.Advance(75 * time.Millisecond)
	press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
	stop := func() ReaderStop { return a.Target(StageRegion).Stop }
	for _, object := range []string{"m", "t"} {
		press("gg]" + object)
		first := stop()
		press("]" + object)
		next := stop()
		valid := func(s ReaderStop) bool {
			if object == "m" {
				return s.Kind == ReaderHead
			}
			return s.Kind == ReaderToolGroup || s.Kind == ReaderTool
		}
		if !valid(first) || !valid(next) || next == first {
			t.Errorf("]%s did not visit two distinct %s stops: %+v -> %+v", object, object, first, next)
		}
		press("[" + object)
		if got := stop(); got != first {
			t.Errorf("[%s reached %+v instead of returning to %+v", object, got, first)
		}
		press("gg2]" + object)
		if got := stop(); got != next {
			t.Errorf("2]%s from gg reached %+v, want second stop %+v", object, got, next)
		}
	}
}

// Both readers drop the character motions. Table pan is wheel-only.
var retiredReaderMotions = []string{"h", "l", "w", "b", "e", "0", "$", "(", ")", "*", "#", "zh", "zl", "<Left>", "<Right>"}

func TestWorkspaceConversationRetiredKeyCoverage(t *testing.T) {
	const source = "é🙂 Some distinctive words at the reader stop."
	a, tt := coverageConversationText(t, source)
	const clipboard = "untouched"
	for _, mode := range []keys.Mode{keys.Normal, keys.Visual} {
		if mode == keys.Visual {
			coveragePress(t, tt, "V")
		}
		bindings := a.Keymap().ActiveBindings(keys.Conversation, mode)
		stop := a.Target(StageRegion)
		box := convBounds(t, tt, source)
		// Editor-only keys and the nonexistent gb must not become reader commands either.
		for _, seq := range slices.Concat(retiredReaderMotions, []string{"f", "t", "%", ".", "gb"}) {
			if slices.ContainsFunc(bindings, func(b keys.Binding) bool { return keys.Written(b.Sequence) == seq }) {
				t.Errorf("Conversation/%s still advertises %s", mode, seq)
			}
			tt.SetClipboard(clipboard)
			coveragePress(t, tt, seq)
			if a.active().scope.Peek() != (keyScope{keys.Conversation, mode}) || a.Target(StageRegion) != stop ||
				!a.region(StageRegion).host.FocusWithin() || a.top.Peek() != nil || a.pending.Peek() != "" ||
				tt.Clipboard() != clipboard || convBounds(t, tt, source) != box {
				t.Errorf("retired Conversation %s/%s affected motion, clipboard, command state or focus", mode, seq)
			}
		}
	}
	tt.SetClipboard(clipboard)
	coveragePress(t, tt, "y")
	if got := tt.Clipboard(); got != source {
		t.Errorf("retired keys changed the whole-stop Visual range: copied %q, want %q", got, source)
	}
	for _, ctx := range []keys.Context{keys.Composer, keys.Start, keys.Note, keys.Field} {
		bindings := a.Keymap().ActiveBindings(ctx, keys.Normal)
		for _, seq := range []string{"h", "w", "0", "$"} {
			if !hasEffectiveBinding(bindings, seq, "") {
				t.Errorf("%s lost %s outside the Conversation reader", ctx, seq)
			}
		}
	}
}

func TestWorkspaceConversationNativeMouseCopyCoverage(t *testing.T) {
	const picked = "é🙂日本"
	const source = picked + " stays in a longer block."
	a, tt := coverageConversationText(t, source)
	box := convBounds(t, tt, source)
	y := box.Center().Y
	at := func(prefix string) float32 { return box.X + ui.ShapeText(prefix, Type("prose").Style(), 0).Width }
	drag := func(x1, x2 float32) { tt.Drag(ui.Point{X: x1, Y: y}, ui.Point{X: x2, Y: y}) }
	drag(box.X+1, at(picked)-1)
	stop := a.Target(StageRegion)
	copied := func(action, want string) {
		t.Helper()
		tt.SetClipboard("untouched")
		tt.Key(ui.Cmd, ui.KeyC)
		if got := tt.Clipboard(); got != want {
			t.Errorf("%s + Cmd-C copied %q, want %q", action, got, want)
		}
		if a.Target(StageRegion) != stop || a.active().scope.Peek() != (keyScope{keys.Conversation, keys.Normal}) {
			t.Errorf("%s moved the whole-stop cursor or entered Vim Visual", action)
		}
	}
	copied("native mouse drag", picked)
	tt.Key(ui.Shift, ui.KeyRight)
	copied("Shift+Right", picked+" ")
	tt.Key(ui.Shift, ui.KeyLeft)
	copied("Shift+Left", picked)
	tt.Key(ui.Shift, ui.KeyEnd)
	copied("Shift+End", source)
	drag(at(picked)-1, at("é🙂")-1)
	tt.Key(ui.Shift, ui.KeyHome)
	copied("Shift+Home", picked)
}

func TestWorkspaceConversationNativeVerticalSelectionKeyCoverage(t *testing.T) {
	const source = "Prefix in the first line.\nPrefix in the second line."
	a, tt := coverageConversationText(t, source)
	box := convBounds(t, tt, source)
	y := box.Y + Type("prose").Line/2
	x := box.X + ui.ShapeText("Prefix", Type("prose").Style(), 0).Width
	tt.Drag(ui.Point{X: box.X + 1, Y: y}, ui.Point{X: x - 1, Y: y})
	stop := a.Target(StageRegion)
	for _, tc := range []struct {
		key  ui.Key
		want string
	}{
		{ui.KeyDown, "Prefix in the first line.\nPrefix"}, {ui.KeyUp, "Prefix"},
	} {
		tt.Key(ui.Shift, tc.key)
		tt.SetClipboard("untouched")
		tt.Key(ui.Cmd, ui.KeyC)
		if got := tt.Clipboard(); got != tc.want || a.Target(StageRegion) != stop {
			t.Errorf("Shift+%v copied %q, want %q without changing reader stop", tc.key, got, tc.want)
		}
	}
}
