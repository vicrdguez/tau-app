package client

import (
	"cmp"
	"errors"
	"slices"
)

type activityState struct {
	enabled, rejected     bool
	directoryRead         bool
	epoch, directoryEpoch string
	membership            uint64
}

type activityHint struct {
	id    ProjectID
	stamp string
	// Local generation for this exact observation. Fully read results can
	// survive a cut; an intervening change (even A → B → A) cannot.
	version uint64
}

type activityFrame struct {
	epoch string
	hints []activityHint // sorted by project ID
}

type projectActivity struct {
	conversations, faults, refreshTurn uint64
	refreshKind                        readKind
	events, eventPending, eventTurn    uint64
	eventDue                           Stamp
	eventFailures                      uint8
}

func decodeActivity(root any) (activityFrame, error) {
	o := obj(root)
	epoch, ok := wireDisplayText(o["epoch"])
	stamps := obj(o["stamps"])
	if !ok || epoch == "" || stamps == nil {
		return activityFrame{}, errors.New("invalid project activity snapshot")
	}
	f := activityFrame{epoch: epoch, hints: make([]activityHint, 0, len(stamps))}
	for name, value := range stamps {
		stamp, ok := wireDisplayText(value)
		if name == "" || name == "@tau" || !ok || stamp == "" {
			return activityFrame{}, errors.New("invalid project activity stamp")
		}
		f.hints = append(f.hints, activityHint{id: ProjectID(name), stamp: stamp})
	}
	slices.SortFunc(f.hints, func(a, b activityHint) int { return cmp.Compare(a.id, b.id) })
	return f, nil
}

func (m *Model) activityHint(id ProjectID) activityHint {
	i, ok := slices.BinarySearchFunc(m.activityHints, id, func(h activityHint, id ProjectID) int {
		return cmp.Compare(h.id, id)
	})
	if ok {
		return m.activityHints[i]
	}
	return activityHint{}
}

func (m *Model) activityStreamIndex() int {
	return indexBy(m.streams, activityStream, func(s streamState) streamKind { return s.key.kind })
}

func (m *Model) activityLive() bool {
	i := m.activityStreamIndex()
	return i >= 0 && m.streams[i].live
}

// Activity can keep display data connected, but is not a usable stream for
// writes. In particular it cannot clear an authorization refusal.
func (m *Model) hasLinkStream() bool { return m.hasLiveStream() || m.activityLive() }

func (m *Model) activityVersion(id ProjectID) uint64 {
	if m.activity.enabled && m.session.ready && m.Authorization.Code == "" && m.activityLive() {
		return m.activityHint(id).version
	}
	return 0
}

// ProjectsCurrent reports freshness independently of the last list receipt.
// The activity map can invalidate the directory, but only projects can fill it.
func (m *Model) ProjectsCurrent() bool {
	if !m.ProjectsAt.Present || m.ProjectsFailed {
		return false
	}
	if !m.activity.enabled {
		return true
	}
	return m.session.ready && m.Authorization.Code == "" && m.activityLive() &&
		m.activity.directoryEpoch == m.activity.epoch && m.directoryMatches()
}

// ConversationsCurrent reports whether the held list is complete and current.
func (m *Model) ConversationsCurrent(id ProjectID) bool {
	i := m.projectIndex(id)
	if i < 0 || !m.Projects[i].ConversationsAt.Present || m.Projects[i].ConversationsFailed {
		return false
	}
	if !m.activity.enabled {
		return true
	}
	return m.statusCurrent(m.Projects[i], conversationsRead)
}

// FaultsCurrent reports whether the held list is complete and current.
func (m *Model) FaultsCurrent(id ProjectID) bool {
	i := m.projectIndex(id)
	if i < 0 || !m.Projects[i].FaultsAt.Present {
		return false
	}
	if !m.activity.enabled {
		return true
	}
	return m.statusCurrent(m.Projects[i], faultsRead)
}

func (m *Model) directoryMatches() bool {
	if len(m.Projects) != len(m.activityHints) {
		return false
	}
	for _, p := range m.Projects {
		if m.activityHint(p.ID).version == 0 {
			return false
		}
	}
	return true
}

func (m *Model) receiveActivity(i int, f activityFrame, at Stamp) {
	s := m.streams[i]
	first := !s.live
	s.activity, s.live, s.failures, s.failedEnds, s.recover = at, true, 0, 0, false
	m.streams = withRow(m.streams, i, s)
	m.Link.LastReceived = at
	if first {
		m.removeNotice("activity-cut", "")
		m.removeNotice("activity-failed", "")
	}
	oldEpoch := m.activity.epoch
	membershipChanged := len(m.activityHints) != len(f.hints)
	for j, h := range f.hints {
		old := m.activityHint(h.id)
		membershipChanged = membershipChanged || old.version == 0
		if f.epoch == oldEpoch && old.version != 0 && old.stamp == h.stamp {
			h.version = old.version
		} else {
			h.version = m.nextID()
		}
		f.hints[j] = h
	}
	m.activity.epoch, m.activityHints = f.epoch, f.hints
	if oldEpoch == "" && m.activity.directoryRead && !m.ProjectsFailed && m.directoryMatches() {
		// The cold projects reply can race the first activity frame in either order.
		m.activity.directoryEpoch = f.epoch
	}
	if membershipChanged {
		m.activity.membership = m.nextID()
	}
	if first || membershipChanged || oldEpoch != f.epoch {
		if !m.ProjectsCurrent() {
			m.queueActivityDirectory(at)
		}
	}
}

func (m *Model) syncActivity(at Stamp, fx *[]effect) {
	i := m.activityStreamIndex()
	if !m.activity.enabled {
		if i >= 0 {
			m.dropStream(i, at, fx)
		}
		return
	}
	if i < 0 {
		m.streams = withRow(m.streams, -1, streamState{key: streamKey{kind: activityStream}, due: at})
	}
}

func (m *Model) fallbackActivity(i int, at Stamp, fx *[]effect) {
	m.activity.enabled, m.activity.rejected, m.activity.directoryRead = false, true, false
	m.dropStream(i, at, fx)
	m.removeNotice("activity-cut", "")
	m.removeNotice("activity-failed", "")
	m.syncTimelines(at, fx)
	m.queue(readKey{kind: projectsRead}, at)
	if m.session.focused {
		m.queuePolls(at)
	}
}

func (m *Model) stopActivityWork(at Stamp, fx *[]effect) {
	for i, r := range m.reads {
		if !r.key.kind.projectStatus() || !r.passive {
			continue
		}
		if r.id != 0 {
			discardAttempt(fx, r.id)
		}
		r.id, r.activity, r.failures, r.due = 0, 0, 0, at
		m.reads = withRow(m.reads, i, r)
	}
	m.stopEventSnapshots(at, fx)
}

func (m *Model) queueActivityDirectory(at Stamp) {
	key := readKey{kind: projectsRead}
	i := indexBy(m.reads, key, func(r readTask) readKey { return r.key })
	if i < 0 {
		m.reads = withRow(m.reads, -1, readTask{key: key, due: at, passive: true})
	} else if m.reads[i].id == 0 {
		r := m.reads[i]
		r.due = earlier(r.due, at)
		m.reads = withRow(m.reads, i, r)
	}
}

func (m *Model) finishActivityDirectory(r readTask, success bool, at Stamp) readTask {
	if success && (r.epoch == "" || r.epoch == m.activity.epoch) {
		m.activity.directoryRead, m.activity.directoryEpoch = true, m.activity.epoch
	}
	if success && (!m.activityLive() || m.activity.directoryEpoch == m.activity.epoch && m.directoryMatches()) {
		return r
	}
	r.due = later(at, retryMS(r.failures))
	if r.epoch != m.activity.epoch || r.activity != m.activity.membership {
		// A frame changed the directory while this reply was on the wire.
		r.due = at
	}
	r.failures = min(5, r.failures+1)
	return r
}

func (m *Model) removeProjectAcquisitions(rows []Project, fx *[]effect) {
	for _, old := range m.Projects {
		if indexBy(rows, old.ID, func(p Project) ProjectID { return p.ID }) >= 0 {
			continue
		}
		for _, k := range []readKind{conversationsRead, faultsRead} {
			m.invalidateRead(readKey{kind: k, project: old.ID}, fx)
		}
		if ref := old.Timeline.Ref; validConv(ref) && !m.shown(ref) {
			m.invalidateRead(readKey{kind: gapCall, conv: ref}, fx)
			m.invalidateRead(readKey{kind: olderCall, conv: ref}, fx)
			m.gaps = filterRows(m.gaps, func(g gapRead) bool { return g.ref != ref })
		}
	}
}
