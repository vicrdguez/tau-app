package app

import (
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"tuios.dev/sketch"
)

const flowDiagram = "flowchart TD\n  A[Input] --> B[Output]\n"
const sequenceDiagram = "sequenceDiagram\n  Alice->>Bob: Hello\n  Bob-->>Alice: Hi\n"
const diagramLabel = "Mermaid diagram"

func mermaidFence(code string) string { return "```mermaid\n" + code + "```\n" }

func diagramOptions(variant func() Variant, width func() float32) *markdown.Options {
	return &markdown.Options{
		Code:   map[string]func(*markdown.CodeBlockView){"mermaid": diagram(variant, width, nil)},
		Reveal: &markdown.Reveal{Unit: markdown.AtOnce},
	}
}

func TestDiagramFailureShowsCodeAndOneReason(t *testing.T) {
	for _, tc := range []struct{ name, src, reason string }{
		{"unknown type", "not a diagram\n", "no diagram type found"},
		{"syntax", "flowchart TD\n  A --> )\n", "syntax error at line 2, column 9"},
		{"semantic", "flowchart TD\n  A@{ shape: nonexistent }\n", "the diagram isn't valid"},
		{"input limit", flowDiagram + "%% " + strings.Repeat("x", 50_001) + "\n", "too large to draw"},
		{"edge limit", "flowchart TD\n  " + strings.Repeat("A & ", 70) + "A --> " + strings.Repeat("B & ", 70) + "B\n", "too large to draw"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(func() {
				markdown.View(mermaidFence(tc.src), diagramOptions(func() Variant { return Ember }, func() float32 { return 480 }))
			}, 500, 240)
			defer tt.Close()
			if _, ok := tt.Find(diagramLabel); ok {
				t.Fatal("failed diagram displayed an image")
			}
			var reasons []string
			for _, label := range tt.Texts() {
				if strings.HasPrefix(label, "diagram not drawn") {
					reasons = append(reasons, label)
				}
			}
			if len(reasons) != 1 || reasons[0] != "diagram not drawn · "+tc.reason {
				t.Fatalf("wanted one line explaining %q; got %q (visible text: %q)", tc.reason, reasons, tt.Texts())
			}
			if !tt.HasExactText("mermaid") || !tt.HasText(strings.Split(tc.src, "\n")[0]) {
				t.Fatalf("fallback lost language or source: %q", tt.Texts())
			}
			assertDiagramCopy(t, tt, tc.src)
		})
	}
}

func TestDiagramReasonForKnownUnsupportedTypeAndUndrawableSVG(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&sketch.Error{Code: sketch.CodeUnsupported, Type: "timeline"}, "diagram not drawn · timeline diagrams aren't drawn here"},
		{errors.New("internal SVG detail\nnot for display"), "diagram not drawn · the drawing couldn't be shown"},
	} {
		if got := notDrawn(tc.err); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestDiagramStreamsAsCodeUntilFenceCloses(t *testing.T) {
	src := ui.NewSignal("```mermaid\nflowchart TD\n")
	done := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		markdown.Stream(src, done, diagramOptions(func() Variant { return Ember }, func() float32 { return 400 }))
	}, 440, 280)
	defer tt.Close()
	assertStreamingCode := func() {
		t.Helper()
		if _, ok := tt.Find(diagramLabel); ok || tt.HasText("diagram not drawn") || !tt.HasText("flowchart TD") {
			t.Fatalf("open fence should show only ordinary code: %q", tt.Texts())
		}
	}
	assertStreamingCode()
	src.Set("```mermaid\n" + flowDiagram)
	tt.Frame()
	assertStreamingCode()
	if r, ok := tt.Find("Copy code"); !ok {
		t.Fatal("open code block lost its Copy button")
	} else {
		tt.ClickAt(r.Center())
		if got := tt.Clipboard(); got != "" {
			t.Fatalf("open fence copied %q", got)
		}
	}
	src.Set(mermaidFence(flowDiagram))
	tt.Frame()
	if _, ok := tt.Find(diagramLabel); !ok || tt.HasText("flowchart TD") || !tt.HasExactText("mermaid") {
		t.Fatalf("closing fence should replace the source with a diagram and retain its header: %q", tt.Texts())
	}
	assertDiagramCopy(t, tt, flowDiagram)
}

func TestDiagramStaysMountedWhileNextBlockStreams(t *testing.T) {
	src := ui.NewSignal(mermaidFence(flowDiagram) + "\nWriting")
	renders := 0
	opt := diagramOptions(func() Variant { return Ember }, func() float32 {
		renders++
		return 400
	})
	tt := ui.NewTester(func() { markdown.Stream(src, false, opt) }, 440, 320)
	defer tt.Close()
	assertDiagramCopy(t, tt, flowDiagram)
	if !tt.HasExactText("Copied") || renders == 0 {
		t.Fatal("did not observe the finished diagram and its Copy state")
	}
	before := renders
	src.Set(mermaidFence(flowDiagram) + "\nWriting more text")
	tt.Frame()
	if !tt.HasExactText("Copied") || renders != before {
		t.Fatalf("unrelated stream updated finished diagram: changing render inputs %d → %d, text %q", before, renders, tt.Texts())
	}
}

func assertDiagramCopy(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	if err := tt.Click("Copy code"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); got != want {
		t.Fatalf("Copy changed the source: got %d bytes, want %d bytes", len(got), len(want))
	}
}

func TestDiagramFitsReadingBasisAndPeekWidths(t *testing.T) {
	code := "flowchart LR\n  A[Start of a deliberately wide diagram] --> B[An intermediate node with a long label] --> C[Another node with a very long label] --> D[Yet another node to exceed the reading column] --> E[End of the deliberately wide diagram]\n"
	width := ui.NewSignal[float32](1200)
	tt := ui.NewTester(func() {
		markdown.View(mermaidFence(code), diagramOptions(func() Variant { return Ember }, width.Get))
	}, 1450, 300)
	defer tt.Close()
	var aspect float32
	for _, cap := range []float32{1200, 840, 384, 840} {
		width.Set(cap)
		tt.Frame()
		b := findDiagram(t, tt)
		if b.W > cap || b.W < cap-2 || b.H <= 0 {
			t.Fatalf("diagram at %.0f px: %+v", cap, b)
		}
		if aspect == 0 {
			aspect = b.W / b.H
		} else if math.Abs(float64(b.W/b.H/aspect-1)) > 0.02 {
			t.Fatalf("width %.0f changed the diagram's aspect ratio: %+v", cap, b)
		}
	}
}

func TestDiagramDoesNotEmitLinksImagesOrLabelMarkup(t *testing.T) {
	const code = `flowchart TD
  A["See <script>example</script> <img src=https://example.com/label.png>"] --> B@{ img: "https://example.com/image.png", label: "Image", w: 24, h: 24 }
  click A href "https://example.com/link"
  click B href "javascript:alert(1)"
`
	out, err := diagramSVG(code, 840, Ember)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Links) != 0 {
		t.Fatalf("diagram exported links: %v", out.Links)
	}
	d := xml.NewDecoder(strings.NewReader(out.Data))
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if el, ok := tok.(xml.StartElement); ok {
			switch el.Name.Local {
			case "a", "image", "script", "foreignObject":
				t.Fatalf("diagram emitted <%s>", el.Name.Local)
			}
			for _, a := range el.Attr {
				if a.Name.Local == "href" && !strings.HasPrefix(a.Value, "#") {
					t.Fatalf("diagram emitted external href %q", a.Value)
				}
			}
		}
	}
}

func TestDiagramPixelsRepaintWithoutMoving(t *testing.T) {
	for _, tc := range []struct {
		name, src    string
		vertical     bool
		label, arrow image.Rectangle // regions in hundredths of the diagram's bounds
	}{
		{"flowchart", flowDiagram, true, image.Rect(25, 11, 74, 31), image.Rect(38, 37, 63, 65)},
		{"sequence", sequenceDiagram, false, image.Rect(30, 33, 70, 46), image.Rect(64, 44, 79, 53)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			variant := ui.NewSignal(Ember)
			tt := ui.NewTester(func() {
				MountMarkdown(func() string { return mermaidFence(tc.src) }, MarkdownOptions{Variant: variant.Get})
			}, 480, 360)
			defer tt.Close()
			tt.SetLocale("en-US")
			assertDiagramCopy(t, tt, tc.src)
			bounds := findDiagram(t, tt)
			for _, v := range markdownPaletteSwitches {
				before := tt.Stats()
				variant.Set(v)
				tt.Frame()
				assertMarkdownPaintOnly(t, tt, before, v)
				if !tt.HasExactText("Copied") {
					t.Errorf("%s: lost diagram's Copy feedback", v)
				}
				if got := findDiagram(t, tt); got != bounds {
					t.Fatalf("%s moved diagram: got %+v, was %+v", v, got, bounds)
				}
				ink := func(token string) color.RGBA {
					c := v.Color(token)
					return color.RGBA{c.R, c.G, c.B, c.A}
				}
				img := tt.Image()
				box := image.Rect(int(bounds.X), int(bounds.Y), int(bounds.X+bounds.W), int(bounds.Y+bounds.H))
				label := diagramRegion(box, tc.label)
				// Thin Aile strokes are antialiased; even the darkest pixels of
				// a light-palette label can blend slightly with its background.
				if n := matchingPixelsWithin(img, label, ink("fg.default"), 12); n < 8 {
					t.Errorf("%s: missing SVG label ink in %v (%d matching pixels)", v, label, n)
				}
				if n := markdownInk(img, box, v, "surface.code"); n < 100 {
					t.Errorf("%s: missing node fill (%d matching pixels)", v, n)
				}
				arrow := diagramRegion(box, tc.arrow)
				// An arrowhead is thicker across the route than the straight shaft.
				thick := 0
				if tc.vertical {
					for y := arrow.Min.Y; y < arrow.Max.Y; y++ {
						thick = max(thick, matchingPixels(img, image.Rect(arrow.Min.X, y, arrow.Max.X, y+1), ink("rule.focus")))
					}
				} else {
					for x := arrow.Min.X; x < arrow.Max.X; x++ {
						thick = max(thick, matchingPixels(img, image.Rect(x, arrow.Min.Y, x+1, arrow.Max.Y), ink("rule.focus")))
					}
				}
				if thick < 4 {
					t.Errorf("%s: missing coloured arrowhead in %v (cross section %d px)", v, arrow, thick)
				}
			}
		})
	}
}

func findDiagram(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	b, ok := tt.Find(diagramLabel)
	if !ok {
		t.Fatalf("no diagram: %q", tt.Texts())
	}
	return b
}

func diagramRegion(box, percent image.Rectangle) image.Rectangle {
	return image.Rect(box.Min.X+box.Dx()*percent.Min.X/100, box.Min.Y+box.Dy()*percent.Min.Y/100,
		box.Min.X+box.Dx()*percent.Max.X/100, box.Min.Y+box.Dy()*percent.Max.Y/100)
}

func matchingPixels(img *image.RGBA, r image.Rectangle, want color.RGBA) int {
	return matchingPixelsWithin(img, r, want, 4)
}

func matchingPixelsWithin(img *image.RGBA, r image.Rectangle, want color.RGBA, tolerance uint8) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p := img.RGBAAt(x, y)
			if absChan(p.R, want.R) <= tolerance && absChan(p.G, want.G) <= tolerance && absChan(p.B, want.B) <= tolerance && p.A == want.A {
				n++
			}
		}
	}
	return n
}

func absChan(a, b uint8) uint8 { return max(a, b) - min(a, b) }
