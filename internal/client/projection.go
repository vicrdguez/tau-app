package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
)

type windowParts uint16

const (
	partName windowParts = 1 << iota
	partEntries
	partBefore
	partRun
	partTail
	partTools
	partQueue
	partAgent
	allParts = partName | partEntries | partBefore | partRun | partTail | partTools | partQueue | partAgent
)

type streamFrame struct {
	eventTag
	first         bool
	activity      activityFrame
	inbox         []Decision
	inboxProjects []ProjectID
	window        openRead
	parts         windowParts
}

// Only the wire worker ever sees the document. Project changed paths before
// posting, so streaming text does not marshal or decode the retained window.
func projectFrame(r request, u wireUpdate) (streamFrame, error) {
	f := streamFrame{first: u.first}
	if r.stream.kind == activityStream {
		var err error
		f.activity, err = decodeActivity(u.root)
		return f, err
	}
	if r.stream.kind == inboxStream || u.first || affectsRoot(u) {
		var raw json.RawMessage
		if _, err := u.decode(&raw); err != nil {
			return f, err
		}
		var err error
		if r.stream.kind == inboxStream {
			f.inbox, err = decodeInbox(raw)
			for _, id := range slices.Sorted(maps.Keys(obj(u.root))) {
				f.inboxProjects = append(f.inboxProjects, ProjectID(id))
			}
		} else {
			f.window, err = decodeOpenWindow(r.stream.project, raw, r.compact)
			f.parts = allParts
			if err == nil && r.stream.kind == openStream && f.window.Conv.Ref.ID != r.stream.conv {
				return f, errors.New("open window belongs to another conversation")
			}
		}
		return f, err
	}

	p := &frameProjection{update: u}
	c := &f.window.Conv
	f.parts = 0
	if u.affects("conversation") {
		id := ConversationID(unsigned(obj(p.read("conversation"))["id"]))
		if id == 0 || (r.stream.kind == openStream && id != r.stream.conv) {
			return f, errors.New("invalid conversation ID in stream update")
		}
		// The reducer verifies this is still the same timeline conversation.
		c.Ref = ConvRef{r.stream.project, id}
	}
	if u.affects("name") {
		f.parts |= partName
		c.Name = str(p.read("name"))
	}
	if u.affects("entries") {
		f.parts |= partEntries
		entries := array(p.read("entries"))
		if entries == nil {
			return f, errors.New("invalid entries window")
		}
		h, err := readEntries(r.stream.project, entries, r.compact, false)
		if err != nil {
			return f, err
		}
		c.Entries, c.Blocks = h.Entries, h.Blocks
	}
	if f.parts&partEntries != 0 || u.affects("before") {
		f.parts |= partBefore
		f.window.Before = EntryID(unsigned(p.read("before")))
		if r.compact && len(c.Entries) != 0 && f.window.Before >= c.Entries[0].ID {
			return f, errors.New("invalid compact window boundary")
		}
	}
	// Build just the invalidated piece of docs for the shared domain decoder.
	live := object{}
	docs := object{"pi.live": map[string]any(live)}
	if u.affects("docs", "pi.live", "run") || u.affects("docs", "pi.live", "runFailure") {
		f.parts |= partRun
		live["run"] = p.read("docs", "pi.live", "run")
		live["runFailure"] = p.read("docs", "pi.live", "runFailure")
	}
	if u.affects("docs", "pi.live", "generation") {
		f.parts |= partTail
		live["generation"] = p.read("docs", "pi.live", "generation")
	}
	if u.affects("docs", "pi.live", "tools") {
		f.parts |= partTools
		live["tools"] = p.read("docs", "pi.live", "tools")
	}
	if u.affects("docs", "pi.inbox") {
		f.parts |= partQueue
		docs["pi.inbox"] = p.read("docs", "pi.inbox")
	}
	if u.affects("docs", "pi.agent") {
		f.parts |= partAgent
		docs["pi.agent"] = p.read("docs", "pi.agent")
	}
	readDocs(docs, c)
	return f, p.err
}

func affectsRoot(u wireUpdate) bool {
	return slices.ContainsFunc(u.paths, func(p wirePath) bool { return len(p) == 0 })
}

type frameProjection struct {
	update wireUpdate
	err    error
}

func (p *frameProjection) read(path ...any) any {
	if p.err != nil {
		return nil
	}
	var raw json.RawMessage
	ok, err := p.update.decode(&raw, path...)
	p.err = err
	if !ok || err != nil {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value any
	p.err = d.Decode(&value)
	return value
}

func (c *Conv) project(f streamFrame) {
	p := f.window.Conv
	if f.parts&partName != 0 {
		c.Name = p.Name
	}
	if f.parts&partEntries != 0 {
		c.merge(p.Entries, p.Blocks)
	}
	if f.parts&partRun != 0 {
		c.Live.State, c.Live.Task, c.Live.First = p.Live.State, p.Live.Task, p.Live.First
		c.Live.Turns, c.Live.Reason, c.Live.Detail = p.Live.Turns, p.Live.Reason, p.Live.Detail
		c.awaitingFirstReply = p.awaitingFirstReply
	}
	if f.parts&partTail != 0 {
		c.Tail = p.Tail
		c.Live.Writing, c.Live.Generation, c.Live.TailAt = p.Live.Writing, p.Live.Generation, p.Live.TailAt
	}
	if f.parts&partTools != 0 {
		c.Tools = p.Tools
	}
	if f.parts&partQueue != 0 {
		c.Queue = p.Queue
	}
	if f.parts&partAgent != 0 {
		c.Agent, c.Settings = p.Agent, p.Settings
	}
}

func (c Conv) newest() EntryID {
	if n := len(c.Entries); n != 0 {
		return c.Entries[n-1].ID
	}
	return 0
}

// A trim only changes the wire window. In the held union, committed full
// entries and their blocks win over deferred positions in either arrival order.
func (c *Conv) merge(entries []Entry, blocks []Block) {
	var changed map[EntryID]Entry
	for _, e := range entries {
		if i, found := slices.BinarySearchFunc(c.Entries, e.ID, compareEntryID); found &&
			(c.Entries[i].Kind != Deferred || e.Kind == Deferred) {
			continue
		}
		if prev, ok := changed[e.ID]; ok && prev.Kind != Deferred {
			continue
		}
		if changed == nil {
			changed = make(map[EntryID]Entry)
		}
		changed[e.ID] = e
	}
	if len(changed) == 0 {
		return
	}
	es := make([]Entry, 0, len(c.Entries)+len(changed))
	for _, e := range c.Entries {
		if _, replaces := changed[e.ID]; !replaces {
			es = append(es, e)
		}
	}
	for _, e := range changed {
		es = append(es, e)
	}
	sortEntries(es)
	// Previously held deferred entries have no blocks to remove.
	bs := slices.Clone(c.Blocks)
	for _, b := range blocks {
		if e, ok := changed[b.Entry]; ok && e.Kind != Deferred {
			bs = append(bs, b)
		}
	}
	slices.SortStableFunc(bs, compareBlock)
	c.Entries, c.Blocks = es, bs
}

func firstInput(entries []Entry, blocks []Block) labelResult {
	for _, e := range entries {
		if e.Kind == Deferred {
			return labelResult{blocked: true}
		}
		if e.Kind != Input {
			continue
		}
		for _, b := range blocks {
			if b.Entry == e.ID && b.Kind == TextBlock {
				line, _, _ := strings.Cut(b.Text, "\n")
				return labelResult{text: strings.TrimSuffix(line, "\r"), found: true}
			}
		}
		return labelResult{found: true}
	}
	return labelResult{}
}
