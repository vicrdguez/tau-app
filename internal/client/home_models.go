package client

import "maps"

// WatchHomeModels replaces desktop Home's set of visible individual model
// slots. Leaving Home, losing the slots or hiding the view declares no demand.
func (c *Client) WatchHomeModels(refs []ConvRef) {
	set := make(map[ConvRef]bool, len(refs))
	var order []ConvRef
	for _, ref := range refs {
		if validConv(ref) && !ref.IsServerChat() && !set[ref] {
			set[ref] = true
			order = append(order, ref)
		}
	}
	if !maps.Equal(c.declaredHomeModels, set) {
		c.declaredHomeModels = set
		c.dispatch(command{kind: watchHomeModels, homeRefs: order})
	}
}

type homeModel struct {
	ref   ConvRef
	model ModelID
}

// HomeModelProbesAvailable reports whether this session can take live
// one-shot snapshots. Demo never advertises that capability.
func (m *Model) HomeModelProbesAvailable() bool { return m.session.probeOpen }

// HomeModel is a display hint only. A live watch wins even without a
// model, then the latest complete poll, then a legacy held or probed model.
func (m *Model) HomeModel(ref ConvRef) ModelID {
	c, _ := m.conv(ref)
	if c.StreamLive {
		return c.Agent.Model
	}
	if row := polledRow(m.Conversations, ref); row.State == Running && row.assignedModel != "" {
		return row.assignedModel
	}
	if !m.session.probeOpen {
		return c.Agent.Model
	}
	if i := m.homeModelIndex(ref); i >= 0 {
		return m.homeModels[i].model
	}
	return ""
}

func (m *Model) homeModelIndex(ref ConvRef) int {
	return indexBy(m.homeModels, ref, func(h homeModel) ConvRef { return h.ref })
}

func (m *Model) watchHomeModels(refs []ConvRef, at Stamp, fx *[]effect) {
	next := make([]homeModel, 0, len(refs))
	keep := make(map[ConvRef]bool, len(refs))
	for _, ref := range refs {
		keep[ref] = true
		if i := m.homeModelIndex(ref); i >= 0 {
			next = append(next, m.homeModels[i])
			continue
		}
		next = append(next, homeModel{ref: ref})
		m.queueHomeModel(polledRow(m.Conversations, ref), at)
	}
	m.dropProbes(homeModelProbe, fx, func(ref ConvRef) bool { return !keep[ref] })
	m.homeModels = next
}

func (m *Model) queueHomeModel(row ConvRow, at Stamp) {
	if !m.session.focused || !m.session.ready || !m.session.probeOpen || row.State != Running || row.assignedModel != "" {
		return
	}
	if c, ok := m.conv(row.Ref); !ok || !c.StreamLive {
		m.queue(readKey{kind: homeModelProbe, conv: row.Ref}, at)
	}
}

// When the watch leaves a visible row with no list model, keep only the
// current watched value as we resume probing; the pre-watch hint is obsolete.
func (m *Model) resumeHomeModel(ref ConvRef, at Stamp) {
	i := m.homeModelIndex(ref)
	if i < 0 || !m.session.focused || !m.session.probeOpen {
		return
	}
	c, _ := m.conv(ref)
	row := polledRow(m.Conversations, ref)
	if c.StreamLive || row.State != Running || row.assignedModel != "" {
		return
	}
	if c.Live.State == Running {
		m.homeModels = withRow(m.homeModels, i, homeModel{ref: ref, model: c.Agent.Model})
	}
	m.queueHomeModel(row, at)
}

func (m *Model) pollHomeModels(project ProjectID, prior []ConvRow, at Stamp, fx *[]effect) {
	for _, h := range m.homeModels {
		if h.ref.Project != project {
			continue
		}
		row := polledRow(m.Conversations, h.ref)
		// An unchanged Running observation may retain its hint and any queued
		// or pending open. A changed or removed row cannot inherit either.
		if row != polledRow(prior, h.ref) {
			m.resetHomeModels(fx, func(ref ConvRef) bool { return ref == h.ref })
		}
		m.queueHomeModel(row, at)
	}
}

func (m *Model) resetHomeModels(fx *[]effect, drop func(ConvRef) bool) {
	if len(m.homeModels) == 0 {
		return
	}
	m.dropProbes(homeModelProbe, fx, drop)
	for i, h := range m.homeModels {
		if h.model != "" && drop(h.ref) {
			m.homeModels = withRow(m.homeModels, i, homeModel{ref: h.ref})
		}
	}
}

func (m *Model) probeResult(key readKey, v readResult) {
	// Inconclusive or failed attempts don't schedule retries. The next
	// complete poll can try again. A failed refresh clears its display hint.
	if key.kind == failureProbe {
		state, _ := v.value.(RunState)
		if state == Failed || state == Stopped {
			m.setPolledFailure(key.conv, state, true)
		}
	} else if i := m.homeModelIndex(key.conv); i >= 0 {
		model, _ := v.value.(ModelID)
		m.homeModels = withRow(m.homeModels, i, homeModel{ref: key.conv, model: model})
	}
}
