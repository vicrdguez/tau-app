package content

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"
)

const MarkdownExtensions = parser.GFM | parser.ExtFootnotes | parser.ExtAlerts

// Prepare clips the display, exposes hidden characters, and preserves the
// line endings that mygo parsed as soft breaks. It does not change the input
// used for source, byte ranges or wire offsets.
func Prepare(src string) string { return PrepareWithDocument(src, nil) }

// PrepareWithDocument also lets the caller read the unmodified visible parse
// during preparation. The document is borrowed only for the callback.
func PrepareWithDocument(src string, inspect func(d *parser.Document, clipped bool)) string {
	prefix, omitted := Clip(src)
	return prepare(prefix, omitted > 0, inspect)
}

// PrepareClipped prepares a prefix already cut at a line limit by a caller
// that split the visible document into blocks before mounting Markdown.
// The prefix must include the line ending at the cut.
func PrepareClipped(prefix string) string { return prepare(prefix, true, nil) }

func prepare(src string, clipped bool, inspect func(d *parser.Document, clipped bool)) string {
	d := parser.New(MarkdownExtensions)
	d.Set(src)
	if inspect != nil {
		inspect(d, clipped)
	}
	type edit struct {
		from, to int
		text     string
	}
	var changes []edit
	var literals []struct{ from, to int }
	for i := 1; i < d.Len(); i++ {
		b := d.Block(i)
		if b.Kind == parser.CodeBlock || b.Kind == parser.HTMLBlock {
			literals = append(literals, struct{ from, to int }{b.Start, b.End})
		}
		for _, n := range d.Inlines(i) {
			switch n.Kind {
			case parser.SoftBreak:
				changes = append(changes, edit{n.Start, n.Start, "  "})
			case parser.Code, parser.HTML:
				literals = append(literals, struct{ from, to int }{n.Start, n.End})
			}
		}
	}
	// The parser also decodes entities in link destinations and titles,
	// including definitions. Code and literal HTML don't decode them.
	for at, literal := 0, 0; at < len(src); {
		ch, width := utf8.DecodeRuneInString(src[at:])
		if ch != '\r' && ch != '\n' && ch != '\t' && hostile(ch) {
			changes = append(changes, edit{at, at + width, escape(ch)})
		}
		if ch == '\\' && at+1 < len(src) && (src[at+1] == '\\' || src[at+1] == '&') {
			width++
		}
		if ch == '&' {
			for literal < len(literals) && literals[literal].to <= at {
				literal++
			}
			if literal == len(literals) || at < literals[literal].from {
				if n, value := parser.Entity(src[at:]); n > 0 {
					if escaped := Escape(value); escaped != value {
						changes = append(changes, edit{at, at + n, escaped})
					}
					width = n
				}
			}
		}
		at += width
	}
	var close string
	if clipped && d.Len() > 1 {
		i := d.Len() - 1
		if b := d.Block(i); b.Kind == parser.CodeBlock && b.Fenced && b.Open {
			close = closeFence(d, i)
		}
	}
	if len(changes) == 0 {
		return src + close
	}
	slices.SortStableFunc(changes, func(a, b edit) int { return a.from - b.from })
	var out strings.Builder
	at := 0
	for _, e := range changes {
		if e.from >= at {
			out.WriteString(src[at:e.from])
			out.WriteString(e.text)
			at = e.to
		}
	}
	out.WriteString(src[at:])
	out.WriteString(close)
	return out.String()
}

// Only the pin decides whether there is an open fence. Its Start points
// to the first delimiter byte; reproduce that run, not any marker in its body.
func closeFence(d *parser.Document, i int) string {
	src, b := d.Source(), d.Block(i)
	opener := src[b.Start:]
	marker := opener[:len(opener)-len(strings.TrimLeft(opener, opener[:1]))]
	ending := src[len(src)-1:]
	if strings.HasSuffix(src, "\r\n") {
		ending = "\r\n"
	}
	if b.Parent == 0 {
		return marker + ending
	}

	// Continue enclosing quotes and indent under list markers rather than
	// starting new items. Footnotes use a four-column continuation indent.
	start := strings.LastIndexAny(src[:b.Start], "\r\n") + 1
	prefix := src[start:b.Start]
	for p := b.Parent; p > 0; p = d.Block(p).Parent {
		parent := d.Block(p)
		if parent.Start < start {
			continue
		}
		a := parent.Start - start
		switch {
		case parent.Kind == parser.FootnoteDefinition:
			z := a + len(parent.Label()) + len("[^]:")
			prefix = prefix[:a] + "    " + strings.TrimLeft(prefix[z:], " \t")
		case parent.Kind == parser.Item && parent.Task != 0:
			if n := strings.IndexByte(prefix[a:], '['); n >= 0 {
				n += a
				prefix = prefix[:n] + prefix[n+4:]
			}
		}
	}
	indent := []byte(prefix)
	for j, c := range indent {
		if c != '>' && c != '\t' {
			indent[j] = ' '
		}
	}
	close := string(indent) + marker + ending
	// A continuation must close this exact block, not start an extra,
	// empty fence if a container's indentation didn't match.
	d.Append(close)
	if next := d.Block(i); !next.Open && next.End > len(src) {
		return close
	}
	return ""
}
