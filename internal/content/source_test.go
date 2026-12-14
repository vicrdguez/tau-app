package content_test

import (
	"slices"
	"testing"

	"tau/internal/content"
)

func TestSourcePassagesKeepMarkdownAndIdentifyOnlyLiteralProse(t *testing.T) {
	parts := []string{"## Café", "Save 🐈 after editing.", "A *formatted* paragraph.", "[![Figure][thumb]][full]", "[thumb]: https://example.org/thumb.png\n[full]: https://example.org/full.png", "A &amp; B.", "```\nA plain-looking line.\n```"}
	var src string
	for _, part := range parts {
		src += part + "\n\n"
	}
	var visible, plain, headings []string
	for _, p := range content.SourcePassages(src) {
		raw := src[p.Start:p.End]
		visible = append(visible, raw)
		if p.Prose {
			plain = append(plain, raw)
		}
		if p.Heading {
			headings = append(headings, p.Label)
		}
	}
	if !slices.Contains(visible, parts[3]) || !slices.Equal(plain, parts[1:2]) || !slices.Equal(headings, []string{"Café"}) {
		t.Fatalf("visible=%q plain=%q headings=%q", visible, plain, headings)
	}
}
