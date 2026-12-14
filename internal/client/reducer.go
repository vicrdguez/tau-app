package client

import "slices"

type event interface{ clientEvent() }
type eventTag struct{}

func (eventTag) clientEvent() {}

type commandKind uint8

const (
	start commandKind = iota
	tick
	show
	watchDecision
	older
	watchMetrics
	wantLabel
	catalogue
	optionsNow
	focus
	reconnect
	closeSession
	readDecisionOnce
	watchHomeModels
	refreshConversations
	watchEvents
	loadEntry
	showServerChat
)

type command struct {
	eventTag
	kind     commandKind
	focused  bool
	slot     Slot
	conv     ConvRef
	decision DecisionRef
	project  ProjectID
	queries  []Query
	querySet map[Query]bool
	homeRefs []ConvRef
	entry    EntryID
}

type fact struct {
	at    Stamp
	id    uint64
	event event
}

type effect struct {
	run               request
	cancel            uint64
	wake              Stamp
	labels            []Label // persist new first-input lines on close
	mergeCachedLabels bool    // close arrived before the asynchronous cache read
}

type sessionState struct {
	next, handshake         uint64
	handshakeDue, downSince Stamp
	handshakeFailures       uint8
	ready, closed, focused  bool
	labelsDirty, probeOpen  bool
	labelsLoaded            bool
	compactOpen             bool // history available for a small initial window
	compactEntries          bool // this transport can try compact entries
	liveOnlyRefused         bool // initialEntryLimit refusal kept across handshakes
	compactRefused          bool // entryView refusal kept across handshakes
	serverChat              bool // Stage is owned by ShowServerChat, even before resolution
	decision                DecisionRef
	endReason               string
}

type handshakeResult struct {
	eventTag
	ready, incompatible bool
	projectActivity     bool
	probeOpen           bool // transport can take a one-shot open snapshot
	compactOpen         bool // live host advertises both open and history
	compactEntries      bool // live transport opts in; recorded Demo does not
	capabilities        Capabilities
	labels              []Label
	refusal             Refusal
	message             string
}

type cachedLabels struct {
	eventTag
	rows []Label
}

func (m *Model) nextID() uint64 {
	m.session.next++
	return m.session.next
}

// apply owns every transition. Facts contain their wall time and generation
// or attempt; no clock, store, network or worker state is read here.
func (m *Model) apply(f fact) []effect {
	if m.session.closed {
		return nil
	}
	if m.Link.State == Revoked {
		if c, ok := f.event.(command); !ok || c.kind != closeSession {
			return nil
		}
	}
	var fx []effect
	switch e := f.event.(type) {
	case command:
		m.command(e, f.at, &fx)
	case cachedLabels:
		m.Labels = mergeLabels(m.Labels, e.rows)
		m.session.labelsLoaded = true
	case handshakeResult:
		if f.id == 0 || m.session.handshake != f.id {
			return nil
		}
		m.handshaken(e, f.at)
		if m.session.serverChat {
			if e.ready {
				m.refreshServerChat(f.at, &fx)
			} else {
				m.serverChatError(e.message, e.refusal)
			}
		}
		if e.ready {
			m.syncActivity(f.at, &fx)
			m.syncTimelines(f.at, &fx)
		}
	case streamFrame, streamHeartbeat, streamEnd:
		if f.id == 0 {
			return nil
		}
		i := indexBy(m.streams, f.id, func(s streamState) uint64 { return s.id })
		if i < 0 {
			end, ok := e.(streamEnd)
			if !ok || end.reason != wireEndRevoked || !slices.ContainsFunc(m.reads, func(r readTask) bool {
				return r.id == f.id && r.key.kind.isProbe()
			}) {
				return nil
			}
			m.revoked(f.at, &fx)
			break
		}
		switch s := e.(type) {
		case streamFrame:
			m.receiveFrame(i, s, f.at, &fx)
		case streamHeartbeat:
			row := m.streams[i]
			row.activity = f.at
			m.streams = withRow(m.streams, i, row)
		case streamEnd:
			m.ended(i, s, f.at, &fx)
		}
	case readResult:
		i := indexBy(m.reads, f.id, func(r readTask) uint64 { return r.id })
		if i < 0 || f.id == 0 {
			return nil
		}
		m.readResult(i, e, f.at, &fx)
		if _, ok := e.value.([]Project); ok {
			m.syncTimelines(f.at, &fx)
		}
	}
	if m.Link.State == Revoked || m.session.closed {
		return append(fx, effect{})
	}
	m.maintainLink(f.at, &fx)
	m.startReads(f.at, &fx)
	return append(fx, effect{wake: m.nextWake()})
}

func (m *Model) command(c command, at Stamp, fx *[]effect) {
	switch c.kind {
	case start:
		m.session.focused, m.session.downSince, m.session.handshakeDue = true, at, at
		m.streams = withRow(m.streams, -1, streamState{key: streamKey{kind: inboxStream}, due: at})
	case reconnect:
		m.disconnect(at, fx, false)
		m.session.handshakeDue = at
		m.session.handshakeFailures = 0
	case closeSession:
		m.disconnect(at, fx, true)
		if m.session.labelsDirty {
			*fx = append(*fx, effect{labels: m.Labels, mergeCachedLabels: !m.session.labelsLoaded})
		}
		m.session.closed = true
	case show:
		if c.conv.IsServerChat() {
			return // only a resolved serverChat summary can mount this address
		}
		if c.slot == Stage && m.session.serverChat {
			m.session.serverChat = false
			m.invalidateRead(readKey{kind: serverChatRead}, fx)
			m.serverChatPhase(ServerChatDormant, "", Refusal{})
		}
		m.show(c.slot, c.conv, at, fx)
	case showServerChat:
		if !m.session.serverChat {
			m.session.serverChat = true
			m.show(Stage, ConvRef{}, at, fx)
		}
		m.refreshServerChat(at, fx)
	case watchDecision:
		if c.decision != m.session.decision {
			m.session.decision = c.decision
			if validDecision(c.decision) {
				m.queue(readKey{kind: decisionCall, decision: c.decision}, at)
			}
		}
	case readDecisionOnce:
		m.queueDecisionOnce(c.decision, at)
	case older:
		m.older(c.conv, at)
	case refreshConversations:
		m.forceConversations(c.project, at, fx)
	case watchEvents:
		m.watchEvents(c.project, c.focused, at, fx)
	case loadEntry:
		m.loadEntry(c.conv, c.entry, at, fx)
	case watchMetrics:
		m.watchQueries(c.queries, c.querySet, at)
	case watchHomeModels:
		m.watchHomeModels(c.homeRefs, at, fx)
	case wantLabel:
		m.wantLabel(c.conv, at)
	case catalogue:
		key := readKey{kind: projectsRead}
		if i := indexBy(m.reads, key, func(r readTask) readKey { return r.key }); i >= 0 && m.reads[i].passive {
			m.invalidateRead(key, fx) // explicit catalogue refresh can supply its own receipt
		}
		m.queueCatalogue(at)
		m.refreshServerChat(at, fx)
	case optionsNow:
		if c.project != "" && c.project != serverChatProject {
			m.queue(readKey{kind: optionsCall, project: c.project}, at)
		}
	case focus:
		was := m.session.focused
		m.session.focused = c.focused
		if !c.focused && was {
			m.resetHomeModels(fx, func(ConvRef) bool { return true })
		}
		if c.focused && !was {
			m.queuePolls(at)
			m.queueMetrics(at)
			m.refreshServerChat(at, fx)
		}
	}
}

func (m *Model) queueMetrics(at Stamp) {
	for _, r := range m.reads {
		if r.key.kind == metricsCall && r.watched {
			m.queue(r.key, at)
		}
	}
}

func (m *Model) projectIndex(id ProjectID) int {
	return indexBy(m.Projects, id, func(p Project) ProjectID { return p.ID })
}

func (m *Model) updateProject(id ProjectID, edit func(*Project)) {
	i := m.projectIndex(id)
	if i >= 0 {
		row := m.Projects[i]
		edit(&row)
		m.Projects = withRow(m.Projects, i, row)
	}
}

func (m *Model) projectList(in []Project, at Stamp, fx *[]effect) {
	rows := make([]Project, 0, len(in))
	for _, p := range in {
		if p.ID == serverChatProject {
			continue
		}
		if i := m.projectIndex(p.ID); i >= 0 {
			old := m.Projects[i]
			old.Workdir, old.Extensions = p.Workdir, p.Extensions
			p = old
		} else if m.session.focused && !m.activity.enabled {
			m.queue(readKey{kind: conversationsRead, project: p.ID}, at)
			m.queue(readKey{kind: faultsRead, project: p.ID}, at)
		}
		rows = append(rows, p)
	}
	if m.activity.enabled {
		m.removeProjectAcquisitions(rows, fx)
	}
	m.Projects, m.ProjectsAt, m.ProjectsFailed = rows, at, false
	m.Conversations = filterRows(m.Conversations, func(r ConvRow) bool { return m.projectIndex(r.Ref.Project) >= 0 })
	removed := func(ref ConvRef) bool { return m.projectIndex(ref.Project) < 0 }
	m.dropProbes(failureProbe, fx, removed)
	m.resetHomeModels(fx, removed)
}

func (m *Model) conversationList(project ProjectID, rows []ConvRow, at Stamp, fx *[]effect) {
	if m.projectIndex(project) < 0 {
		return
	}
	prior := m.Conversations
	var merged []ConvRow
	for _, p := range m.Projects {
		if p.ID == project {
			i := len(merged)
			merged = append(merged, rows...)
			m.reconcileFailureProbes(project, merged[i:], at, fx)
		} else {
			for _, r := range m.Conversations {
				if r.Ref.Project == p.ID {
					merged = append(merged, r)
				}
			}
		}
	}
	m.Conversations = merged
	m.updateProject(project, func(p *Project) { p.ConversationsAt, p.ConversationsFailed = at, false })
	m.pollHomeModels(project, prior, at, fx)
}

// Return the original backing array when no row is removed.
func filterRows[T any](rows []T, keep func(T) bool) []T {
	for i, row := range rows {
		if keep(row) {
			continue
		}
		result := append(make([]T, 0, len(rows)-1), rows[:i]...)
		for _, r := range rows[i+1:] {
			if keep(r) {
				result = append(result, r)
			}
		}
		return result
	}
	return rows
}

func (m *Model) inboxFrame(next []Decision, at Stamp) {
	for _, old := range m.Inbox {
		if indexBy(next, old.Ref, func(d Decision) DecisionRef { return d.Ref }) >= 0 {
			continue
		}
		i := indexBy(m.Decisions, old.Ref, func(d Decision) DecisionRef { return d.Ref })
		if i < 0 && old.Ref != m.session.decision {
			continue
		}
		d := old
		if i >= 0 {
			d = m.Decisions[i]
		}
		if d.Status != "open" {
			continue
		}
		d.Status, d.syntheticClosed = "closed", true
		for _, newRow := range next {
			if newRow.Ref.Project == old.Ref.Project && newRow.Subject == old.Subject {
				d.Status, d.ReplacedBy, d.syntheticClosed = "superseded", newRow.Ref, false
				break
			}
		}
		m.Decisions = withRow(m.Decisions, i, d)
		if d.syntheticClosed && d.Ref == m.session.decision {
			m.queue(readKey{kind: decisionCall, decision: d.Ref}, at)
		}
	}
	// A watched request that reappears needs matching decision detail before
	// its synthetic closure can be lifted.
	if ref := m.session.decision; validDecision(ref) {
		if d, ok := decisionByRef(m.Decisions, ref); ok && d.syntheticClosed {
			if _, present := decisionByRef(next, ref); present {
				m.queue(readKey{kind: decisionCall, decision: ref}, at)
			}
		}
	}
	m.Inbox, m.InboxAt = next, at
}

func (m *Model) decisionDetail(d decisionRead) Decision {
	i := indexBy(m.Decisions, d.Row.Ref, func(r Decision) DecisionRef { return r.Ref })
	if i >= 0 {
		old := m.Decisions[i]
		if d.Row.Status == "open" {
			switch {
			case old.Status == "answered":
				return old // a confirmed decision cannot reopen under the same ID
			case old.Status == "superseded":
				d.Row.Status = old.Status
			case old.Status == "closed" && (!old.syntheticClosed || !m.openBasis(d.Row)):
				d.Row.Status, d.Row.syntheticClosed = old.Status, old.syntheticClosed
			}
		}
		if d.Row.Status == "superseded" {
			d.Row.ReplacedBy = old.ReplacedBy
		}
	}
	m.Decisions = withRow(m.Decisions, i, d.Row)
	m.Choices = slices.Concat(filterRows(m.Choices, func(c Choice) bool { return c.Decision != d.Row.Ref }), d.Choices)
	m.Notes = slices.Concat(filterRows(m.Notes, func(n Note) bool { return n.Decision != d.Row.Ref }), d.Notes)
	return d.Row
}

func (m *Model) setDecisionRefusal(ref DecisionRef, r Refusal) {
	if r.Code == "" {
		return
	}
	i := indexBy(m.Decisions, ref, func(d Decision) DecisionRef { return d.Ref })
	d := Decision{Ref: ref}
	if i >= 0 {
		d = m.Decisions[i]
	}
	d.Refusal = r
	d.publication = decisionPublication{}
	m.Decisions = withRow(m.Decisions, i, d)
}
