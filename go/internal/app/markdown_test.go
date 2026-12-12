package app

import (
	"image/color"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMarkdownNativeBlocks(t *testing.T) {
	src := "# Report <b>tag</b> <design>unknown</design>\n\nfirst\nsecond <b>literal</b> <mark>marker</mark> ~~old~~ <br>  \nthird\n\n" +
		"> First quote line\n> second quote line\n\n" +
		"- [x] task\n  second list line\n- *next*\n\n> [!TIP]\n> alert-body\n\n" +
		"| left | right |\n| --- | --- |\n| one | two |\n\n" +
		"footnote[^a]\n\n[^a]: footnote-body\n\n" +
		"```go\nconst x = 1\n```"
	tt := ui.NewTester(func() { MountMarkdown(func() string { return src }, MarkdownOptions{}) }, 720, 920)
	defer tt.Close()
	for _, want := range []string{"Report tag <design>unknown</design>", "first\nsecond literal marker old \n\nthird", "First quote line\nsecond quote line",
		"task\nsecond list line", "next", "Tip", "alert-body", "one", "two", "footnote", "footnote-body", "const x = 1"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in %q", want, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleHeading, "Report tag <design>unknown</design>"); !ok {
		t.Error("heading lost its native role")
	}
	if _, ok := tt.AccessByRole(ui.RoleTable, ""); !ok {
		t.Error("table lost its native role")
	}
}

func TestFS4MarkdownEscapesAndOriginalCopy(t *testing.T) {
	hostile := "a\u202eb\u202cc\u200bd\x07e"
	src := hostile + "\n\n```txt\n" + hostile + "\n```\n\n" +
		"<div>" + hostile + "</div>\n\n" +
		"| " + hostile + " | entities |\n| --- | --- |\n| `x\u200by` | z&#x202e;q&ZeroWidthSpace;r |\n\n" +
		"after 😀 exact"
	var view *MarkdownSurface
	tt := ui.NewTester(func() { view = MountMarkdown(func() string { return src }, MarkdownOptions{}) }, 720, 720)
	defer tt.Close()
	escaped := "aU+202EbU+202CcU+200BdU+0007e"
	for _, want := range []string{escaped, "<div>" + escaped + "</div>", "xU+200By", "zU+202EqU+200Br", "after 😀 exact"} {
		if !tt.HasText(want) {
			t.Errorf("missing escape %q in %q", want, tt.Texts())
		}
	}
	if n := strings.Count(strings.Join(tt.Texts(), "\n"), escaped); n != 4 {
		t.Errorf("escaped paragraph, code, HTML and table: got %d occurrences", n)
	}
	if strings.ContainsAny(strings.Join(tt.Texts(), ""), "\u202e\u202c\u200b\x07") {
		t.Fatalf("invisible characters reached native text: %q", tt.Texts())
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != escaped+"\n" {
		t.Errorf("native Copy code = %q, want the visible escape", got)
	}
	if view.Source() != src {
		t.Fatal("display projection changed the source")
	}
	if err := tt.Click("after 😀 exact"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyC)
	if got := tt.Clipboard(); strings.ContainsAny(got, "\u202e\u202c\u200b\x07") || !strings.Contains(got, escaped) ||
		!strings.Contains(got, "zU+202EqU+200Br") || !strings.Contains(got, "after 😀 exact") {
		t.Errorf("native Copy as Markdown didn't preserve the visible escapes: %q", got)
	}
	view.CopySource()
	if got := tt.Clipboard(); got != src {
		t.Errorf("Copy Source lost original text: %q", got)
	}
}

func TestFS4MarkdownNativeTableHoverConfirmAndCopy(t *testing.T) {
	for _, tc := range []struct{ name, link, definitions, dest, tip string }{
		{"title", "[**hover**](<https://example.test/a?x=1&amp;y=2> \"a\u202eb &quot;quoted&quot;\")", "", "https://example.test/a?x=1&y=2", `aU+202Eb "quoted"`},
		{"dest", "[hover](<https://example.test/a\u200bb>)", "", "", "https://example.test/aU+200Bb"},
		{"empty dest", "[hover](<> \"a\u202eb &#124; c\")", "", "", "aU+202Eb | c"},
		{"reference", "[hover][ref]", "\n\n[ref]: https://example.test/a&#x202e;b \"keep &#x202c; me\"", "", "keep U+202C me"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := "| link |\n| --- |\n| " + tc.link + " |"
			src := table + tc.definitions
			var view *MarkdownSurface
			var confirmed []string
			tt := ui.NewTester(func() {
				view = MountMarkdown(func() string { return src }, MarkdownOptions{
					ConfirmLink: func(dest string) { confirmed = append(confirmed, dest) },
				})
			}, 540, 280)
			defer tt.Close()
			if err := tt.Hover("hover"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if !tt.HasExactText(tc.tip) {
				t.Errorf("hover tooltip: %q, want %q", tt.Texts(), tc.tip)
			}
			for _, a := range tt.AccessAll() {
				if strings.ContainsAny(a.Name+a.Description+a.Value, "\u202e\u202c\u200b") {
					t.Errorf("accessibility text leaked a hidden control: %q / %q / %q", a.Name, a.Description, a.Value)
				}
			}
			if err := tt.Click("hover"); err != nil {
				t.Fatal(err)
			}
			var want []string
			if tc.dest != "" {
				want = []string{tc.dest}
			}
			if !slices.Equal(confirmed, want) || len(tt.OpenedURLs()) != 0 {
				t.Errorf("mouse click requested %q, want %q; opened %q", confirmed, want, tt.OpenedURLs())
			}
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Key(ui.Cmd, ui.KeyC)
			if got := tt.Clipboard(); strings.ContainsAny(got, "\u202e\u202c\u200b") || !strings.Contains(got, "hover") {
				t.Errorf("selected table copy = %q, want safe text", got)
			}
			view.CopySource()
			if got := tt.Clipboard(); got != src {
				t.Errorf("Copy Source = %q, want %q", got, src)
			}
		})
	}
}

func TestFS4MarkdownTableAutolinkNeverConfirmsEscapedDestination(t *testing.T) {
	const dest = "https://example.test/a\u202eb"
	const src = "| link |\n| --- |\n| <" + dest + "> |"
	confirmed := ""
	tt := ui.NewTester(func() {
		MountMarkdown(func() string { return src }, MarkdownOptions{ConfirmLink: func(s string) { confirmed = s }})
	}, 480, 180)
	defer tt.Close()
	if err := tt.Click("https://example.test/aU+202Eb"); err != nil {
		t.Fatal(err)
	}
	if confirmed != "" || len(tt.OpenedURLs()) != 0 {
		t.Errorf("escaped address became actionable: %q", confirmed)
	}
}

func TestFS4MarkdownProjectedTableKeepsFollowingBoundsAfterEdit(t *testing.T) {
	const first = "| a |\n| --- |\n| a\u202eb |\n\n😀 after"
	second := strings.Replace(first, "\u202e", "U+202E", 1)
	var source *ui.Signal[string]
	var view *MarkdownSurface
	tt := ui.NewTester(func() {
		source = ui.NewSignal(first)
		view = MountMarkdown(source.Get, MarkdownOptions{Kind: MarkdownBasis})
	}, 450, 300)
	defer tt.Close()
	source.Set(second) // same painted string, different original byte bounds
	tt.Frame()
	at := strings.Index(second, "😀")
	box := convBounds(t, tt, "😀 after")
	tt.Drag(ui.Point{X: box.X + 1, Y: box.Center().Y}, ui.Point{X: box.X + box.W - 1, Y: box.Center().Y})
	if got, ok := view.Selection(); !ok || got.Start != at || got.End != len(second) {
		t.Errorf("original range changed when display didn't: %+v (%v)", got, ok)
	}
	tt.Key(ui.Cmd, ui.KeyC)
	if tt.Clipboard() != "😀 after" {
		t.Errorf("native Copy = %q", tt.Clipboard())
	}
}

func TestMarkdownLinksAskForConfirmationAndImagesStayInert(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	link := server.URL + "/link"
	src := "[follow me](" + link + ") ![alt](" + server.URL + "/inline)\n\n" +
		"![standalone](" + server.URL + "/image)\n\n" +
		"| link | image |\n| --- | --- |\n| [table link](" + link + ") | ![cell](" + server.URL + "/cell) |"
	var confirmed []string
	var view *MarkdownSurface
	tt := ui.NewTester(func() {
		view = MountMarkdown(func() string { return src }, MarkdownOptions{ConfirmLink: func(dest string) {
			confirmed = append(confirmed, dest)
		}})
	}, 520, 460)
	defer tt.Close()
	p := convBounds(t, tt, "follow me [alt]")
	tt.ClickAt(ui.Point{X: p.X + 10, Y: p.Center().Y})
	if err := tt.Click("table link"); err != nil {
		t.Fatal(err)
	}
	if !view.ConfirmAt(MarkdownPoint{0, 2}) {
		t.Fatal("gx did not find the prose link")
	}
	if !slices.Equal(confirmed, []string{link, link, link}) || len(tt.OpenedURLs()) != 0 {
		t.Fatalf("confirm = %v; opened = %v", confirmed, tt.OpenedURLs())
	}
	for _, text := range []string{"alt", "standalone", "cell"} {
		if !strings.Contains(strings.Join(tt.Texts(), "\n"), text) {
			t.Errorf("missing inert image description %q in %q", text, tt.Texts())
		}
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("%d image/link requests before confirmation", got)
	}

	withoutConfirm := ui.NewTester(func() {
		MountMarkdown(func() string { return "[inert](" + link + ")" }, MarkdownOptions{})
	}, 400, 200)
	defer withoutConfirm.Close()
	if err := withoutConfirm.Click("inert"); err != nil {
		t.Fatal(err)
	}
	if len(withoutConfirm.OpenedURLs()) != 0 {
		t.Fatal("missing confirm callback enabled mygo's default launch")
	}
}

func TestMarkdownStreamRevealsImmediatelyAndKeepsFinishedBlocks(t *testing.T) {
	var source *ui.Signal[string]
	var done *ui.Signal[bool]
	var view *MarkdownSurface
	const head = "# A heading\n\nFirst paragraph\n\n"
	const code = "```mermaid\nflowchart LR\nA[Alpha] --> B[Beta]\n"
	tt := ui.NewTester(func() {
		source, done = ui.NewSignal(head+"tail"), ui.NewSignal(false)
		view = MountMarkdown(source.Get, MarkdownOptions{Done: done.Get})
	}, 540, 440)
	defer tt.Close()
	before, ok := tt.Find("First paragraph")
	if !ok || !tt.HasText("tail") {
		t.Fatalf("initial stream frame: %q", tt.Texts())
	}
	id := view.Element.ID()
	source.Set(head + "tail extended in the next frame\n")
	tt.Frame()
	source.Set(head + "tail extended in the next frame\nsecond line")
	tt.Frame()
	if !tt.HasText("tail extended in the next frame\nsecond line") {
		t.Fatalf("new streamed line did not retain its soft break: %q", tt.Texts())
	}
	source.Set(head + "tail extended in the next frame\n\n" + code)
	tt.Frame()
	if !tt.HasText("tail extended in the next frame") || !tt.HasText("A[Alpha]") {
		t.Fatalf("streaming tail or open fence not present immediately: %q", tt.Texts())
	}
	if _, ok := tt.AccessNamed("Mermaid diagram"); ok {
		t.Fatal("open fence was drawn as a diagram")
	}
	source.Set(head + "tail extended in the next frame\n\n" + code + "```\n")
	tt.Frame()
	if _, ok := tt.AccessNamed("Mermaid diagram"); !ok {
		t.Fatal("closed fence was not drawn")
	}
	if after, _ := tt.Find("First paragraph"); before != after || view.Element.ID() != id {
		t.Fatal("finished paragraph moved or remounted as the tail streamed")
	}
	done.Set(true)
	tt.Frame()
}

func TestMarkdownClipsAnUnfinishedFenceWithoutChangingSource(t *testing.T) {
	for _, tc := range []struct {
		name, language, code string
		kind                 MarkdownKind
		stream               bool
	}{
		{"live reply", "rust", "let value = 42;\n", MarkdownTranscript, true},
		{"decision basis", "rust", "let value = 42;\n", MarkdownBasis, false},
		{"partial diagram", "mermaid", "flowchart LR\nA[Alpha] --> B[Beta]\n", MarkdownTranscript, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const head = "😀 prior paragraph\n\n"
			visible := tc.code + strings.Repeat("\n", 1997-strings.Count(tc.code, "\n"))
			fence := "~~~~" + tc.language + "\n" + visible + "never paint this tail\n~~~~"
			src := head + fence + "\n\nnever paint this paragraph"
			var view *MarkdownSurface
			tt := ui.NewTester(func() {
				options := MarkdownOptions{Kind: tc.kind}
				if tc.stream {
					options.Done = func() bool { return false }
				}
				view = MountMarkdown(func() string { return src }, options)
			}, 540, 440)
			defer tt.Close()
			tt.SetLocale("en-US")
			if _, ok := tt.AccessNamed("Mermaid diagram"); ok || !tt.HasText(strings.TrimSpace(tc.code)) ||
				!tt.HasText("… 4 more lines") || tt.HasText("never paint") {
				t.Error("clipping drew an incomplete diagram, lost visible code or the omission notice, or leaked the tail")
			}
			clickFenceCopy(t, tt, visible)
			if blocks := view.Blocks(); len(blocks) != 2 || view.Source() != src {
				t.Fatal("clipping changed the original source or visible block count")
			} else if tc.kind == MarkdownBasis && blocks[1].Range != (MarkdownRange{len(head), len(head) + len(fence)}) {
				t.Errorf("Decision note range = %+v, want the original whole fence, not a new boundary at the clip", blocks[1].Range)
			}
			view.CopySource()
			if tt.Clipboard() != src {
				t.Error("Copy Source did not include the clipped tail")
			}
		})
	}
}

func TestMarkdownThemesAndDiagramsPerSurface(t *testing.T) {
	const src = "# Heading\n\nParagraph of text\n\n```mermaid\nflowchart LR\nA --> B\n```"
	for _, kind := range []MarkdownKind{MarkdownTranscript, MarkdownRecord, MarkdownBasis, MarkdownPeek} {
		var variant *ui.Signal[Variant]
		tt := ui.NewTester(func() {
			variant = ui.NewSignal(Ember)
			// Do not change the window theme; each Markdown mount owns its palette.
			MountMarkdown(func() string { return src }, MarkdownOptions{Kind: kind, Variant: variant.Get})
		}, 420, 320)
		for _, v := range []Variant{Ember, EmberSoft, EmberLight} {
			variant.Set(v)
			tt.Frame()
			if _, ok := tt.AccessNamed("Mermaid diagram"); !ok {
				t.Errorf("surface %d (%s) missing Mermaid diagram", kind, v)
			}
			head, _ := tt.Find("Heading")
			rule := v.Color("border.strong")
			if y := firstMarkdownColor(tt, color.RGBA{rule.R, rule.G, rule.B, rule.A}, 0, 420); y < int(head.Y+head.H) {
				t.Errorf("surface %d (%s) missing heading rule below %+v (y=%d)", kind, v, head, y)
			}
			body, _ := tt.Find("Paragraph of text")
			if kind == MarkdownPeek && (head.H >= 27 || body.H >= 21) ||
				kind != MarkdownPeek && (head.H < 27 || body.H < 21) {
				t.Errorf("surface %d: heading/body typography = %v / %v", kind, head, body)
			}
		}
		tt.Close()
	}
}

func firstMarkdownColor(tt *ui.Tester, color color.RGBA, x0, x1 int) int {
	im := tt.Image()
	for y := 0; y < im.Bounds().Dy(); y++ {
		for x := x0; x < min(x1, im.Bounds().Dx()); x++ {
			if im.RGBAAt(x, y) == color {
				return y
			}
		}
	}
	return -1
}
