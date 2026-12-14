package app

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/conversations"
	"tau/internal/keys"
)

var (
	assistantHistoryIcon = ui.MustParseSVG([]byte(`<svg viewBox="0 0 16 16"><path d="M2 7a6 6 0 1 1 1 5M2 3v4h4m2-3v4l2 1" stroke="currentColor" stroke-width="1.1" fill="none"/></svg>`))
	assistantCloseIcon   = ui.MustParseSVG([]byte(`<svg viewBox="0 0 16 16"><path d="m4 4 8 8m0-8-8 8" stroke="currentColor" stroke-width="1.1"/></svg>`))
)

func (s *conversationSlot) assistantHistoryHeader(a *App, route Route) {
	shown := a.Model.Select(func(m *client.Model) bool {
		ref := m.ServerChat.Ref
		return ref.IsServerChat() && ref.ID != 0 && !assistantWelcome(m, ref)
	})
	ui.Show(shown.Get, func() {
		label := func() string {
			if s.historyOpen.Get() {
				return "Close history"
			}
			return "History"
		}
		assistantButton(label, func() bool {
			return a.top.Get() != nil || a.hints.Get() != nil || a.pending.Get() != ""
		}, func() {
			if v := s.view(a, route); v != nil {
				if v.historyActive() {
					v.closeAssistantHistory(0)
				} else {
					v.openAssistantHistory()
				}
			}
		}).Description(func() string {
			if s.historyOpen.Get() {
				return "Escape · Return to the passage you were reading"
			}
			return "Shift-Q in the Normal reader · Show your messages"
		}).Style(style.Align(style.Center), style.Gap(8), style.Height(26), style.Shrink(0)).Children(func() {
			ui.Icon(func() *ui.SVG {
				if s.historyOpen.Get() {
					return assistantCloseIcon
				}
				return assistantHistoryIcon
			}).Style(style.Size(16), style.TextColor(a.paint("fg.alt"))).AccessHidden(true)
			ui.Text(label).Style(Type("ui").Style(), style.TextColor(a.paint("fg.alt")), style.SingleLine(true)).AccessHidden(true)
		})
		a.assistantHeaderDivider()
	})
}

func (v *conversationView) historyActive() bool {
	return v.slot.assistant && v.slot.historyOpen.Get()
}

func (v *conversationView) openAssistantHistory() {
	if !v.slot.assistant || !v.assistantCurrent() || v.reader == nil || v.historyActive() {
		return
	}
	v.leaveVisual()
	v.focusReader()
	v.slot.historyOpen.Set(true)
	v.a.SetScope(StageRegion, keys.AssistantHistory, keys.Normal)
}

func (v *conversationView) closeAssistantHistory(entry client.EntryID) {
	if !v.assistantCurrent() || !v.historyActive() {
		return
	}
	stop := ReaderStop{Kind: ReaderHead, Entry: entry}
	if entry != 0 && (v.reader == nil || !v.reader.HasStop(stop)) {
		v.a.Say("That message is no longer held")
		return
	}
	v.slot.historyOpen.Set(false)
	v.focusReader()
	if entry != 0 {
		v.reader.nav.paused.Set(true)
		v.reader.Restore(stop)
		v.reader.selectRow(stop)
	}
}

// The list is mounted only while History is open. A day header and a prompt
// have different keys: neither paging nor a peer input changes a prompt's key.
type assistantHistoryKey struct {
	entry client.EntryID
	day   time.Time
}

type assistantHistoryRow struct {
	key  assistantHistoryKey
	text string
}

func (r assistantHistoryRow) header() bool { return r.key.entry == 0 }

type assistantHistory struct {
	rows   *ui.Memo[[]assistantHistoryRow]
	chosen *ui.Signal[client.EntryID]
	list   *ui.ListElement[assistantHistoryRow, assistantHistoryKey]
}

func assistantHistoryRows(entries []client.Entry, blocks []client.Block, now time.Time) []assistantHistoryRow {
	dayOf := func(t time.Time) time.Time {
		y, m, d := t.In(now.Location()).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	}
	type prompt struct {
		id  client.EntryID
		day time.Time
	}
	var prompts []prompt
	firstLines := make(map[client.EntryID]string)
	for _, e := range entries {
		if e.Kind == client.Input {
			p := prompt{id: e.ID}
			if e.At.Present {
				p.day = dayOf(time.UnixMilli(e.At.Millis))
			}
			prompts = append(prompts, p)
			firstLines[e.ID] = ""
		}
	}
	for _, b := range blocks {
		if line, input := firstLines[b.Entry]; input && line == "" && b.Kind == client.TextBlock {
			text := strings.TrimSpace(b.Text)
			if i := strings.IndexAny(text, "\r\n"); i >= 0 {
				text = text[:i]
			}
			firstLines[b.Entry] = text
		}
	}
	slices.SortFunc(prompts, func(a, b prompt) int {
		if a.day.IsZero() != b.day.IsZero() {
			if a.day.IsZero() {
				return 1
			}
			return -1
		}
		if day := b.day.Compare(a.day); day != 0 {
			return day
		}
		return cmp.Compare(b.id, a.id)
	})
	var rows []assistantHistoryRow
	for i, p := range prompts {
		if i == 0 || p.day != prompts[i-1].day {
			label := p.day.Format("Mon, Jan 2")
			switch {
			case p.day.IsZero():
				label = "Date unknown"
			case p.day == dayOf(now):
				label = "Today"
			case p.day == dayOf(now.AddDate(0, 0, -1)):
				label = "Yesterday"
			case p.day.Year() != now.Year():
				label = p.day.Format("Mon, Jan 2, 2006")
			}
			rows = append(rows, assistantHistoryRow{assistantHistoryKey{day: p.day}, label})
		}
		label := cmp.Or(conversations.PlainLabel(firstLines[p.id]), "Message without text")
		rows = append(rows, assistantHistoryRow{assistantHistoryKey{entry: p.id}, label})
	}
	return rows
}

func (v *conversationView) mountAssistantHistory(gutter func() float32) {
	a := v.a
	now := v.slot.opts.Now
	if now == nil {
		now = a.ctx.Now
	}
	today := now()
	type records struct {
		entries []client.Entry
		blocks  []client.Block
	}
	source := a.Model.SelectFunc(func(m *client.Model) records {
		c := conversationIn(m.Open, v.ref)
		return records{c.Entries, c.Blocks}
	}, func(a, b records) bool { return slices.Equal(a.entries, b.entries) && slices.Equal(a.blocks, b.blocks) })
	h := &assistantHistory{rows: ui.NewMemoFunc(func() []assistantHistoryRow {
		r := source.Get()
		return assistantHistoryRows(r.entries, r.blocks, today)
	}, slices.Equal), chosen: ui.NewSignal(client.EntryID(0))}
	v.history = h
	ui.OnCleanup(func() { v.history = nil })
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.PaddingTop(44), style.PaddingBottom(22), style.PaddingX(gutter)).Children(func() {
		prose := Type("prose")
		prose.Size, prose.Line, prose.Weight = 34, 42, 300
		ui.Text("Your messages").Role(ui.RoleHeading).Style(prose.Style(), style.TextColor(a.paint("fg.default")), style.PaddingX(10)).Unselectable()
		prose.Size, prose.Line = 17, 24
		ui.Text("Jump to a message in this chat.").Style(prose.Style(), style.TextColor(a.paint("fg.alt")), style.PaddingX(10)).Unselectable()
		// The list virtualizes grouping and paint; only prompt buttons act.
		// In particular a screen reader must not get a second, selectable row.
		h.list = ui.List(h.rows, func(r assistantHistoryRow) assistantHistoryKey { return r.key }, func(r assistantHistoryRow, _ ui.ListRow) {
			v.assistantHistoryRow(r, h.chosen)
		}).EstimatedRowHeight(36)
		h.list.Label("Your messages by day").TabStop(false).Style(style.Grow(1), style.MinHeight(0), style.MarginTop(8))
		v.assistantHistoryFoot(h)
	})
	ui.WatchFunc(h.rows.Get, func(rows, _ []assistantHistoryRow) {
		key := h.chosen.Peek()
		if key != 0 && slices.ContainsFunc(rows, func(r assistantHistoryRow) bool { return r.key.entry == key }) {
			return
		}
		var first client.EntryID
		if i := slices.IndexFunc(rows, func(r assistantHistoryRow) bool { return !r.header() }); i >= 0 {
			first = rows[i].key.entry
		}
		h.chosen.Set(first)
	}, slices.Equal)
}

func (v *conversationView) assistantHistoryRow(r assistantHistoryRow, chosen *ui.Signal[client.EntryID]) {
	a := v.a
	if r.header() {
		ui.Row().Style(style.Height(49), style.Align(style.End), style.Padding(0, 10, 9)).Children(func() {
			a.text(r.text, "ui.small", "fg.muted").Role(ui.RoleHeading).Style(style.FontSize(14)).Unselectable()
		})
		return
	}
	selected := func() bool { return chosen.Get() == r.key.entry }
	assistantButton(r.text, func() bool { return false }, func() { v.closeAssistantHistory(r.key.entry) }).Description(func() string {
		if selected() {
			return "Current selection"
		}
		return ""
	}).Style(
		style.Height(36), style.Align(style.Center), style.Justify(style.Start), style.PaddingX(8), style.BorderWidth(0, 0, 0, 2),
		style.Background(func() style.Color {
			if selected() {
				return a.Color("surface.cursor.read")
			}
			return a.Color("surface.read")
		}), style.BorderColor(func() style.Color {
			if selected() && a.CursorActive(StageRegion) {
				return a.Color("state.ok")
			}
			return style.Color{}
		})).Children(func() {
		prose := Type("prose")
		prose.Size, prose.Line, prose.Weight = 18, 24, 300
		ui.Text(r.text).Style(prose.Style(), style.TextColor(a.paint("fg.default")), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).AccessHidden(true)
	})
}

func (v *conversationView) assistantHistoryFoot(h *assistantHistory) {
	a := v.a
	type status struct {
		line, action  string
		gap, deferred bool
	}
	page := a.Model.Select(func(m *client.Model) status {
		c := conversationIn(m.Open, v.ref)
		p := status{gap: c.Gap.Pending, deferred: hasDeferredEntries(c)}
		switch {
		case c.OlderPending || c.OlderError != "":
			p.line = conversationHistory(c)
		case !p.deferred && len(h.rows.Get()) == 0 && c.ReceivedAt.Present && c.StreamRefusal.Code == "":
			if c.OlderDone && !p.gap {
				p.line = "No user messages yet"
			} else {
				p.line = "No user messages in the loaded history"
			}
		}
		if canRequestOlder(m, c) {
			if c.OlderError != "" {
				p.action = "Retry history"
			} else if c.LatestKnownEntry() != 0 {
				p.action = "Earlier messages"
			}
		}
		return p
	})
	ui.Show(func() bool { return page.Get().gap }, func() {
		a.text("Fetching entries missed while away…", "ui.small", "fg.muted").Role(ui.RoleStatus).Style(style.PaddingX(10)).Unselectable()
	})
	ui.Show(func() bool { return page.Get().deferred }, func() {
		a.text("Only loaded messages are shown. Use Load (Enter) in the chat.", "ui.small", "fg.alt").
			Role(ui.RoleStatus).Style(style.Padding(8, 10, 0), style.Shrink(0)).Unselectable()
	})
	ui.Show(func() bool { return page.Get().line != "" || page.Get().action != "" }, func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Padding(8, 10, 0), style.Shrink(0)).Children(func() {
			ui.Show(func() bool { return page.Get().line != "" }, func() {
				ui.Text(func() string { return page.Get().line }).Role(ui.RoleStatus).Unselectable().
					Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")), style.MinWidth(0), style.Shrink(1))
			})
			ui.DynamicOn(func() string { return page.Get().action }, func(action string) {
				if action != "" {
					assistantButton(action, func() bool { return page.Get().action != action }, func() {
						if v.assistantCurrent() && v.history == h {
							v.slot.opts.Client.Older(v.ref)
						}
					}).Style(style.Shrink(0), style.Padding(5, 0)).Children(func() {
						a.text(action, "ui", "fg.alt").AccessHidden(true)
					})
				}
			})
		})
	})
}

func (v *conversationView) moveAssistantHistory(r Run) {
	h := v.history
	if h == nil {
		return
	}
	rows := h.rows.Peek()
	key := h.chosen.Peek()
	at := slices.IndexFunc(rows, func(row assistantHistoryRow) bool { return !row.header() && row.key.entry == key })
	step, n := 1, int(max(1, r.Count))
	if key := sequence(r); key == "k" || key == "<Up>" {
		step = -1
	}
	for i := at + step; i >= 0 && i < len(rows); i += step {
		if !rows[i].header() {
			at = i
			n--
			if n == 0 {
				break
			}
		}
	}
	if at >= 0 && at < len(rows) && !rows[at].header() {
		h.chosen.Set(rows[at].key.entry)
		h.list.ScrollTo(at, 0)
		v.stage.host.Focus(ui.FocusOptions{PreventScroll: true})
	}
}
