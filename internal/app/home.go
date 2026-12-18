package app

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/conversations"
	"tau/internal/keys"
	"tau/internal/local"
)

const (
	nothingReceived = "Nothing received from the server yet"
	noEvents        = "No events yet. Bare conversations write none."
	noProjects      = "No projects yet · ␣pb binds one"
)

type hiddenTask struct {
	Project client.ProjectID
	Task    client.TaskID
}

type homeLocal struct {
	Runs   []client.ConvRef `json:"hiddenFailedRuns,omitempty"`
	Faults []hiddenTask     `json:"hiddenFaults,omitempty"`
	Since  sinceBase        `json:"sinceBase"`
}

type sinceBase struct {
	At     *int64                              `json:"at,omitempty"`
	Newest map[client.ProjectID]client.EntryID `json:"newestEvent,omitempty"`
}

// PlaceCounts is the shared Home/sidebar/bottom-bar source. Unknown counts
// must not become zero badges. Filters and the eight-row cap never enter it.
type PlaceCounts struct {
	Needs, Failed, Running, Unknown       int
	NeedsKnown, FailedKnown, RunningKnown bool
	FailedReceived, RunningReceived       bool
}

func (p *ListPlaces) Counts(a *App) PlaceCounts {
	return a.Model.Select(func(m *client.Model) PlaceCounts { return placeCounts(m, p.home.Get()) }).Get()
}

func placeCounts(m *client.Model, h homeLocal) PlaceCounts {
	conv, faults := placeData(m, RouteConversations, ""), placeData(m, RouteFaults, "")
	c := PlaceCounts{
		NeedsKnown: m.InboxAt.Present, RunningKnown: conv.current, FailedKnown: conv.current && faults.current,
		RunningReceived: conv.received, FailedReceived: conv.received || faults.received,
	}
	if c.NeedsKnown {
		for _, d := range m.Inbox {
			if d.Status == "open" {
				c.Needs++
			}
		}
	}
	for _, r := range m.Conversations {
		switch r.State {
		case client.Running:
			c.Running++
		case client.Failed:
			if !slices.Contains(h.Runs, r.Ref) {
				c.Failed++
			}
		}
	}
	for _, p := range m.Projects {
		for _, f := range p.Faults {
			if !slices.Contains(h.Faults, hiddenTask{p.ID, f.Task}) {
				c.Failed++
			}
		}
	}
	for _, w := range m.Outbox {
		if w.State == "unknown" {
			c.Unknown++
		}
	}
	return c
}

func openDecisions(m *client.Model) []client.Decision {
	var out []client.Decision
	for _, d := range m.Inbox {
		if d.Status == "open" {
			out = append(out, d)
		}
	}
	slices.SortStableFunc(out, func(a, b client.Decision) int {
		if a.RequestedAt.Present != b.RequestedAt.Present {
			if a.RequestedAt.Present {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.RequestedAt.Millis, b.RequestedAt.Millis)
	})
	return out
}

func homeRows(m *client.Model, h homeLocal, opts PlaceOptions, counts PlaceCounts) []placeRow {
	var rows []placeRow
	if counts.NeedsKnown {
		for _, d := range openDecisions(m) {
			rows = append(rows, placeRow{key: rowKey{group: needsSection, target: Target{Decision: d.Ref}}, kind: placeNeed, title: placePlain(d.Title), detail: placePlain(string(d.Subject)), project: d.Ref.Project, conv: d.Conv, decision: d.Ref, at: d.RequestedAt})
		}
	} else {
		rows = append(rows, placeNote("inbox-wait", nothingReceived))
	}
	if len(m.Projects) == 0 && m.ProjectsCurrent() {
		return append(rows, placeNote("no-projects", noProjects))
	}
	if counts.NeedsKnown && !counts.FailedReceived && !counts.FailedKnown {
		rows = append(rows, placeNote("poll-wait", nothingReceived))
	}
	showFailed := counts.Failed > 0
	showRunning := counts.Running > 0
	var poll *conversations.Poll
	var hidden map[client.ConvRef]bool
	if showFailed || showRunning {
		poll, hidden = conversations.NewPoll(m), hiddenRuns(h)
	}
	if showFailed {
		rows = append(rows, placeHead(failedSection, fmt.Sprintf("Failed %d", counts.Failed)))
		var failed []placeRow
		faults := faultRows(m, h, "", false, failedSection)
		for _, r := range faults {
			if r.decision.ID != "" {
				failed = append(failed, r)
			}
		}
		for _, r := range poll.FailedRuns(hidden, opts.StartLabel) {
			l := r.Label
			failed = append(failed, placeRow{key: rowKey{group: failedSection, target: Target{Conv: r.Ref}}, kind: placeFailure, title: l.Text, needsLabel: l.NeedsFirstInput, muted: l.Muted, project: r.Ref.Project, conv: r.Ref, state: client.Failed, detail: "run failed", extension: convExtension(m, r.Ref)})
		}
		for _, r := range faults {
			if r.decision.ID == "" {
				failed = append(failed, r)
			}
		}
		rows = append(rows, failed[:min(len(failed), 8)]...)
		var tasks, other int
		for _, r := range failed[min(len(failed), 8):] {
			if r.kind == placeFault {
				tasks++
			} else {
				other++
			}
		}
		if other > 0 {
			rows = append(rows, overflowRow(failedSection, RouteConversations, counted(other, "more failed run")+" · in Conversations"))
		}
		if tasks > 0 {
			rows = append(rows, overflowRow(failedSection, RouteFaults, counted(tasks, "more faulted task")+" · in Faults"))
		}
	}
	if showRunning {
		list := poll.List(conversations.ListOptions{
			Mode: conversations.HomeRunning, Hidden: hidden, ConversationsReady: counts.RunningReceived, StartLabel: opts.StartLabel,
		})
		rows = append(rows, placeHead(runningSection, listCount(list, conversations.HomeRunning)))
		rows = append(rows, changeRows(m, list, "", runningSection)...)
	}
	events := eventRows(m, "", activitySection)
	eventsReady := placeData(m, RouteTimeline, "")
	if len(events) > 0 || eventsReady.current {
		rows = append(rows, placeHead(activitySection, "Activity"))
		rows = append(rows, events[:min(len(events), 12)]...)
		if n := len(events) - 12; n > 0 {
			rows = append(rows, overflowRow(activitySection, RouteTimeline, fmt.Sprintf("%d older in the timeline", n)))
		}
		if len(events) == 0 {
			rows = append(rows, placeNote("no-events", noEvents))
		}
	} else if counts.FailedReceived {
		message := nothingReceived
		if eventsReady.received {
			message = "Waiting for current events"
		}
		rows = append(rows, placeNote("timeline-wait", message))
	}
	return rows
}

func homeTitle(c PlaceCounts) string {
	if !c.NeedsKnown {
		return "Home"
	}
	if c.Needs == 0 {
		return "Nothing needs you"
	}
	return "Needs you"
}

func (p *ListPlaces) updateHome(a *App, h homeLocal) {
	if p.HomeFile.Bound() {
		err := p.homeErr
		if err == nil {
			var raw []byte
			raw, err = json.Marshal(h)
			if err == nil {
				err = p.HomeFile.Write(raw)
			}
		}
		if err != nil {
			a.Say(fmt.Sprintf("Could not save %s on this device: %v", local.Home, err))
			return
		}
	}
	p.home.Set(h)
}

// FaultRestarted hides the old continuation after a done receipt for a
// local send-again. The readback pins the old task before sending; the new
// continuation may already have faulted and must not be hidden.
func (p *ListPlaces) FaultRestarted(a *App, ref client.DecisionRef, previous client.TaskID) {
	if ref.Project == "" || ref.ID == "" || previous == 0 {
		return
	}
	h := p.home.Peek()
	id := hiddenTask{ref.Project, previous}
	if !slices.Contains(h.Faults, id) {
		h.Faults = append(slices.Clone(h.Faults), id)
		p.updateHome(a, h)
	}
}

// Observe window visits and nonfailed poll states even while a different
// page has the stage. Call once at the paired shell root.
func (p *ListPlaces) Observe(a *App) {
	ui.Watch(a.ctx.WindowActive().Get, func(focused, _ bool) { p.WindowFocused(a, focused) })
	clean := a.Model.SelectFunc(func(m *client.Model) []client.ConvRef {
		var out []client.ConvRef
		for _, ref := range p.home.Get().Runs {
			if !m.ConversationsCurrent(ref.Project) {
				continue
			}
			if i := slices.IndexFunc(m.Conversations, func(r client.ConvRow) bool { return r.Ref == ref }); i >= 0 {
				switch m.Conversations[i].State {
				case client.Idle, client.Running, client.Stopped:
					out = append(out, ref)
				}
			}
		}
		return out
	}, slices.Equal)
	remove := func(gone []client.ConvRef) {
		if len(gone) == 0 {
			return
		}
		h := p.home.Peek()
		h.Runs = slices.DeleteFunc(slices.Clone(h.Runs), func(ref client.ConvRef) bool { return slices.Contains(gone, ref) })
		p.updateHome(a, h)
	}
	ui.WatchFunc(clean.Get, func(v, _ []client.ConvRef) { remove(v) }, slices.Equal)
}

type sinceVisit struct {
	Base   client.Stamp
	AwayMS int64
}

// WindowFocused records a device-local base on blur/quit and measures the
// away span once on return. Root calls this alongside Client.SetFocused.
func (p *ListPlaces) WindowFocused(a *App, focused bool) {
	now := p.now(a).UnixMilli()
	h := p.home.Peek()
	if focused {
		if at := h.Since.At; at != nil && now-*at >= int64(5*time.Minute/time.Millisecond) {
			p.away.Set(sinceVisit{client.Stamp{Millis: *at, Present: true}, now - *at})
		}
		return
	}
	p.away.Set(sinceVisit{})
	p.seen.Set(nil)
	h.Since.At = &now
	h.Since.Newest = a.Model.SelectFunc(func(m *client.Model) map[client.ProjectID]client.EntryID {
		ids := make(map[client.ProjectID]client.EntryID)
		for _, project := range m.Projects {
			for _, e := range project.Timeline.Entries {
				ids[project.ID] = max(ids[project.ID], e.ID)
			}
		}
		return ids
	}, maps.Equal).Peek()
	p.updateHome(a, h)
}

func newer(at, base client.Stamp) bool { return at.Present && base.Present && at.Millis > base.Millis }

type sinceFacts struct {
	Decisions, Faults, Events int
	Pending                   bool
}

func sinceOf(m *client.Model, base sinceVisit) sinceFacts {
	var out sinceFacts
	if !base.Base.Present {
		return out
	}
	out.Pending = !m.InboxAt.Present || !placeData(m, RouteFaults, "").current || !placeData(m, RouteTimeline, "").current
	for _, d := range m.Inbox {
		if d.Status == "open" && newer(d.RequestedAt, base.Base) {
			out.Decisions++
		}
	}
	for _, p := range m.Projects {
		for _, f := range p.Faults {
			if newer(f.EndedAt, base.Base) {
				out.Faults++
			}
		}
	}
	for _, e := range eventRows(m, "", activitySection) {
		if newer(e.at, base.Base) {
			out.Events++
		}
	}
	return out
}

func nextPlaceDecision(a *App, _ Run) {
	ref := a.Model.Select(func(m *client.Model) client.DecisionRef {
		if d := openDecisions(m); len(d) > 0 {
			return d[0].Ref
		}
		return client.DecisionRef{}
	}).Peek()
	if ref.ID == "" {
		a.Say("Nothing needs you")
		return
	}
	a.Show(Route{Kind: RouteDecision, Decision: ref})
}

func (v *placeView) decisionMotion(a *App, r Run) {
	if v.kind == RouteHome {
		v.move(a, r, func(row placeRow) bool { return row.kind == placeNeed }, signedPlaceCount(r))
		return
	}
	a.Say("no decision rows here")
}

// Keep the command names with the screen that owns their meaning.
func (v *placeView) homeCommands(run map[keys.CommandID]Handler) {
	run["next.decision"] = nextPlaceDecision
	run["decision.next"] = v.decisionMotion
}
