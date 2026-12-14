package client

import "maps"

// Show opens the stage or peek stream. A zero ref releases that slot, but
// retains its last received state for the next open. Use ShowServerChat for
// the server-scoped assistant, not a Show with its routing address.
func (c *Client) Show(slot Slot, ref ConvRef) {
	if slot == Stage || slot == Peek {
		c.dispatch(command{kind: show, slot: slot, conv: ref})
	}
}

// Watch refreshes the displayed decision (zero releases the watch).
func (c *Client) Watch(ref DecisionRef) {
	c.dispatch(command{kind: watchDecision, decision: ref})
}

// ReadDecision requests one cached detail per ref for this session without
// changing Watch or lifting a write authorization fence. The result joins
// Decisions, Choices and Notes in the Model.
// Repeated declarations, including from store observers, do not start new reads.
func (c *Client) ReadDecision(ref DecisionRef) {
	if c.closed || !validDecision(ref) || c.requestedDecisions[ref] {
		return
	}
	if c.requestedDecisions == nil {
		c.requestedDecisions = make(map[DecisionRef]bool)
	}
	c.requestedDecisions[ref] = true
	c.env.Post(func() { c.dispatch(command{kind: readDecisionOnce, decision: ref}) })
}

// Older pages backwards for a transcript, including the event log of a project.
func (c *Client) Older(ref ConvRef) { c.dispatch(command{kind: older, conv: ref}) }

// WatchMetrics declares the entire visible set. Repeating a set, in any
// order, does not restart its requests or change their refresh times.
func (c *Client) WatchMetrics(queries []Query) {
	// This may be called every frame. Suppress equal declarations at the
	// boundary so they don't even republish the store.
	set := make(map[Query]bool, len(queries))
	order := make([]Query, 0, len(queries))
	for _, q := range queries {
		if q.Project != "" && q.Project != serverChatProject && q.Metric != "" && metricCadence(q.Range) != 0 && !set[q] {
			set[q] = true
			order = append(order, q)
		}
	}
	if maps.Equal(set, c.declaredMetrics) {
		return
	}
	c.declaredMetrics = set
	c.dispatch(command{kind: watchMetrics, queries: order, querySet: set})
}

// WantLabel asks for the first input of an unnamed conversation when drawn.
func (c *Client) WantLabel(ref ConvRef) { c.dispatch(command{kind: wantLabel, conv: ref}) }

// RefreshCatalogue rereads the projects, extensions, models and telemetry.
func (c *Client) RefreshCatalogue() { c.dispatch(command{kind: catalogue}) }

// ReadOptions refreshes the option schema and values for a project.
func (c *Client) ReadOptions(project ProjectID) {
	c.dispatch(command{kind: optionsNow, project: project})
}

func (c *Client) SetFocused(focused bool) {
	c.dispatch(command{kind: focus, focused: focused})
}

// Reconnect also handles wake from sleep. Streams resume from the newest held
// entry before any unrepaired gap. Facts from previous attempts are invalidated.
func (c *Client) Reconnect() { c.dispatch(command{kind: reconnect}) }

func (c *Client) Close() {
	if c.closed {
		return
	}
	c.dispatch(command{kind: closeSession})
	c.closed = true
}
