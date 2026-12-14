package app

import (
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/internal/content"
)

func markdownDocument(src string) *parser.Document {
	d := parser.New(markdownExtensions)
	d.Set(src)
	return d
}

// markdownBlocks is reader metadata, never used as the source of painted
// prose. Byte ranges always refer to the original document.
func markdownBlocks(src string) []MarkdownBlock {
	visible, _ := content.Clip(src)
	return markdownBlocksIn(markdownDocument(visible), false)
}

func markdownBlocksIn(d *parser.Document, figures bool) []MarkdownBlock {
	visible := d.Source()
	var out []MarkdownBlock
	previous := parser.Root
	for p := range content.Passages(d) {
		kind := d.Block(p.Block).Kind
		if kind == parser.Paragraph && d.LineCount(p.Block) == 0 {
			continue
		}
		b := MarkdownBlock{
			Range: MarkdownRange(p.ByteSpan), Kind: kind, raw: visible[p.Start:p.End],
			Text: readerBlockText(d, p.Block), gap: markdownGap(previous, kind, false),
		}
		if figures {
			b.figure = publishedFigure(d, p.Block)
		}
		out = append(out, b)
		previous = kind
	}
	return out
}

func readerBlockText(d *parser.Document, i int) string {
	var plain strings.Builder
	for j := i; j < d.Block(i).Next; j++ {
		in := d.Inlines(j)
		if len(in) == 0 || d.Block(j).Kind == parser.TableCell {
			continue
		}
		if plain.Len() > 0 {
			plain.WriteByte('\n')
		}
		for _, n := range in {
			plain.WriteString(readerInlineText(n))
		}
	}
	return plain.String()
}

func readerInlineText(n parser.Inline) string {
	switch n.Kind {
	case parser.SoftBreak, parser.LineBreak:
		return "\n"
	default:
		return content.Escape(parser.PlainText([]parser.Inline{n}))
	}
}

// ConfirmBlock offers the first eligible link in the rendered block.
func (s *MarkdownSurface) ConfirmBlock(start int) bool {
	blocks := s.Blocks()
	if i := basisBlock(blocks, start); i >= 0 {
		return s.requestLink(firstMarkdownLink(blocks[i].raw + blocks[i].referenceContext))
	}
	return false
}

func firstMarkdownLink(raw string) string {
	d := markdownDocument(raw)
	for i := 1; i < d.Len(); i++ {
		for _, n := range d.Inlines(i) {
			if n.Kind == parser.Link && !n.Pending && safeMarkdownLink(n.Dest) {
				return n.Dest
			}
		}
	}
	return ""
}

func (s *MarkdownSurface) requestLink(dest string) bool {
	if s.opts.ConfirmLink == nil || !safeMarkdownLink(dest) {
		return false
	}
	s.opts.ConfirmLink(dest)
	return true
}

func safeMarkdownLink(dest string) bool {
	if content.Escape(dest) != dest {
		return false
	}
	u, err := url.Parse(dest)
	return err == nil && u.User == nil && u.Hostname() != "" &&
		(strings.EqualFold(u.Scheme, "https") || strings.EqualFold(u.Scheme, "http"))
}

// mygo reports only the displayed URL, not its position. A prepared
// escape must never become a different, actionable URL. If an unsafe URL
// projects to the same text as a literal safe URL, refuse the mouse click;
// gx can still authorize an original safe link in the selected block.
func (s *MarkdownSurface) activatePreparedLink(src, dest string) {
	if s.opts.ConfirmLink == nil || dest == "" {
		return
	}
	raw, _ := content.Clip(src)
	d := markdownDocument(raw)
	original := false
	for i := 1; i < d.Len(); i++ {
		for _, n := range d.Inlines(i) {
			if n.Kind != parser.Link {
				continue
			}
			if n.Dest == dest {
				original = true
			} else if content.Escape(n.Dest) == dest {
				return
			}
		}
	}
	if original {
		s.requestLink(dest)
	}
}

type preparedTailMarkdown struct {
	display     string
	first, last parser.Kind
}

func prepareTailMarkdown(src string) preparedTailMarkdown {
	var md preparedTailMarkdown
	md.display = hideMarkdownCredentials(content.PrepareWithDocument(src, func(d *parser.Document, clipped bool) {
		endsInBody := !clipped
		for i := range d.Children(0) {
			kind := d.Block(i).Kind
			if kind == parser.Paragraph && d.LineCount(i) == 0 {
				continue
			}
			if kind == parser.FootnoteDefinition {
				// Native footnotes render after the body regardless of source order.
				endsInBody = false
				continue
			}
			if md.first == parser.Root {
				md.first = kind
			}
			md.last = kind
		}
		if !endsInBody {
			md.last = parser.Root
		}
	}))
	return md
}

func markdownDisplay(src string, clipped bool) string {
	if clipped {
		src = content.PrepareClipped(src)
	} else {
		src = content.Prepare(src)
	}
	return hideMarkdownCredentials(src)
}

// The native link exposes its destination to assistive technology even
// with OnLink disabled. Hide user-info URLs; they are never actionable.
func hideMarkdownCredentials(src string) string {
	if !strings.Contains(src, "@") && !strings.Contains(src, "&") {
		return src
	}
	d := markdownDocument(src)
	var display strings.Builder
	at := 0
	for i := 1; i < d.Len(); i++ {
		in := d.Inlines(i)
		for j, n := range in {
			if n.Kind != parser.Link || n.Start < at {
				continue
			}
			u, err := url.Parse(n.Dest)
			if err != nil || u.User == nil {
				continue
			}
			display.WriteString(src[at:n.Start])
			// Keep one safe literal label. Preserve the original line
			// count so a later Mermaid fence still has its source line.
			label := u.Hostname()
			if !n.Auto {
				label = parser.PlainText(in[j+1 : n.Next])
			}
			display.WriteString(strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "[", "&#91;", "]", "&#93;").Replace(label))
			for _, ch := range src[n.Start:n.End] {
				if ch == '\r' || ch == '\n' {
					display.WriteRune(ch)
				}
			}
			at = n.End
		}
	}
	if at == 0 {
		return src
	}
	display.WriteString(src[at:])
	return display.String()
}
