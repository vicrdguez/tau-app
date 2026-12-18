package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

func TestAttachmentPublishedFigure(t *testing.T) {
	id := strings.Repeat("ab", 32) + ".png"
	image := "![Toolbar](attachment:" + id + ")"
	reference := "![**Resolved** 🦊][captured]"
	src := "Before.\n\n" + image + "\n\nAfter.\n\n  " + reference + "  \n\n" +
		"![URL reference][network]\n\n![path reference][local]\n\n[link reference][captured]\n\n" +
		"![not standalone][captured] with prose\n\n" +
		"[captured]: attachment:" + id + "\n[network]: https://example.invalid/a.png\n[local]: /tmp/private.png\n\n" +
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
	at := strings.Index(src, reference)
	resolved := MarkdownFigure{ID: client.SnapshotID(id), Alt: "Resolved 🦊", Range: MarkdownRange{at, at + len(reference)}}
	if !slices.Equal(mounted, []MarkdownFigure{figure, resolved}) {
		t.Fatalf("figure scope got %+v, want only %+v and %+v", mounted, figure, resolved)
	}
	texts := w.Texts()
	if a, b, c := slices.Index(texts, "Before."), slices.Index(texts, "Published Toolbar"), slices.Index(texts, "After."); a < 0 || b <= a || c <= b {
		t.Fatalf("figure wasn't rendered in its passage: %q", texts)
	}
	blocks := md.Blocks()
	if len(blocks) < 2 || blocks[1].Range != figure.Range || !blocks[1].Element.Valid() {
		t.Fatalf("figure is not a mounted note stop at its original range: %+v", blocks)
	}
	if b := blocks[3]; b.Range != (MarkdownRange{at - 2, at + len(reference) + 2}) || !b.Element.Valid() {
		t.Fatalf("resolved image changed the surrounding note passage: %+v", b)
	}
}
