package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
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
			v.retryWrite(r.Target.Write)
		}),
		"composer.focus":    wrap(func(v *conversationView, _ Run) { v.compose() }),
		"composer.send":     wrap(func(v *conversationView, _ Run) { v.sendInput(v.drawnMode) }),
		"composer.followup": wrap(func(v *conversationView, _ Run) { v.sendInput(client.FollowUp) }),
		"float.close": wrap(func(v *conversationView, _ Run) {
			if v.historyActive() {
				v.closeAssistantHistory(0)
			} else {
				v.leaveVisual()
				v.focusReader()
			}
		}),
		"assistant.history":      wrap(func(v *conversationView, _ Run) { v.openAssistantHistory() }),
		"assistant.history_move": wrap(func(v *conversationView, r Run) { v.moveAssistantHistory(r) }),
		"assistant.history_jump": wrap(func(v *conversationView, _ Run) {
			if v.history != nil {
				v.closeAssistantHistory(v.history.chosen.Peek())
			}
		}),
		"conv.stop":      wrap(func(v *conversationView, r Run) { v.runControl("conv.stop", r.Target) }),
		"conv.continue":  wrap(func(v *conversationView, r Run) { v.runControl("conv.continue", r.Target) }),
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
				if p.Stop.Kind != ReaderDeferred {
					v.reader.Activate(p)
				}
			}
		}),
		"message.next": wrap(func(v *conversationView, r Run) {
			v.reader.Move(pinnedCount(r), ReaderMessages, r.Target.Stop)
		}),
		"toolcall.next": wrap(func(v *conversationView, r Run) {
			v.reader.Move(pinnedCount(r), ReaderTools, r.Target.Stop)
		}),
		"yank": wrap(func(v *conversationView, r Run) { v.yankBlocks(r) }),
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
			if dest := v.reader.FirstLink(r.Target.Stop); dest != "" {
				v.confirmLink(r.Target.Stop, dest)
			} else {
				v.a.Say("no openable link in this block")
			}
		}),
	}
}

func (s *conversationSlot) why(a *App, r Run) string {
	v := s.view(a, r.Route)
	if r.Command == "assistant.history" {
		switch {
		case !s.assistant:
			// Q is a no-op in project readers. The command catalogue still
			// explains why the action is unavailable here.
			if len(r.Keys) == 0 {
				return "only in Tau Assistant"
			}
			return ""
		case v == nil || v.reader == nil:
			return "no messages to read yet"
		case v.stage.scope.Get() != (keyScope{keys.Conversation, keys.Normal}) || v.composing.Get():
			return "only in the Normal reader"
		}
	}
	if v == nil {
		if r.Command == "conv.stop" || r.Command == "conv.continue" || r.Command == "conv.model" || r.Command == "conv.thinking" {
			return "conversation is not open"
		}
		return ""
	}
	if v.historyActive() {
		switch r.Command {
		case "peek", "yank", "yank.clipboard", "goto.linked", "decision.next", "hint.pane":
			return "close History to read the conversation"
		case "assistant.history_jump":
			if v.history == nil || v.history.chosen.Get() == 0 {
				return "no message selected"
			}
		}
	}
	if s.assistant {
		switch r.Command {
		case "conv.thinking", "toggle.details", "decision.next", "goto.linked":
			return "not available in Tau Assistant"
		case "composer.send", "composer.followup":
			if v.slot.opts.Drafts.loadErr != nil {
				return "could not read composer drafts"
			}
			return v.assistantSendWhy()
		}
		if v.reader == nil {
			switch r.Command {
			case "toggle.follow", "list.open", "fold.toggle", "message.next", "toolcall.next", "link.external", "yank":
				return "no messages to read yet"
			case "peek", "yank.clipboard":
				if !v.composing.Get() {
					return "no messages to read yet"
				}
			}
		}
	}
	switch r.Command {
	case "conv.stop", "conv.continue":
		if r.Target.Conv != v.ref {
			return "the run has changed"
		}
		return v.whyRun(r.Command, r.Target.Task)
	case "conv.model", "conv.thinking":
		if !s.assistant {
			return v.modelWhy()
		}
	case "goto.linked":
		if r.Target.Stop.selectable() && !v.reader.HasStop(r.Target.Stop) {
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
		if r.Target.Conv != v.ref || !v.reader.HasStop(r.Target.Stop) {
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
	if v.slot.assistant && !f.writeReady {
		return "shared chat is read-only"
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
	} else {
		if f.run.State != client.Failed && f.run.State != client.Stopped {
			return "no failed or stopped run"
		}
		if v.slot.assistant && !f.inputReady {
			return "Continue needs a ready shared model"
		}
	}
	return ""
}

func (v *conversationView) runControl(cmd keys.CommandID, t Target) {
	if v.slot.view(v.a, v.stage.route) != v || t.Conv != v.ref {
		return
	}
	if why := v.whyRun(cmd, t.Task); why != "" {
		v.a.Say(why)
		return
	}
	if cmd == "conv.stop" {
		if v.sendWrite(client.Stop{Conv: v.ref, Task: t.Task}) {
			v.stopped.Set(t.Task)
		}
	} else {
		v.sendWrite(client.Continue{Conv: v.ref})
	}
}

func (v *conversationView) retryWrite(id client.WriteID) {
	if v.slot.assistant && (v.slot.view(v.a, v.stage.route) != v || !slices.ContainsFunc(v.a.Model.Peek().Outbox, func(p client.Pending) bool {
		return p.Conv == v.ref && p.ID == id && p.CanRetry
	})) {
		return
	}
	if err := v.slot.opts.Client.Retry(id); err != nil {
		v.a.Say(err.Error())
	}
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

func (v *conversationView) openDetail(t Target) bool {
	if v.slot.assistant || t.Stop.selectable() {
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
	decision, related := v.reader.Related(t.Stop)
	if decision != (client.DecisionRef{}) {
		return v.a.Show(Route{Kind: RouteDecision, Decision: decision})
	}
	if related != (client.ConvRef{}) && related != v.ref {
		return v.a.Show(Route{Kind: RouteConversation, Conversation: related})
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
	if v.reader != nil && v.reader.EndVisual() {
		v.a.SetScope(StageRegion, keys.Conversation, keys.Normal)
	}
}

func (v *conversationView) yankBlocks(r Run) {
	if source, active, incomplete := v.reader.VisualSource(r.Target.Stop); active {
		if incomplete {
			v.a.Say("Not copied: selection contains an entry that isn't loaded")
		} else if source != "" {
			v.a.ctx.WriteClipboard(source)
		}
		v.leaveVisual()
		return
	}
	stop := r.Target.Stop
	if stop.Kind == ReaderDeferred {
		v.a.Say("Not copied: entry isn't loaded")
		return
	}
	kind := ReaderBlockSource
	switch sequence(r) {
	case "yy":
		kind = ReaderLineSource
	case "yim":
		kind = ReaderInnerMessage
	case "yam":
		kind = ReaderAroundMessage
	case "yip":
		kind = ReaderInnerParagraph
	case "yap":
		kind = ReaderAroundParagraph
	}
	if source, partial := v.reader.Source(stop, kind); source != "" {
		v.a.ctx.WriteClipboard(source)
		if partial {
			v.a.Say("Copied loaded message text only · some entries aren't loaded")
		}
	}
}

func (v *conversationView) builtin(r Run) bool {
	key := sequence(r)
	if v.historyActive() {
		if key == "<Up>" || key == "<Down>" {
			v.moveAssistantHistory(r)
			return true
		}
		return false
	}
	if v.reader == nil {
		return false
	}
	count := int(max(1, r.Count))
	switch key {
	case "<Esc>":
		v.leaveVisual()
		return true
	case "v", "V":
		if v.reader.BeginVisual() {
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
		v.reader.Move(count, ReaderAllStops, r.Target.Stop)
	case "gg":
		v.reader.MoveToTop()
	case "G":
		v.reader.ScrollToEnd()
	case "H":
		v.reader.SelectInViewport(style.Start)
	case "M":
		v.reader.SelectInViewport(style.Center)
	case "L":
		v.reader.SelectInViewport(style.End)
	case "zz":
		v.reader.AlignCursor(style.Center)
	case "zt":
		v.reader.AlignCursor(style.Start)
	case "zb":
		v.reader.AlignCursor(style.End)
	case "<C-f>":
		v.reader.ScrollPages(count)
	case "<C-b>":
		v.reader.ScrollPages(-count)
	case "<C-e>":
		v.reader.ScrollLines(count)
	case "<C-y>":
		v.reader.ScrollLines(-count)
	case "/", "?":
		title := "Search conversation"
		if hasDeferredEntries(v.reader.convModel()) {
			title = "Search loaded text"
		}
		v.promptSearch(title, func(q string) {
			v.search, v.searchBack = q, key == "?"
			v.jumpFind(q, v.searchBack, 1)
		})
	case "n", "N":
		v.jumpFind(v.search, v.searchBack != (key == "N"), count)
	default:
		return false
	}
	v.reader.PinVisualEndpoint()
	return true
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
	if query != "" && !v.reader.Find(query, backward, count) {
		if hasDeferredEntries(v.reader.convModel()) {
			v.a.Say("pattern not found in loaded text: " + query)
		} else {
			v.a.Say("pattern not found: " + query)
		}
	}
	v.a.left(before)
}
