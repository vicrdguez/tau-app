package app

import (
	"math"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui/markdown/parser"

	"tau/internal/client"
)

// ReaderStop names a transcript location independently of its row index.
// A text position names the entry, content block, and Markdown part.
type ReaderStop struct {
	Kind        ReaderStopKind
	Entry       client.EntryID
	Block, Part int
	Call        client.CallID
}

type ReaderStopKind uint8

const (
	ReaderHead ReaderStopKind = iota + 1
	ReaderText
	ReaderThinking
	ReaderTool
	ReaderToolGroup
	ReaderChrome
	readerImage
	readerGap
	readerWriting
	readerFailure
	readerStopped
)

func (s ReaderStop) selectable() bool {
	return s.Kind >= ReaderHead && s.Kind <= ReaderChrome
}

type took struct {
	Ms int64
	OK bool
}

// shown holds only facts that change the committed rows or add/remove a live
// row. Tool membership is compared by Call; derivation never reads Output.
type shown struct {
	Entries        []client.Entry
	Blocks         []client.Block
	Tools          []client.Tool
	Gap            client.Gap
	State          client.RunState
	Writing        bool
	Task           client.TaskID // failure or stop
	Reason, Detail string
}

type folds map[ReaderStop]bool

type outcome uint8

const (
	toolOK outcome = iota + 1
	toolFailed
	toolRunning
	toolNoResult
)

// item is flat: a rebuilt list can keep rows that have the same value.
// A summary is part of its final drawn row, never a row or a stop itself.
type item struct {
	Key   ReaderStop
	Entry client.Entry
	Block client.Block
	Gap   client.Gap
	Head  client.EntryID
	Took  took
	Task  client.TaskID

	Source, Label, Output string
	MarkdownGap           float32
	markdownKind          parser.Kind
	Start                 int // byte offset of Source in its committed content block
	ClipEnd               int // nonzero end of the line-limited prefix, for Markdown display only
	Outcome               outcome
	Count                 int
	Open, Foldable        bool
	InputLane, EndMessage bool
	// For bulk fold operations, the closed group's children are still rows
	// in the derivation; only the group header is visible.
	Hidden bool
}

func transcript(s shown, f folds) []item {
	blocks := make(map[client.EntryID][]client.Block)
	for _, b := range s.Blocks {
		blocks[b.Entry] = append(blocks[b.Entry], b)
	}
	results := make(map[client.CallID]client.Entry)
	for _, e := range s.Entries {
		if e.Kind == client.Result {
			results[e.Call] = e
		}
	}
	running := make(map[client.CallID]bool, len(s.Tools))
	for _, t := range s.Tools {
		running[t.Call] = true
	}
	tool := func(e client.Entry, b client.Block) item {
		id := ReaderStop{Kind: ReaderTool, Call: b.Call}
		result, hasResult := results[b.Call]
		r := item{Key: id, Entry: e, Block: b, Foldable: true}
		switch {
		case running[b.Call], !hasResult && s.State == client.Running:
			r.Outcome = toolRunning
		case hasResult:
			r.Outcome = toolOK
			if result.IsError {
				r.Outcome = toolFailed
			}
			var lines []string
			for _, out := range blocks[result.ID] {
				if out.Kind == client.TextBlock {
					lines = append(lines, out.Text)
				}
			}
			r.Output = strings.Join(lines, "\n")
		default:
			r.Outcome = toolNoResult
		}
		r.Open = foldOpen(f, id, r.Outcome == toolRunning)
		return r
	}

	var rows, parts []item
	var first, last client.Entry
	var start client.Stamp
	var haveInput bool
	liveEnd := -1
	finish := func() {
		if first.ID == 0 {
			return
		}
		rows = appendToolGroups(rows, parts, f)
		at := start
		if !haveInput {
			at = first.At
		}
		n := len(rows) - 1
		for rows[n].Hidden {
			n--
		}
		rows[n].Head, rows[n].Took = first.ID, turnTime(at, last)
		rows[n].EndMessage = true
		liveEnd = n
		first = client.Entry{}
		parts = parts[:0]
	}
	appendGap := func() {
		finish()
		rows = append(rows, item{Key: ReaderStop{Kind: readerGap, Entry: s.Gap.After}, Gap: s.Gap, EndMessage: true})
	}
	gap := s.Gap.Pending
	for _, e := range s.Entries {
		if gap && e.ID > s.Gap.Before {
			appendGap()
			gap = false
		}
		if e.Kind == client.Result {
			continue
		}
		if e.Kind != client.Agent {
			finish()
		}
		switch e.Kind {
		case client.Input, client.Record:
			input := e.Kind == client.Input
			if input {
				start, haveInput, liveEnd = e.At, true, -1
			}
			rows = append(rows, item{Key: ReaderStop{Kind: ReaderHead, Entry: e.ID}, Entry: e, InputLane: input})
			for _, b := range blocks[e.ID] {
				switch b.Kind {
				case client.TextBlock:
					rows = appendMarkdownParts(rows, e, b)
				case client.ImageBlock:
					rows = append(rows, item{Key: ReaderStop{Kind: readerImage, Entry: e.ID, Block: b.Index}, Entry: e, Block: b, InputLane: input})
				}
			}
			rows[len(rows)-1].EndMessage = true
		case client.Chrome:
			r := item{Key: ReaderStop{Kind: ReaderChrome, Entry: e.ID}, Entry: e, EndMessage: true}
			var added, removed, details []string
			for _, b := range blocks[e.ID] {
				switch b.Kind {
				case client.ToolAddedBlock:
					added = append(added, b.Name)
				case client.ToolRemovedBlock:
					removed = append(removed, b.Name)
				case client.TextBlock:
					details = append(details, b.Text)
				}
			}
			r.Label = e.RecordKind
			switch e.RecordKind {
			case "pi.system":
				r.Label = "tools: " + strings.Join(added, ", ")
				if len(removed) > 0 {
					r.Label += " · removed " + strings.Join(removed, ", ")
				}
			case "pi.reset":
				r.Label = "context reset"
			case "pi.compaction":
				r.Label = "earlier context summarised"
			}
			r.Source = strings.Join(details, "\n")
			r.Foldable, r.Open = r.Source != "", r.Source != "" && f[r.Key]
			rows = append(rows, r)
		case client.Agent:
			if first.ID == 0 {
				first = e
				rows = append(rows, item{Key: ReaderStop{Kind: ReaderHead, Entry: e.ID}, Entry: e})
			}
			last = e
			for _, b := range blocks[e.ID] {
				switch b.Kind {
				case client.TextBlock:
					parts = appendMarkdownParts(parts, e, b)
				case client.ToolCallBlock:
					parts = append(parts, tool(e, b))
				case client.ThinkingBlock:
					id := ReaderStop{Kind: ReaderThinking, Entry: e.ID, Block: b.Index}
					parts = append(parts, item{Key: id, Entry: e, Block: b, Source: b.Text, Foldable: true, Open: f[id]})
				}
			}
		}
	}
	finish()
	if gap {
		appendGap()
	}
	if s.State == client.Running && liveEnd >= 0 {
		rows[liveEnd].Took = took{}
	}
	if s.Writing {
		rows = append(rows, item{Key: ReaderStop{Kind: readerWriting}, EndMessage: true})
	}
	switch s.State {
	case client.Failed:
		if s.Reason != "" { // the held runFailure has a reason; the state alone is not its detail
			rows = append(rows, item{Key: ReaderStop{Kind: readerFailure}, Label: s.Reason, Source: s.Detail, Task: s.Task})
		}
	case client.Stopped:
		rows = append(rows, item{Key: ReaderStop{Kind: readerStopped}, Task: s.Task})
	}
	return rows
}

func foldOpen(f folds, key ReaderStop, fallback bool) bool {
	if open, ok := f[key]; ok {
		return open
	}
	return fallback
}

func appendToolGroups(rows, parts []item, f folds) []item {
	for i := 0; i < len(parts); {
		j := i
		for j < len(parts) && parts[j].Outcome == toolOK {
			j++
		}
		if j-i < 2 {
			rows = append(rows, parts[i])
			i++
			continue
		}
		id := ReaderStop{Kind: ReaderToolGroup, Call: parts[i].Key.Call}
		names := make([]string, 0, j-i)
		for _, r := range parts[i:j] {
			names = append(names, r.Block.Name)
		}
		open := f[id]
		rows = append(rows, item{Key: id, Label: strings.Join(names, ", "), Outcome: toolOK, Count: j - i, Foldable: true, Open: open})
		for _, r := range parts[i:j] {
			r.Hidden = !open
			rows = append(rows, r)
		}
		i = j
	}
	return rows
}

func appendMarkdownParts(dst []item, e client.Entry, b client.Block) []item {
	if strings.TrimSpace(b.Text) == "" {
		return dst
	}
	d := parser.New(parser.GFM | parser.ExtFootnotes | parser.ExtAlerts)
	d.Set(b.Text)
	part, previousList := 0, 0
	previous := parser.Root
	if n := len(dst); n > 0 && dst[n-1].Key.Kind == ReaderText && !dst[n-1].EndMessage {
		previous = dst[n-1].markdownKind
	}
	add := func(i, list int) {
		node := d.Block(i)
		source := b.Text[node.Start:node.End]
		if endsInTable(d, i) {
			// The table's last cell can set the end of the whole stop, before the end of the source row.
			end := len(b.Text)
			if n := strings.IndexAny(b.Text[node.End:], "\r\n"); n >= 0 {
				end = node.End + n
			}
			source = b.Text[node.Start:end]
		} else {
			source = strings.TrimRightFunc(source, unicode.IsSpace)
		}
		if source == "" {
			return
		}
		dst = append(dst, item{
			Key: ReaderStop{Kind: ReaderText, Entry: e.ID, Block: b.Index, Part: part}, Entry: e, Block: b,
			Source: source, Start: node.Start, InputLane: e.Kind == client.Input,
			MarkdownGap:  markdownGap(previous, node.Kind, list != 0 && list == previousList && d.Block(list).Tight),
			markdownKind: node.Kind,
		})
		previous, previousList = node.Kind, list
		part++
	}
	for i := range d.Children(0) {
		if d.Block(i).Kind == parser.List {
			for j := range d.Children(i) {
				add(j, i)
			}
		} else {
			add(i, 0)
		}
	}
	return dst
}

func endsInTable(d *parser.Document, i int) bool {
	// Blocks are in preorder. Walk from the stop's last descendant back up
	// to the stop, skipping tables that have another block after them.
	for j := d.Block(i).Next - 1; j >= i; {
		node := d.Block(j)
		if node.Kind == parser.Table {
			return true
		}
		j = node.Parent
	}
	return false
}

func turnTime(start client.Stamp, last client.Entry) took {
	if !last.Finished || !start.Present || !last.At.Present {
		return took{}
	}
	at := uint64(last.At.Millis)
	// Unsigned subtraction gives the full nonnegative headroom even if At
	// is negative. Converting Spent to int64 first would reject valid sums.
	if last.Spent > uint64(math.MaxInt64)-at {
		return took{}
	}
	return took{Ms: elapsed(start.Millis, int64(at+last.Spent)), OK: true}
}

func elapsed(start, end int64) int64 {
	if end <= start {
		return 0
	}
	return int64(min(uint64(end)-uint64(start), math.MaxInt64))
}

func stops(items []item) []ReaderStop {
	var out []ReaderStop
	for _, r := range items {
		if !r.Hidden && r.Key.selectable() {
			out = append(out, r.Key)
		}
	}
	return out
}
