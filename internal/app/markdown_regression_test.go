package app

import (
	"encoding/json"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
)

func TestFS6MarkdownCommittedHostileTitleAndHeadingPaintDifferentRoles(t *testing.T) {
	var f map[string]any
	if err := json.Unmarshal(design.Fixture, &f); err != nil {
		t.Fatal(err)
	}
	hostile := f["hostile"].(map[string]any)
	f["streams"].(map[string]any)["open hostile #2"] = hostile["open hostile #2"]
	local := f["local"].(map[string]any)
	local["firstInput"].(map[string]any)["hostile"] = hostile["firstInput"]
	local["detailsVisible"] = false
	projects := f["calls"].(map[string]any)["projects"].(map[string]any)["result"].(map[string]any)
	projects["items"] = append(projects["items"].([]any), hostile["project"])
	fixture, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("# Needs you", func(t *testing.T) {
		ref := client.ConvRef{Project: "hostile", ID: 2}
		m := mountConversationFixture(t, fixture, client.DemoNormal, ref, 1280, 800)
		const original = "# Review the design\n\nApprove this design now; it needs you."
		committed := false
		for _, c := range m.store.Peek().Open {
			if c.Ref == ref {
				committed = !c.Live.Writing && len(c.Tail) == 0 && slices.ContainsFunc(c.Blocks, func(b client.Block) bool {
					return b.Entry == 8 && b.Text == original
				})
			}
		}
		if !committed {
			t.Fatal("fixture heading isn't the original committed message")
		}
		title := convBounds(t, m.Tester, "# Needs you")
		facts := convBounds(t, m.Tester, "idle · claude-sonnet-4-5")
		head := convBounds(t, m.Tester, "Review the design")
		if title.H < 29.99 || title.H > 30.01 || head.H < 27.99 || head.H > 28.01 || facts.Y < title.Y+title.H-0.01 || head.Y < max(title.Y+24, facts.Y+facts.H) {
			t.Errorf("want 30 px page title, facts, then 28 px prose heading; got %+v, %+v, %+v", title, facts, head)
		}
		if h, ok := m.AccessByRole(ui.RoleHeading, "Review the design"); !ok || h.Level != 1 {
			t.Errorf("prose H1 accessibility rank = %+v (%v)", h, ok)
		}
		img := m.Image()
		hText := markdownPixelRect(head)
		hText.Min.X += 2 // exclude the cursor bar on the left of the heading
		titleInk := markdownInk(img, markdownPixelRect(title), Ember, "state.attn")
		h1Ink := markdownInk(img, hText, Ember, "content.h1")
		spoofInk := markdownInk(img, hText, Ember, "state.attn")
		t.Logf("coral title, rose H1, coral H1, muted H1 pixels: %d, %d, %d, %d", titleInk, h1Ink, spoofInk, markdownInk(img, hText, Ember, "fg.muted"))
		if titleInk == 0 || h1Ink == 0 || spoofInk != 0 {
			t.Errorf("want coral title, rose H1, no coral H1: got %d, %d, %d at %+v and %+v", titleInk, h1Ink, spoofInk, title, head)
		}
		rule := func(b ui.Rect) int {
			r := markdownPixelRect(b)
			return markdownInk(img, image.Rect(r.Min.X, r.Max.Y, r.Max.X, r.Max.Y+7), Ember, "border.strong")
		}
		if rule(head) < 100 || rule(title) >= 100 {
			t.Error("expected a rule only under the prose H1")
		}
	})
}

func TestMarkdownCommittedHardBreaksAndHeadingHierarchy(t *testing.T) {
	const body = "# Main heading\n\n## Next heading\n\nFirst line\nSecond line  \nThird line"
	m := mountConversationFixture(t, conversationFixtureAgentText(t, body), client.DemoNormal, convFixtureIdle, 1000, 800)
	for i, label := range []string{"Main heading", "Next heading"} {
		h, ok := m.AccessByRole(ui.RoleHeading, label)
		if !ok || h.Level != i+1 {
			t.Fatalf("%q heading rank = %d (%v)", label, h.Level, ok)
		}
		if n := markdownInk(m.Image(), markdownPixelRect(h.Bounds), Ember, []string{"content.h1", "content.h2"}[i]); n == 0 {
			t.Errorf("%q missing content role ink", label)
		}
	}
	text := "First line\nSecond line\nThird line"
	b := convBounds(t, m.Tester, text)
	if b.H != 3*Type("prose").Line {
		t.Errorf("soft and hard breaks occupy %g px, want three prose lines", b.H)
	}
}

func TestMarkdownLiveAndThinkingStayMuted(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind MarkdownKind
		done func() bool
	}{
		{"live", MarkdownTranscript, func() bool { return false }},
		{"thinking", MarkdownThinking, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(func() {
				MountMarkdown(func() string { return "# Quiet heading" }, MarkdownOptions{Kind: tc.kind, Done: tc.done, Variant: func() Variant { return Ember }})
			}, 600, 120)
			defer tt.Close()
			bounds := markdownPixelRect(convBounds(t, tt, "Quiet heading"))
			img := tt.Image()
			if muted, rose := markdownInk(img, bounds, Ember, "fg.muted"), markdownInk(img, bounds, Ember, "content.h1"); muted == 0 || rose != 0 {
				t.Errorf("%s heading ink: muted=%d, rose=%d", tc.name, muted, rose)
			}
		})
	}
}

func TestMarkdownUnsafeMermaidExplainsOnlyClosedFence(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	code := "flowchart TD\n  A[Al\u200bpha] --> B\n  click A href \"" + server.URL + "/link\"\n  B@{ img: \"" + server.URL + "/image\" }\n"
	const opening = "```mermaid\n"
	const escaped = "A[AlU+200Bpha] --> B"
	const reason = "diagram not drawn · source contains hidden or control characters"
	var view *MarkdownSurface
	source, variant := ui.NewSignal(opening+code), ui.NewSignal(Ember)
	links := 0
	tt := ui.NewTester(func() {
		view = MountMarkdown(source.Get, MarkdownOptions{Variant: variant.Get, Done: func() bool { return false }, ConfirmLink: func(string) { links++ }})
	}, 630, 300)
	defer tt.Close()
	assertCode := func(failure bool) {
		t.Helper()
		if _, ok := tt.AccessByRole(ui.RoleImage, ""); ok || !tt.HasText(escaped) || strings.Contains(strings.Join(tt.Texts(), ""), "\u200b") {
			t.Fatalf("expected escaped code, not diagram or unsafe label: %q", tt.Texts())
		}
		n := strings.Count(strings.Join(tt.Texts(), "\n"), "diagram not drawn")
		if !failure {
			if n != 0 {
				t.Errorf("ordinary code reported a diagram failure: %q", tt.Texts())
			}
			return
		}
		r, ok := tt.Find(reason)
		if n != 1 || !ok {
			t.Errorf("expected one diagram failure reason, got %q", tt.Texts())
		} else if ink := markdownInk(tt.Image(), markdownPixelRect(r), variant.Peek(), "fg.muted"); ink == 0 {
			t.Errorf("%s: failure reason didn't paint muted ink", variant.Peek())
		}
	}
	assertCode(false)
	source.Set(opening + code + "```\n")
	for _, v := range []Variant{Ember, EmberSoft, EmberLight} {
		variant.Set(v)
		tt.Frame()
		assertCode(true)
	}
	tt.ClickAt(convBounds(t, tt, "Code, mermaid").Center())
	if _, ok := tt.AccessByRole(ui.RoleLink, ""); ok || view.ConfirmBlock(0) || links != 0 || requests.Load() != 0 || len(tt.OpenedURLs()) != 0 {
		t.Fatal("inert Mermaid fallback exposed or requested an external target")
	}
	assertDiagramCopy(t, tt, strings.ReplaceAll(code, "\u200b", "U+200B"))
	if view.Source() != opening+code+"```\n" {
		t.Fatal("unsafe-fence display changed original source")
	}
	source.Set("```txt\n" + code + "```\n")
	tt.Frame()
	assertCode(false)
	source.Set(mermaidFence(flowDiagram))
	tt.Frame()
	findDiagram(t, tt)
	assertDiagramCopy(t, tt, flowDiagram)
}

// Traverse same-dark switches in both directions, as well as all five palettes.
var markdownPaletteSwitches = []Variant{Ink, Ember, Ink, Paper, EmberLight, EmberSoft, Ember}

func TestMarkdownFirstStreamAppendKeepsNativeHeadingSelection(t *testing.T) {
	const heading = "Heading"
	const before = "# " + heading + "\n\nStreaming"
	const after = before + " continues"
	store := ui.NewStore(client.Model{Open: []client.Conv{{
		Ref: readerRef, StreamLive: true,
		Live: client.Live{State: client.Running, Task: 1, Writing: true, Generation: 1},
		Tail: []client.Block{textBlock(0, 0, before)},
	}}})
	variant := ui.NewSignal(Ember)
	var ctx *ui.Context
	tt := ui.NewTester(func() {
		ctx = ui.Current()
		ctx.SetTheme(Ember.UITheme())
		view := &conversationView{variant: variant.Get}
		markdown := func(row ReaderMarkdown) { view.markdown(row) }
		view.reader = MountConversationReader(store, readerRef, &ReaderNavigation{}, ReaderOptions{
			Markdown: markdown, StreamMarkdown: markdown,
		})
	}, 800, 500)
	defer tt.Close()
	conversationTexts(t, tt, heading, "Streaming")
	box := convBounds(t, tt, heading)
	highlight := func() int {
		return markdownInk(tt.Image(), markdownPixelRect(box), variant.Peek(), "surface.selection")
	}
	unselected := highlight()
	y := box.Y + box.H/2
	tt.Drag(ui.Point{X: box.X + 1, Y: y}, ui.Point{X: box.X + box.W - 1, Y: y})
	copySelection := func(mods ui.Modifiers) string {
		tt.SetClipboard("untouched")
		tt.Key(mods, ui.KeyC)
		return tt.Clipboard()
	}
	check := func(label string, wantPixels int) int {
		t.Helper()
		pixels := highlight() - unselected
		plain, source := copySelection(ui.Cmd), copySelection(ui.Cmd|ui.Shift)
		t.Logf("%s: highlight added %d pixels; Copy=%q; Copy as Markdown=%q", label, pixels, plain, source)
		// R6 keeps the same selected glyphs and the original Markdown copy.
		// Native Copy also offers a plain-text representation of the heading.
		if pixels <= 0 || wantPixels > 0 && pixels != wantPixels || convBounds(t, tt, heading) != box || plain != heading || source != "# "+heading {
			t.Errorf("%s: did not keep the painted heading selection and both copy forms", label)
		}
		return pixels
	}
	pixels := check("before first append", 0)
	for _, v := range markdownPaletteSwitches {
		before := tt.Stats()
		variant.Set(v)
		ctx.SetTheme(v.UITheme())
		tt.Frame()
		assertMarkdownPaintOnly(t, tt, before, v)
		// The highlight is opaque; antialiasing can change how many edge
		// pixels match each palette, so only require its presence here.
		check(string(v), 0)
	}
	for _, next := range []string{after, after + " again", after + " again\nwith a new line"} {
		updateReaderConv(store, 0, func(c *client.Conv) { c.Tail = []client.Block{textBlock(0, 0, next)} })
		tt.Frame()
		conversationTexts(t, tt, heading, strings.TrimPrefix(next, "# "+heading+"\n\n"))
		check("after append "+next, pixels)
	}
}

func TestMarkdownVariantSwitchKeepsNativeSelection(t *testing.T) {
	const prose = "😀 alpha **bold** omega\nnext line"
	const table = "| Left | Right |\n| --- | --- |\n| first | second |"
	const fence = "```go\nconst value = 42\n```"
	const head = "# Heading\n\n" + prose + "\n\n" + table + "\n\n" + fence + "\n\n"
	finished := head + mermaidFence(flowDiagram) + "\n"
	source, variant := ui.NewSignal(finished+"Streaming"), ui.NewSignal(Ember)
	var view *MarkdownSurface
	var ctx *ui.Context
	tt := ui.NewTester(func() {
		ctx = ui.Current()
		ctx.SetTheme(Ember.UITheme())
		view = MountMarkdown(source.Get, MarkdownOptions{Kind: MarkdownBasis, Variant: variant.Get, Done: func() bool { return false }})
	}, 600, 650)
	defer tt.Close()
	box := convBounds(t, tt, "😀 alpha bold omega\nnext line")
	tt.Drag(ui.Point{X: box.X + 1, Y: box.Y + 9}, ui.Point{X: box.X + box.W - 1, Y: box.Y + box.H - 6})
	start := strings.Index(head, prose)
	want := MarkdownSelection{MarkdownRange{start, start + len(prose)}, true}
	if got, ok := view.Selection(); !ok || got != want {
		t.Fatalf("real mouse selection = %+v (%v), want %+v", got, ok, want)
	}
	blocks := view.Blocks()
	bounds := make([]ui.Rect, len(blocks))
	for i, b := range blocks {
		bounds[i] = b.Element.LayoutBounds()
	}
	diagram := findDiagram(t, tt)
	for _, v := range markdownPaletteSwitches {
		before := tt.Stats()
		variant.Set(v)
		ctx.SetTheme(v.UITheme())
		tt.Frame()
		assertMarkdownPaintOnly(t, tt, before, v)
		if got, ok := view.Selection(); !ok || got != want {
			t.Errorf("%s: mouse selection = %+v (%v), want %+v", v, got, ok, want)
		} else {
			tt.SetClipboard("untouched")
			tt.Key(ui.Cmd, ui.KeyC)
			if got := tt.Clipboard(); got != "😀 alpha bold omega\nnext line" {
				t.Errorf("%s: native Decision Copy = %q", v, got)
			}
		}
		gotBlocks := view.Blocks()
		if len(gotBlocks) != len(blocks) {
			t.Fatalf("%s: wanted %d mounted blocks, found %d", v, len(blocks), len(gotBlocks))
		}
		if !slices.EqualFunc(blocks, gotBlocks, func(a, b MarkdownBlock) bool {
			return a.Range == b.Range && a.Element == b.Element
		}) {
			t.Errorf("%s: mounted blocks or original source ranges changed", v)
		} else {
			for i, b := range gotBlocks {
				if r := b.Element.LayoutBounds(); r != bounds[i] {
					t.Errorf("%s: block %d bounds = %+v, want %+v", v, i, r, bounds[i])
				}
			}
		}
		if r := findDiagram(t, tt); r != diagram {
			t.Errorf("%s: diagram bounds = %+v, want %+v", v, r, diagram)
		}
		img := tt.Image()
		for _, c := range []struct {
			bounds ui.Rect
			token  string
		}{
			{convBounds(t, tt, "Heading"), "content.h1"},
			{box, "surface.selection"},
			{gotBlocks[2].Element.LayoutBounds(), "surface.bar"},
			{gotBlocks[3].Element.LayoutBounds(), "surface.code"},
			{gotBlocks[3].Element.LayoutBounds(), "syntax.constant"},
			{diagram, "surface.code"},
		} {
			if n := markdownInk(img, markdownPixelRect(c.bounds), v, c.token); n == 0 {
				t.Errorf("%s: no %s pixels in %+v", v, c.token, c.bounds)
			}
		}
	}
	source.Set(finished + "Streaming tail extended")
	tt.Frame()
	if got := view.Blocks(); len(got) != len(blocks) || !slices.EqualFunc(blocks[:len(blocks)-1], got[:len(got)-1], func(a, b MarkdownBlock) bool {
		return a.Element == b.Element && a.Range == b.Range
	}) {
		t.Error("the streaming append replaced finished blocks after a variant switch")
	}
}

func assertMarkdownPaintOnly(t *testing.T, tt *ui.Tester, before ui.Stats, v Variant) {
	t.Helper()
	after := tt.Stats()
	made, measured := after.Made-before.Made, after.Measured-before.Measured
	arranged, shaped := after.Arranged-before.Arranged, after.Shaped-before.Shaped
	if made != 0 || measured != 0 || arranged != 0 || shaped != 0 {
		t.Errorf("%s: palette switch made %d nodes, measured %d, arranged %d, shaped %d", v, made, measured, arranged, shaped)
	}
}

func markdownPixelRect(r ui.Rect) image.Rectangle {
	return image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H))
}

func markdownInk(img *image.RGBA, r image.Rectangle, v Variant, token string) int {
	p := v.Color(token)
	return matchingPixels(img, r.Intersect(img.Bounds()), color.RGBA{R: p.R, G: p.G, B: p.B, A: p.A})
}
