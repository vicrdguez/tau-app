package client

import (
	"cmp"
	"errors"
	"slices"
	"strings"
)

// LoadEntry requests the full body for a deferred entry in a displayed
// conversation. Use the viewed ref, not Entry.Conv (which names the origin).
// The entry itself reports progress and retryable failures.
func (c *Client) LoadEntry(ref ConvRef, id EntryID) {
	c.dispatch(command{kind: loadEntry, conv: ref, entry: id})
}

type entryLoadMode uint8

const (
	explicitEntryLoad entryLoadMode = iota
	missingReplyLoad
	streamedReplyLoad
)

func decodeEntryLoad(r request, data []byte) (historyRead, error) {
	page, err := decodeObject(data)
	if err != nil {
		return historyRead{}, err
	}
	// Ordinary history tolerates skipped malformed rows. An exact lookup
	// must check the raw cardinality before projecting the record.
	items := array(page["items"])
	if next, present := page["next"]; len(items) != 1 || present && next != "" {
		return historyRead{}, errors.New("expected exactly one history record")
	}
	if model, present := obj(items[0])["model"]; present {
		messages := array(model)
		if messages == nil || slices.ContainsFunc(messages, func(m any) bool { return obj(m) == nil }) {
			return historyRead{}, errors.New("invalid history record model")
		}
	}
	h, err := readEntries(r.key.conv.Project, items, false, false)
	if err != nil || len(h.Entries) != 1 || h.Entries[0].ID != r.key.entry {
		return historyRead{}, errors.New("unexpected history record")
	}
	return h, nil
}

func (c Conv) deferredIndex(id EntryID) int {
	i, found := slices.BinarySearchFunc(c.Entries, id, compareEntryID)
	if !found || c.Entries[i].Kind != Deferred {
		return -1
	}
	return i
}

func (c *Conv) entryLoadStatus(i int, loading bool, message string) {
	e := c.Entries[i]
	e.Loading, e.LoadError = loading, message
	c.Entries = withRow(c.Entries, i, e)
}

func (m *Model) loadEntry(ref ConvRef, id EntryID, at Stamp, fx *[]effect) {
	if !m.session.ready || m.Link.State == Offline || m.Authorization.Code != "" || !m.shown(ref) {
		return
	}
	c, _ := m.conv(ref)
	if c.deferredIndex(id) < 0 {
		return
	}
	key := readKey{kind: entryLoadCall, conv: ref, entry: id}
	if i := indexBy(m.reads, key, func(r readTask) readKey { return r.key }); i >= 0 {
		r := m.reads[i]
		if r.entryMode != explicitEntryLoad {
			r.entryMode = explicitEntryLoad
			m.reads = withRow(m.reads, i, r)
		}
		return
	}
	// User requests take the connection bandwidth from speculative reads.
	m.cancelEntryLoads(fx, func(r readTask) bool { return r.entryMode == missingReplyLoad })
	m.updateConv(ref, func(c *Conv) { m.queueEntryLoad(c, id, explicitEntryLoad, at) })
}

func (m *Model) queueEntryLoad(c *Conv, id EntryID, mode entryLoadMode, at Stamp) {
	c.entryLoadStatus(c.deferredIndex(id), true, "")
	if mode != explicitEntryLoad {
		c.autoLoadedThrough = id
	}
	// Start ahead of other reads queued in this transaction. Already active
	// history pagination keeps its independent attempt and cursor.
	r := readTask{key: readKey{kind: entryLoadCall, conv: c.Ref, entry: id}, entryMode: mode, due: at}
	m.reads = append([]readTask{r}, m.reads...)
}

func (m *Model) entryLoadResult(r readTask, v readResult, fx *[]effect) {
	m.updateConv(r.key.conv, func(c *Conv) {
		i := c.deferredIndex(r.key.entry)
		if i < 0 {
			return
		}
		if h, ok := v.value.(historyRead); ok && h.Entries[0].Conv == c.Entries[i].Conv {
			c.merge(h.Entries, h.Blocks)
			m.labelFromConv(c, fx)
			return
		}
		message := v.message
		if v.refusal.Message != "" {
			message = v.refusal.Message
		}
		if message == "" {
			message = "Could not load this entry."
		}
		c.entryLoadStatus(i, false, message)
	})
}

func (m *Model) cancelEntryLoad(i int, fx *[]effect) {
	if id := m.reads[i].id; id != 0 {
		discardAttempt(fx, id)
	}
	m.reads = without(m.reads, i)
}

func (m *Model) cancelEntryLoads(fx *[]effect, match func(readTask) bool) {
	for i := len(m.reads) - 1; i >= 0; i-- {
		r := m.reads[i]
		if r.key.kind != entryLoadCall || !match(r) {
			continue
		}
		m.cancelEntryLoad(i, fx)
		m.updateConv(r.key.conv, func(c *Conv) {
			if j := c.deferredIndex(r.key.entry); j >= 0 {
				c.entryLoadStatus(j, false, "")
			}
		})
	}
}

func (m *Model) cancelUpgradedEntryLoads(c *Conv, fx *[]effect) {
	for i := len(m.reads) - 1; i >= 0; i-- {
		r := m.reads[i]
		if r.key.kind == entryLoadCall && r.key.conv == c.Ref && c.deferredIndex(r.key.entry) < 0 {
			m.cancelEntryLoad(i, fx)
		}
	}
}

// Only a Stage window or its automatic recent continuation can nominate
// work. Text deltas, explicit Older and gap repair never nominate a body.
func (m *Model) loadStageReply(prior Conv, c *Conv, f streamFrame, at Stamp, fx *[]effect) {
	if m.Authorization.Code != "" || c.Gap.Pending {
		return
	}
	before := f.window.Before
	want, turnStart := missingReply(*c)
	mode := missingReplyLoad
	// The host appends the assistant before clearing the generation in the
	// same commit (and before any queued inputs it places at that boundary).
	// A prior answer is not evidence that this disappearing text is held.
	if !f.first && prior.Live.Writing && !c.Live.Writing && readableReply(prior.Tail) {
		i, held := slices.BinarySearchFunc(c.Entries, prior.newest(), compareEntryID)
		if held {
			i++
		}
		if i < len(c.Entries) {
			e := c.Entries[i]
			if e.Kind == Deferred && e.ID > before && e.Conv == c.Ref {
				want, mode = e.ID, streamedReplyLoad
			}
		}
	}
	m.prioritizeReply(c, want, turnStart, want > before, mode, at, fx)
}

func (m *Model) loadRecentReply(c *Conv, oldest EntryID, at Stamp, fx *[]effect) {
	if oldest == 0 || c.Gap.Pending || m.Authorization.Code != "" || !slices.ContainsFunc(m.streams, func(s streamState) bool {
		return s.key.kind == openStream && s.key.slot == Stage && s.ref() == c.Ref && s.live
	}) {
		return
	}
	want, turnStart := missingReply(*c)
	m.prioritizeReply(c, want, turnStart, want >= oldest, missingReplyLoad, at, fx)
}

func (m *Model) prioritizeReply(c *Conv, want, turnStart EntryID, eligible bool, mode entryLoadMode, at Stamp, fx *[]effect) {
	// An inline answer may make a speculative read unnecessary. Explicit
	// work and a known live handoff don't depend on the older answer.
	busy := false
	for i := len(m.reads) - 1; i >= 0; i-- {
		r := m.reads[i]
		if r.key.kind != entryLoadCall {
			continue
		}
		if r.key.conv == c.Ref && r.entryMode == missingReplyLoad && (want == 0 || turnStart > r.key.entry || mode == streamedReplyLoad && r.key.entry != want) {
			m.cancelEntryLoad(i, fx)
			if j := c.deferredIndex(r.key.entry); j >= 0 {
				c.entryLoadStatus(j, false, "")
			}
			continue
		}
		busy = busy || mode == missingReplyLoad || r.key.conv == c.Ref && r.key.entry == want
	}
	if eligible && !busy && want > c.autoLoadedThrough && (mode == streamedReplyLoad || c.autoLoadedThrough == 0 || turnStart > c.autoLoadedThrough) {
		m.queueEntryLoad(c, want, mode, at)
	}
}

// Compact slots don't identify a kind. Look only within the current turn.
// The caller decides whether the winning slot came from foreground history.
func missingReply(c Conv) (want, turnStart EntryID) {
	// The run can place one or more deferred prompts before committing any
	// reply. A just-streamed commit is handled separately by loadStageReply.
	if c.awaitingFirstReply || readableReply(c.Tail) {
		return 0, 0
	}
	turnStart = c.Live.First
	for i := len(c.Entries) - 1; i >= 0; i-- {
		e := c.Entries[i]
		if e.ID < turnStart {
			break
		}
		switch {
		case e.Kind == Input || e.RecordKind == "pi.reset":
			return want, e.ID
		case e.Kind == Deferred && want == 0:
			want = e.ID
		case e.Kind == Agent:
			j, _ := slices.BinarySearchFunc(c.Blocks, e.ID, func(b Block, id EntryID) int { return cmp.Compare(b.Entry, id) })
			end := j
			for end < len(c.Blocks) && c.Blocks[end].Entry == e.ID {
				end++
			}
			if readableReply(c.Blocks[j:end]) {
				return 0, 0
			}
		}
	}
	return want, turnStart
}

func readableReply(blocks []Block) bool {
	return slices.ContainsFunc(blocks, func(b Block) bool {
		return b.Kind == TextBlock && strings.TrimSpace(b.Text) != "" || b.Kind == ImageBlock && b.ImageBytes != ""
	})
}
