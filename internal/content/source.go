package content

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// SourcePassage is parser-free metadata for a top-level Markdown block. Label
// is the plain text of a heading. Prose means literal paragraph text (not
// formatted or decoded). References is a comparison key for resolved inline
// destinations and footnotes, whose definitions may be outside ByteSpan.
type SourcePassage struct {
	ByteSpan
	Heading    bool
	Label      string
	Prose      bool
	References string
}

// SourcePassages describes the supplied original source without preparing or
// clipping it. Use the source (not Label or References) to render a passage.
func SourcePassages(src string) []SourcePassage {
	d := parser.New(MarkdownExtensions)
	d.Set(src)
	var out []SourcePassage
	for p := range Passages(d) {
		b := d.Block(p.Block)
		sp := SourcePassage{ByteSpan: p.ByteSpan, Heading: b.Kind == parser.Heading,
			Prose: b.Kind == parser.Paragraph && d.LineCount(p.Block) > 0}
		if sp.Heading {
			sp.Label = strings.Join(strings.Fields(parser.PlainText(d.Inlines(p.Block))), " ")
		}
		var refs strings.Builder
		for i := p.Block; i < b.Next; i++ {
			for _, n := range d.Inlines(i) {
				if n.Kind != parser.SoftBreak && (n.Kind != parser.Text || n.Text != src[n.Start:n.End] || Escape(n.Text) != n.Text) {
					sp.Prose = false
				}
				switch n.Kind {
				case parser.Link, parser.Image:
					refs.WriteString(strconv.Quote(n.Dest))
					refs.WriteString(strconv.Quote(n.Title))
				case parser.FootnoteRef:
					if j, ok := d.Footnote(n.Text); ok {
						span := passageBytes(d, j)
						refs.WriteString(strconv.Quote(src[span.Start:span.End]))
					}
				}
			}
		}
		sp.References = refs.String()
		out = append(out, sp)
	}
	return out
}
