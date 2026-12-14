package app

import (
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

const mixedMarkdown = `First paragraph.

Second paragraph.

## First heading

Text after heading.

> A quote.

Text after quote.

## Second heading

Text before list.

- First tight item.
- Second tight item.

One line.
Same paragraph.`

func TestNativeMarkdownSpacing(t *testing.T) {
	packagedMarkdownFonts(t)
	if err := validateNativeOutput(); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, tt *ui.Tester) {
		t.Helper()
		checkProseGaps(t, tt, []string{
			"First paragraph.", "Second paragraph.", "First heading", "Text after heading.",
			"A quote.", "Text after quote.", "Second heading", "Text before list.",
			"First tight item.", "Second tight item.", "One line.\nSame paragraph.",
		}, []float32{12, 18, 8, 12, 12, 18, 8, 12, 3.5, 12})
		if h := convBounds(t, tt, "One line.\nSame paragraph.").H; math.Abs(float64(h-42)) > 0.001 {
			t.Errorf("two-line paragraph height = %g, want 42", h)
		}
	}
	for _, tc := range []struct {
		name  string
		width float32
	}{{"committed-narrow", 720}, {"committed-wide", 1280}} {
		t.Run(tc.name, func(t *testing.T) {
			m := mountConversationFixture(t, conversationFixtureAgentText(t, mixedMarkdown), client.DemoNormal, convFixtureIdle, tc.width, 800)
			check(t, m.Tester)
			if out := *nativeEvidence; out != "" {
				if t.Failed() {
					out = filepath.Join(out, "rejected")
				}
				if err := writeNativePNG(filepath.Join(out, "markdown-spacing", tc.name+".png"), m.Image()); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	for _, tc := range []struct {
		name string
		kind MarkdownKind
	}{{"basis", MarkdownBasis}, {"whole", MarkdownTranscript}} {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(func() {
				ui.Column().Children(func() {
					ui.Text("Before Markdown")
					MountMarkdown(func() string { return mixedMarkdown }, MarkdownOptions{Kind: tc.kind})
					ui.Text("After Markdown")
				})
			}, 720, 800)
			defer tt.Close()
			check(t, tt)
			for _, edge := range [][]string{{"Before Markdown", "First paragraph."}, {"One line.\nSame paragraph.", "After Markdown"}} {
				checkProseGaps(t, tt, edge, []float32{0})
			}
		})
	}
	t.Run("live", func(t *testing.T) {
		m := mountConversationFixture(t, conversationFixtureAgentText(t, "Previous reply."), client.DemoNormal, convFixtureIdle, 1280, 800)
		updateConversationFrame(t, m, func(c *client.Conv) {
			c.Live = client.Live{State: client.Running, Task: 1, Writing: true, Generation: 1}
			c.Tail = []client.Block{textBlock(0, 0, mixedMarkdown)}
		})
		check(t, m.Tester)
	})
}

func TestNativeMarkdownSpacingBoundaries(t *testing.T) {
	packagedMarkdownFonts(t)
	m := mountConversationFixture(t, conversationFixtureAgentText(t, "Previous reply."), client.DemoNormal, convFixtureIdle, 1280, 800)
	updateConversationFrame(t, m, func(c *client.Conv) {
		input, agent := c.Entries[0].ID, c.Entries[1].ID
		c.Blocks = []client.Block{
			textBlock(input, 0, "Input first.\n\nInput last."),
			textBlock(agent, 0, "## Adjacent first\n\n## Adjacent second"),
			textBlock(agent, 1, "Across text parts.\n\n- Loose first.\n\n- Loose last."),
			textBlock(agent, 2, "Clipped prefix."+strings.Repeat("\n", 2000)+"Hidden line."),
			textBlock(agent, 3, "## After omission\n\nLast prose."),
		}
	})
	checkProseGaps(t, m.Tester, []string{"input", "Input first.", "Input last.", "agent"}, []float32{0, 12, 18})
	checkProseGaps(t, m.Tester, []string{
		"agent", "Adjacent first", "Adjacent second", "Across text parts.", "Loose first.", "Loose last.",
		"Clipped prefix.", "… 1 more lines", "After omission", "Last prose.", "Turn summary mark",
	}, []float32{0, 18, 8, 12, 12, 12, 0, 0, 8, 8})

	first := convBounds(t, m.Tester, "Input first.")
	last := convBounds(t, m.Tester, "Input last.")
	if last.Y > first.Y+first.H {
		m.ClickAt(first.Center())
		x, y := int(first.X-15), int((first.Y+first.H+last.Y)/2)
		c := Ember.Color("tint.input")
		if got, want := m.Image().RGBAAt(x, y), (color.RGBA{c.R, c.G, c.B, c.A}); got != want {
			t.Errorf("input gap pixel = %v, want input tint %v outside the cursor band", got, want)
		}
	}
}

func TestNativeMarkdownSpacingAcrossLiveParts(t *testing.T) {
	packagedMarkdownFonts(t)
	m := mountConversationFixture(t, conversationFixtureAgentText(t, "Previous reply."), client.DemoNormal, convFixtureIdle, 1280, 940)
	updateConversationFrame(t, m, func(c *client.Conv) {
		c.Live = client.Live{State: client.Running, Task: 1, Writing: true, Generation: 1}
		c.Tail = []client.Block{
			textBlock(0, 0, "Alpha planet.\n\nBeta planet."),
			textBlock(0, 1, "Gamma planet."),
			textBlock(0, 2, "## Highlights"),
			textBlock(0, 3, "What changed.\n\n- First place\n- Next place\n\nSummary line."),
		}
	})
	checkProseGaps(t, m.Tester, []string{
		"Alpha planet.", "Beta planet.", "Gamma planet.", "Highlights", "What changed.", "First place", "Next place", "Summary line.",
	}, []float32{12, 12, 18, 8, 12, 3.5, 12})
}

func packagedMarkdownFonts(t *testing.T) {
	t.Helper()
	if os.Getenv("TAU_ASSETS") == "" {
		t.Skip("native Markdown spacing requires packaged fonts from nix develop")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
}

func checkProseGaps(t *testing.T, tt *ui.Tester, labels []string, want []float32) {
	t.Helper()
	got := make([]float32, 0, len(want))
	prev := convBounds(t, tt, labels[0])
	matches := true
	for i, label := range labels[1:] {
		next := convBounds(t, tt, label)
		gap := next.Y - (prev.Y + prev.H)
		got = append(got, gap)
		matches = matches && math.Abs(float64(gap-want[i])) <= 0.001
		prev = next
	}
	if !matches {
		t.Errorf("gaps = %v, want %v", got, want)
	} else {
		t.Logf("gaps = %v", got)
	}
}
