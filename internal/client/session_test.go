package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"tau/internal/local"
)

type fakeTimer struct {
	at  time.Time
	run func()
}

type fakeClock struct {
	now    time.Time
	timers []*fakeTimer
}

func (f *fakeClock) after(delay time.Duration, run func()) func() {
	t := &fakeTimer{at: f.now.Add(delay), run: run}
	f.timers = append(f.timers, t)
	return func() { t.run = nil }
}

// A jump changes wall time without giving the event loop a chance to run.
func (f *fakeClock) jump(d time.Duration) { f.now = f.now.Add(d) }
func (f *fakeClock) advance(d time.Duration) {
	f.jump(d)
	for {
		i := slices.IndexFunc(f.timers, func(t *fakeTimer) bool { return t.run != nil && !t.at.After(f.now) })
		if i < 0 {
			return
		}
		run := f.timers[i].run
		f.timers[i].run = nil
		run()
	}
}

type exchange struct {
	req       request
	emit      func(event)
	doc       wireDocument
	started   bool
	cancelled bool
}

func (x *exchange) frame(t *testing.T, raw []byte) {
	t.Helper()
	f, err := parseWireFrame(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.end != "" {
		x.emit(streamEnd{reason: f.end})
		return
	}
	u, err := x.doc.apply(f.ops)
	if err != nil {
		t.Fatal(err)
	}
	u.first = !x.started
	x.started = true
	e, err := projectFrame(x.req, u)
	if err != nil {
		t.Fatal(err)
	}
	x.emit(e)
}

type sessionTest struct {
	*testing.T
	*fakeClock
	*Client
	model    Model
	commits  int
	requests []*exchange
	onCommit func()
}

func sessionHarness(t *testing.T) *sessionTest {
	s := &sessionTest{T: t, fakeClock: &fakeClock{now: time.UnixMilli(1794674400000)}}
	s.Client = newSession(Env{
		Now: func() time.Time { return s.now }, After: s.after,
		Post: func(f func()) { s.after(0, f) },
		Commit: func(f func(*Model)) {
			s.commits++
			f(&s.model)
			if s.onCommit != nil {
				s.onCommit()
			}
		},
	}, func(r request, emit func(event)) func() {
		x := &exchange{req: r, emit: emit}
		s.requests = append(s.requests, x)
		return func() { x.cancelled = true }
	})
	t.Cleanup(s.Close)
	return s
}

func (s *sessionTest) take(name string) *exchange {
	s.Helper()
	for i, r := range s.requests {
		if r.req.name() == name {
			s.requests = slices.Delete(s.requests, i, i+1)
			return r
		}
	}
	var left []string
	for _, r := range s.requests {
		left = append(left, r.req.name())
	}
	s.Fatalf("no %q request; pending %v", name, left)
	return nil
}

func (s *sessionTest) none(names ...string) {
	s.Helper()
	for _, r := range s.requests {
		if slices.Contains(names, r.req.name()) {
			s.Fatalf("unexpected %s: %+v", r.req.name(), r.req)
		}
	}
}

func (s *sessionTest) ready() *exchange {
	s.take("").emit(handshakeResult{ready: true, probeOpen: true})
	return s.take("inbox")
}

func (s *sessionTest) open(ref ConvRef) Conv {
	s.Helper()
	for _, c := range s.model.Open {
		if c.Ref == ref {
			return c
		}
	}
	s.Fatalf("no conversation %v", ref)
	return Conv{}
}

func rawAt(t *testing.T, raw []byte, keys ...string) json.RawMessage {
	t.Helper()
	for _, k := range keys {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		raw = m[k]
		if raw == nil {
			t.Fatalf("fixture lacks %q", k)
		}
	}
	return raw
}

func fixture(t *testing.T, keys ...string) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("../../design/fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	return rawAt(t, raw, keys...)
}

func frames(t *testing.T, stream string) []json.RawMessage {
	t.Helper()
	var a []json.RawMessage
	if err := json.Unmarshal(fixture(t, "streams", stream, "later"), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func (x *exchange) answer(call func(request) wireReply) {
	x.emit(fetchRead(x.req, call))
}
func (x *exchange) reply(raw []byte) {
	x.answer(func(request) wireReply { return parseWireReply(raw) })
}
func result(raw json.RawMessage) wireReply { return wireReply{kind: wireDone, result: raw} }

func TestFC7_RevokedStreamFreezesAllReads(t *testing.T) {
	s := sessionHarness(t)
	i := s.ready()
	i.frame(t, fixture(t, "streams", "inbox", "first"))
	s.Show(Stage, ConvRef{"notes-cli", 4})
	open := s.take("open")
	open.frame(t, fixture(t, "streams", "open notes-cli #4", "first"))
	open.frame(t, fixture(t, "streams", "ends", "revoked"))
	if !i.cancelled || !open.cancelled || s.model.Link.State != Revoked || len(s.model.Inbox) != 3 || s.model.Open[0].StreamLive {
		t.Fatalf("revocation did not freeze all streams: %+v", s.model.Link)
	}
	s.Reconnect()
	s.advance(time.Hour)
	s.none("", "inbox", "open")
}

func TestFC11_UnauthorizedDoesNotRevoke(t *testing.T) {
	s := sessionHarness(t)
	i := s.ready()
	s.take("projects").reply(rawAt(t, fixture(t, "refusals", "unauthorized (revoked)"), "reply"))
	if s.model.Link.State == Revoked || s.model.Authorization != (Refusal{"unauthorized", "Send a valid device token."}) || s.model.ProjectsFailed {
		t.Fatalf("link=%+v refusal=%+v projects failed=%v", s.model.Link, s.model.Authorization, s.model.ProjectsFailed)
	}
	i.emit(streamEnd{})
	s.advance(time.Second)
	s.take("inbox").frame(t, fixture(t, "streams", "inbox", "first"))
	if s.model.Authorization.Code != "" || s.model.Link.State != LiveLink {
		t.Fatal(s.model.Link, s.model.Authorization)
	}
}

func TestInboxFixtureSupersedesWatchedDecision(t *testing.T) {
	s := sessionHarness(t)
	i := s.ready()
	i.frame(t, fixture(t, "streams", "inbox", "first"))
	if !s.model.InboxAt.Present || len(s.model.Inbox) != 3 || s.model.Inbox[0].Ref.Project != "render-core" {
		t.Fatal(s.model.Inbox)
	}
	d := DecisionRef{"render-core", "w1:3:design#2"}
	s.Watch(d)
	x := s.take("decision")
	for n, f := range frames(t, "inbox")[:3] {
		i.frame(t, rawAt(t, f, "frame"))
		if n == 0 && len(s.model.Inbox) != 2 {
			t.Fatal(s.model.Inbox)
		}
	}
	// A late detail response cannot make an inbox-superseded decision open again.
	x.reply(fixture(t, "calls", "decision", "render-core/w1:3:design#2"))
	if len(s.model.Decisions) != 1 || s.model.Decisions[0].Status != "superseded" ||
		s.model.Decisions[0].ReplacedBy.ID != "w1:3:design#3" || !s.model.Decisions[0].HasText {
		t.Fatal(s.model.Decisions)
	}
}

func TestReadDecisionCachesEarlierWithoutReplacingWatch(t *testing.T) {
	s := sessionHarness(t)
	watch := DecisionRef{"p", "current"}
	earlier := DecisionRef{"p", "earlier"}
	s.Watch(watch)
	// Store observers can ask for the same earlier detail during Commit,
	// even before the first handshake or after the detail is published.
	inObserver := false
	s.onCommit = func() {
		if inObserver {
			t.Fatal("ReadDecision committed reentrantly")
		}
		inObserver = true
		s.ReadDecision(earlier)
		inObserver = false
	}
	s.ReadDecision(earlier)
	s.advance(0)
	s.none("decision")
	s.ready().frame(t, []byte(`{"ops":[["r",{}]]}`))

	take := func(ref DecisionRef) *exchange {
		t.Helper()
		x := s.take("decision")
		want := fmt.Sprintf(`{"project":"p","decision":%q}`, ref.ID)
		if body := string(x.req.encode()); body != want {
			t.Fatalf("decision request = %s; want %s", body, want)
		}
		return x
	}
	answer := func(x *exchange, ref DecisionRef, text string) {
		t.Helper()
		x.reply([]byte(fmt.Sprintf(`{"result":{"decision":{"id":%q,"conversation":1,"status":"answered","choices":["yes"],"annotations":[{"text":"note"}]},"text":%q,"then":{"status":"running"}}}`, ref.ID, text)))
	}
	checkCache := func(ref DecisionRef, text string) {
		t.Helper()
		for _, d := range s.model.Decisions {
			if d.Ref == ref && d.Status == "answered" && d.HasText && d.Text == text &&
				slices.Contains(s.model.Choices, Choice{Decision: ref, ID: "yes"}) &&
				slices.Contains(s.model.Notes, Note{Decision: ref, Text: "note", Scope: WholeNote}) {
				return
			}
		}
		t.Fatalf("missing detail, choices or notes for %v: %+v", ref, s.model.Decisions)
	}

	active, old := take(watch), take(earlier)
	answer(old, earlier, "earlier basis")
	answer(active, watch, "current basis")
	checkCache(earlier, "earlier basis")
	checkCache(watch, "current basis")
	s.advance(30 * time.Second)
	pending := take(watch)
	s.none("decision")
	s.Reconnect()
	s.ready().frame(t, []byte(`{"ops":[["r",{}]]}`))
	answer(take(watch), watch, "after reconnect")
	answer(pending, watch, "stale attempt")
	checkCache(watch, "after reconnect")
	checkCache(earlier, "earlier basis")

	before := s.commits
	s.ReadDecision(earlier)
	s.advance(0)
	if s.commits != before {
		t.Fatal("repeated request for cached detail republished the store")
	}
	s.advance(30 * time.Second)
	take(watch)
	s.none("decision")
}

func TestInboxLiveIsNotTheOverallLink(t *testing.T) {
	s := sessionHarness(t)
	ref := ConvRef{"p", 1}
	s.Show(Stage, ref)
	inbox := s.ready()
	open := s.take("open")
	open.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":1},"entries":[]}]]}`))
	inbox.emit(streamHeartbeat{})
	if s.model.InboxLive() || s.model.Link.State != LiveLink {
		t.Fatal("another live stream or an inbox heartbeat is not an inbox snapshot")
	}
	first := fixture(t, "streams", "inbox", "first")
	inbox.frame(t, first)
	at, rows := s.model.InboxAt, s.model.Inbox
	if !s.model.InboxLive() || !at.Present || len(rows) == 0 {
		t.Fatal("inbox snapshot did not become live")
	}
	inbox.emit(streamEnd{})
	inbox.frame(t, first) // stale generation must not revive the inbox
	if s.model.InboxLive() || s.model.Link.State != LiveLink || !s.open(ref).StreamLive ||
		s.model.InboxAt != at || !slices.Equal(s.model.Inbox, rows) {
		t.Fatal("cut inbox must be stale with its last rows retained, even while open is live")
	}
	s.advance(time.Second)
	reopened := s.take("inbox")
	if s.model.InboxLive() {
		t.Fatal("starting a replacement stream did not receive a snapshot")
	}
	reopened.frame(t, first)
	if !s.model.InboxLive() || s.model.InboxAt == at {
		t.Fatal("replacement snapshot did not restore inbox liveness")
	}
	s.Reconnect()
	if s.model.InboxLive() {
		t.Fatal("reconnect left canceled inbox marked live")
	}
}

func TestLinkConnectedSinceTracksContinuousStreamAvailability(t *testing.T) {
	s := sessionHarness(t)
	s.Show(Stage, ConvRef{"p", 1})
	inbox := s.ready()
	open := s.take("open")
	inboxFrame := []byte(`{"ops":[["r",{}]]}`)
	stamp := func() Stamp { return Stamp{Millis: s.now.UnixMilli(), Present: true} }
	liveSince := func(when string, want Stamp) {
		t.Helper()
		if got := s.model.Link; got.State != LiveLink || got.At != want {
			t.Errorf("%s: link=%+v, want Live since %+v", when, got, want)
		}
	}

	s.advance(time.Second)
	inbox.emit(streamHeartbeat{})
	if got := s.model.Link; got.State != Connecting || got.At.Present {
		t.Fatalf("heartbeat before first usable frame: %+v", got)
	}
	inbox.frame(t, inboxFrame)
	since := stamp()
	liveSince("first usable frame", since)

	s.advance(time.Second)
	open.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":1},"entries":[]}]]}`))
	liveSince("second stream joins", since)
	s.advance(time.Second)
	inbox.emit(streamHeartbeat{})
	liveSince("heartbeat", since)
	inbox.frame(t, inboxFrame)
	liveSince("later frame", since)
	if s.model.Link.LastReceived != stamp() {
		t.Fatal("last receipt did not advance separately from connected-since")
	}
	inbox.emit(streamEnd{})
	liveSince("one stream remains", since)

	s.advance(250 * time.Millisecond)
	open.emit(streamEnd{})
	if got := s.model.Link; got.State != Retrying || got.At.Millis != s.now.UnixMilli()+750 {
		t.Fatalf("all streams down: %+v, want next retry not connected-since", got)
	}
	s.advance(750 * time.Millisecond)
	reopened := s.take("inbox")
	reopened.emit(streamHeartbeat{})
	if s.model.Link.State != Retrying {
		t.Fatal("started stream must receive a frame before the link becomes live")
	}
	s.advance(100 * time.Millisecond)
	reopened.frame(t, inboxFrame)
	liveSince("usable frame after all-down", stamp())
}

func TestFC8_FailedStreamsEscalateOnThirdEnd(t *testing.T) {
	for _, name := range []string{"inbox", "timeline"} {
		t.Run(name, func(t *testing.T) {
			s := sessionHarness(t)
			i := s.ready()
			want := "Open decisions may be out of date for every project:"
			if name == "timeline" {
				s.take("projects").reply([]byte(`{"result":{"items":[{"project":"render-core"}]}}`))
				i = s.take("timeline")
				want = "The server keeps failing to stream render-core."
			}
			f := fixture(t, "streams", "ends", "failed")
			for n, delay := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
				i.frame(t, f)
				if got := slices.ContainsFunc(s.model.Notices, func(n Notice) bool { return strings.HasPrefix(n.Message, want) }); got != (n == 2) {
					t.Fatalf("end %d: notices %+v", n+1, s.model.Notices)
				}
				s.advance(delay - time.Millisecond)
				s.none(name)
				s.advance(time.Millisecond)
				i = s.take(name)
			}
		})
	}
}

func TestStreamSilenceUsesWallClockAndResumeInvalidatesPosts(t *testing.T) {
	s := sessionHarness(t)
	i := s.ready()
	i.frame(t, []byte(`{"ops":[["r",{}]]}`))
	if !s.model.InboxAt.Present || len(s.model.Inbox) != 0 {
		t.Fatal("empty inbox did not arrive")
	}
	i.frame(t, fixture(t, "streams", "ends", "stopping"))
	if s.model.Link.EndReason != "stopping" || s.model.Link.At.Millis != s.now.UnixMilli()+1000 {
		t.Fatal(s.model.Link)
	}
	s.advance(time.Second)
	i = s.take("inbox")
	s.advance(40 * time.Second)
	i.emit(streamHeartbeat{})
	s.advance(44 * time.Second)
	if i.cancelled {
		t.Fatal("heartbeat ignored")
	}
	s.jump(2 * time.Hour)
	s.advance(0)
	if !i.cancelled {
		t.Fatal("sleep did not count toward silence")
	}
	s.advance(2 * time.Second)
	i = s.take("inbox")
	s.jump(time.Hour)
	s.Reconnect()
	s.take("")
	if !i.cancelled {
		t.Fatal("resume did not cancel the current generation")
	}
	i.frame(t, fixture(t, "streams", "inbox", "first"))
	if len(s.model.Inbox) != 0 {
		t.Fatal("stale stream mutated inbox")
	}
}

func TestFM13OfflineWithoutData(t *testing.T) {
	s := sessionHarness(t)
	if s.model.InboxAt.Present || s.model.Link.State != Connecting {
		t.Fatal(s.model.Link)
	}
	s.advance(59 * time.Second)
	if s.model.Link.State == Offline {
		t.Fatal("offline early")
	}
	s.advance(time.Second)
	if s.model.Link.State != Offline || s.model.InboxAt.Present || s.model.Link.LastReceived.Present {
		t.Fatal(s.model.Link)
	}
}

func TestFC5HistoryGapAndOlder(t *testing.T) {
	s := sessionHarness(t)
	ref := ConvRef{"render-core", 7}
	s.Show(Stage, ref)
	s.ready()
	win := s.take("open")
	win.frame(t, fixture(t, "streams", "open render-core #7", "first"))
	s.none("history")
	s.Show(Stage, ConvRef{})
	s.Show(Stage, ref)
	reopen := s.take("open")
	if reopen.req.after != 45 {
		t.Fatalf("after=%d", reopen.req.after)
	}
	ex := fixture(t, "examples", "gap rule")
	reopen.frame(t, rawAt(t, ex, "first"))
	if !s.open(ref).Gap.Pending {
		t.Fatal("no visible gap")
	}
	var pages []json.RawMessage
	if err := json.Unmarshal(rawAt(t, ex, "history"), &pages); err != nil {
		t.Fatal(err)
	}
	var n int
	s.take("history").answer(func(r request) wireReply {
		if r.min != 46 || r.max != 165 || r.body().Order != "ascending" || r.body().Limit != 100 {
			t.Fatalf("bad gap request %+v", r.body())
		}
		var want struct {
			Cursor string `json:"cursor"`
		}
		_ = json.Unmarshal(rawAt(t, pages[n], "request"), &want)
		if want.Cursor != r.cursor {
			t.Fatalf("cursor %q want %q", r.cursor, want.Cursor)
		}
		v := result(rawAt(t, pages[n], "result"))
		n++
		return v
	})
	got := s.open(ref)
	if n != 2 || got.Gap.Pending || len(got.Entries) != 166 || got.Entries[0].ID != 40 || got.Entries[len(got.Entries)-1].ID != 215 {
		t.Fatalf("pages=%d gap=%+v entries=%d", n, got.Gap, len(got.Entries))
	}
	s.none("history")
	ref = ConvRef{"render-core", 3}
	s.Show(Stage, ref)
	s.take("open").frame(t, fixture(t, "examples", "gap rule, first open", "first"))
	s.none("history")
	s.Older(ref)
	old := s.take("history")
	if b := old.req.body(); b.Max != 33 || b.Order != "descending" {
		t.Fatal(b)
	}
	old.reply([]byte(`{"result":{"items":[{"id":31,"conversationId":2,"kind":"pi.user","model":[{"content":"First line\nsecond"}]}]}}`))
	if c := s.open(ref); c.Entries[0].ID != 31 || c.Entries[0].Conv.ID != 2 || !c.OlderDone {
		t.Fatal(c)
	}
	if !slices.Contains(s.model.Labels, Label{Ref: ref, Text: "First line"}) {
		t.Fatal(s.model.Labels)
	}
}

func TestFC9WindowProjectionAndStaleGenerations(t *testing.T) {
	s := sessionHarness(t)
	ref := ConvRef{"notes-cli", 4}
	s.Show(Stage, ref)
	s.ready()
	w := s.take("open")
	raw := fixture(t, "streams", "open notes-cli #4", "first")
	w.frame(t, raw)
	before := s.open(ref)
	last := frames(t, "open notes-cli #4")
	w.frame(t, last[0])
	next := s.open(ref)
	if len(before.Entries) == 0 || len(next.Entries) == 0 || len(before.Blocks) == 0 || len(next.Blocks) == 0 || len(before.Tools) != 1 || len(next.Tools) != 1 {
		t.Fatalf("tool frame changed shape: entries %d -> %d, blocks %d -> %d, tools %d -> %d", len(before.Entries), len(next.Entries), len(before.Blocks), len(next.Blocks), len(before.Tools), len(next.Tools))
	}
	if &before.Entries[0] != &next.Entries[0] || &before.Blocks[0] != &next.Blocks[0] || before.Tools[0].Output == next.Tools[0].Output {
		t.Fatal("tool output did not update in isolation")
	}
	for _, f := range last[1:] {
		w.frame(t, f)
	}
	got := s.open(ref)
	if len(got.Queue) != 0 || got.Entries[len(got.Entries)-1].Kind != Input || !got.Live.Writing || len(got.Tools) != 0 || !strings.Contains(got.Tail[0].Text, "NOTES_CONFIG") {
		t.Fatalf("bad final projection: queue=%v live=%+v tools=%v tail=%v", got.Queue, got.Live, got.Tools, got.Tail)
	}
	root, err := json.Marshal(map[string]any{"ops": [][]any{{"r", w.doc.root}}})
	if err != nil {
		t.Fatal(err)
	}
	s.Show(Peek, ref)
	fresh := s.take("open")
	fresh.frame(t, root)
	if !reflect.DeepEqual(got, s.open(ref)) {
		t.Fatal("deltas differ from fresh snapshot")
	}
	w.emit(streamEnd{})
	fresh.emit(streamEnd{})
	held := s.open(ref)
	if held.StreamLive || held.Live != got.Live || !slices.Equal(held.Tail, got.Tail) {
		t.Fatal("cut changed live facts")
	}
	s.Show(Peek, ConvRef{})
	s.advance(time.Second)
	reopened := s.take("open")
	reopened.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":4},"name":"Renamed","entries":[],"docs":{"pi.live":{"runFailure":{"reason":"aborted"}}}}]]}`))
	newer := s.open(ref)
	if newer.Name != "Renamed" || newer.Live.State != Stopped || len(newer.Tail) != 0 || len(newer.Entries) != len(got.Entries) {
		t.Fatal(newer)
	}
	fresh.frame(t, []byte(`{"ops":[["s",["name"],"stale"]]}`))
	if c := s.open(ref); c.Name != "Renamed" || !strings.Contains(before.Tools[0].Output, "reads notes.toml") ||
		strings.Contains(before.Tools[0].Output, "rejects a table") {
		t.Fatal("stale frame or mutated snapshot")
	}
}

func TestFM8_AbortedRunProjectsAsStopped(t *testing.T) {
	s := sessionHarness(t)
	ref := ConvRef{"notes-cli", 4}
	s.Show(Stage, ref)
	s.ready()
	s.take("open").frame(t, []byte(`{"ops":[["r",{"conversation":{"id":4},"entries":[],"docs":{"pi.live":{"runFailure":{"reason":"aborted"}}}}]]}`))
	if c := s.open(ref); c.Live.State != Stopped || !c.StreamLive {
		t.Fatal(c.Live)
	}
}

func TestFC14_CompletePollCommitsAtomically(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"render-core"}]}}`))
	x := s.take("conversations")
	pair := fixture(t, "calls", "conversations render-core (two pages)", "pages")
	var pages []json.RawMessage
	if err := json.Unmarshal(pair, &pages); err != nil {
		t.Fatal(err)
	}
	x.answer(func(r request) wireReply {
		if r.body().Limit != 500 {
			t.Fatal(r.body())
		}
		if r.cursor == "" {
			return result(rawAt(t, pages[0], "result"))
		}
		return wireReply{err: io.ErrUnexpectedEOF}
	})
	if s.model.Projects[0].ConversationsAt.Present || len(s.model.Conversations) != 0 {
		t.Fatal("partial poll escaped")
	}
	s.advance(10 * time.Second)
	n := 0
	s.take("conversations").answer(func(r request) wireReply {
		if n == 1 && r.cursor == "" {
			t.Fatal("short page stopped or cursor lost")
		}
		v := result(rawAt(t, pages[n], "result"))
		n++
		return v
	})
	prior := s.model
	if n != 2 || !prior.Projects[0].ConversationsAt.Present || len(prior.Conversations) != 7 || prior.Conversations[0].Ref.ID != 8 || prior.Conversations[0].Owner.Conv != 3 {
		t.Fatal(prior.Conversations)
	}
}

func TestProjectsReadFailure(t *testing.T) {
	const projects = `{"result":{"items":[{"project":"alpha","workdir":"/held"}]}}`
	const empty = `{"result":{"items":[]}}`
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"refused":{"code":"storage_failed","message":"internal detail"}}`))
	if !s.model.ProjectsFailed || s.model.ProjectsAt.Present || len(s.model.Projects) != 0 {
		t.Fatalf("failed first projects read: failed=%v stamp=%+v rows=%v", s.model.ProjectsFailed, s.model.ProjectsAt, s.model.Projects)
	}
	s.RefreshCatalogue()
	if !s.model.ProjectsFailed {
		t.Fatal("starting retry cleared projects failure")
	}
	s.take("projects").reply([]byte(projects))
	x := s.take("conversations")
	held := s.model
	if held.ProjectsFailed || !held.ProjectsAt.Present || len(held.Projects) != 1 {
		t.Fatal("populated retry did not recover the catalogue")
	}

	s.jump(time.Second)
	s.RefreshCatalogue()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"new"},{}]}}`))
	x.reply([]byte(empty)) // independent success, also updates the cached project row
	failed := s.model
	if !failed.ProjectsFailed || failed.ProjectsAt != held.ProjectsAt || len(failed.Projects) != 1 ||
		failed.Projects[0].ID != "alpha" || failed.Projects[0].Workdir != "/held" || failed.Projects[0].ConversationsFailed {
		t.Fatalf("malformed refresh: failed=%v stamp=%+v rows=%v", failed.ProjectsFailed, failed.ProjectsAt, failed.Projects)
	}
	s.RefreshCatalogue()
	s.take("projects").reply([]byte(`{"refused":{"code":"unauthorized","message":"No device"}}`))
	if s.model.Authorization.Code != "unauthorized" || !s.model.ProjectsFailed || s.model.ProjectsAt != held.ProjectsAt {
		t.Fatal("authorization refusal lost the earlier projects failure or receipt")
	}
	s.RefreshCatalogue()
	s.take("projects").reply([]byte(empty))
	if s.model.ProjectsFailed || !s.model.ProjectsAt.Present || s.model.ProjectsAt == held.ProjectsAt || len(s.model.Projects) != 0 {
		t.Fatal("empty catalogue success did not recover")
	}
}

func TestConversationReadFailure(t *testing.T) {
	const projects = `{"result":{"items":[{"project":"alpha"},{"project":"beta"}]}}`
	const one = `{"result":{"items":[{"conversation":1,"name":"Held"}]}}`
	const empty = `{"result":{"items":[]}}`
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(projects))
	s.take("conversations").reply([]byte(one))
	s.take("conversations").reply([]byte(empty))
	held := s.model

	s.advance(10 * time.Second)
	s.take("conversations").answer(func(r request) wireReply {
		if r.cursor == "" {
			return result(json.RawMessage(`{"items":[{"conversation":2,"name":"Partial"}],"next":"second"}`))
		}
		return wireReply{err: io.ErrUnexpectedEOF}
	})
	failed := s.model
	if !failed.Projects[0].ConversationsFailed || failed.ProjectsFailed || failed.Projects[1].ConversationsFailed ||
		failed.Projects[0].ConversationsAt != held.Projects[0].ConversationsAt || len(failed.Conversations) != 1 ||
		failed.Conversations[0].Ref != (ConvRef{"alpha", 1}) || failed.Conversations[0].Name != "Held" || held.Projects[0].ConversationsFailed {
		t.Fatalf("failed later page: projects=%v rows=%v", failed.Projects, failed.Conversations)
	}
	s.take("conversations").reply([]byte(one))
	s.RefreshCatalogue()
	s.take("projects").reply([]byte(projects))
	if !s.model.Projects[0].ConversationsFailed || s.model.Projects[0].ConversationsAt != held.Projects[0].ConversationsAt {
		t.Fatal("unrelated successes cleared alpha's failure")
	}

	s.advance(10 * time.Second)
	x := s.take("conversations")
	if !s.model.Projects[0].ConversationsFailed {
		t.Fatal("starting poll cleared alpha's failure")
	}
	x.reply([]byte(empty))
	alpha := s.model.Projects[0]
	if alpha.ConversationsFailed || !alpha.ConversationsAt.Present || alpha.ConversationsAt == held.Projects[0].ConversationsAt ||
		len(s.model.Conversations) != 1 || s.model.Conversations[0].Ref != (ConvRef{"beta", 1}) || !failed.Projects[0].ConversationsFailed {
		t.Fatalf("empty poll or immutable snapshot lost: project=%+v rows=%v", alpha, s.model.Conversations)
	}
}

func TestFM3_PollsTrackFocusNotTheView(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"render-core"}]}}`))
	s.take("conversations").reply(fixture(t, "calls", "conversations render-core"))
	s.take("faults").reply(fixture(t, "calls", "faults render-core"))
	s.Watch(DecisionRef{"render-core", "w1:3:design#2"})
	s.take("decision")
	prior := s.model
	s.advance(10 * time.Second)
	s.take("conversations").reply(fixture(t, "calls", "conversations render-core"))
	s.none("faults")
	s.SetFocused(false)
	s.advance(11 * time.Second)
	s.none("conversations", "faults")
	s.SetFocused(true)
	s.take("conversations").reply([]byte(`{"result":{"items":[]}}`))
	s.take("faults").reply(fixture(t, "calls", "faults render-core"))
	if len(s.model.Conversations) != 0 || len(prior.Conversations) == 0 ||
		s.model.Projects[0].ConversationsAt == prior.Projects[0].ConversationsAt {
		t.Fatal("empty poll or immutable snapshot lost")
	}
}

var hourQuery = Query{"render-core", "pi.ai.tokens", Hour1, 330}

func TestFT2_MetricRepliesStayInTheirQuerySlots(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	a, b := hourQuery, hourQuery
	b.OffsetMinutes = 345
	s.WatchMetrics([]Query{a, a})
	first := s.take("metrics")
	before := s.commits
	s.WatchMetrics([]Query{a})
	if s.commits != before {
		t.Fatal("same watch set republished the store")
	}
	s.none("metrics")
	s.WatchMetrics([]Query{b})
	second := s.take("metrics")
	if first.req.key.query != a || second.req.key.query != b {
		t.Fatal(first.req, second.req)
	}
	first.reply(fixture(t, "calls", "metrics render-core pi.ai.tokens"))
	if len(s.model.Metrics) != 1 || s.model.Metrics[0].Query != a || !s.model.Metrics[0].ReceivedAt.Present || len(s.model.Metrics[0].Samples) == 0 {
		t.Fatal(s.model.Metrics)
	}
	second.reply([]byte(`{"result":{"items":[]}}`))
	if len(s.model.Metrics) != 2 || s.model.Metrics[1].Query != b || !s.model.Metrics[1].ReceivedAt.Present || len(s.model.Metrics[1].Samples) != 0 {
		t.Fatal(s.model.Metrics)
	}
}

func TestFT10_MetricWatchSurvivesHandshakeAndReconnect(t *testing.T) {
	s := sessionHarness(t)
	q := hourQuery
	q.Range = Days7
	s.WatchMetrics([]Query{q})
	s.none("metrics")
	s.ready()
	old := s.take("metrics")
	b := old.req.body()
	if b.StartMin == nil || *b.StartMin != 1794076200000 {
		t.Fatal(b.StartMin, old.req)
	}
	s.Reconnect()
	s.ready()
	fresh := s.take("metrics")
	old.reply(fixture(t, "calls", "metrics render-core pi.ai.tokens"))
	if !old.cancelled || len(s.model.Metrics) != 0 {
		t.Fatal(s.model.Metrics)
	}
	fresh.reply([]byte(`{"result":{"items":[]}}`))
	if len(s.model.Metrics) != 1 || s.model.Metrics[0].Query != q {
		t.Fatal(s.model.Metrics)
	}
}

func TestFT11_MetricsCadenceOnlyWhileShownAndFocused(t *testing.T) {
	for _, v := range []struct {
		rangeOf MetricRange
		cadence time.Duration
	}{{Hour1, 10 * time.Second}, {Hours24, time.Minute}, {Days7, 5 * time.Minute}} {
		s := sessionHarness(t)
		q := hourQuery
		q.Range = v.rangeOf
		i := s.ready()
		i.frame(t, []byte(`{"ops":[["r",{}]]}`))
		s.SetFocused(false)
		s.WatchMetrics([]Query{q})
		s.none("metrics")
		s.SetFocused(true)
		s.take("metrics").reply([]byte(`{"result":{"items":[]}}`))
		advance := func(d time.Duration) {
			for d > 0 {
				step := min(d, 30*time.Second)
				s.advance(step)
				i.emit(streamHeartbeat{})
				d -= step
			}
		}
		advance(v.cadence - time.Millisecond)
		s.none("metrics")
		advance(time.Millisecond)
		s.take("metrics").reply([]byte(`{"result":{"items":[]}}`))
		s.WatchMetrics(nil)
		advance(v.cadence)
		s.none("metrics")
	}
}

func TestFT12_FailedMetricRefreshRetainsDataAndTimestamp(t *testing.T) {
	s := sessionHarness(t)
	i := s.ready()
	i.frame(t, []byte(`{"ops":[["r",{}]]}`))
	s.WatchMetrics([]Query{hourQuery})
	s.take("metrics").reply(fixture(t, "calls", "metrics render-core pi.ai.tokens"))
	prior := s.model.Metrics[0]
	s.advance(10 * time.Second)
	s.take("metrics").answer(func(request) wireReply { return wireReply{err: context.DeadlineExceeded} })
	got := s.model.Metrics[0]
	if got.ReceivedAt != prior.ReceivedAt || got.NoReplyAt != (Stamp{Millis: s.now.UnixMilli(), Present: true}) || !slices.Equal(got.Samples, prior.Samples) {
		t.Fatal(got)
	}
	s.advance(29 * time.Second)
	s.none("metrics")
	i.emit(streamHeartbeat{})
	s.advance(time.Second)
	s.take("metrics").reply([]byte(`{"refused":{"code":"telemetry_unavailable","message":"no telemetry"}}`))
	for range 2 {
		s.advance(30 * time.Second)
		i.emit(streamHeartbeat{})
	}
	s.none("metrics")
	if s.model.Metrics[0].Refusal.Code != "telemetry_unavailable" {
		t.Fatal(s.model.Metrics)
	}
}

func TestFirstOpenCanBeRefusedWithoutFabricatingReceipt(t *testing.T) {
	s := sessionHarness(t)
	ref := ConvRef{"render-core", 99}
	s.Show(Stage, ref)
	s.ready()
	x := s.take("open")
	x.emit(streamEnd{refusal: Refusal{"unknown_conversation", "render-core has no conversation 99."}})
	got := s.open(ref)
	if got.StreamLive || got.ReceivedAt.Present || got.StreamRefusal.Code != "unknown_conversation" {
		t.Fatal(got)
	}
}

func TestEmptyCataloguesAndTimelineHaveFirstReceipt(t *testing.T) {
	s := sessionHarness(t)
	readyRecent(s)
	if s.model.ProjectsAt.Present || s.model.ExtensionsAt.Present || s.model.ModelsAt.Present {
		t.Fatal("claimed catalogue results before a reply")
	}
	empty := []byte(`{"result":{"items":[]}}`)
	s.take("projects").reply(empty)
	s.take("extensions").reply(empty)
	s.take("models").reply(empty)
	if !s.model.ProjectsAt.Present || !s.model.ExtensionsAt.Present || !s.model.ModelsAt.Present ||
		len(s.model.Projects)+len(s.model.Extensions)+len(s.model.Models) != 0 {
		t.Fatal("empty catalogues did not become ready")
	}
	s.RefreshCatalogue()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"},{"project":"q"}]}}`))
	if s.model.Projects[0].Timeline.ReceivedAt.Present {
		t.Fatal("project list claimed a timeline result")
	}
	log := s.take("timeline")
	checkOpenJSON(t, log.req.encode(), ConvRef{Project: "p"}, "")
	log.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":4},"entries":[]}]]}`))
	c := s.model.Projects[0].Timeline
	if !c.ReceivedAt.Present || c.Ref != (ConvRef{"p", 4}) || len(c.Entries) != 0 {
		t.Fatal("empty timeline did not become ready", c)
	}
	log.emit(streamEnd{})
	if c = s.model.Projects[0].Timeline; c.StreamLive || !c.ReceivedAt.Present {
		t.Fatal(c)
	}
	s.Older(c.Ref)
	s.none("history")
	log = s.take("timeline")
	log.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":2},"entries":[{"id":5,"conversationId":2,"kind":"test.event"}],"before":4}]]}`))
	s.Older(ConvRef{"q", 2})
	h := s.take("history")
	if b := h.req.body(); b.Project != "q" || b.Conversation != 2 || b.Order != "descending" || b.Max != 4 {
		t.Fatal(b)
	}
	h.reply([]byte(`{"result":{"items":[{"id":4,"conversationId":2,"kind":"test.event"}]}}`))
	if log := s.model.Projects[1].Timeline; len(log.Entries) != 2 || len(s.model.Open) != 0 {
		t.Fatal(log)
	}
}

func TestDialProtocolNoticesDoNotEchoHeaders(t *testing.T) {
	const badHeader = "Bearer tau.laptop.test-secret"
	const mismatch = "server speaks protocol 2; this client speaks 1"
	const invalid = "invalid Tau-Protocol header"
	for _, tt := range []struct {
		name, path, code, want string
		headers                []string
	}{
		{"hostile_handshake", "/v1/", "handshake", invalid, []string{badHeader}},
		{"hostile_stream", "/v1/inbox", "stream-cut", invalid, []string{badHeader}},
		{"small_number", "/v1/", "handshake", mismatch, []string{"2"}},
		{"missing", "/v1/", "handshake", "missing Tau-Protocol header", nil},
		{"duplicate", "/v1/", "handshake", invalid, []string{"1", "2"}},
		{"long_number", "/v1/", "handshake", invalid, []string{"12345678901234567890"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != badHeader {
					t.Error("expected an authenticated request")
				}
				if r.URL.Path == tt.path {
					for _, value := range tt.headers {
						w.Header().Add("Tau-Protocol", value)
					}
					return
				}
				w.Header().Set("Tau-Protocol", "1")
				if r.URL.Path == "/v1/" {
					fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox"]}}`)
				} else {
					fmt.Fprint(w, `{"result":{"items":[]}}`)
				}
			}))
			defer h.Close()
			server, err := local.Memory().Remember(h.URL, "laptop", pairTestToken)
			if err != nil {
				t.Fatal(err)
			}
			clock := &fakeClock{now: time.Now()}
			var m Model
			posts := make(chan func(), 32)
			c := Dial(Env{Now: func() time.Time { return clock.now }, After: clock.after, Post: func(f func()) { posts <- f }, Commit: func(f func(*Model)) { f(&m) }, Local: server})
			defer c.Close()
			timeout := time.After(3 * time.Second)
			for {
				select {
				case post := <-posts:
					post()
				case <-timeout:
					t.Fatalf("no %q notice", tt.code)
				}
				for _, n := range m.Notices {
					if strings.Contains(n.Message, pairTestToken) {
						t.Fatal("notice exposed the credential from a protocol header")
					}
				}
				for _, n := range m.Notices {
					if n.Code == tt.code {
						if n.Message != tt.want {
							t.Errorf("notice = %q, want %q", n.Message, tt.want)
						}
						return
					}
				}
			}
		})
	}
}

func TestDialPairLiveHTTP(t *testing.T) {
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if r.Method != http.MethodPost {
			t.Error(r.Method)
		}
		if r.URL.Path == "/v1/pair" {
			if r.Header.Get("Authorization") != "" || string(body) != `{"code":"ABCD-EFGH"}` {
				t.Errorf("bad pair: %s %s", r.Header.Get("Authorization"), body)
			}
			fmt.Fprint(w, `{"result":{"device":"laptop","token":"tau.laptop.secret"}}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tau.laptop.secret" {
			t.Error("missing token")
		}
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","open","projects","putAttachment"]}}`)
		case "/v1/inbox":
			fmt.Fprint(w, `{"result":{}}`)
		case "/v1/open":
			if string(body) != `{"project":"p","conversation":4}` {
				t.Error(string(body))
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"ops":[["r",{"conversation":{"id":4},"name":"initial","entries":[{"id":5,"conversationId":4,"kind":"pi.user","model":[{"content":"First input"}]}]}]]}`+"\n\n")
			fmt.Fprint(w, "data: {\"ops\":[[\"s\",[\"name\"],\"renamed\"]]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		}
	}))
	defer h.Close()
	p := local.Memory()
	if _, err := Pair(context.Background(), p, "http://example.com", "ABCD-EFGH", false); !errors.Is(err, ErrPlainHTTP) {
		t.Fatal(err)
	}
	server, err := Pair(context.Background(), p, h.URL, "ABCD-EFGH", false)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok, err := p.Current(); err != nil || !ok || v.Device() != "laptop" {
		t.Fatal(v, ok, err)
	}
	if err := server.Write(local.Labels, []byte(`{"labels":[{"Ref":{"Project":"p","ID":2},"Text":"Cached input"}]}`)); err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{now: time.Now()}
	var m Model
	posts := make(chan func(), 32)
	c := Dial(Env{Now: func() time.Time { return clock.now }, After: clock.after, Post: func(f func()) { posts <- f }, Commit: func(f func(*Model)) { f(&m) }, Local: server})
	defer c.Close()
	c.Show(Stage, ConvRef{"p", 4})
	timeout := time.After(3 * time.Second)
	for {
		_, cached := m.FirstInput(ConvRef{"p", 2})
		if cached && len(m.Open) != 0 && m.Open[0].Name == "renamed" {
			break
		}
		select {
		case post := <-posts:
			post()
		case <-timeout:
			t.Fatal("live stream or local label did not reach model")
		}
	}
	if !m.Open[0].StreamLive {
		t.Fatal(m.Open[0])
	}
	if !m.HandshakeAt.Present || !m.Capabilities.PutAttachment || m.Capabilities.GetAttachment {
		t.Fatal(m.HandshakeAt, m.Capabilities)
	}
	if line, ok := m.FirstInput(ConvRef{"p", 2}); !ok || line != "Cached input" {
		t.Fatal(m.Labels)
	}
	c.Close()
	raw, err := server.Read(local.Labels)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Labels []Label `json:"labels"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Labels) != 2 || !slices.Contains(saved.Labels, Label{ConvRef{"p", 4}, "First input"}) {
		t.Fatal(saved.Labels)
	}
}
