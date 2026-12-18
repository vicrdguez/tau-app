package client

import "slices"

type streamKind uint8

const (
	inboxStream streamKind = iota
	timelineStream
	openStream
	activityStream
)

type streamKey struct {
	kind    streamKind
	slot    Slot
	project ProjectID
	conv    ConversationID // set only for open; timeline learns the log ID from its frame
}

type streamState struct {
	key                  streamKey
	snapshot             bool // a bounded, demand-owned timeline attempt
	basis                uint64
	log                  ConversationID
	id                   uint64
	due, activity        Stamp
	live, recover        bool
	after                EntryID // the real resume point used for this attempt
	liveOnly, recent     bool    // this attempt sent zero or six as its initialEntryLimit
	compact              bool    // this attempt requested entryView
	retryOrdinary        bool    // immediate retry with no initialEntryLimit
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
	reason                                string
	refusal                               Refusal
	message                               string
	compactRejected, initialLimitRejected bool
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
	if i := m.projectIndex(ref.Project); !m.activity.enabled && i >= 0 && m.Projects[i].Timeline.Ref == ref {
		return
	}
	m.streams = withRow(m.streams, -1, streamState{
		key: streamKey{kind: openStream, slot: slot, project: ref.Project, conv: ref.ID}, due: at,
	})
}

func (m *Model) syncTimelines(at Stamp, fx *[]effect) {
	if m.activity.enabled {
		m.pruneEventSnapshots(at, fx)
	}
	for i := len(m.streams) - 1; i >= 0; i-- {
		s := m.streams[i]
		if s.key.kind == timelineStream && !s.snapshot && (m.activity.enabled || m.projectIndex(s.key.project) < 0) {
			m.dropStream(i, at, fx)
		}
	}
	if m.activity.enabled {
		return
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
		if s.key.kind == openStream {
			m.resumeHomeModel(s.ref(), at)
		}
		m.noteDownSince(at)
	}
	if s.key.kind == openStream {
		shown := m.shown(s.ref())
		m.cancelEntryLoads(fx, func(r readTask) bool {
			return r.key.conv == s.ref() && (!shown || s.key.slot == Stage && r.entryMode != explicitEntryLoad)
		})
		if c, ok := m.conv(s.ref()); !shown && ok && c.older.before != 0 {
			m.cancelOlder(c.Ref, false, fx)
		}
	}
}

func (m *Model) inboxStreamIndex() int {
	return indexBy(m.streams, streamKey{kind: inboxStream}, func(s streamState) streamKey { return s.key })
}

// InboxLive reports whether the current inbox stream has delivered a frame
// and is still running. Inbox and InboxAt retain the last snapshot on cuts.
func (m *Model) InboxLive() bool {
	i := m.inboxStreamIndex()
	return i >= 0 && m.streams[i].live
}

func (m *Model) acceptedInboxFrame(id uint64) bool {
	i := m.inboxStreamIndex()
	return id != 0 && i >= 0 && m.streams[i].id == id && m.streams[i].live
}

// Keep the held inbox on renewal, but only a frame from its replacement
// can make it live again.
func (m *Model) renewInbox(at Stamp, fx *[]effect) {
	i := m.inboxStreamIndex()
	if !m.session.ready || i < 0 {
		return
	}
	s := m.streams[i]
	if s.id != 0 {
		discardAttempt(fx, s.id)
	}
	s.id, s.live, s.due = 0, false, at
	m.streams = withRow(m.streams, i, s)
	m.noteDownSince(at)
	m.maintainLink(at, fx)
}

// Only streams that supplied the pre-existing write authority belong here.
func (m *Model) hasLiveStream() bool {
	for _, s := range m.streams {
		if s.live && s.key.kind != activityStream && !s.snapshot {
			return true
		}
	}
	return false
}

func (m *Model) noteDownSince(at Stamp) {
	if !m.hasLinkStream() && !m.session.downSince.Present {
		m.session.downSince = at
	}
}

func (m *Model) receiveFrame(i int, f streamFrame, at Stamp, fx *[]effect) {
	s := m.streams[i]
	if s.key.kind == activityStream {
		m.receiveActivity(i, f.activity, at)
		return
	}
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
	if s.snapshot {
		m.acceptEventSnapshot(i, s, f, at, fx)
		return
	}
	wasRecovering := s.recover || m.Link.State == Offline
	live := s
	live.activity, live.live, live.failures, live.recover = at, true, 0, false
	m.streams = withRow(m.streams, i, live)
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
			if !f.first && project != serverChatProject && m.projectIndex(project) < 0 {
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
	if s.snapshot {
		m.eventSnapshotFailed(i, e, at, fx)
		return
	}
	if s.key.kind == activityStream {
		m.stopActivityWork(at, fx)
		i = m.activityStreamIndex()
		if e.refusal.Code == "unknown_call" {
			m.fallbackActivity(i, at, fx)
			return
		}
	}
	if !s.live && s.compact && e.compactRejected {
		m.session.compactRefused = true
		s.id, s.due = 0, at
		m.streams = withRow(m.streams, i, s)
		return
	}
	if !s.live && (s.liveOnly && e.refusal.Code == "bad_request" || s.recent && e.initialLimitRejected) {
		m.session.liveOnlyRefused = true
		s.id, s.due, s.retryOrdinary = 0, at, true
		m.streams = withRow(m.streams, i, s)
		return
	}
	wasLive := s.live
	s.recover = s.recover || wasLive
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
		} else if s.key.kind == activityStream {
			m.notice("activity-failed", "", "Project activity failed on the server and is reopening.", at)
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
	if s.key.kind == openStream {
		c, _ := m.conv(s.ref())
		m.cancelEntryLoads(fx, func(r readTask) bool { return r.key.conv == s.ref() && !c.StreamLive })
	}
	if wasLive && s.key.kind == openStream {
		m.resumeHomeModel(s.ref(), at)
	}
	m.noteDownSince(at)
	if !m.hasLinkStream() {
		m.session.endReason = e.reason
	}
	if e.refusal.Code == "unauthorized" {
		m.unauthorized(e.refusal, at)
	} else if s.key.kind == activityStream {
		if e.refusal.Code != "" || e.message != "" {
			m.notice("activity-cut", "", "Project activity is unavailable and is reopening.", at)
		}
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
	if s.key.project == serverChatProject && serverChatLookupRefusal(e.refusal.Code) {
		m.refreshServerChat(at, fx)
	}
}

type gapRead struct {
	ref           ConvRef
	after, before EntryID
}

func (c Conv) resumeAfter() EntryID {
	if c.Gap.Pending {
		return c.Gap.After // held before the oldest unresolved gap, or zero
	}
	return c.newest()
}

func (m *Model) findGap(ref ConvRef) int {
	return indexBy(m.gaps, ref, func(g gapRead) ConvRef { return g.ref })
}

func (m *Model) window(s streamState, f streamFrame, at Stamp, fx *[]effect) {
	ref := s.ref()
	c, _ := m.conv(ref)
	// Use the held suffix to detect a new gap, but the oldest unresolved
	// gap limits what we can use to resume.
	held, hadWindow := c.newest(), c.ReceivedAt.Present
	prior := c
	c.Ref = ref
	c.project(f)
	c.StreamLive, c.ReceivedAt, c.StreamRefusal = !s.snapshot || c.StreamLive, at, Refusal{}
	if f.parts&partBefore != 0 {
		before := f.window.Before
		switch {
		case c.older.fallback && f.first && !s.liveOnly && !s.recent && s.after == 0 && (len(f.window.Conv.Entries) != 0 || before == 0):
			m.cancelOlder(ref, false, fx)
			if c.waitingForGapAnchor() {
				c.Gap = Gap{}
			}
			c.older = olderWalk{}
			c.OlderPending, c.OlderDone, c.OlderError = false, before == 0, ""
		case !hadWindow && before != 0 && (s.compact || s.liveOnly && len(c.Entries) == 0):
			// Anchor Older to the actual omitted position, not an arithmetic
			// guess from the first visible ID. Inline slots spend the budget.
			c.older.before, c.older.max = before, before
			if len(c.Entries) != 0 {
				c.older.oldest = c.Entries[0].ID
			}
			if s.recent || s.liveOnly {
				c.older.left = max(0, recentBudget-len(c.Entries))
			}
			c.OlderDone = false
		case !hadWindow && before == 0:
			c.OlderDone = true
		case hadWindow && before > held:
			if c.waitingForGapAnchor() || held == 0 && c.older.before != 0 {
				// Never use the first before as a held entry or scan back
				// through the pre-open transcript to repair a newer gap.
				if before > max(c.older.before, c.Gap.Before) {
					c.Gap = Gap{Before: before, Pending: true}
				}
			} else {
				m.queueGap(&c, held, before, at)
			}
		}
	}
	if c.Gap.Pending {
		c.noInput = false
	}
	if f.parts&partEntries != 0 {
		m.cancelUpgradedEntryLoads(&c, fx)
		if s.key.kind == openStream {
			if s.key.slot == Stage && s.compact {
				m.loadStageReply(prior, &c, f, at, fx)
			}
			m.labelFromConv(&c, fx)
		}
	}
	m.setConv(c, s.key.kind == timelineStream || m.activity.enabled && m.timelineAlias(ref))
	if s.key.kind == openStream {
		if ref.IsServerChat() {
			m.serverChatFrame(f, s.recover || s.failures != 0, prior.Agent, c.Agent, at, fx)
		} else {
			if f.parts&partRun != 0 {
				m.setPolledFailure(ref, c.Live.State, conclusiveFailure(c.Live))
				m.dropProbes(failureProbe, fx, func(pending ConvRef) bool { return pending == ref })
			}
			if f.parts&(partRun|partAgent) != 0 {
				m.resetHomeModels(fx, func(pending ConvRef) bool { return pending == ref })
			}
		}
		if f.parts&partEntries != 0 {
			m.fillRecent(c, at, fx)
		}
	}
}

func (m *Model) queueGap(c *Conv, held, before EntryID, at Stamp) {
	for _, g := range m.gaps {
		if g.ref == c.Ref {
			held = max(held, g.before)
		}
	}
	if before <= held {
		return
	}
	m.gaps = withRow(m.gaps, -1, gapRead{ref: c.Ref, after: held, before: before})
	if !c.Gap.Pending {
		c.Gap = Gap{After: held, Before: before, Pending: true}
	}
	m.queue(readKey{kind: gapCall, conv: c.Ref}, at)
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
	i := indexBy(m.Open, c.Ref, func(c Conv) ConvRef { return c.Ref })
	if timeline {
		m.updateProject(c.Ref.Project, func(p *Project) { p.Timeline = c })
		// A known alias shares the document, but a snapshot alone neither
		// creates an open row nor marks it live.
		if !m.activity.enabled || i < 0 && !c.StreamLive {
			return
		}
	}
	m.Open = withRow(m.Open, i, c)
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
	// A complete poll may have changed while the watch covered its state.
	if state := polledRow(m.Conversations, ref).summaryFailure(); state != UnknownRunState {
		m.setPolledFailure(ref, state, false)
	}
}

func (m *Model) refreshStreamFlags() {
	for _, c := range m.Open {
		m.setStreamLive(c.Ref)
	}
	for _, p := range m.Projects {
		m.setStreamLive(p.Timeline.Ref)
	}
}

func (m *Model) gapHistory(ref ConvRef, h historyRead, fx *[]effect) {
	m.gaps = without(m.gaps, m.findGap(ref))
	m.updateConv(ref, func(c *Conv) {
		c.merge(h.Entries, h.Blocks)
		m.cancelUpgradedEntryLoads(c, fx)
		c.Gap = Gap{}
		if j := m.findGap(ref); j >= 0 {
			g := m.gaps[j]
			// A queued lower bound came from a held entry or the visible
			// upper bound of the gap just filled.
			c.Gap = Gap{After: g.after, Before: g.before, Pending: true}
		}
		m.labelFromConv(c, fx)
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

// labelEntries stops at the first unresolved gap. It need not include the
// start of history; a bounded label read can prove that missing prefix.
func (c Conv) labelEntries() []Entry {
	if c.Gap.Pending {
		for i, e := range c.Entries {
			if e.ID > c.Gap.After {
				return c.Entries[:i]
			}
		}
	}
	return c.Entries
}

func (m *Model) labelFromConv(c *Conv, fx *[]effect) {
	if c.Ref.IsServerChat() || !c.OlderDone || m.hasLabel(c.Ref) {
		return
	}
	label := firstInput(c.labelEntries(), c.Blocks)
	c.noInput = !c.Gap.Pending && !label.found && !label.blocked
	if label.found {
		m.saveLabel(c.Ref, label.text)
	}
	if label.found || c.noInput && c.StreamLive {
		m.invalidateRead(readKey{kind: labelCall, conv: c.Ref}, fx)
	}
}

// Merge a disposable local cache without replacing evidence acquired
// while it was loading or modifying a previously published slice.
func mergeLabels(held, cached []Label) []Label {
	if len(cached) == 0 {
		return held
	}
	seen := make(map[ConvRef]bool, len(held)+len(cached))
	for _, l := range held {
		seen[l.Ref] = true
	}
	out := slices.Grow(slices.Clone(held), len(cached))
	for _, l := range cached {
		if validConv(l.Ref) && !l.Ref.IsServerChat() && !seen[l.Ref] {
			seen[l.Ref] = true
			out = append(out, l)
		}
	}
	return out
}

func (m *Model) saveLabel(ref ConvRef, text string) {
	if !m.hasLabel(ref) {
		m.Labels = withRow(m.Labels, -1, Label{Ref: ref, Text: text})
		m.session.labelsDirty = true
	}
}
