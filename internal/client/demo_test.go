package client_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

// Advance as an event loop would: timers created by a callback are relative
// to that callback's time, even when the test advances across several frames.
type demoTimer struct {
	at  time.Time
	run func()
}

type demoLoop struct {
	now    time.Time
	timers []*demoTimer
}

func (l *demoLoop) after(delay time.Duration, run func()) func() {
	t := &demoTimer{l.now.Add(delay), run}
	l.timers = append(l.timers, t)
	return func() { t.run = nil }
}

func (l *demoLoop) advance(span time.Duration) {
	end := l.now.Add(span)
	for {
		var next *demoTimer
		for _, t := range l.timers {
			if t.run != nil && !t.at.After(end) && (next == nil || t.at.Before(next.at)) {
				next = t
			}
		}
		if next == nil {
			l.now = end
			return
		}
		l.now = next.at
		run := next.run
		next.run = nil
		run()
	}
}

var (
	notes4  = client.ConvRef{Project: "notes-cli", ID: 4}
	render3 = client.ConvRef{Project: "render-core", ID: 3}
	render7 = client.ConvRef{Project: "render-core", ID: 7}
	design2 = client.DecisionRef{Project: "render-core", ID: "w1:3:design#2"}
)

func demoHarness(t *testing.T, offset time.Duration, scenario client.DemoScenario) (*demoLoop, *client.Client, *client.Model) {
	t.Helper()
	_, server, clock, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	l := &demoLoop{now: clock.Add(offset)}
	m := new(client.Model)
	env := client.Env{
		Now: func() time.Time { return l.now }, After: l.after, Local: server,
		Post:   func(func()) { t.Fatal("the demo used Post instead of the event-loop timer") },
		Commit: func(apply func(*client.Model)) { apply(m) },
	}
	var c *client.Client
	if scenario == client.DemoNormal {
		c = client.Demo(design.Fixture, env)
	} else {
		c = client.DemoWithScenario(design.Fixture, env, scenario)
	}
	t.Cleanup(c.Close)
	return l, c, m
}

func demoOpen(t *testing.T, m *client.Model, ref client.ConvRef) client.Conv {
	t.Helper()
	for _, c := range m.Open {
		if c.Ref == ref {
			return c
		}
	}
	t.Fatalf("no open conversation %v", ref)
	return client.Conv{}
}

func demoDetail(t *testing.T, m *client.Model, ref client.DecisionRef) client.Decision {
	t.Helper()
	for _, d := range m.Decisions {
		if d.Ref == ref {
			return d
		}
	}
	t.Fatalf("no decision detail %v: %+v", ref, m.Decisions)
	return client.Decision{}
}

func TestFM13FC14DemoReadsFixtureAndReplaysLaterInOrder(t *testing.T) {
	l, c, m := demoHarness(t, 0, client.DemoNormal)
	c.SetFocused(true)
	c.Show(client.Stage, notes4)
	c.Show(client.Peek, render3)
	c.Watch(design2)
	if m.Link.State != client.Connecting || m.InboxAt.Present || len(m.Projects) != 0 {
		t.Fatal("demo delivered data before the event loop advanced")
	}
	l.advance(100 * time.Millisecond)
	if m.Link.State != client.LiveLink || len(m.Inbox) != 3 || m.Inbox[0].Ref != design2 {
		t.Fatalf("first inbox: %+v, %+v", m.Link, m.Inbox)
	}
	if text, ok := m.FirstInput(client.ConvRef{Project: "notes-cli", ID: 2}); !ok || text != "Add a `--json` flag to `notes list` so scripts can read the output." {
		t.Fatalf("the paired device's first input cache was lost: %q (%v)", text, ok)
	}
	var ids []client.ConversationID
	for _, row := range m.Conversations {
		if row.Ref.Project == "render-core" {
			ids = append(ids, row.Ref.ID)
		}
		if row.Ref == render7 && (row.Name != "Event log retention" || !row.Owner.Present || row.Owner.Conv != 3) {
			t.Fatalf("lost conversation name or owner in poll: %+v", row)
		}
		if row.Ref == (client.ConvRef{Project: "render-core", ID: 8}) && (!row.Owner.Present || row.Owner.Conv != 3 || row.Owner.Task != 24) {
			t.Fatalf("lost owner on second page: %+v", row)
		}
	}
	if !slices.Equal(ids, []client.ConversationID{8, 7, 6, 5, 4, 3, 2}) {
		t.Fatalf("render-core pages: %v", ids)
	}
	before := demoOpen(t, m, notes4)
	if len(before.Queue) != 1 || before.Queue[0].ID != 31 || len(before.Tools) != 1 || strings.Contains(before.Tools[0].Output, "nested twice") {
		t.Fatalf("not the recorded first frame: %+v %+v", before.Queue, before.Tools)
	}
	basis := demoDetail(t, m, design2)
	if basis.Basis != 34 || !strings.Contains(basis.Text, "```mermaid\nflowchart") || strings.Count(basis.Text, "```mermaid") != 2 || !strings.Contains(basis.Text, "A --> )") {
		t.Fatalf("decision basis missing the valid and broken fence: %+v", basis)
	}
	stage := demoOpen(t, m, render3)
	if stage.Name != "Export the event log" {
		t.Fatalf("first open name %q", stage.Name)
	}
	l.advance(time.Second)
	if len(m.Inbox) != 2 || demoOpen(t, m, render3).Name != "NDJSON event log export" {
		t.Fatalf("first later frame did not remove one decision and rename the open conversation: %+v", m.Inbox)
	}
	tool := demoOpen(t, m, notes4).Tools[0].Output
	if !strings.Contains(tool, "nested twice") || strings.Contains(tool, "tests 4") {
		t.Fatalf("first output update: %q", tool)
	}
	l.advance(2 * time.Second)
	after := demoOpen(t, m, notes4)
	if len(after.Tools) != 0 || !slices.ContainsFunc(after.Entries, func(e client.Entry) bool { return e.ID == 22 && e.Kind == client.Result && !e.IsError }) {
		t.Fatal("the finished tool never replaced its running output")
	}
	if demoDetail(t, m, design2).Status != "superseded" {
		t.Fatal("the open decision was not superseded")
	}
	l.advance(3 * time.Second)
	after = demoOpen(t, m, notes4)
	if len(after.Queue) != 0 || !slices.ContainsFunc(after.Entries, func(e client.Entry) bool { return e.ID == 23 && e.Kind == client.Input }) || len(after.Tail) != 1 || !strings.Contains(after.Tail[0].Text, "`NOTES_CONFIG`") {
		t.Fatalf("steer was not placed or tail not updated: queue=%+v tail=%+v", after.Queue, after.Tail)
	}
	// #23 needs only protocol facts. This closes a six-second turn in the
	// shared recording; the demo must not compute a summary or move its time.
	c.Show(client.Stage, client.ConvRef{Project: "render-core", ID: 8})
	l.advance(100 * time.Millisecond)
	closed := demoOpen(t, m, client.ConvRef{Project: "render-core", ID: 8})
	if len(closed.Entries) != 2 || !closed.Entries[0].At.Present || !closed.Entries[1].At.Present || !closed.Entries[1].Finished || closed.Entries[1].At.Millis-closed.Entries[0].At.Millis != 6000 || closed.Live.State != client.Idle {
		t.Fatalf("finished turn facts: %+v", closed)
	}
}

func TestDemoCancelsReplacedAndClosedStreamsWithoutAffectingPeek(t *testing.T) {
	l, c, m := demoHarness(t, 0, client.DemoNormal)
	c.Show(client.Stage, render7)
	c.Show(client.Peek, notes4)
	l.advance(500 * time.Millisecond)
	first := demoOpen(t, m, render7).Tail[0].Text
	c.Show(client.Stage, render3)
	l.advance(700 * time.Millisecond)
	if demoOpen(t, m, render7).Tail[0].Text != first || !strings.Contains(demoOpen(t, m, notes4).Tools[0].Output, "nested twice") {
		t.Fatal("replaced stage kept delivering or canceled peek as well")
	}
	c.Show(client.Stage, render7)
	l.advance(500 * time.Millisecond)
	if demoOpen(t, m, render7).Tail[0].Text != first {
		t.Fatal("new stage got the old attempt's later frame")
	}
	l.advance(600 * time.Millisecond)
	if !strings.Contains(demoOpen(t, m, render7).Tail[0].Text, "every client") {
		t.Fatal("new stage did not receive its own later frame")
	}
	c.Close()
	seen := m.InboxAt
	peek := demoOpen(t, m, notes4)
	l.advance(time.Minute)
	if m.InboxAt != seen || !slices.Equal(demoOpen(t, m, notes4).Tools, peek.Tools) || !slices.Equal(demoOpen(t, m, notes4).Entries, peek.Entries) {
		t.Fatal("demo delivered after Close")
	}
}

func TestFT3FT4DemoChartAtFixtureClockAndShiftedClock(t *testing.T) {
	for _, offset := range []time.Duration{0, 24*time.Hour + 7*time.Second} {
		t.Run(offset.String(), func(t *testing.T) {
			l, c, m := demoHarness(t, offset, client.DemoNormal)
			chart := client.Query{Project: "render-core", Metric: "pi.durable.phase.duration", Range: client.Hours24}
			scratch := client.Query{Project: "scratch", Metric: chart.Metric, Range: chart.Range}
			empty := client.Query{Project: "forecasts", Metric: chart.Metric, Range: chart.Range}
			c.SetFocused(true)
			c.WatchMetrics([]client.Query{chart, scratch, empty})
			l.advance(100 * time.Millisecond)
			for _, q := range []client.Query{chart, scratch, empty} {
				i := slices.IndexFunc(m.Metrics, func(s client.Series) bool { return s.Query == q })
				if i < 0 {
					t.Fatalf("missing chart %v", q)
				}
				s := m.Metrics[i]
				switch q {
				case chart:
					at := int64(1794648000000)
					if offset != 0 {
						at += 86410000
					}
					if len(s.Samples) != 61 || s.Unit != "ms" || !slices.ContainsFunc(s.Samples, func(v client.Sample) bool {
						return v.At.Millis == at && v.Count == 5 && v.Sum.Missing && v.Min.Missing && v.Max.Missing
					}) {
						t.Fatalf("lost fixture metric rows or null bucket: %d (%s)", len(s.Samples), s.Unit)
					}
				case scratch:
					if s.Refusal.Code != "telemetry_unavailable" {
						t.Fatalf("scratch: %+v", s)
					}
				case empty:
					if len(s.Samples) != 0 || s.Refusal.Code != "" || !s.ReceivedAt.Present {
						t.Fatalf("empty chart: %+v", s)
					}
				}
			}
		})
	}
}

func TestDemoScenarioOpenFenceAndOwnerEdges(t *testing.T) {
	l, c, m := demoHarness(t, 0, client.DemoStreaming)
	c.Show(client.Stage, render7)
	l.advance(100 * time.Millisecond)
	if text := demoOpen(t, m, render7).Tail[0].Text; strings.Count(text, "```") != 1 || !strings.Contains(text, "```mermaid\nflowchart") {
		t.Fatalf("expected an open stream fence: %q", text)
	}
	l.advance(time.Second)
	if text := demoOpen(t, m, render7).Tail[0].Text; strings.Count(text, "```") != 2 {
		t.Fatalf("expected the stream to close the fence: %q", text)
	}

	l, c, m = demoHarness(t, 0, client.DemoOwnerEdges)
	c.SetFocused(true)
	l.advance(100 * time.Millisecond)
	for id, owner := range map[client.ConversationID]client.ConversationID{2: 99, 3: 4, 4: 3} {
		ref := client.ConvRef{Project: "render-core", ID: id}
		if !slices.ContainsFunc(m.Conversations, func(r client.ConvRow) bool { return r.Ref == ref && r.Owner.Present && r.Owner.Conv == owner }) {
			t.Fatalf("missing edge %d -> %d", id, owner)
		}
	}
}

func TestFC5DemoHistoryPagesGapOnlyAfterReopen(t *testing.T) {
	l, c, m := demoHarness(t, 0, client.DemoGap)
	c.Show(client.Stage, render3)
	l.advance(100 * time.Millisecond)
	if es := demoOpen(t, m, render3).Entries; len(es) != 3 || es[0].ID != 34 {
		t.Fatalf("first open fetched earlier history: %+v", es)
	}
	c.Older(render3)
	l.advance(100 * time.Millisecond)
	if es := demoOpen(t, m, render3).Entries; len(es) != 17 || es[0].ID != 2 {
		t.Fatalf("Older did not fetch the recorded preceding entries: %+v", es)
	}
	c.Show(client.Stage, render7)
	l.advance(100 * time.Millisecond)
	if es := demoOpen(t, m, render7).Entries; len(es) != 6 || es[5].ID != 45 {
		t.Fatalf("wrong initial gap setup: %+v", es)
	}
	c.Reconnect()
	l.advance(100 * time.Millisecond)
	conv := demoOpen(t, m, render7)
	if conv.Gap.Pending || len(conv.Entries) != 166 || conv.Entries[6].ID != 56 || conv.Entries[115].ID != 165 || conv.Entries[165].ID != 215 {
		t.Fatalf("gap did not join the retained, history and reopen windows: gap=%+v entries=%d", conv.Gap, len(conv.Entries))
	}
}

func TestFC7DemoStreamEndsAndHeartbeat(t *testing.T) {
	l, c, m := demoHarness(t, 0, client.DemoNormal)
	c.Show(client.Stage, notes4)
	l.advance(time.Minute)
	if m.Link.State != client.LiveLink || !demoOpen(t, m, notes4).StreamLive || len(demoOpen(t, m, notes4).Queue) != 0 {
		t.Fatal("quiet demo streams expired instead of staying live")
	}

	l, c, m = demoHarness(t, 0, client.DemoRevoked)
	l.advance(100 * time.Millisecond)
	if m.Link.State != client.LiveLink {
		t.Fatal("revoked before the first frame")
	}
	l.advance(time.Second)
	seen := m.InboxAt
	c.Reconnect()
	l.advance(time.Minute)
	if m.Link.State != client.Revoked || m.InboxAt != seen {
		t.Fatal("reconnect did not stay revoked")
	}

	l, _, m = demoHarness(t, 0, client.DemoStopping)
	l.advance(1100 * time.Millisecond)
	if m.Link.State != client.Retrying || m.Link.EndReason != "stopping" {
		t.Fatalf("not retrying after stopping: %+v", m.Link)
	}
	l.advance(time.Second)
	if m.Link.State != client.LiveLink {
		t.Fatalf("did not reopen after first backoff: %+v", m.Link)
	}
}

func TestDemoStreamRejectsPartialReplacementAndInvalidBatch(t *testing.T) {
	for _, tc := range []struct {
		name, script, notice string
		received             bool
	}{
		{"mixed first frame", `{"first":{"ops":[["r",{}],["s",["p"],{}]]}}`,
			"demo stream did not begin with a replacement", false},
		{"invalid later batch", `{"first":` + openInbox + `,"later":[{"ops":[["d",["p"]],["d",[]]]}]}`,
			"chord op 1: invalid op shape", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, server, clock, err := client.DemoProfile(design.Fixture)
			if err != nil {
				t.Fatal(err)
			}
			var root, streams map[string]json.RawMessage
			if err := json.Unmarshal(design.Fixture, &root); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(root["streams"], &streams); err != nil {
				t.Fatal(err)
			}
			streams["inbox"] = json.RawMessage(tc.script)
			root["streams"], err = json.Marshal(streams)
			if err != nil {
				t.Fatal(err)
			}
			replay, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			l := &demoLoop{now: clock}
			var m client.Model
			c := client.Demo(replay, client.Env{
				Local: server, Now: func() time.Time { return l.now }, After: l.after,
				Commit: func(apply func(*client.Model)) { apply(&m) },
			})
			defer c.Close()
			l.advance(20 * time.Millisecond)
			seen := m.InboxAt
			if seen.Present != tc.received || m.InboxLive() != tc.received {
				t.Fatalf("unexpected initial inbox receipt %v (live: %v)", seen, m.InboxLive())
			}
			l.advance(time.Second)
			if m.InboxLive() || m.InboxAt != seen ||
				!slices.ContainsFunc(m.Notices, func(n client.Notice) bool { return n.Code == "stream-cut" && n.Message == tc.notice }) {
				t.Fatalf("bad frame did not end the inbox attempt: at=%v, notices=%+v", m.InboxAt, m.Notices)
			}
			if tc.received && (len(m.Inbox) != 1 || m.Inbox[0].Ref != writeDecision) {
				t.Fatalf("invalid batch changed the last good inbox: %+v", m.Inbox)
			}
		})
	}
}

func TestDemoProfileSeedsAndPersistsInMemory(t *testing.T) {
	p, s, clock, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if clock.UnixMilli() != 1794674400000 || s.Device() != "laptop" || s.URL() != "https://tau.tail4e2f.ts.net" {
		t.Fatalf("pair or fixture clock: %s %s %v", s.URL(), s.Device(), clock)
	}
	read := func(server local.Server, doc local.Document) []byte {
		t.Helper()
		b, err := server.Read(doc)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if data := read(s, local.Outbox); data != nil {
		t.Fatalf("outbox should be imported by the first Demo session, not by creating the profile: %s", data)
	}
	loop := &demoLoop{now: clock}
	var m client.Model
	c := client.Demo(design.Fixture, client.Env{Local: s, After: loop.after, Now: func() time.Time { return loop.now }, Commit: func(f func(*client.Model)) { f(&m) }})
	t.Cleanup(c.Close)
	for doc, text := range map[local.Document]string{
		local.Workspace: `"w1:3:design#2"`, local.Start: `"w1"`, local.Notes: `Measure it on the render-core store`,
		local.Metrics: `"pi.durable.phase.duration"`, local.Outbox: `r-01JCV8Q6W3M2`, local.Labels: `Add a`, local.Places: `conversation render-core/7`,
		local.Home: `1794659400000`, local.ComposerDrafts: `notes-cli/4`,
	} {
		if b := read(s, doc); !json.Valid(b) || !strings.Contains(string(b), text) {
			t.Fatalf("missing %q in %s: %s", text, doc, b)
		}
	}
	var saved struct {
		Device string
		Rows   []struct {
			ID, Call, State, Body string
			At                    client.Stamp
		}
	}
	var recorded struct {
		Local struct {
			Outbox []struct{ Body json.RawMessage }
		}
	}
	if err := json.Unmarshal(design.Fixture, &recorded); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(read(s, local.Outbox), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Device != "laptop" || len(saved.Rows) != 1 {
		t.Fatalf("not the native outbox snapshot: %+v", saved)
	}
	row := saved.Rows[0]
	if row.ID != "w-01JCV8Q6W3M2" || row.Call != "input" || row.State != "done" || row.At != (client.Stamp{Millis: 1794674391000, Present: true}) || row.Body != string(recorded.Local.Outbox[0].Body) {
		t.Fatal("native outbox must retain the exact request body, state and recorded time")
	}
	if settings, err := p.Settings(); err != nil || settings.Values["theme"] != "tau-ink" {
		t.Fatalf("demo theme: %+v %v", settings, err)
	}
	if err := s.Write(local.ComposerDrafts, []byte(`{"notes-cli/4":"new draft"}`)); err != nil {
		t.Fatal(err)
	}
	reopened, ok, err := p.Current()
	if err != nil || !ok || string(read(reopened, local.ComposerDrafts)) != `{"notes-cli/4":"new draft"}` {
		t.Fatalf("did not reopen paired memory server: %v", err)
	}
	_, fresh, _, err := client.DemoProfile(design.Fixture)
	if err != nil || strings.Contains(string(read(fresh, local.ComposerDrafts)), "new draft") {
		t.Fatal("demo profiles leaked into each other")
	}
}
