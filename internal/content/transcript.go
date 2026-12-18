package content

import (
	"iter"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// TranscriptPart is one stop in a Markdown transcript. Unlike decision
// passages, top-level lists yield a stop for each item.
type TranscriptPart struct {
	ByteSpan
	Kind        parser.Kind
	TightBefore bool // follows another stop in the same tight list
}

// TranscriptParts reads the supplied source as-is. The caller owns clipping
// and can use the byte spans on an original document given just a prefix.
func TranscriptParts(src string) iter.Seq[TranscriptPart] {
	return func(yield func(TranscriptPart) bool) {
		if strings.TrimSpace(src) == "" {
			return
		}
		d := parser.New(MarkdownExtensions)
		d.Set(src)
		previousList := 0
		add := func(i, list int) bool {
			node := d.Block(i)
			end := node.End
			if endsInTable(d, i) {
				// The final cell can end before the end of its source row.
				end = lineEnd(src, end)
			} else {
				end = node.Start + len(strings.TrimRightFunc(src[node.Start:end], unicode.IsSpace))
			}
			if end == node.Start {
				return true
			}
			tight := list != 0 && list == previousList && d.Block(list).Tight
			previousList = list
			return yield(TranscriptPart{ByteSpan{node.Start, end}, node.Kind, tight})
		}
		for i := range d.Children(0) {
			if d.Block(i).Kind == parser.List {
				for j := range d.Children(i) {
					if !add(j, i) {
						return
					}
				}
			} else if !add(i, 0) {
				return
			}
		}
	}
}

func endsInTable(d *parser.Document, i int) bool {
	// Walk from the last descendant back up to the stop, skipping tables
	// that have another block after them.
	for j := d.Block(i).Next - 1; j >= i; {
		node := d.Block(j)
		if node.Kind == parser.Table {
			return true
		}
		j = node.Parent
	}
	return false
}
