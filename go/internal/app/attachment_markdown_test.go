package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

func TestAttachmentPublishedFigure(t *testing.T) {
	id := strings.Repeat("ab", 32) + ".png"
	image := "![Toolbar](attachment:" + id + ")"
	src := "Before.\n\n" + image + "\n\nAfter.\n\n" +
		"![network](https://example.invalid/a.png)\n\n![path](/tmp/private.png)\n\n" +
		"![file URL](file:///tmp/private.png)\n\n\x60" + image + "\x60\n\n" +
		"[not a figure](attachment:" + id + ")"
	var md *MarkdownSurface
	var mounted []MarkdownFigure
	w := ui.NewTester(func() {
		md = MountMarkdown(func() string { return src }, MarkdownOptions{Kind: MarkdownBasis,
			Figure: func(f MarkdownFigure) {
				mounted = append(mounted, f)
				ui.Text("Published " + f.Alt)
			}})
	}, 620, 620)
	defer w.Close()
	start := strings.Index(src, image)
	figure := MarkdownFigure{ID: client.SnapshotID(id), Alt: "Toolbar", Range: MarkdownRange{start, start + len(image)}}
	if !slices.Equal(mounted, []MarkdownFigure{figure}) {
		t.Fatalf("figure scope got %+v, want only %+v", mounted, figure)
	}
	texts := w.Texts()
	if a, b, c := slices.Index(texts, "Before."), slices.Index(texts, "Published Toolbar"), slices.Index(texts, "After."); a < 0 || b <= a || c <= b {
		t.Fatalf("figure wasn't rendered in its passage: %q", texts)
	}
	blocks := md.Blocks()
	if len(blocks) < 2 || blocks[1].Range != figure.Range || !blocks[1].Element.Valid() {
		t.Fatalf("figure is not a mounted note stop at its original range: %+v", blocks)
	}
}
