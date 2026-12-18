package client

import "slices"

const maxEventSnapshots = 3

type eventWatch struct {
	project ProjectID // empty means all projects in the directory
	count   int
}

// WatchEvents acquires event data for id, or all projects if id is empty.
// The returned release belongs to this acquisition; like WatchEvents, call
// it on the client thread. Older hosts retain their usual timeline watches.
func (c *Client) WatchEvents(id ProjectID) func() {
	var released bool
	c.dispatch(command{kind: watchEvents, project: id, focused: true})
	return func() {
		if !released {
			released = true
			c.dispatch(command{kind: watchEvents, project: id})
		}
	}
}

func (m *Model) watchEvents(id ProjectID, add bool, at Stamp, fx *[]effect) {
	i := indexBy(m.eventWatches, id, func(w eventWatch) ProjectID { return w.project })
	w := eventWatch{project: id}
	if i >= 0 {
		w = m.eventWatches[i]
	}
	if add {
		w.count++
	} else if w.count > 0 {
		w.count--
	}
	if w.count != 0 {
		m.eventWatches = withRow(m.eventWatches, i, w)
	} else if i >= 0 {
		m.eventWatches = without(m.eventWatches, i)
	}
	m.pruneEventSnapshots(at, fx)
}

func (m *Model) wantsEvents(id ProjectID) bool {
	for _, w := range m.eventWatches {
		if w.project == "" || w.project == id {
			return true
		}
	}
	return false
}

// EventsCurrent is separate from both a first-frame receipt and the liveness
// of an actual Show stream. A snapshot with an unresolved gap is not current.
func (m *Model) EventsCurrent(id ProjectID) bool {
	i := m.projectIndex(id)
	if i < 0 {
		return false
	}
	p := m.Projects[i]
	if !p.Timeline.ReceivedAt.Present || p.Timeline.Gap.Pending {
		return false
	}
	if !m.activity.enabled {
		return true
	}
	version := m.activityVersion(id)
	return version != 0 && (p.activity.events == version || p.Timeline.StreamLive)
}

func (m *Model) timelineAlias(ref ConvRef) bool {
	i := m.projectIndex(ref.Project)
	return validConv(ref) && i >= 0 && m.Projects[i].Timeline.Ref == ref
}

func (m *Model) eventSnapshotIndex(id ProjectID) int {
	for i, s := range m.streams {
		if s.snapshot && s.key.project == id {
			return i
		}
	}
	return -1
}

func (m *Model) eventSnapshotSlots() int {
	free := maxEventSnapshots
	for _, s := range m.streams {
		if s.snapshot {
			free--
		}
	}
	for _, p := range m.Projects {
		if p.activity.eventPending != 0 {
			free--
		}
	}
	return free
}

func (m *Model) eventSnapshotCandidates(yield func(Project, uint64)) {
	if !m.activity.enabled {
		return
	}
	for _, p := range m.Projects {
		if !m.wantsEvents(p.ID) || p.activity.eventPending != 0 || m.eventSnapshotIndex(p.ID) >= 0 {
			continue
		}
		version := m.activityVersion(p.ID)
		if version == 0 || m.EventsCurrent(p.ID) {
			continue
		}
		if p.Timeline.StreamLive && m.shown(p.Timeline.Ref) {
			continue
		} // open owns gap repair too
		yield(p, version)
	}
}

func (m *Model) startEventSnapshots(at Stamp, fx *[]effect) {
	for free := m.eventSnapshotSlots(); free > 0; free-- {
		var best Project
		var version uint64
		m.eventSnapshotCandidates(func(p Project, v uint64) {
			if p.activity.eventDue.Present && !due(p.activity.eventDue, at) {
				return
			}
			if best.ID == "" || p.activity.eventTurn < best.activity.eventTurn {
				best, version = p, v
			}
		})
		if best.ID == "" {
			return
		}
		s := streamState{key: streamKey{kind: timelineStream, project: best.ID}, id: m.nextID(), snapshot: true,
			basis: version, activity: at, log: best.Timeline.Ref.ID, after: best.Timeline.resumeAfter()}
		m.updateProject(best.ID, func(p *Project) { p.activity.eventTurn = s.id })
		m.streams = withRow(m.streams, -1, s)
		*fx = append(*fx, effect{run: request{id: s.id, at: at, op: streamOp, stream: s.key, after: s.after, snapshot: true}})
	}
}

func (m *Model) eventSnapshotWake() Stamp {
	var wake Stamp
	if m.activity.enabled && m.eventSnapshotSlots() > 0 {
		m.eventSnapshotCandidates(func(p Project, _ uint64) { wake = earlier(wake, p.activity.eventDue) })
	}
	return wake
}

func (m *Model) cancelEventSnapshot(i int, fx *[]effect) {
	discardAttempt(fx, m.streams[i].id)
	m.streams = without(m.streams, i)
}

func (m *Model) pruneEventSnapshots(at Stamp, fx *[]effect) {
	for i := len(m.streams) - 1; i >= 0; i-- {
		s := m.streams[i]
		if s.snapshot && (!m.wantsEvents(s.key.project) || m.projectIndex(s.key.project) < 0) {
			m.cancelEventSnapshot(i, fx)
		}
	}
	for _, p := range m.Projects {
		if p.activity.eventPending != 0 && !m.wantsEvents(p.ID) {
			m.detachEventGap(p.Timeline.Ref, at, fx)
		}
	}
}

func (m *Model) stopEventSnapshots(at Stamp, fx *[]effect) {
	for i := len(m.streams) - 1; i >= 0; i-- {
		if m.streams[i].snapshot {
			m.cancelEventSnapshot(i, fx)
		}
	}
	for _, p := range m.Projects {
		if p.activity.eventPending != 0 {
			m.detachEventGap(p.Timeline.Ref, at, fx)
		}
	}
}

func (m *Model) detachEventGap(ref ConvRef, at Stamp, fx *[]effect) {
	m.updateProject(ref.Project, func(p *Project) { p.activity.eventPending = 0 })
	if m.shown(ref) {
		return
	}
	i := indexBy(m.reads, readKey{kind: gapCall, conv: ref}, func(r readTask) readKey { return r.key })
	if i >= 0 && m.reads[i].id != 0 {
		r := m.reads[i]
		discardAttempt(fx, r.id)
		r.id, r.due = 0, at
		m.reads = withRow(m.reads, i, r)
	}
}

func (m *Model) acceptEventSnapshot(i int, s streamState, f streamFrame, at Stamp, fx *[]effect) {
	m.cancelEventSnapshot(i, fx)
	ref := s.ref()
	if !m.timelineAlias(ref) {
		// The reader might have opened the log before we learned its address.
		// Keep that document and its live authority; the snapshot adds entries.
		c, _ := m.conv(ref)
		c.Ref = ref
		m.updateProject(ref.Project, func(p *Project) { p.Timeline = c })
	}
	if c, _ := m.conv(ref); c.StreamLive {
		f.parts &= partEntries | partBefore
	}
	m.window(s, f, at, fx)
	m.updateProject(ref.Project, func(p *Project) {
		p.activity.eventFailures, p.activity.eventDue = 0, Stamp{}
		if !p.Timeline.Gap.Pending {
			p.activity.events = s.basis
		} else {
			p.activity.eventPending = s.basis
		}
	})
	if c, _ := m.conv(ref); c.Gap.Pending {
		if m.findGap(ref) < 0 {
			// A compact open can be waiting for its first held position. The
			// full timeline can instead repair from the known lower bound.
			m.updateConv(ref, func(c *Conv) {
				g := c.Gap
				c.Gap = Gap{}
				m.queueGap(c, g.After, g.Before, at)
			})
		}
		m.queue(readKey{kind: gapCall, conv: ref}, at)
	}
}

func (m *Model) eventSnapshotFailed(i int, e streamEnd, at Stamp, fx *[]effect) {
	id := m.streams[i].key.project
	m.cancelEventSnapshot(i, fx)
	if e.refusal.Code == "unauthorized" {
		m.unauthorized(e.refusal, at)
	}
	m.retryEventSnapshot(id, e.refusal, at)
}

func (m *Model) retryEventSnapshot(id ProjectID, refusal Refusal, at Stamp) {
	m.updateProject(id, func(p *Project) {
		p.Timeline.StreamRefusal = refusal
		p.activity.eventPending = 0
		p.activity.eventDue = later(at, retryMS(p.activity.eventFailures))
		p.activity.eventFailures = min(5, p.activity.eventFailures+1)
	})
}

func (m *Model) eventGapEnabled(ref ConvRef) bool {
	if !m.activity.enabled || !m.timelineAlias(ref) || m.shown(ref) {
		return true
	}
	return m.Projects[m.projectIndex(ref.Project)].activity.eventPending != 0
}

func (m *Model) isEventGap(ref ConvRef) bool {
	return m.activity.enabled && m.timelineAlias(ref) && m.Projects[m.projectIndex(ref.Project)].activity.eventPending != 0
}

// A moving timeline boundary names a real missing position. An empty
// history reply (or one that stops short) cannot certify that boundary.
func (m *Model) validateEventGap(ref ConvRef, v readResult) readResult {
	h, ok := v.value.(historyRead)
	if ok && m.isEventGap(ref) && !slices.ContainsFunc(h.Entries, func(e Entry) bool { return e.ID == m.gaps[m.findGap(ref)].before }) {
		return readResult{message: "The server did not reach the event gap boundary."}
	}
	return v
}

func (m *Model) finishEventGap(ref ConvRef, success bool, at Stamp) {
	if !m.timelineAlias(ref) {
		return
	}
	p := m.Projects[m.projectIndex(ref.Project)]
	if p.activity.eventPending == 0 {
		return
	}
	if !success {
		m.retryEventSnapshot(ref.Project, Refusal{}, at)
	} else if !p.Timeline.Gap.Pending {
		m.updateProject(ref.Project, func(p *Project) {
			p.activity.events, p.activity.eventPending = p.activity.eventPending, 0
		})
	}
}
