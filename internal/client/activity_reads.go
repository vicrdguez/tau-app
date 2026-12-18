package client

// Eight shortened the mounted 32-project pass without adding live-reply
// cadence spikes in the burst run. Event snapshots have a separate budget.
const maxProjectRefreshes = 8

func (k readKind) projectStatus() bool { return k == conversationsRead || k == faultsRead }

// RefreshConversations requests a new complete list, even on an unchanged
// activity stamp or while unfocused. A prior attempt cannot supply its receipt.
func (c *Client) RefreshConversations(id ProjectID) {
	if id != "" {
		c.dispatch(command{kind: refreshConversations, project: id})
	}
}

func (m *Model) forceConversations(id ProjectID, at Stamp, fx *[]effect) {
	key := readKey{kind: conversationsRead, project: id}
	m.invalidateRead(key, fx)
	m.updateProject(id, func(p *Project) { p.activity.conversations = 0 })
	m.reads = withRow(m.reads, -1, readTask{key: key, due: at, forced: true, passive: m.activity.enabled})
	if m.projectIndex(id) < 0 {
		m.queue(readKey{kind: projectsRead}, at)
	}
}

func (m *Model) statusCurrent(p Project, kind readKind) bool {
	want := m.activityVersion(p.ID)
	got := p.activity.conversations
	if kind == faultsRead {
		got = p.activity.faults
	}
	return got != 0 && got == want
}

func (m *Model) statusSlots() int {
	free := maxProjectRefreshes
	for _, r := range m.reads {
		if r.id != 0 && r.key.kind.projectStatus() {
			free--
		}
	}
	return free
}

// The least recently started eligible project goes first. In particular,
// while pages drain, churn cannot reinsert that project at the front. An
// explicit read gets priority without sharing a slot with the same project.
func (m *Model) statusCandidates(yield func(Project, readTask, int, uint64)) {
	if !m.activity.enabled {
		return
	}
	for _, p := range m.Projects {
		keys := [2]readKey{{kind: conversationsRead, project: p.ID}, {kind: faultsRead, project: p.ID}}
		i := indexBy(m.reads, keys[0], func(r readTask) readKey { return r.key })
		j := indexBy(m.reads, keys[1], func(r readTask) readKey { return r.key })
		if i >= 0 && m.reads[i].id != 0 || j >= 0 && m.reads[j].id != 0 {
			continue
		}
		version := m.activityVersion(p.ID)
		order := [2]int{0, 1}
		if p.activity.refreshKind == conversationsRead {
			order = [2]int{1, 0}
		}
		for _, n := range order {
			index, k := [2]int{i, j}[n], keys[n]
			r := readTask{key: k}
			if index >= 0 {
				r = m.reads[index]
			}
			if !r.forced && (!m.session.focused || version == 0 || m.statusCurrent(p, k.kind)) {
				continue
			}
			yield(p, r, index, version)
		}
	}
}

func (m *Model) startProjectRefreshes(at Stamp, fx *[]effect) {
	for free := m.statusSlots(); free > 0; free-- {
		var best readTask
		var index int
		var turn, version uint64
		m.statusCandidates(func(p Project, r readTask, i int, v uint64) {
			if r.due.Present && !due(r.due, at) {
				return
			}
			if best.key.project == "" || r.forced && !best.forced || r.forced == best.forced && p.activity.refreshTurn < turn {
				best, index, turn, version = r, i, p.activity.refreshTurn, v
			}
		})
		if best.key.project == "" {
			return
		}
		id := m.nextID()
		best.id, best.activity, best.passive = id, version, true
		m.reads = withRow(m.reads, index, best)
		m.updateProject(best.key.project, func(p *Project) { p.activity.refreshTurn, p.activity.refreshKind = id, best.key.kind })
		*fx = append(*fx, effect{run: request{id: id, op: readOp, at: at, key: best.key}})
	}
}

func (m *Model) statusWake() Stamp {
	var wake Stamp
	if m.activity.enabled && m.statusSlots() > 0 {
		m.statusCandidates(func(_ Project, r readTask, _ int, _ uint64) { wake = earlier(wake, r.due) })
	}
	return wake
}

func (m *Model) finishProjectRefresh(r readTask, success bool, at Stamp) readTask {
	if success {
		r.forced = false
		m.updateProject(r.key.project, func(p *Project) {
			// A receipt still records when the complete read landed, even if
			// activity moved during paging or this was an unverified forced read.
			if r.key.kind == conversationsRead {
				p.activity.conversations = r.activity
			} else {
				p.activity.faults = r.activity
			}
		})
	} else {
		r.due = later(at, retryMS(r.failures))
		r.failures = min(5, r.failures+1)
	}
	return r
}
