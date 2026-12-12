package app

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/edit"
	"tau/go/internal/keys"
)

// Project has logical rows, not transcript entries or a source Markdown
// document. Each mounted row supplies just the safe text it actually draws.
// The row identity survives reordering; all columns are UTF-8 byte offsets.
type projectPoint struct {
	target Target
	byteAt int
}

type projectYank struct {
	from      projectPoint
	text      string
	count     int
	clipboard bool
}

type projectVisual struct {
	from projectPoint
	mode byte // v or V
}

type projectReadRow struct {
	element ui.Element
	parts   func() []string
}

func (r projectReadRow) text() string {
	var parts []string
	for _, s := range r.parts() {
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

type projectReader struct {
	a        *App
	page     *ProjectDetail
	rows     map[Target]projectReadRow
	order    *ui.Memo[[]Target]
	viewport ui.Element
	scroll   *ui.ScrollState

	point    *ui.Signal[projectPoint]
	visual   *ui.Signal[projectVisual]
	marks    *ui.Memo[map[Target]edit.Selection]
	yank     projectYank
	object   byte
	query    string
	backward bool
}

func newProjectReader(a *App, page *ProjectDetail, id client.ProjectID) *projectReader {
	r := &projectReader{a: a, page: page, rows: make(map[Target]projectReadRow), scroll: ui.NewScrollState(),
		point: ui.NewSignal(projectPoint{}), visual: ui.NewSignal(projectVisual{})}
	r.order = a.Model.SelectFunc(func(m *client.Model) []Target { return projectReadOrder(m, id) }, slices.Equal)
	r.marks = ui.NewMemoFunc(r.visualMarks, nil)
	a.page.Peek().readerLinewise = func() bool { return r.visual.Get().mode == 'V' }
	ui.Watch(a.Keymap, func(_, _ *keys.Map) { r.yank, r.object = projectYank{}, 0 })
	ui.Watch(a.Focus, func(region, _ Region) {
		if region != StageRegion {
			r.yank, r.object = projectYank{}, 0
		}
	})
	return r
}

func projectKeys(r Run) string {
	var b strings.Builder
	for _, k := range r.Keys {
		b.WriteString(string(k))
	}
	return b.String()
}

// The Place tag distinguishes the extension summary from every option key,
// including an unusual schema that has a property with an empty name.
func projectExtensionTarget(id client.ProjectID, ext client.ExtensionID) Target {
	return Target{Project: id, Place: RouteProject, Option: client.OptionKey{Extension: ext}}
}

func projectReadOrder(m *client.Model, id client.ProjectID) []Target {
	p, ok := projectByID(*m, id)
	if !ok {
		return nil
	}
	var stops []Target
	if p.Workdir != "" {
		stops = append(stops, Target{Project: id})
	}
	for _, w := range projectWork {
		stops = append(stops, Target{Project: id, Place: w.kind})
	}
	for _, e := range p.Extensions {
		stops = append(stops, projectExtensionTarget(id, e.ID))
	}
	keys := orderedProjectOptions(p, m.Extensions)
	seen := make(map[client.ExtensionID]bool)
	for _, key := range keys {
		if seen[key.Extension] {
			continue
		}
		seen[key.Extension] = true
		for _, field := range keys {
			if field.Extension == key.Extension {
				stops = append(stops, Target{Project: id, Option: field})
			}
		}
	}
	return stops
}

func (r *projectReader) stops() []Target {
	return slices.DeleteFunc(slices.Clone(r.order.Get()), func(t Target) bool { return !r.rows[t].element.Valid() })
}

func (p *ProjectDetail) readerWhy(a *App, run Run) string {
	r := p.reader
	if r != nil && r.yank.count != 0 && !run.Click {
		switch run.Command {
		case "list.open", "goto.linked", "field.edit", "field.reset", "options.save", "recover.retry", "peek", "float.close":
			return "" // the reader handles these as operator input, not actions
		}
	}
	switch run.Command {
	case "yank", "yank.clipboard":
		if r == nil || p.editing.Get() != nil {
			return "return to the Project reader first"
		}
		if r.yank.count == 0 && !slices.Contains(r.stops(), run.Target) {
			return "no Project row selected"
		}
		return ""
	}
	field := run.Target.Place == 0 && run.Target.Option != (client.OptionKey{})
	if run.Command == "goto.linked" || run.Command == "list.open" && !field {
		work := slices.ContainsFunc(projectWork[:], func(w projectWorkLink) bool { return w.kind == run.Target.Place })
		if !work || a.pages.screen(run.Target.Place).View == nil {
			return "no linked destination on this row"
		}
		if r == nil || !slices.Contains(r.stops(), run.Target) {
			return "that Work row is no longer shown"
		}
		return ""
	}
	switch run.Command {
	case "field.edit", "field.reset", "peek", "list.open":
		if !field {
			return "select an option field"
		}
		// Don't preload a stale secret draft into the new plain editor
		// after a catalogue/schema replacement.
		if (run.Command == "field.edit" || run.Command == "list.open") &&
			p.drafts.Get()[projectField{run.Target.Project, run.Target.Option}].secret {
			if _, op, ok := heldOption(a.Model.Peek(), run.Target); ok && op.Format != "secret" {
				return "the option schema changed · reset the hidden draft first"
			}
		}
	}
	return p.why(a, run)
}

func (r *projectReader) row(t Target, parts func() []string) ui.Element {
	row := projectRow(r.a, t)
	land := func() bool {
		if r.rows[t].element != row || !slices.Contains(r.order.Peek(), t) {
			return false
		}
		r.clearVisual()
		r.land(projectPoint{target: t})
		return true
	}
	row.OnClick(func() {
		if r.page.editing.Peek() == nil && land() {
			r.a.FocusStage()
		}
	})
	r.rows[t] = projectReadRow{row, parts}
	r.a.registerHint(StageRegion, row, 12, land)
	ui.OnCleanup(func() {
		if r.rows[t].element == row {
			delete(r.rows, t)
		}
	})
	ui.Watch(func() bool { return r.a.Target(StageRegion) == t }, func(selected, _ bool) {
		if selected {
			r.reveal(t)
		}
	})
	return row
}

func (r *projectReader) text(t Target, parts func() []string, part int) ui.Element {
	return ui.Spans(func() []ui.Span {
		items := parts()
		text := items[part]
		if text == "" || !r.a.CursorActive(StageRegion) || r.page.editing.Get() != nil {
			return []ui.Span{{Text: text}}
		}
		var marked edit.Selection
		if r.visual.Get().mode != 0 {
			marked = r.marks.Get()[t]
		} else if point := r.point.Get(); point.target == t && t == r.a.Target(StageRegion) {
			marked = edit.Selection{Anchor: point.byteAt, Head: point.byteAt + 1}
		}
		offset := 0
		for _, prev := range items[:part] {
			if prev != "" {
				offset += len(prev) + 1
			}
		}
		lo, hi := max(0, marked.Anchor-offset), min(len(text), marked.Head-offset)
		if hi <= lo {
			return []ui.Span{{Text: text}}
		}
		for lo > 0 && !utf8.RuneStart(text[lo]) {
			lo--
		}
		for hi < len(text) && !utf8.RuneStart(text[hi]) {
			hi++
		}
		return []ui.Span{{Text: text[:lo]}, {Text: text[lo:hi], Style: style.Background(r.a.Color("surface.selection"))}, {Text: text[hi:]}}
	})
}

func (r *projectReader) reveal(t Target) {
	if row := r.rows[t].element; row.Valid() {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}
}

func (r *projectReader) land(p projectPoint) {
	r.page.first = projectLanding{}
	r.point.Set(p)
	r.a.SetTarget(StageRegion, p.target)
	r.reveal(p.target)
}

func (r *projectReader) at(t Target) projectPoint {
	p := r.point.Peek()
	if p.target != t {
		return projectPoint{target: t}
	}
	p.byteAt = edit.NormalCaret(r.rows[t].text(), p.byteAt)
	return p
}

func (r *projectReader) clearVisual() {
	r.yank, r.object = projectYank{}, 0
	if r.visual.Peek().mode != 0 {
		r.visual.Set(projectVisual{})
		r.a.SetScope(StageRegion, keys.Project, keys.Normal)
	}
}

func (r *projectReader) visualMarks() map[Target]edit.Selection {
	v := r.visual.Get()
	if v.mode == 0 {
		return nil
	}
	head := r.point.Get()
	stops := r.stops()
	a, b, lo, hi := r.rangeBetween(stops, v.from, head, v.mode == 'V', true)
	marks := make(map[Target]edit.Selection)
	for i := a; i <= b && a >= 0; i++ {
		t := stops[i]
		start, end := 0, len(r.rows[t].text())
		if i == a {
			start = lo
		}
		if i == b {
			end = hi
		}
		marks[t] = edit.Selection{Anchor: start, Head: end}
	}
	return marks
}

func (r *projectReader) rangeBetween(stops []Target, from, to projectPoint, linewise, inclusive bool) (a, b, lo, hi int) {
	a, b = slices.Index(stops, from.target), slices.Index(stops, to.target)
	if a < 0 || b < 0 {
		return -1, -1, 0, 0
	}
	if a > b || a == b && from.byteAt > to.byteAt {
		a, b, from, to = b, a, to, from
	}
	x, y := r.rows[from.target].text(), r.rows[to.target].text()
	if linewise {
		return a, b, 0, len(y)
	}
	lo, hi = edit.NormalCaret(x, from.byteAt), edit.NormalCaret(y, to.byteAt)
	if inclusive && hi < len(y) {
		_, n := utf8.DecodeRuneInString(y[hi:])
		hi += n
	}
	return a, b, lo, hi
}

func (r *projectReader) copyBetween(stops []Target, from, to projectPoint, linewise, inclusive, clipboard bool) {
	a, b, lo, hi := r.rangeBetween(stops, from, to, linewise, inclusive)
	if a < 0 {
		r.a.Say("that Project row is no longer shown")
		return
	}
	var result strings.Builder
	for i := a; i <= b; i++ {
		s := r.rows[stops[i]].text()
		start, end := 0, len(s)
		if i == a {
			start = lo
		}
		if i == b {
			end = hi
		}
		if i > a {
			result.WriteByte('\n')
		}
		result.WriteString(s[start:end])
	}
	if linewise && result.Len() > 0 {
		result.WriteByte('\n')
	}
	r.copy(result.String(), clipboard)
}

func (r *projectReader) copy(text string, clipboard bool) {
	if text == "" {
		r.a.Say("no Project text in that range")
		return
	}
	r.page.register = text
	if clipboard {
		r.a.ctx.WriteClipboard(text)
	}
}

func (p *ProjectDetail) yankText(_ *App, run Run) {
	r := p.reader
	count, clip := int(min(9999, max(1, run.Count))), run.Command == "yank.clipboard"
	stops := r.stops()
	if v := r.visual.Peek(); v.mode != 0 {
		if slices.Contains(stops, run.Target) {
			r.copyBetween(stops, v.from, r.at(run.Target), v.mode == 'V', true, clip)
		}
		r.clearVisual()
		return
	}
	if r.yank.count != 0 && !run.Click {
		r.finishLine(stops, count)
		return
	}
	if at := slices.Index(stops, run.Target); at >= 0 {
		from := r.at(run.Target)
		if run.Click {
			r.copyBetween(stops, from, from, true, true, clip)
		} else if s := r.rows[run.Target].text(); s != "" {
			r.yank = projectYank{from, s, count, clip}
			r.a.Say("yank · motion or text object")
		}
	}
}

func (r *projectReader) takeYank(stops []Target) (projectYank, int) {
	y := r.yank
	r.yank, r.object = projectYank{}, 0
	at := slices.Index(stops, y.from.target)
	if at < 0 || r.rows[y.from.target].text() != y.text {
		r.a.Say("that Project row is no longer shown as drawn")
		return y, -1
	}
	return y, at
}

func (r *projectReader) finishLine(stops []Target, count int) {
	if y, i := r.takeYank(stops); i >= 0 {
		to := projectPoint{target: stops[min(len(stops)-1, i+y.count*count-1)]}
		r.copyBetween(stops, y.from, to, true, true, y.clipboard)
	}
}

// Use the same read-only motion and object calculations as the native editor.
// For an exact half-open range ask for a delete plan, but never apply the edit.
func projectEdit(text string, at, count int, keys ...string) edit.Plan {
	g, p := edit.New(edit.SingleLine), edit.Plan{}
	s := edit.Selection{Anchor: at, Head: at}
	if count > 1 {
		for _, digit := range strconv.Itoa(count) {
			g.Step(text, s, string(digit))
		}
	}
	for _, k := range keys {
		p = g.Step(text, s, k)
	}
	return p
}

func (r *projectReader) finishObject(stops []Target, from projectPoint, count int, key string) {
	object := string(r.object)
	r.object = 0
	y := r.yank
	if y.count != 0 {
		var at int
		if y, at = r.takeYank(stops); at < 0 {
			return
		}
		from, count = y.from, min(9999, count*y.count)
	}
	s := r.rows[from.target].text()
	switch key {
	case "m":
		r.a.Say("no message object in the Project reader")
		return
	case "p":
		i := slices.Index(stops, from.target)
		to := projectPoint{target: stops[min(len(stops)-1, i+count-1)]}
		if y.count != 0 {
			r.copyBetween(stops, from, to, true, true, y.clipboard)
		} else {
			r.visual.Set(projectVisual{from, 'V'})
			r.land(to)
		}
	case "w", "s":
		if change := projectEdit(s, from.byteAt, count, "d", object, key).Edit; change != nil && change.Start < change.End {
			if y.count != 0 {
				r.copy(s[change.Start:change.End], y.clipboard)
			} else {
				_, width := utf8.DecodeLastRuneInString(s[:change.End])
				r.visual.Set(projectVisual{projectPoint{from.target, change.Start}, 'v'})
				r.land(projectPoint{from.target, change.End - width})
			}
		}
	default:
		r.a.Say("not a Project text object")
	}
}

func (r *projectReader) builtin(run Run) bool {
	key, n := projectKeys(run), int(min(9999, max(1, run.Count)))
	if key == "<Esc>" {
		r.clearVisual()
		return true
	}
	stops := r.stops()
	start := run.Target
	if r.yank.count != 0 {
		start = r.yank.from.target
	}
	i := slices.Index(stops, start)
	if i < 0 {
		if r.yank.count != 0 {
			r.takeYank(stops)
			return true
		}
		// A vanished row is not a substitute target. An explicit new
		// navigation can recover the cursor without acting on a neighbor.
		if len(stops) > 0 && (key == "j" || key == "k" || key == "gg" || key == "G") {
			i = 0
		} else if key != "/" && key != "?" {
			r.a.Say("no Project row selected")
			return false
		}
	}
	from := projectPoint{target: start}
	if i >= 0 {
		from = r.at(stops[i])
	}
	if r.object != 0 {
		r.finishObject(stops, from, n, key)
		return true
	}
	if (r.yank.count != 0 || r.visual.Peek().mode != 0) && (key == "i" || key == "a") {
		r.object = key[0]
		return true
	}
	if r.yank.count != 0 && key == "y" {
		r.finishLine(stops, n)
		return true
	}
	if key == "/" || key == "?" {
		r.prompt(from, key == "?", n)
		return true
	}
	if r.yank.count != 0 {
		y, i := r.takeYank(stops)
		if i >= 0 {
			r.yankMotion(stops, i, y, key, min(9999, y.count*n))
		}
		return true
	}
	if key == "v" || key == "V" {
		v := r.visual.Peek()
		if v.mode == key[0] {
			r.clearVisual()
		} else {
			if v.mode == 0 {
				v.from = from
			}
			v.mode = key[0]
			r.point.Set(from)
			r.visual.Set(v)
			r.a.SetScope(StageRegion, keys.Project, keys.Visual)
		}
		return true
	}
	if key == "*" || key == "#" || key == "n" || key == "N" {
		if key == "*" || key == "#" {
			s := r.rows[from.target].text()
			p := projectEdit(s, from.byteAt, 1, "d", "i", "w")
			if p.Edit == nil {
				return true
			}
			r.query, r.backward = s[p.Edit.Start:p.Edit.End], key == "#"
		}
		r.find(from, r.query, r.backward != (key == "N"), n, projectYank{})
		return true
	}
	if to, _, ok := r.motion(stops, i, from, key, n, run.Count != 0); ok {
		r.land(to)
		return true
	}
	return r.reposition(stops, i, key, n)
}

func (r *projectReader) yankMotion(stops []Target, i int, y projectYank, key string, n int) {
	if key == "n" || key == "N" {
		r.find(y.from, r.query, r.backward != (key == "N"), n, y)
		return
	}
	switch key {
	case "h", "l", "w", "b", "e", "0", "$":
		if p := projectEdit(y.text, y.from.byteAt, n, "d", key); p.Edit != nil {
			r.copy(y.text[p.Edit.Start:p.Edit.End], y.clipboard)
			return
		}
	default:
		if to, linewise, ok := r.motion(stops, i, y.from, key, n, n > 1); ok {
			if to != y.from {
				r.copyBetween(stops, y.from, to, linewise, false, y.clipboard)
				return
			}
		}
	}
	r.a.Say("no Project text for that motion")
}

func (r *projectReader) motion(stops []Target, i int, from projectPoint, key string, n int, counted bool) (projectPoint, bool, bool) {
	k, col, lines := i, 0, true
	switch key {
	case "j", "<Down>":
		k += n
	case "k", "<Up>":
		k -= n
	case "gg":
		k = n - 1
	case "G":
		k = len(stops) - 1
		if counted {
			k = n - 1
		}
	case "}":
		k += n
	case "{":
		k -= n
		if from.byteAt > 0 {
			k++
		}
	case "(", ")":
		lines = false
		col = from.byteAt
		for range n {
			s := r.rows[stops[k]].text()
			inner := projectEdit(s, col, 1, "d", "i", "s").Edit
			if key == ")" {
				around := projectEdit(s, col, 1, "d", "a", "s").Edit
				if around != nil && around.End < len(s) {
					col = around.End
				} else if k < len(stops)-1 {
					k, col = k+1, 0
				}
			} else if inner != nil && inner.Start < col {
				col = inner.Start
			} else if inner != nil && inner.Start > 0 {
				col = projectEdit(s, inner.Start-1, 1, "d", "i", "s").Edit.Start
			} else if k > 0 {
				k--
				prev := r.rows[stops[k]].text()
				col = projectEdit(prev, len(prev), 1, "d", "i", "s").Edit.Start
			}
		}
	case "h", "l", "w", "b", "e", "0", "$", "<Left>", "<Right>":
		if key == "<Left>" {
			key = "h"
		} else if key == "<Right>" {
			key = "l"
		}
		lines = false
		col = projectEdit(r.rows[from.target].text(), from.byteAt, n, key).Selection.Head
	case "H", "M", "L", "<C-d>", "<C-u>", "<C-f>", "<C-b>":
		k = r.viewportStop(stops, i, key, n)
	default:
		return from, false, false
	}
	return projectPoint{stops[min(len(stops)-1, max(0, k))], col}, lines, true
}

func (r *projectReader) viewportStop(stops []Target, i int, key string, n int) int {
	view := r.viewport.Bounds()
	center := func(t Target) float32 { b := r.rows[t].element.Bounds(); return b.Y + b.H/2 }
	var visible []int
	for i, t := range stops {
		b := r.rows[t].element.Bounds()
		if b.H > 0 && b.Y < view.Y+view.H && b.Y+b.H > view.Y {
			visible = append(visible, i)
		}
	}
	if len(visible) != 0 {
		switch key {
		case "H":
			return visible[min(len(visible), n)-1]
		case "M":
			return visible[len(visible)/2]
		case "L":
			return visible[max(0, len(visible)-n)]
		}
	}
	delta := view.H * float32(n)
	switch key {
	case "<C-d>":
		delta /= 2
	case "<C-u>":
		delta /= -2
	case "<C-b>":
		delta = -delta
	}
	goal, at := center(stops[i])+delta, i
	abs := func(x float32) float32 { return max(x, -x) }
	for j, t := range stops {
		if abs(center(t)-goal) < abs(center(stops[at])-goal) {
			at = j
		}
	}
	return at
}

func (r *projectReader) reposition(stops []Target, i int, key string, n int) bool {
	x, y := r.scroll.X(), r.scroll.Y()
	step := Type("ui").Line * float32(n)
	switch key {
	case "zt", "zz", "zb":
		view, row := r.viewport.Bounds(), r.rows[stops[i]].element.Bounds()
		y += row.Y - view.Y
		if key == "zz" {
			y -= (view.H - row.H) / 2
		} else if key == "zb" {
			y -= view.H - row.H
		}
	case "<C-e>":
		y += step
	case "<C-y>":
		y -= step
	case "zh":
		x -= step
	case "zl":
		x += step
	default:
		return false
	}
	r.scroll.ScrollTo(x, y)
	return true
}

func (r *projectReader) prompt(from projectPoint, back bool, n int) {
	var y projectYank
	if r.yank.count != 0 {
		var i int
		y, i = r.takeYank(r.stops())
		if i < 0 {
			return
		}
		from, n = y.from, min(9999, n*y.count)
	}
	q := ui.NewSignal("")
	r.a.Float(Float{Ctx: keys.Picker, Title: "Search Project", Keep: from.target, Body: func() {
		field := ui.TextInput(q).Label("Search Project")
		r.a.FocusInput(FloatRegion, field)
	}, Run: map[keys.CommandID]Handler{"picker.keys": func(a *App, run Run) {
		switch projectKeys(run) {
		case "<CR>":
			a.CloseFloat()
			if query := q.Peek(); r.page.reader == r && query != "" {
				r.query, r.backward = query, back
				r.find(from, query, back, n, y)
			}
		case "<Esc>", "<C-c>":
			a.CloseFloat()
		}
	}}})
}

func (r *projectReader) find(from projectPoint, query string, back bool, n int, y projectYank) {
	if query == "" {
		r.a.Say("no Project search yet")
		return
	}
	stops := r.stops()
	origin := slices.Index(stops, from.target)
	if y.count != 0 && (origin < 0 || r.rows[y.from.target].text() != y.text) {
		r.a.Say("that Project row is no longer shown as drawn")
		return
	}
	var hits []projectPoint
	at := 0 // number of matches strictly preceding the origin (or at it, when forward)
	for i, t := range stops {
		s := r.rows[t].text()
		for base := 0; base < len(s); {
			x := strings.Index(s[base:], query)
			if x < 0 {
				break
			}
			x += base
			hits = append(hits, projectPoint{t, x})
			if i < origin || i == origin && (x < from.byteAt || x == from.byteAt && !back) {
				at++
			}
			_, w := utf8.DecodeRuneInString(s[x:])
			base = x + w
		}
	}
	if len(hits) == 0 {
		r.a.Say("pattern not found") // never echo text typed into search
		return
	}
	delta := n - 1
	if back {
		delta = -n
	}
	to := hits[((at+delta)%len(hits)+len(hits))%len(hits)]
	if y.count != 0 {
		land := slices.Index(stops, to.target)
		if back && (land > origin || land == origin && to.byteAt >= from.byteAt) ||
			!back && (land < origin || land == origin && to.byteAt <= from.byteAt) {
			r.a.Say("yank search would wrap")
			return
		}
		r.copyBetween(stops, from, to, false, false, y.clipboard)
		return
	}
	before := r.a.here()
	r.land(to)
	r.a.left(before)
}
