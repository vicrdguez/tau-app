package client

import (
	"context"
	"errors"
)

var errProbeComplete = errors.New("open probe received its first frame")

// A probe is a read attempt, not a watched stream. It uses the same wire
// protocol and decoder, but publishes no transcript, liveness or retry facts.
func probeRun(ctx context.Context, w *wireTransport, r request) event {
	ctx, cancel := context.WithTimeout(ctx, wireCallTimeout)
	defer cancel()
	ref := r.key.conv
	r.stream = streamKey{kind: openStream, project: ref.Project, conv: ref.ID}
	var result readResult
	end := w.stream(ctx, r.name(), r.encode(), func(u wireUpdate) error {
		f, err := projectFrame(r, u)
		if err != nil {
			return err
		}
		c := f.window.Conv
		switch r.key.kind {
		case failureProbe:
			if conclusiveFailure(c.Live) {
				result.value = c.Live.State
			}
		case homeModelProbe:
			if c.Live.State == Running && c.Agent.Model != "" {
				result.value = c.Agent.Model
			}
		}
		return errProbeComplete // exits the wire loop and closes the body before posting
	}, nil)
	if end.err == errProbeComplete {
		return result
	}
	if end.reason == wireEndRevoked {
		return streamEnd{reason: end.reason}
	}
	return failedRead(end.reply)
}

func conclusiveFailure(live Live) bool {
	return live.Reason != "" && (live.State == Failed || live.State == Stopped)
}

func (r ConvRow) summaryFailure() RunState {
	switch r.runFailureReason {
	case "":
		return UnknownRunState
	case "aborted":
		return Stopped
	default:
		return Failed
	}
}

// rows is the fresh backing array for this project's completed poll. Only
// unchanged, ambiguous failures can retain a legacy classification or probe.
func (m *Model) reconcileFailureProbes(project ProjectID, rows []ConvRow, at Stamp, fx *[]effect) {
	prior := make(map[ConvRef]ConvRow)
	for _, row := range m.Conversations {
		if row.Ref.Project == project && row.polledFailed && row.runFailureReason == "" {
			prior[row.Ref] = row
		}
	}
	probes := make(map[ConvRef]bool) // ref -> raw row unchanged, may keep an in-flight probe
	for i := range rows {
		r := &rows[i]
		if r.State != Failed {
			continue
		}
		r.polledFailed = true
		if c, ok := m.conv(r.Ref); ok && c.StreamLive {
			r.State, r.failureConfirmed = c.Live.State, conclusiveFailure(c.Live)
			continue
		}
		if state := r.summaryFailure(); state != UnknownRunState {
			r.State = state
			continue
		}
		old, existed := prior[r.Ref]
		unchanged := existed && old.Name == r.Name && old.Owner == r.Owner && old.assignedModel == r.assignedModel
		if unchanged && old.failureConfirmed {
			r.State, r.failureConfirmed = old.State, true
			continue
		}
		if m.session.probeOpen {
			probes[r.Ref] = unchanged
		}
	}
	m.dropProbes(failureProbe, fx, func(ref ConvRef) bool { return ref.Project == project && !probes[ref] })
	for _, row := range rows {
		if _, needed := probes[row.Ref]; needed {
			m.queue(readKey{kind: failureProbe, conv: row.Ref}, at)
		}
	}
}

func (m *Model) dropProbes(kind readKind, fx *[]effect, drop func(ConvRef) bool) {
	m.reads = filterRows(m.reads, func(r readTask) bool {
		if r.key.kind != kind || !drop(r.key.conv) {
			return true
		}
		if r.id != 0 {
			*fx = append(*fx, effect{cancel: r.id})
		}
		return false
	})
}

func (m *Model) setPolledFailure(ref ConvRef, state RunState, confirmed bool) {
	for i, row := range m.Conversations {
		if row.Ref == ref && row.polledFailed {
			if row.State != state || row.failureConfirmed != confirmed {
				row.State, row.failureConfirmed = state, confirmed
				m.Conversations = withRow(m.Conversations, i, row)
			}
			return
		}
	}
}
