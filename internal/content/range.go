package content

import (
	"iter"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// ByteSpan is half-open in the original, unprepared source.
type ByteSpan struct{ Start, End int }

// Passage names a top-level block in the supplied parsed document.
type Passage struct {
	ByteSpan
	Block int
}

// Passages yields nonempty top-level source spans without trailing blank
// lines. Keep the document intact while using its block indexes for inlines
// and reference definitions. Callers choose whether to clip before parsing.
func Passages(d *parser.Document) iter.Seq[Passage] {
	return func(yield func(Passage) bool) {
		for i := range d.Children(0) {
			span := passageBytes(d, i)
			if span.Start < span.End && !yield(Passage{span, i}) {
				return
			}
		}
	}
}

// Range is a half-open span in the original source's UTF-16 coordinates.
type Range struct{ Start, End int }

// Blocks returns original top-level spans in UTF-16 coordinates. The client
// separately validates and converts user-selected note ranges on the wire.
func Blocks(src string) []Range {
	d := parser.New(MarkdownExtensions)
	d.Set(src)
	var out []Range
	byteAt, units := 0, 0
	for p := range Passages(d) {
		units += utf16Len(src[byteAt:p.Start])
		end := units + utf16Len(src[p.Start:p.End])
		out = append(out, Range{units, end})
		byteAt, units = p.End, end
	}
	return out
}

func utf16Len(s string) int {
	n := 0
	for _, ch := range s {
		n++
		if ch > 0xffff {
			n++
		}
	}
	return n
}

func passageBytes(d *parser.Document, i int) ByteSpan {
	src, b := d.Source(), d.Block(i)
	start := strings.LastIndexAny(src[:b.Start], "\r\n") + 1
	end := lineEnd(src, b.End)
	if b.Kind == parser.Heading && b.Level <= 2 && d.LineCount(i) != 0 && end < len(src) {
		if _, a := d.Line(i, 0); a == b.Start {
			// Setext headings omit the underline from the content segment.
			end = lineEnd(src, afterEnding(src, end))
		}
	}
	last := end
	for last > start && strings.ContainsRune(" \t\r\n", rune(src[last-1])) {
		last--
	}
	if n := strings.IndexAny(src[last:end], "\r\n"); n >= 0 {
		end = last + n
	}
	return ByteSpan{start, end}
}

func lineEnd(src string, from int) int {
	if n := strings.IndexAny(src[from:], "\r\n"); n >= 0 {
		return from + n
	}
	return len(src)
}
