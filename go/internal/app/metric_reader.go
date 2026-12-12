package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/edit"
	"tau/go/internal/keys"
)

// Chart is a read-only document with a separate data cursor. These addresses
// name its actual painted controls and text, never transcript/message stops.
// The string and its element come from the same call that renders the value.
type chartTextKind uint8

const (
	chartTitle chartTextKind = iota + 1
	chartControl
	chartSummary
	chartScale
	chartStripText
	chartReadout
	chartUnknown
	chartDetail
)

type chartTextID struct {
	kind  chartTextKind
	n     int
	strip client.Scalar
}

type chartPoint struct {
	id chartTextID
	at int // rune offset in the painted value
}

type chartMark struct {
	head, anchor chartPoint
	end          int // exclusive end of a search match, or zero
	visual       keys.Mode
	linewise     bool
}

type chartText struct {
	el   ui.Element
	text func() string
	face style.Attr
}

type chartViewport struct {
	el     ui.Element
	scroll *ui.ScrollState
}

type chartReader struct {
	a       *App
	view    *metricView
	blocks  map[chartTextID]chartText
	panes   [2]chartViewport
	mark    *ui.Signal[chartMark]
	pattern string
	dir     int
	column  *float32 // requested visual x, kept across short wrapped lines
}

func newChartReader(a *App, view *metricView) *chartReader {
	r := &chartReader{a: a, view: view, blocks: make(map[chartTextID]chartText), mark: ui.NewSignal(chartMark{}), dir: 1}
	a.page.Peek().readerLinewise = func() bool { return r.mark.Get().linewise }
	return r
}

func (r *chartReader) viewport(el ui.Element, details bool) {
	if r == nil {
		return
	}
	i := 0
	if details {
		i = 1
	}
	v := chartViewport{el, ui.NewScrollState()}
	r.panes[i] = v
	el.TrackScroll(v.scroll)
}

func (id chartTextID) pane() int {
	if id.kind == chartDetail {
		return 1
	}
	return 0
}

func (id chartTextID) fact() chartFact {
	if id.kind == chartControl {
		return chartFact(id.n)
	}
	return 0
}

func (r *chartReader) register(id chartTextID, el ui.Element, value func() string, face style.Attr) {
	if r == nil {
		return
	}
	r.blocks[id] = chartText{el, value, face}
	ui.OnCleanup(func() {
		if r.blocks[id].el == el {
			delete(r.blocks, id)
		}
	})
	el.Draw(func(p *ui.Painter, b ui.Rect) {
		m := r.mark.Peek()
		if m.head.id.kind == 0 {
			return
		}
		lo, hi := m.head, m.anchor
		if m.visual != keys.Visual {
			if lo.id != id {
				return
			}
			hi = chartPoint{id, max(lo.at+1, m.end)}
		} else if chartPointLess(hi, lo) {
			lo, hi = hi, lo
		}
		if cmpChartID(id, lo.id) < 0 || cmpChartID(id, hi.id) > 0 {
			return
		}
		s := p.ShapeText(value(), face, b.W)
		start, end := 0, len(s.Runes)
		if id == lo.id {
			start = clampChartOffset(lo.at, len(s.Runes))
			if m.linewise && len(s.Lines) > 0 {
				start = s.Lines[s.LineAt(start)].Start
			}
		}
		if id == hi.id {
			end = min(hi.at, len(s.Runes))
			if m.visual == keys.Visual {
				if m.linewise && len(s.Lines) > 0 {
					end = s.Lines[s.LineAt(end)].End
				} else {
					end = min(end+1, len(s.Runes))
				}
			}
		}
		ink := r.a.Color("surface.selection")
		for _, box := range s.Selection(start, end) {
			p.Fill(ui.Rect{X: b.X + box.X, Y: b.Y + box.Y, W: box.W, H: box.H}, ink, 0)
		}
	})
	ui.Effect(func() { r.mark.Get(); r.a.theme.Get(); el.Repaint() })
}

func clampChartOffset(at, length int) int { return chartClamp(at, 0, max(0, length-1)) }

func chartClamp(x, lo, hi int) int { return min(max(lo, x), hi) }

func cmpChartID(a, b chartTextID) int {
	if c := cmp.Compare(a.kind, b.kind); c != 0 {
		return c
	}
	return cmp.Compare(a.n, b.n)
}

func chartPointLess(a, b chartPoint) bool {
	if c := cmpChartID(a.id, b.id); c != 0 {
		return c < 0
	}
	return a.at < b.at
}

func (r *chartReader) ids(pane int) []chartTextID {
	var ids []chartTextID
	for id, b := range r.blocks {
		if (pane < 0 || id.pane() == pane) && b.el.Bounds().W > 0 && b.text() != "" {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, cmpChartID)
	return ids
}

func (r *chartReader) position(fact chartFact) chartPoint {
	h := r.mark.Peek().head
	if fact != 0 && h.id.fact() != fact {
		return chartPoint{id: chartTextID{kind: chartControl, n: int(fact)}}
	}
	if _, ok := r.blocks[h.id]; !ok {
		return chartPoint{id: chartTextID{kind: chartSummary}}
	}
	return h
}

func (r *chartReader) land(h chartPoint, end int) {
	b, ok := r.blocks[h.id]
	if !ok {
		return
	}
	m := r.mark.Peek()
	h.at = clampChartOffset(h.at, utf8.RuneCountInString(b.text()))
	m.head, m.end = h, end
	r.mark.Set(m)
	t := r.a.Target(StageRegion)
	t.Fact = h.id.fact()
	r.a.SetTarget(StageRegion, t)
	if h.id.kind == chartStripText && m.visual != keys.Visual {
		r.view.strip.Set(metricStripCursor{h.id.strip, true})
	}
	b.el.ScrollIntoView(ui.ScrollIntoViewOptions{})
}

// A line is a mygo layout line, not a source newline. Keep all width and
// caret decisions in the native shaper so 0/$, j/k and H/M/L agree with paint.
type chartLine struct {
	id        chartTextID
	start     int
	end       int // inclusive cursor bound
	y, height float32
}

func (r *chartReader) lines(pane int) []chartLine {
	var lines []chartLine
	for _, id := range r.ids(pane) {
		b := r.blocks[id]
		box := b.el.Bounds()
		layout := r.a.ctx.ShapeText(b.text(), b.face, box.W)
		for _, l := range layout.Lines {
			lines = append(lines, chartLine{id, l.Start, max(l.Start, l.End-1), box.Y + l.Y, l.Height})
		}
	}
	return lines
}

func chartLineAt(lines []chartLine, h chartPoint) int {
	return slices.IndexFunc(lines, func(l chartLine) bool { return l.id == h.id && h.at <= l.end })
}

func (r *chartReader) run(run Run) bool {
	key := keys.Written(run.Keys)
	n := int(max(1, run.Count))
	h := r.position(run.Target.Fact)
	mark := r.mark.Peek()
	if key != "j" && key != "k" {
		r.column = nil
	}
	switch key {
	case "v", "V", "<Esc>":
		if key == "<Esc>" && mark.visual != keys.Visual {
			return false
		}
		linewise := key == "V"
		if key == "<Esc>" || mark.visual == keys.Visual && mark.linewise == linewise {
			mark.visual = keys.Normal
		} else {
			if mark.visual != keys.Visual {
				mark.anchor = h
			}
			mark.visual, mark.linewise = keys.Visual, linewise
		}
		mark.head, mark.end = h, 0
		r.mark.Set(mark)
		r.a.SetScope(StageRegion, keys.Chart, mark.visual)
		r.land(h, 0)
	case "/", "?":
		r.prompt(h, run.Target, key == "?")
	case "n", "N", "*", "#":
		dir := r.dir
		if key == "*" || key == "#" {
			if b, ok := r.blocks[h.id]; ok {
				r.pattern = chartWord(b.text(), h.at)
			}
			dir = 1
			if key == "#" {
				dir = -1
			}
			r.dir = dir
		} else if key == "N" {
			dir = -dir
		}
		r.repeat(h, n, dir)
	case "<C-d>", "<C-u>", "<C-f>", "<C-b>", "<C-e>", "<C-y>", "zt", "zz", "zb", "zh", "zl":
		return r.scroll(h, key, n)
	case "w", "b", "e", "(", ")", "{", "}":
		r.object(h, key, n)
	case "gg", "G", "H", "M", "L", "0", "$", "h", "l", "j", "k":
		r.moveLine(h, key, n, run.Count != 0)
	default:
		return false
	}
	return true
}

func (r *chartReader) scroll(h chartPoint, key string, n int) bool {
	v := r.panes[h.id.pane()]
	if !v.el.Valid() {
		return false
	}
	x, y := v.scroll.X(), v.scroll.Y()
	box := v.el.Bounds()
	d := float32(n)
	switch key {
	case "zh", "zl":
		// Chart wraps text and reserves room for the plot and figures. There
		// normally is no horizontal extent to scroll, even at a narrow width.
		if key == "zh" {
			d = -d
		}
		x += d * 8
	case "zt", "zz", "zb":
		lines := r.lines(h.id.pane())
		if i := chartLineAt(lines, h); i >= 0 {
			l := lines[i]
			y += l.y - box.Y
			if key == "zz" {
				y -= (box.H - l.height) / 2
			} else if key == "zb" {
				y -= box.H - l.height
			}
		}
	default:
		step := box.H / 2
		switch key {
		case "<C-f>", "<C-b>":
			step = max(0, box.H-2*Type("ui").Line)
		case "<C-e>", "<C-y>":
			step = Type("ui").Line
		}
		if key == "<C-u>" || key == "<C-b>" || key == "<C-y>" {
			d = -d
		}
		y += d * step
	}
	x, y = min(max(0, x), v.scroll.MaxX()), min(max(0, y), v.scroll.MaxY())
	if x == v.scroll.X() && y == v.scroll.Y() {
		return false
	}
	v.scroll.ScrollTo(x, y)
	return true
}

func (r *chartReader) moveLine(h chartPoint, key string, n int, counted bool) {
	lines := r.lines(h.id.pane())
	if len(lines) == 0 {
		return
	}
	at := max(0, chartLineAt(lines, h))
	cur := lines[at]
	switch key {
	case "gg", "G":
		at = min(n-1, len(lines)-1)
		if key == "G" && !counted {
			at = len(lines) - 1
		}
	case "H", "M", "L":
		box := r.panes[h.id.pane()].el.Bounds()
		first := slices.IndexFunc(lines, func(l chartLine) bool { return l.y+l.height > box.Y })
		last := slices.IndexFunc(lines, func(l chartLine) bool { return l.y >= box.Y+box.H })
		if last < 0 {
			last = len(lines)
		}
		if first < 0 || first >= last {
			return
		}
		at = min(first+n-1, last-1)
		if key == "L" {
			at = max(first, last-n)
		} else if key == "M" {
			at = first + (last-1-first)/2
		}
	case "j", "k":
		if key == "k" {
			n = -n
		}
		l := lines[chartClamp(at+n, 0, len(lines)-1)]
		x := float32(0)
		if r.column == nil {
			b := r.blocks[cur.id]
			x, _, _ = r.a.ctx.ShapeText(b.text(), b.face, b.el.Bounds().W).Caret(h.at)
			r.column = &x
		}
		b := r.blocks[l.id]
		box := b.el.Bounds()
		pos := r.a.ctx.ShapeText(b.text(), b.face, box.W).IndexAt(*r.column, l.y-box.Y+l.height/2)
		r.land(chartPoint{l.id, min(pos, l.end)}, 0)
		return
	case "h", "l":
		// These only arrive as reader keys in Visual. Normal shadows them
		// with the time cursor commands, including counted presses.
		if key == "h" {
			n = -n
		}
		atRune := h.at + n
		for atRune > lines[at].end && at < len(lines)-1 {
			atRune -= lines[at].end + 1
			at++
			atRune += lines[at].start
		}
		for atRune < lines[at].start && at > 0 {
			atRune -= lines[at].start
			at--
			atRune += lines[at].end + 1
		}
		r.land(chartPoint{lines[at].id, chartClamp(atRune, lines[at].start, lines[at].end)}, 0)
		return
	case "$":
		l := lines[min(at+n-1, len(lines)-1)]
		r.land(chartPoint{l.id, l.end}, 0)
		return
	}
	l := lines[at]
	r.land(chartPoint{l.id, l.start}, 0)
}

func (r *chartReader) object(h chartPoint, key string, n int) {
	ids := r.ids(h.id.pane())
	i := slices.Index(ids, h.id)
	if i < 0 {
		return
	}
	if key == "{" || key == "}" {
		if key == "{" {
			if h.at == 0 {
				i--
			}
			i -= n - 1
		} else {
			i += n
		}
		r.land(chartPoint{ids[chartClamp(i, 0, len(ids)-1)], 0}, 0)
		return
	}
	// Reuse the editor's lexical word motions. Between values, move to
	// the adjacent painted block, like a boundary between paragraphs.
	for range n {
		s := r.blocks[ids[i]].text()
		pos := h.at
		if key == "(" || key == ")" {
			pos = chartSentence(s, pos, key == "(")
		} else {
			at := len(string([]rune(s)[:clampChartOffset(pos, utf8.RuneCountInString(s))]))
			g := edit.New(edit.MultiLine)
			moved := g.Step(s, edit.Selection{Anchor: at, Head: at}, key).Selection.Head
			pos = utf8.RuneCountInString(s[:moved])
		}
		length := utf8.RuneCountInString(s)
		if (pos == h.at || pos >= length) && key != "b" && key != "(" && i+1 < len(ids) {
			i++
			pos = 0
		} else if pos == h.at && (key == "b" || key == "(") && i > 0 {
			i--
			pos = 0
			if key == "b" {
				pos = utf8.RuneCountInString(r.blocks[ids[i]].text()) - 1
			}
		}
		h = chartPoint{ids[i], pos}
	}
	r.land(h, 0)
}

func chartSentence(s string, at int, back bool) int {
	rs := []rune(s)
	bound := 0
	for i := 1; i < len(rs); i++ {
		if !strings.ContainsRune(".?!", rs[i-1]) || rs[i] != ' ' {
			continue // dots inside metric names and decimal values aren't stops
		}
		for i < len(rs) && rs[i] == ' ' {
			i++
		}
		if i == len(rs) {
			break
		}
		if !back && i > at {
			return i
		}
		if i < at {
			bound = i
		}
	}
	if back {
		return bound
	}
	return at
}

func chartWord(s string, at int) string {
	b := len(string([]rune(s)[:clampChartOffset(at, utf8.RuneCountInString(s))]))
	g := edit.New(edit.MultiLine)
	sel := g.Step(s, edit.Selection{Anchor: b, Head: b}, "v").Selection
	sel = g.Step(s, sel, "i").Selection
	sel = g.Step(s, sel, "w").Selection
	return strings.TrimSpace(s[min(sel.Head, sel.Anchor):max(sel.Head, sel.Anchor)])
}

type chartMatch struct {
	chartPoint
	end int
}

type chartSearchValue struct {
	id   chartTextID
	text string
}

func (r *chartReader) searchValues() []chartSearchValue {
	var values []chartSearchValue
	for _, id := range r.ids(-1) {
		values = append(values, chartSearchValue{id, r.blocks[id].text()})
	}
	return values
}

func chartMatches(values []chartSearchValue, pattern string) []chartMatch {
	if pattern == "" {
		return nil
	}
	var hits []chartMatch
	for _, value := range values {
		s := strings.ToLower(value.text)
		for at := 0; at < len(s); {
			i := strings.Index(s[at:], pattern)
			if i < 0 {
				break
			}
			start := at + i
			at = start + len(pattern)
			hits = append(hits, chartMatch{chartPoint{value.id, utf8.RuneCountInString(s[:start])}, utf8.RuneCountInString(s[:at])})
		}
	}
	return hits
}

func (r *chartReader) repeat(h chartPoint, n, dir int) {
	hits := chartMatches(r.searchValues(), r.pattern)
	if len(hits) == 0 {
		return
	}
	if dir < 0 {
		slices.Reverse(hits)
	}
	i := slices.IndexFunc(hits, func(hit chartMatch) bool {
		if dir < 0 {
			return chartPointLess(hit.chartPoint, h)
		}
		return chartPointLess(h, hit.chartPoint)
	})
	hit := hits[(max(0, i)+n-1)%len(hits)]
	r.land(hit.chartPoint, hit.end)
}

func (r *chartReader) prompt(h chartPoint, keep Target, backwards bool) {
	values := r.searchValues()
	index := make(map[chartTextID]int, len(values))
	for i, value := range values {
		index[value.id] = i
	}
	o := PickerOptions{Title: "Find chart text", Noun: "result", Label: "Search chart text", Keep: keep, Rows: func(query string) []PickerRow {
		matches := chartMatches(values, strings.ToLower(strings.TrimSpace(query)))
		if backwards {
			slices.Reverse(matches)
		}
		next := slices.IndexFunc(matches, func(hit chartMatch) bool {
			if backwards {
				return chartPointLess(hit.chartPoint, h)
			}
			return chartPointLess(h, hit.chartPoint)
		})
		if next > 0 {
			matches = append(matches[next:], matches[:next]...)
		}
		rows := make([]PickerRow, len(matches))
		for i, hit := range matches {
			j := index[hit.id]
			rows[i] = PickerRow{ID: fmt.Sprintf("%d/%d/%d", j, hit.at, hit.end), Label: values[j].text}
		}
		return rows
	}}
	r.a.openPicker(o, pickerControls{choose: func(p *picker, row PickerRow, _ bool) {
		var i, at, end int
		if _, err := fmt.Sscanf(row.ID, "%d/%d/%d", &i, &at, &end); err != nil || i < 0 || i >= len(values) {
			return
		}
		value := values[i]
		if b, ok := r.blocks[value.id]; !ok || b.text() != value.text {
			r.a.CloseFloat() // the last painted match no longer names this value
			return
		}
		r.pattern = strings.ToLower(strings.TrimSpace(p.query.Peek()))
		r.dir = 1
		if backwards {
			r.dir = -1
		}
		r.a.CloseFloat()
		r.land(chartPoint{value.id, at}, end)
	}})
}
