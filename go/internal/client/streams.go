package client

type streamKind uint8

const (
	inboxStream streamKind = iota
	timelineStream
	openStream
)

type streamKey struct {
	kind    streamKind
	slot    Slot
	project ProjectID
	conv    ConversationID // set only for open; timeline learns the log ID from its frame
}

type streamState struct {
	key                  streamKey
	log                  ConversationID
	id                   uint64
	due, activity        Stamp
	live, recover        bool
	failures, failedEnds uint8
}

func (s streamState) ref() ConvRef {
	if s.key.kind == openStream {
		return ConvRef{s.key.project, s.key.conv}
	}
	return ConvRef{s.key.project, s.log}
}

type streamHeartbeat struct{ eventTag }
type streamEnd struct {
	eventTag
	reason  string
	refusal Refusal
	message string
}

func (m *Model) show(slot Slot, ref ConvRef, at Stamp, fx *[]effect) {
	for i, s := range m.streams {
		if s.key.kind != openStream || s.key.slot != slot {
			continue
		}
		if ref == s.ref() {
			return
		}
		m.dropStream(i, at, fx)
		break
	}
	if !validConv(ref) {
		return
	}
	if i := m.projectIndex(ref.Project); i >= 0 && m.Projects[i].Timeline.Ref == ref {
		return
	}
	m.streams = withRow(m.streams, -1, streamState{
		key: streamKey{kind: openStream, slot: slot, project: ref.Project, conv: ref.ID}, due: at,
	})
}

func (m *Model) syncTimelines(at Stamp, fx *[]effect) {
	for i := len(m.streams) - 1; i >= 0; i-- {
		s := m.streams[i]
		if s.key.kind == timelineStream && m.projectIndex(s.key.project) < 0 {
			m.dropStream(i, at, fx)
		}
	}
	for _, p := range m.Projects {
		k := streamKey{kind: timelineStream, project: p.ID}
		if indexBy(m.streams, k, func(s streamState) streamKey { return s.key }) < 0 {
			m.streams = withRow(m.streams, -1, streamState{key: k, log: p.Timeline.Ref.ID, due: at})
		}
	}
}

func (m *Model) dropStream(i int, at Stamp, fx *[]effect) {
	s := m.streams[i]
	m.streams = without(m.streams, i)
	if s.id != 0 {
		*fx = append(*fx, effect{cancel: s.id})
	}
	if s.live {
		m.setStreamLive(s.ref())
		m.noteDownSince(at)
	}
}

// InboxLive reports whether the current inbox stream has delivered a frame
// and is still running. Inbox and InboxAt retain the last snapshot on cuts.
func (m *Model) InboxLive() bool {
	for _, s := range m.streams {
		if s.key.kind == inboxStream {
			return s.live
		}
	}
	return false
}

func (m *Model) hasLiveStream() bool {
	for _, s := range m.streams {
		if s.live {
			return true
		}
	}
	return false
}

func (m *Model) noteDownSince(at Stamp) {
	if !m.hasLiveStream() && !m.session.downSince.Present {
		m.session.downSince = at
	}
}

func (m *Model) receiveFrame(i int, f streamFrame, at Stamp, fx *[]effect) {
	s := m.streams[i]
	if s.key.kind != inboxStream {
		if ref := f.window.Conv.Ref; validConv(ref) {
			if s.key.kind == timelineStream && s.log == 0 {
				s.log = ref.ID
			}
			if s.ref() != ref {
				*fx = append(*fx, effect{cancel: s.id})
				m.ended(i, streamEnd{message: "The stream changed its conversation ID."}, at, fx)
				return
			}
		}
	}
	wasRecovering := s.recover || m.Link.State == Offline
	s.activity, s.live, s.failures, s.recover = at, true, 0, false
	m.streams = withRow(m.streams, i, s)
	m.Link.LastReceived = at
	if f.first {
		m.authorized()
		m.removeNotice("stopping", "")
		m.removeNotice("stream-refused", s.key.project)
		m.removeNotice("stream-cut", s.key.project)
	}
	if s.key.kind == inboxStream {
		m.inboxFrame(f.inbox, at)
		for _, project := range f.inboxProjects {
			if !f.first && m.projectIndex(project) < 0 {
				m.queue(readKey{kind: projectsRead}, at)
				break
			}
		}
	} else {
		m.window(s, f, at, fx)
	}
	if f.first && wasRecovering && (s.key.kind == inboxStream || m.Link.State == Offline) {
		m.queueCatalogue(at)
		if m.session.focused {
			m.queuePolls(at)
			m.queueMetrics(at)
		}
	}
}

func (m *Model) ended(i int, e streamEnd, at Stamp, fx *[]effect) {
	s := m.streams[i]
	if e.reason == wireEndRevoked {
		m.revoked(at, fx)
		return
	}
	s.recover = s.recover || s.live
	s.id, s.live = 0, false
	s.due = later(at, retryMS(s.failures))
	s.failures = min(5, s.failures+1)
	switch e.reason {
	case wireEndFailed:
		s.failedEnds = min(s.failedEnds+1, 3)
		if s.key.kind == inboxStream {
			m.notice("stream-failed", "", "The list of open decisions failed on the server and is reopening.", at)
			if s.failedEnds == 3 {
				m.notice("stream-keeps-failing", "", "Open decisions may be out of date for every project: the server keeps failing to send them.", at)
			}
		} else {
			m.notice("stream-failed", s.key.project, "A stream failed on the server and is reopening.", at)
			if s.failedEnds == 3 {
				m.notice("stream-keeps-failing", s.key.project, "The server keeps failing to stream "+string(s.key.project)+". Its last state is shown.", at)
			}
		}
	case wireEndStopping:
		s.failedEnds = 0
		m.notice("stopping", "", "The server is stopping. tau reconnects when it is back.", at)
	default:
		s.failedEnds = 0
	}
	m.streams = withRow(m.streams, i, s)
	m.setStreamLive(s.ref())
	m.noteDownSince(at)
	if !m.hasLiveStream() {
		m.session.endReason = e.reason
	}
	if e.refusal.Code == "unauthorized" {
		m.unauthorized(e.refusal, at)
	} else if e.refusal.Code != "" {
		m.notice("stream-refused", s.key.project, e.refusal.Message, at)
		switch s.key.kind {
		case openStream:
			c, _ := m.conv(s.ref())
			if !c.StreamLive {
				c.Ref, c.StreamRefusal = s.ref(), e.refusal
				m.setConv(c, false)
			}
		case timelineStream:
			m.updateProject(s.key.project, func(p *Project) { p.Timeline.StreamRefusal = e.refusal })
		}
	} else if e.message != "" {
		m.notice("stream-cut", s.key.project, e.message, at)
	}
}

type gapRead struct {
	ref           ConvRef
	after, before EntryID
}

func (m *Model) findGap(ref ConvRef) int {
	return indexBy(m.gaps, ref, func(g gapRead) ConvRef { return g.ref })
}

func (m *Model) window(s streamState, f streamFrame, at Stamp, fx *[]effect) {
	ref := s.ref()
	c, _ := m.conv(ref)
	held := c.newest()
	c.Ref = ref
	c.project(f)
	c.StreamLive, c.ReceivedAt, c.StreamRefusal = true, at, Refusal{}
	if f.parts&partBefore != 0 {
		before := f.window.Before
		if held == 0 && before == 0 {
			c.OlderDone = true
		}
		if held != 0 && before > held {
			m.gaps = withRow(m.gaps, -1, gapRead{ref: ref, after: held, before: before})
			if !c.Gap.Pending {
				c.Gap = Gap{After: held, Before: before, Pending: true}
			}
			m.queue(readKey{kind: gapCall, conv: ref}, at)
		}
	}
	m.setConv(c, s.key.kind == timelineStream)
	if s.key.kind == openStream {
		if f.parts&partRun != 0 {
			m.setPolledFailure(ref, c.Live.State, conclusiveFailure(c.Live))
			m.dropFailureProbes(fx, func(pending ConvRef) bool { return pending == ref })
		}
		m.labelFromConv(c)
	}
}

func (m *Model) conv(ref ConvRef) (Conv, bool) {
	if !validConv(ref) {
		return Conv{}, false
	}
	if i := m.projectIndex(ref.Project); i >= 0 && m.Projects[i].Timeline.Ref == ref {
		return m.Projects[i].Timeline, true
	}
	if i := indexBy(m.Open, ref, func(c Conv) ConvRef { return c.Ref }); i >= 0 {
		return m.Open[i], true
	}
	return Conv{}, false
}

func (m *Model) setConv(c Conv, timeline bool) {
	if timeline {
		m.updateProject(c.Ref.Project, func(p *Project) { p.Timeline = c })
	} else {
		i := indexBy(m.Open, c.Ref, func(c Conv) ConvRef { return c.Ref })
		m.Open = withRow(m.Open, i, c)
	}
}

func (m *Model) updateConv(ref ConvRef, edit func(*Conv)) {
	c, ok := m.conv(ref)
	if !ok {
		return
	}
	edit(&c)
	i := m.projectIndex(ref.Project)
	m.setConv(c, i >= 0 && m.Projects[i].Timeline.Ref == ref)
}

func (m *Model) setStreamLive(ref ConvRef) {
	c, ok := m.conv(ref)
	if !ok || !c.StreamLive {
		return
	}
	for _, s := range m.streams {
		if s.live && s.ref() == ref {
			return
		}
	}
	m.updateConv(ref, func(c *Conv) { c.StreamLive = false })
}

func (m *Model) refreshStreamFlags() {
	for _, c := range m.Open {
		m.setStreamLive(c.Ref)
	}
	for _, p := range m.Projects {
		m.setStreamLive(p.Timeline.Ref)
	}
}

func (m *Model) older(ref ConvRef, at Stamp) {
	c, ok := m.conv(ref)
	if !ok || c.OlderDone || c.OlderPending || len(c.Entries) == 0 {
		return
	}
	m.updateConv(ref, func(c *Conv) {
		if c.olderCursor == "" {
			c.olderMax = c.Entries[0].ID - 1
		}
		if c.olderMax == 0 {
			c.OlderDone = true
			return
		}
		c.OlderPending = true
	})
	if c.olderCursor != "" || c.Entries[0].ID > 1 {
		m.queue(readKey{kind: olderCall, conv: ref}, at)
	}
}

func (m *Model) history(k readKey, h historyRead) {
	if k.kind == gapCall {
		m.gaps = without(m.gaps, m.findGap(k.conv))
	}
	m.updateConv(k.conv, func(c *Conv) {
		c.merge(h.Entries, h.Blocks)
		switch k.kind {
		case olderCall:
			c.OlderPending, c.OlderDone, c.olderCursor = false, h.Next == "", h.Next
		case gapCall:
			c.Gap = Gap{}
			if j := m.findGap(k.conv); j >= 0 {
				g := m.gaps[j]
				c.Gap = Gap{After: g.after, Before: g.before, Pending: true}
			}
		}
		m.labelFromConv(*c)
	})
}

// FirstInput returns the cached first input line. An empty known line is
// distinct from an unknown label; presentation (including names) is the UI's.
func (m *Model) FirstInput(ref ConvRef) (string, bool) {
	i := indexBy(m.Labels, ref, func(l Label) ConvRef { return l.Ref })
	if i < 0 {
		return "", false
	}
	return m.Labels[i].Text, true
}

func (m *Model) hasLabel(ref ConvRef) bool { _, ok := m.FirstInput(ref); return ok }

func (m *Model) labelFromConv(c Conv) {
	// The first input is only known when the start of the transcript is held.
	// Do not take one from above a gap unless the start is contiguous to it.
	if !c.OlderDone || m.hasLabel(c.Ref) {
		return
	}
	h := c.Entries
	if c.Gap.Pending {
		for i, e := range h {
			if e.ID > c.Gap.After {
				h = h[:i]
				break
			}
		}
	}
	if text, found := firstInput(h, c.Blocks); found {
		m.saveLabel(c.Ref, text)
	}
}

func (m *Model) saveLabel(ref ConvRef, text string) {
	if !m.hasLabel(ref) {
		m.Labels = withRow(m.Labels, -1, Label{Ref: ref, Text: text})
		m.session.labelsDirty = true
	}
}
