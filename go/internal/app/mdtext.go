package app

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/go/internal/content"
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
	return markdownBlocksIn(markdownDocument(visible))
}

func markdownBlocksIn(d *parser.Document) []MarkdownBlock {
	visible := d.Source()
	var out []MarkdownBlock
	for i := range d.Children(0) {
		a, z := content.BlockBytes(d, i)
		if a == z || d.Block(i).Kind == parser.Paragraph && d.LineCount(i) == 0 {
			continue
		}
		out = append(out, MarkdownBlock{
			Range: MarkdownRange{a, z}, Kind: d.Block(i).Kind, raw: visible[a:z],
			Text: readerBlockText(d, i),
		})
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

// For gx, inspect the original parser link under the logical column.
// Native pointer activation uses the same guarded confirmation.
func (s *MarkdownSurface) ConfirmAt(p MarkdownPoint) bool {
	if s.opts.ConfirmLink == nil || p.Rune < 0 {
		return false
	}
	for _, b := range s.Blocks() {
		if b.Range.Start != p.BlockStart {
			continue
		}
		d := markdownDocument(b.raw)
		at := 0
		for i := 1; i < d.Len(); i++ {
			in := d.Inlines(i)
			for j, n := range in {
				if n.Kind == parser.Link && !n.Pending {
					count := 0
					for _, child := range in[j+1 : n.Next] {
						count += utf8.RuneCountInString(readerInlineText(child))
					}
					if at <= p.Rune && p.Rune < at+count {
						return s.requestLink(n.Dest)
					}
				}
				at += utf8.RuneCountInString(readerInlineText(n))
			}
			if len(in) != 0 {
				at++
			}
		}
		break
	}
	return false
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
// gx can still authorize the original safe link by its logical position.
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

// The native link exposes its destination to assistive technology even
// with OnLink disabled. Hide user-info URLs before giving mygo the text;
// they are never actionable. The original is still available as Source.
func markdownDisplay(src string, clipped bool) string {
	if clipped {
		src = content.PrepareClipped(src)
	} else {
		src = content.Prepare(src)
	}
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
