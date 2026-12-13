package content

import (
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// Range is a half-open span in the original source's UTF-16 coordinates.
type Range struct{ Start, End int }

// Blocks returns original top-level spans without trailing blank lines.
// Prepared display text is never used to find a note's coordinates.
func Blocks(src string) []Range {
	d := parser.New(MarkdownExtensions)
	d.Set(src)
	var out []Range
	byteAt, units := 0, 0
	for i := range d.Children(0) {
		a, z := BlockBytes(d, i)
		if a == z {
			continue
		}
		units += utf16Len(src[byteAt:a])
		end := units + utf16Len(src[a:z])
		out = append(out, Range{units, end})
		byteAt, units = z, end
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

// BlockBytes is the original top-level slice used to mount a standalone view.
// The client continues to own conversion of its byte-ranged notes on the wire.
func BlockBytes(d *parser.Document, i int) (start, end int) {
	src, b := d.Source(), d.Block(i)
	start = strings.LastIndexAny(src[:b.Start], "\r\n") + 1
	end = lineEnd(src, b.End)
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
	return start, end
}

func lineEnd(src string, from int) int {
	if n := strings.IndexAny(src[from:], "\r\n"); n >= 0 {
		return from + n
	}
	return len(src)
}
