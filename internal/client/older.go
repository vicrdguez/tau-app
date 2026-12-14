package client

import "slices"

const (
	recentPageSize = 6
	recentBudget   = 50
)

// The cursor belongs to max. oldest lets us resume just below a rejected
// cursor without fetching the same pages again. before is independent of
// both: it anchors the original compact replacement across stream attempts.
type olderWalk struct {
	max, oldest EntryID
	cursor      string
	before      EntryID // newest omitted entry in the original compact replacement
	left        int     // remaining automatic entry budget, zero once stopped
	fallback    bool    // history unavailable; awaiting an ordinary first window
}

// LatestKnownEntry is the latest committed ID known for display, even if
// a compact open reported it in before and history has not arrived yet.
// It does not mean that entry is held and must not be used to resume a stream.
func (c Conv) LatestKnownEntry() EntryID {
	return max(c.newest(), c.older.before)
}

func (c Conv) waitingForGapAnchor() bool {
	return c.Gap.Pending && c.Gap.After == 0 && c.older.before != 0
}

type olderPage struct {
	historyRead
	max, oldest EntryID
}

func decodeOlderPage(r request, h historyRead) readResult {
	var oldest EntryID
	for _, e := range h.Entries {
		if oldest == 0 || e.ID < oldest {
			oldest = e.ID
		}
	}
	if r.limit != 0 && len(h.Entries) > r.limit || r.recentFirst && oldest == 0 ||
		(h.Next != "" && (oldest <= 1 || h.Next == r.cursor)) ||
		(oldest != 0 && r.olderOldest != 0 && oldest >= r.olderOldest) {
		return readResult{message: "The server did not advance the history page."}
	}
	return readResult{value: olderPage{h, r.max, oldest}}
}

func (m *Model) shown(ref ConvRef) bool {
	return slices.ContainsFunc(m.streams, func(s streamState) bool {
		return s.key.kind == openStream && s.ref() == ref
	})
}

func (m *Model) fillRecent(c Conv, at Stamp, fx *[]effect) {
	if !c.StreamLive || c.older.left == 0 || c.OlderDone || m.Authorization.Code != "" {
		return
	}
	// Always acquire the first page, even if a newer prompt just streamed in.
	// Then a held prompt ends the crawl, including one received during a page.
	if c.older.oldest != 0 && slices.ContainsFunc(c.Entries, func(e Entry) bool {
		return e.ID >= c.older.oldest && e.Kind == Input
	}) {
		m.updateConv(c.Ref, func(c *Conv) { c.older.left = 0 })
		m.cancelOlder(c.Ref, true, fx)
		return
	}
	if !c.OlderPending {
		m.queueOlder(c, at, min(recentPageSize, c.older.left))
	}
}

func (m *Model) older(ref ConvRef, at Stamp) {
	c, ok := m.conv(ref)
	if !ok || c.OlderDone || c.OlderPending {
		return
	}
	if c.older.max == 0 {
		if len(c.Entries) == 0 {
			return
		}
		c.older.max = c.Entries[0].ID - 1
		if c.older.max == 0 {
			m.updateConv(ref, func(c *Conv) { c.OlderDone = true })
			return
		}
	}
	c.older.left = 0
	m.queueOlder(c, at, 0)
}

func (m *Model) queueOlder(c Conv, at Stamp, limit int) {
	c.OlderPending = true
	m.updateConv(c.Ref, func(dst *Conv) { *dst = c })
	m.reads = withRow(m.reads, -1, readTask{key: readKey{kind: olderCall, conv: c.Ref}, due: at, limit: limit})
}

func (m *Model) cancelOlder(ref ConvRef, autoOnly bool, fx *[]effect) {
	key := readKey{kind: olderCall, conv: ref}
	i := indexBy(m.reads, key, func(r readTask) readKey { return r.key })
	if i < 0 || (autoOnly && m.reads[i].limit == 0) {
		return
	}
	if id := m.reads[i].id; id != 0 {
		*fx = append(*fx, effect{cancel: id})
	}
	m.reads = without(m.reads, i)
	m.updateConv(ref, func(c *Conv) { c.OlderPending = false })
}

func (m *Model) olderResult(task readTask, v readResult, at Stamp, fx *[]effect) {
	ref := task.key.conv
	if page, ok := v.value.(olderPage); ok {
		m.updateConv(ref, func(c *Conv) {
			c.merge(page.Entries, page.Blocks)
			if c.waitingForGapAnchor() {
				var held EntryID
				for _, e := range page.Entries {
					held = max(held, e.ID)
				}
				if held != 0 {
					before := c.Gap.Before
					c.Gap = Gap{}
					m.queueGap(c, held, before, at)
				}
			}
			c.OlderPending, c.OlderDone, c.OlderError = false, page.Next == "", ""
			c.older.max, c.older.oldest, c.older.cursor = page.max, page.oldest, page.Next
			if task.limit != 0 {
				c.older.left -= len(page.Entries)
			}
			m.labelFromConv(*c)
		})
		c, _ := m.conv(ref)
		m.fillRecent(c, at, fx)
		return
	}
	m.updateConv(ref, func(c *Conv) {
		c.OlderPending, c.older.left = false, 0
		c.OlderError = v.message
		if v.refusal.Message != "" {
			c.OlderError = v.refusal.Message
		}
		if c.OlderError == "" {
			c.OlderError = "Could not load history."
		}
	})
	if v.refusal.Code == "unknown_call" && m.Authorization.Code == "" {
		m.recoverMissingHistory(ref, at, fx)
	}
}

func (m *Model) recoverMissingHistory(ref ConvRef, at Stamp, fx *[]effect) {
	c, _ := m.conv(ref)
	if c.older.before == 0 || c.older.oldest != 0 || c.older.fallback || c.StreamRefusal.Code != "" {
		return
	}
	m.session.compactOpen = false
	m.updateConv(ref, func(c *Conv) { c.older.fallback = true })
	for i, s := range m.streams {
		if s.key.kind != openStream || s.ref() != ref {
			continue
		}
		if s.id != 0 {
			*fx = append(*fx, effect{cancel: s.id})
		}
		s.id, s.live, s.due = 0, false, at
		m.streams = withRow(m.streams, i, s)
		m.setStreamLive(ref)
		m.noteDownSince(at)
		break // one ordinary replacement is enough for both slots
	}
}
