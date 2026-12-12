package app

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
)

func (s *conversationSlot) commands() map[keys.CommandID]Handler {
	wrap := func(h func(*conversationView, Run)) Handler {
		return func(a *App, r Run) {
			if v := s.view(a, r.Route); v != nil {
				h(v, r)
			}
		}
	}
	return map[keys.CommandID]Handler{
		"recover.retry": wrap(func(v *conversationView, r Run) {
			if err := v.slot.opts.Client.Retry(r.Target.Write); err != nil {
				v.a.Say(err.Error())
			}
		}),
		"composer.focus":    wrap(func(v *conversationView, _ Run) { v.compose() }),
		"composer.send":     wrap(func(v *conversationView, _ Run) { v.sendInput(v.drawnMode) }),
		"composer.followup": wrap(func(v *conversationView, _ Run) { v.sendInput(client.FollowUp) }),
		"float.close":       wrap(func(v *conversationView, _ Run) { v.leaveVisual(); v.focusReader() }),
		"conv.stop": wrap(func(v *conversationView, r Run) {
			if v.sendWrite(client.Stop{Conv: v.ref, Task: r.Target.Task}) {
				v.stopped.Set(r.Target.Task)
			}
		}),
		"conv.continue":  wrap(func(v *conversationView, _ Run) { v.sendWrite(client.Continue{Conv: v.ref}) }),
		"conv.model":     wrap(func(v *conversationView, r Run) { v.pickModel(r.Target) }),
		"conv.thinking":  wrap(func(v *conversationView, r Run) { v.pickThinking(r.Target) }),
		"toggle.details": wrap(func(v *conversationView, _ Run) { v.toggleDetails() }),
		"toggle.follow":  wrap(func(v *conversationView, _ Run) { v.reader.ToggleFollow() }),
		"list.open": wrap(func(v *conversationView, r Run) {
			if !v.openDetail(r.Target) {
				v.reader.Activate(v.pin(r.Target))
			}
		}),
		"fold.toggle": wrap(func(v *conversationView, r Run) {
			p := v.pin(r.Target)
			switch sequence(r) {
			case "zo":
				v.reader.SetFold(p, true)
			case "zc":
				v.reader.SetFold(p, false)
			case "zR":
				v.reader.FoldAll(true)
			case "zM":
				v.reader.FoldAll(false)
			default:
				v.reader.Activate(p)
			}
		}),
		"message.next":  wrap(func(v *conversationView, r Run) { v.moveTo(pinnedCount(r), ReaderMessages, r.Target.Stop) }),
		"toolcall.next": wrap(func(v *conversationView, r Run) { v.moveTo(pinnedCount(r), ReaderTools, r.Target.Stop) }),
		"yank":          wrap(func(v *conversationView, r Run) { v.yankBlocks(r) }),
		"yank.clipboard": wrap(func(v *conversationView, r Run) {
			if v.composing.Peek() {
				// The ModalField consumes the pending Vim operator and owns its
				// register. Native Copy is a separate, non-mutating action.
				f := v.composer.Peek()
				s := ui.Untrack(f.Snapshot)
				a, b := min(s.Selection.Anchor, s.Selection.Head), max(s.Selection.Anchor, s.Selection.Head)
				if a != b {
					v.a.ctx.WriteClipboard(s.Text[a:b])
				} else {
					f.step("y", false)
				}
				return
			}
			v.yankBlocks(r)
		}),
		"peek": wrap(func(v *conversationView, r Run) {
			if v.composing.Peek() {
				v.inspectText("Draft", ui.Untrack(v.composer.Peek().Snapshot).Text, r.Target)
				return
			}
			v.inspect(r.Target)
		}),
		"goto.linked": wrap(func(v *conversationView, r Run) {
			if !v.goRelated(r.Target) {
				v.goOwner()
			}
		}),
		"decision.next": wrap(func(v *conversationView, r Run) { v.nextDecision(r) }),
		"link.external": wrap(func(v *conversationView, r Run) {
			if !v.linkAt(r.Target.Stop) {
				v.a.Say("no openable link in this block")
			}
		}),
	}
}

func (s *conversationSlot) why(a *App, r Run) string {
	v := s.view(a, r.Route)
	if v == nil {
		if r.Command == "conv.stop" || r.Command == "conv.continue" || r.Command == "conv.model" || r.Command == "conv.thinking" {
			return "conversation is not open"
		}
		return ""
	}
	switch r.Command {
	case "conv.stop", "conv.continue":
		if r.Target.Conv != v.ref {
			return "the run has changed"
		}
		return v.whyRun(r.Command, r.Target.Task)
	case "conv.model", "conv.thinking":
		return v.modelWhy()
	case "goto.linked":
		if r.Target.Stop.selectable() && !v.hasStop(r.Target.Stop) {
			return "that transcript stop is no longer shown"
		}
	case "recover.retry":
		p := v.write.Get()
		if p.ID == "" || p.ID != r.Target.Write {
			return "no matching write without a reply"
		}
		if !p.CanRetry {
			return "this write cannot be retried now"
		}
	case "composer.send", "composer.followup":
		if v.slot.opts.Drafts.loadErr != nil {
			return "could not read composer drafts"
		}
		return "" // a blank press is a no-op, not an error
	case "list.open", "fold.toggle", "link.external", "yank", "yank.clipboard", "peek":
		if r.Command == "list.open" && !r.Target.Stop.selectable() {
			return ""
		}
		if (r.Command == "peek" || r.Command == "yank.clipboard") && v.composing.Get() {
			return ""
		}
		if r.Command == "fold.toggle" && (sequence(r) == "zR" || sequence(r) == "zM") {
			return ""
		}
		if r.Target.Conv != v.ref || !v.hasStop(r.Target.Stop) {
			return "that transcript stop is no longer shown"
		}
	}
	return ""
}

func (v *conversationView) whyRun(cmd keys.CommandID, task client.TaskID) string {
	f := v.facts.Get()
	if !f.live {
		return "conversation stream is down"
	}
	if !f.authorized {
		return "not authorized to write"
	}
	if task == 0 || task != f.run.Task {
		return "the run has changed"
	}
	if cmd == "conv.stop" {
		if f.run.State != client.Running {
			return "not running"
		}
		if v.stopped.Get() == task {
			return "stop already sent for this run"
		}
	} else if f.run.State != client.Failed && f.run.State != client.Stopped {
		return "no failed or stopped run"
	}
	return ""
}

func sequence(r Run) string { return strings.Join(keysToStrings(r.Keys), "") }

func pinnedCount(r Run) int {
	n := int(max(1, r.Count))
	if len(r.Keys) > 0 && r.Keys[0] == "[" {
		return -n
	}
	return n
}

func (v *conversationView) pin(t Target) ReaderPin { return ReaderPin{Ref: t.Conv, Stop: t.Stop} }

func (v *conversationView) rowAt(stop ReaderStop) (item, bool) {
	if v.reader != nil && stop.selectable() {
		rows := v.reader.visible.Peek()
		if at := slices.IndexFunc(rows, func(row item) bool { return row.Key == stop }); at >= 0 {
			return rows[at], true
		}
	}
	return item{}, false
}

func (v *conversationView) hasStop(stop ReaderStop) bool { _, ok := v.rowAt(stop); return ok }

func (v *conversationView) reveal(stop ReaderStop, align style.Alignment) bool {
	if v.reader == nil || !v.reader.list.Valid() || !stop.selectable() {
		return false
	}
	if i := v.reader.index(stop); i >= 0 {
		first, last := v.reader.list.Visible()
		if i < first || i >= last || align != style.End {
			v.reader.list.ScrollTo(i, align)
		}
		return true
	}
	return false
}

func (v *conversationView) moveTo(n int, kind ReaderJump, from ReaderStop) bool {
	if from.selectable() && from != v.reader.Cursor().Stop && !v.reader.Select(from) {
		return false
	}
	return v.reader.Move(n, kind)
}

func (v *conversationView) openDetail(t Target) bool {
	if t.Stop.selectable() {
		return false
	}
	if t.Conv != v.ref {
		if own := v.facts.Peek().owner; own.Present && t.Conv.Project == v.ref.Project && t.Conv.ID == own.Conv {
			return v.goOwner()
		}
		return false
	}
	m := v.a.Model.Peek()
	if t.Decision != (client.DecisionRef{}) && slices.ContainsFunc(m.Inbox, func(d client.Decision) bool { return d.Conv == v.ref && d.Ref == t.Decision }) {
		return v.a.Show(Route{Kind: RouteDecision, Decision: t.Decision})
	}
	if t.Entry != 0 && v.slot.opts.Details.Peek() {
		for _, e := range conversationEvents(&m, v.ref) {
			if e.id == t.Entry {
				v.inspectText("Event", e.text, t)
				return true
			}
		}
	}
	return false
}

func (v *conversationView) goRelated(t Target) bool {
	if v.openDetail(t) {
		return true
	}
	row, ok := v.rowAt(t.Stop)
	if !ok {
		return false
	}
	if row.Entry.Decision != (client.DecisionRef{}) {
		return v.a.Show(Route{Kind: RouteDecision, Decision: row.Entry.Decision})
	}
	if row.Entry.Related != (client.ConvRef{}) && row.Entry.Related != v.ref {
		return v.a.Show(Route{Kind: RouteConversation, Conversation: row.Entry.Related})
	}
	return false
}

func (v *conversationView) nextDecision(r Run) {
	ids := make([]client.DecisionRef, 0)
	for _, d := range v.a.Model.Peek().Inbox {
		if d.Conv == v.ref {
			ids = append(ids, d.Ref)
		}
	}
	n := pinnedCount(r)
	if n < 0 {
		n = len(ids) + n
	} else {
		n--
	}
	if n >= 0 && n < len(ids) {
		v.a.Show(Route{Kind: RouteDecision, Decision: ids[n]})
	}
}

func (v *conversationView) leaveVisual() {
	if v.selection.Peek().selectable() {
		v.selection.Set(ReaderStop{})
		v.a.SetScope(StageRegion, keys.Conversation, keys.Normal)
	}
}

func blockRange(rows []item, from, to ReaderStop) []item {
	if !from.selectable() || !to.selectable() {
		return nil
	}
	a := slices.IndexFunc(rows, func(row item) bool { return row.Key == from })
	b := slices.IndexFunc(rows, func(row item) bool { return row.Key == to })
	if a < 0 || b < 0 {
		return nil
	}
	return rows[min(a, b) : max(a, b)+1]
}

func (v *conversationView) isVisualStop(s ReaderStop) bool {
	anchor := v.selection.Get()
	if !anchor.selectable() || v.reader == nil {
		return false
	}
	return slices.ContainsFunc(blockRange(v.reader.visible.Get(), anchor, v.reader.cursor.Get()), func(row item) bool {
		return row.Key == s
	})
}

func (v *conversationView) rowSource(row item) string {
	switch row.Key.Kind {
	case ReaderTool:
		if row.Outcome == toolRunning {
			for _, t := range v.reader.convModel().Tools {
				if t.Call == row.Key.Call {
					return t.Output
				}
			}
		}
		if row.Output != "" {
			return row.Output
		}
		return row.Block.Arguments
	case ReaderToolGroup:
		return row.Label
	case ReaderHead:
		if row.Entry.Kind == client.Record {
			return row.Entry.Data
		}
		if row.Entry.Kind == client.Input {
			return "input"
		}
		return "agent"
	default:
		if row.Source != "" {
			return row.Source
		}
		return row.Label
	}
}

func (r *ConversationReader) convModel() client.Conv {
	m := r.store.Peek()
	return r.conv(&m)
}

func (v *conversationView) yankBlocks(r Run) {
	stop := r.Target.Stop
	if anchor := v.selection.Peek(); anchor.selectable() {
		v.copyBlocks(anchor, stop)
		v.leaveVisual()
		return
	}
	row, ok := v.rowAt(stop)
	if !ok {
		return
	}
	source := v.rowSource(row)
	switch sequence(r) {
	case "yim", "yam":
		source = v.messageSource(stop, sequence(r) == "yam")
	case "yy":
		if stop.Kind == ReaderHead {
			source = v.messageSource(stop, false)
		}
	case "yiw", "yaw", "yis", "yas", "yip", "yap":
		if stop.Kind != ReaderText {
			return
		}
		switch sequence(r) {
		case "yiw", "yaw":
			source = firstReaderWord(source, sequence(r) == "yaw")
		case "yis", "yas":
			source = firstReaderSentence(source, sequence(r) == "yas")
		case "yap":
			// Rust's around-paragraph object takes the whitespace after
			// the block, never whitespace from a preceding block.
			document := row.Block.Text
			rest := document[row.Start+len(source):]
			source = document[row.Start : len(document)-len(strings.TrimLeftFunc(rest, unicode.IsSpace))]
		}
	}
	if source != "" {
		v.a.ctx.WriteClipboard(source)
	}
}

// A message is an input, a record or an agent turn. Its text comes from the
// original parts, not the displayed rows (which can be clipped or folded).
func (v *conversationView) messageSource(stop ReaderStop, around bool) string {
	rows := v.reader.rows.Peek()
	at := slices.IndexFunc(rows, func(row item) bool { return row.Key == stop })
	if at < 0 {
		return ""
	}
	for at > 0 && rows[at].Key.Kind != ReaderHead && !rows[at-1].EndMessage {
		at--
	}
	if rows[at].Key.Kind != ReaderHead {
		return ""
	}
	entries := map[client.EntryID]bool{}
	for _, row := range rows[at:] {
		if row.Entry.ID != 0 {
			entries[row.Entry.ID] = true
		}
		if row.EndMessage {
			break
		}
	}
	var parts []string
	for _, b := range v.reader.convModel().Blocks {
		if entries[b.Entry] && b.Kind == client.TextBlock {
			text := b.Text
			if !around {
				text = strings.TrimRightFunc(text, unicode.IsSpace)
			}
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

func firstReaderWord(s string, around bool) string {
	if s == "" {
		return s
	}
	var class int
	end := len(s)
	switchClass := func(r rune) int {
		switch {
		case unicode.IsSpace(r):
			return 0
		case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_':
			return 1
		default:
			return 2
		}
	}
	for i, r := range s {
		if i == 0 {
			class = switchClass(r)
		}
		if r == '\n' || switchClass(r) != class {
			end = i
			break
		}
	}
	if around {
		if class == 0 && end < len(s) && s[end] != '\n' {
			end += len(firstReaderWord(s[end:], false))
		} else if class != 0 {
			end = len(s) - len(strings.TrimLeft(s[end:], " \t"))
		}
	}
	return s[:end]
}

func firstReaderSentence(s string, around bool) string {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	end := len(strings.TrimRightFunc(s, unicode.IsSpace))
	for i, r := range s {
		if r == '\n' && strings.HasPrefix(s[i:], "\n\n") {
			end = i
			break
		}
		if r != '.' && r != '!' && r != '?' {
			continue
		}
		rest := strings.TrimLeft(s[i+1:], ")]\"'’”")
		if rest == "" || len(strings.TrimLeftFunc(rest, unicode.IsSpace)) != len(rest) {
			end = len(s) - len(rest)
			break
		}
	}
	if around {
		end = len(s) - len(strings.TrimLeftFunc(s[end:], unicode.IsSpace))
	}
	return s[:end]
}

func (v *conversationView) copyBlocks(from, to ReaderStop) {
	var out strings.Builder
	var prev item
	for _, row := range blockRange(v.reader.visible.Peek(), from, to) {
		if !row.Key.selectable() {
			continue
		}
		source := v.rowSource(row)
		if source == "" {
			continue
		}
		if out.Len() != 0 {
			// Consecutive Markdown blocks from one part retain the original
			// separator. Independent transcript stops have no shared source.
			if prev.Key.Kind == ReaderText && row.Key.Kind == ReaderText &&
				prev.Key.Entry == row.Key.Entry && prev.Key.Block == row.Key.Block {
				out.WriteString(row.Block.Text[prev.Start+len(prev.Source) : row.Start])
			} else {
				out.WriteByte('\n')
			}
		}
		out.WriteString(source)
		prev = row
	}
	if out.Len() != 0 {
		v.a.ctx.WriteClipboard(out.String())
	}
}

func (v *conversationView) builtin(r Run) bool {
	if v.reader == nil {
		return false
	}
	key, count := sequence(r), int(max(1, r.Count))
	stop := v.reader.Cursor().Stop
	switch key {
	case "<Esc>":
		v.leaveVisual()
		return true
	case "v", "V":
		if stop.selectable() && !v.selection.Peek().selectable() {
			v.selection.Set(stop)
			v.reader.position.cursor.Set(stop)
			v.a.SetScope(StageRegion, keys.Conversation, keys.Visual)
		}
		return true
	case "<C-d>", "<C-u>", "j", "<Down>", "}", "k", "<Up>", "{":
		if key == "<C-d>" || key == "<C-u>" {
			count *= 10
		}
		if key == "k" || key == "<Up>" || key == "{" || key == "<C-u>" {
			count = -count
		}
		v.moveTo(count, ReaderAllStops, r.Target.Stop)
	case "gg":
		if stops := v.reader.Stops(); len(stops) > 0 {
			v.reader.Select(stops[0])
		}
	case "G":
		v.reader.ScrollToEnd()
	case "H", "M", "L":
		v.viewportStop(key)
	case "zz":
		v.reveal(stop, style.Center)
	case "zt":
		v.reveal(stop, style.Start)
	case "zb":
		if at := v.reader.index(stop); at >= 0 {
			v.reader.list.ScrollTo(at, style.End)
		}
	case "<C-f>", "<C-b>", "<C-e>", "<C-y>":
		v.scrollReader(key, count)
	case "/", "?":
		v.promptSearch("Search conversation", func(q string) {
			v.search, v.searchBack = q, key == "?"
			v.jumpFind(q, v.searchBack, 1)
		})
	case "n", "N":
		v.jumpFind(v.search, v.searchBack != (key == "N"), count)
	default:
		return false
	}
	if v.selection.Peek().selectable() {
		// Follow can keep the viewport at the end, but newly arrived rows
		// must not move a Visual endpoint after a key chose it.
		v.reader.position.cursor.Set(v.reader.Cursor().Stop)
	}
	return true
}

func (v *conversationView) viewportStop(key string) {
	first, last := v.reader.list.Visible()
	rows := v.reader.visible.Peek()
	var stops []ReaderStop
	for i := max(0, first); i < min(last, len(rows)); i++ {
		if s := rows[i].Key; s.selectable() {
			stops = append(stops, s)
		}
	}
	if len(stops) == 0 {
		return
	}
	i := 0
	if key == "M" {
		i = len(stops) / 2
	} else if key == "L" {
		i = len(stops) - 1
	}
	v.reader.Select(stops[i])
}

func (v *conversationView) scrollReader(key string, count int) {
	step := v.reader.list.LayoutBounds().H
	if key == "<C-e>" || key == "<C-y>" {
		step = Type("prose").Line
	}
	if key == "<C-b>" || key == "<C-y>" {
		step = -step
	}
	v.reader.list.ScrollBy(step * float32(count))
}

func (v *conversationView) promptSearch(title string, submit func(string)) {
	a, q := v.a, ui.NewSignal("")
	a.Float(Float{Ctx: keys.Picker, Title: title, Keep: a.Target(StageRegion), Body: func() {
		field := ui.TextInput(q).Placeholder(title)
		a.FocusInput(FloatRegion, field.Element)
	}, Run: map[keys.CommandID]Handler{"picker.keys": func(a *App, r Run) {
		switch sequence(r) {
		case "<CR>":
			a.CloseFloat()
			if q.Peek() != "" {
				submit(q.Peek())
			}
		case "<Esc>", "<C-c>":
			a.CloseFloat()
		}
	}}})
}

func (v *conversationView) jumpFind(query string, backward bool, count int) {
	before := v.a.here()
	v.find(query, backward, count)
	v.a.left(before)
}

func (v *conversationView) find(query string, backward bool, count int) {
	if query == "" {
		return
	}
	var hits []int
	for i, row := range v.reader.visible.Peek() {
		if row.Key.selectable() && v.matchesSearch(row, query) {
			hits = append(hits, i)
		}
	}
	if len(hits) == 0 {
		v.a.Say("pattern not found: " + query)
		return
	}
	current := v.reader.index(v.reader.Cursor().Stop)
	at := 0
	if backward {
		at = len(hits) - 1
		for i := len(hits) - 1; i >= 0; i-- {
			if hits[i] < current {
				at = i
				break
			}
		}
		at = ((at-(count-1))%len(hits) + len(hits)) % len(hits)
	} else {
		for i, hit := range hits {
			if hit > current {
				at = i
				break
			}
		}
		at = (at + count - 1) % len(hits)
	}
	v.reader.Select(v.reader.visible.Peek()[hits[at]].Key)
}

func (v *conversationView) matchesSearch(row item, query string) bool {
	source := v.rowSource(row)
	if strings.Contains(source, query) {
		return true
	}
	if row.Key.Kind == ReaderText {
		doc := markdownDocument(source)
		for i := range doc.Children(0) {
			if strings.Contains(readerBlockText(doc, i), query) {
				return true
			}
		}
	}
	return false
}

func taskString(t client.TaskID) string { return fmt.Sprint(t) }
