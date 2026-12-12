package app

import (
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/go/internal/client"
)

// MarkdownFigure names a published snapshot, never an ordinary Markdown URL.
type MarkdownFigure struct {
	ID    client.SnapshotID
	Alt   string
	Range MarkdownRange
}

// Workflows put captured figures in their own paragraphs. Keep one reader
// stop for the figure and its actual source range, not pixel coordinates.
func publishedFigure(block MarkdownBlock) (MarkdownFigure, bool) {
	if block.Kind != parser.Paragraph {
		return MarkdownFigure{}, false
	}
	in := markdownDocument(block.raw).Inlines(1)
	if len(in) == 0 {
		return MarkdownFigure{}, false
	}
	image := in[0]
	if image.Kind != parser.Image || image.Pending || image.Next != len(in) {
		return MarkdownFigure{}, false
	}
	id, ok := client.ParseAttachmentSource(image.Dest)
	if !ok || !strings.HasSuffix(string(id), ".png") {
		return MarkdownFigure{}, false
	}
	return MarkdownFigure{id, parser.PlainText(in[1:]), MarkdownRange{block.Range.Start + image.Start, block.Range.Start + image.End}}, true
}
