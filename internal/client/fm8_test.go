package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"tau/internal/local"
)

func polledState(m *Model, ref ConvRef) RunState {
	for _, row := range m.Conversations {
		if row.Ref == ref {
			return row.State
		}
	}
	return UnknownRunState
}

func fm8Open(id ConversationID, live string) string {
	return fmt.Sprintf(`{"ops":[["r",{"conversation":{"id":%d},"entries":[],"docs":{"pi.live":%s}}]]}`, id, live)
}

func TestFM8_PolledAbortUsesAuthenticatedFirstOpenFrame(t *testing.T) {
	closed := make(chan ConversationID, 4)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+pairTestToken {
			t.Error("expected authenticated POST")
		}
		w.Header().Set("Tau-Protocol", "1")
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["open","inbox","projects","conversations"]}}`)
		case "/v1/projects":
			fmt.Fprint(w, `{"result":{"items":[{"project":"p"}]}}`)
		case "/v1/conversations":
			// The authenticated real server returned failed even with no run and reason aborted.
			fmt.Fprint(w, `{"result":{"items":[{"conversation":8,"state":"failed"},{"conversation":7,"state":"failed"}]}}`)
		case "/v1/open":
			raw := requestJSON(t, r)
			var body readBody
			if err := json.Unmarshal(raw, &body); err != nil || (body.Conversation != 7 && body.Conversation != 8) {
				t.Errorf("unexpected open body: %s (%v)", raw, err)
				return
			}
			checkOpenJSON(t, raw, ConvRef{"p", body.Conversation}, `,"initialEntryLimit":0`)
			first, later := "aborted", "error"
			if body.Conversation == 8 {
				first, later = later, first
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": heartbeat\n\n")
			fmt.Fprintf(w, "data: %s\n\n", fm8Open(body.Conversation, fmt.Sprintf(`{"runFailure":{"taskId":30,"first":28,"reason":%q}}`, first)))
			fmt.Fprintf(w, "data: %s\n\n", fm8Open(body.Conversation, fmt.Sprintf(`{"runFailure":{"reason":%q}}`, later)))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			closed <- body.Conversation
		default:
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
	var ended []ConversationID
	timeout := time.After(3 * time.Second)
	for len(ended) < 2 || polledState(&m, ConvRef{"p", 7}) != Stopped {
		select {
		case post := <-posts:
			post()
		case id := <-closed:
			ended = append(ended, id)
		case <-timeout:
			t.Fatalf("expected two closed one-shot opens and a stopped row; closed=%v rows=%+v", ended, m.Conversations)
		}
	}
	slices.Sort(ended)
	if !slices.Equal(ended, []ConversationID{7, 8}) || polledState(&m, ConvRef{"p", 8}) != Failed || len(m.Open) != 0 || m.Link.LastReceived.Present {
		t.Fatalf("probe replaced watched/live state or misclassified a row: closed=%v model=%+v", ended, m)
	}
}

func TestFM8_ProbeDoesNotClassifyInconclusiveFirstFrame(t *testing.T) {
	for name, first := range map[string]string{
		"idle":           fm8Open(1, `{}`),
		"running":        fm8Open(1, `{"run":{"taskId":12}}`),
		"missing reason": fm8Open(1, `{"runFailure":{"taskId":12}}`),
		"wrong row":      fm8Open(2, `{"runFailure":{"reason":"aborted"}}`),
	} {
		t.Run(name, func(t *testing.T) {
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Tau-Protocol", "1")
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", first, fm8Open(1, `{"runFailure":{"reason":"aborted"}}`))
			}))
			defer h.Close()
			w, err := newWireTransport(h.URL, pairTestToken)
			if err != nil {
				t.Fatal(err)
			}
			r := request{op: readOp, key: readKey{kind: failureProbe, conv: ConvRef{"p", 1}}}
			got, ok := probeRun(context.Background(), w, r).(readResult)
			if !ok || got.value != nil {
				t.Fatalf("inconclusive probe yielded a classification: %+v", got)
			}
		})
	}
}

func TestFM8_ProbeNeverReplacesWatchedStreamsOrDecision(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	stage, peek, offscreen := ConvRef{"p", 1}, ConvRef{"p", 2}, ConvRef{"p", 3}
	s.Show(Stage, stage)
	a := s.take("open")
	a.frame(t, []byte(fm8Open(1, `{"runFailure":{"reason":"aborted"}}`)))
	s.Show(Peek, peek)
	b := s.take("open")
	b.frame(t, []byte(fm8Open(2, `{"run":{"taskId":12}}`)))
	d := DecisionRef{"p", "d"}
	s.Watch(d)
	decision := s.take("decision")
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":3,"state":"failed"},{"conversation":2,"state":"failed"},{"conversation":1,"state":"failed"}]}}`))
	probe := s.take("open")
	s.none("open", "decision")
	if body := probe.req.body(); body.Project != offscreen.Project || body.Conversation != offscreen.ID {
		t.Fatal(body)
	}
	probe.emit(readResult{value: Stopped})
	if a.cancelled || b.cancelled || decision.cancelled || !probe.cancelled || !s.open(stage).StreamLive || !s.open(peek).StreamLive ||
		polledState(&s.model, stage) != Stopped || polledState(&s.model, peek) != Running || polledState(&s.model, offscreen) != Stopped {
		t.Fatal("probe interfered with a live watch or left a stale Failed row", s.model.Conversations)
	}
	a.frame(t, []byte(`{"ops":[["s",["docs","pi.live","runFailure","reason"],"error"]]}`))
	b.frame(t, []byte(`{"ops":[["s",["name"],"still peeking"]]}`))
	decision.emit(readResult{value: decisionRead{Row: Decision{Ref: d, Status: "answered"}}})
	s.advance(30 * time.Second)
	if polledState(&s.model, stage) != Failed || s.open(peek).Name != "still peeking" || s.take("decision").req.body().Decision != d.ID {
		t.Fatal("a watched exchange stopped updating")
	}
}

func TestFM8_DropsStaleProbesByRowProjectAndSession(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"},{"project":"q"}]}}`))
	poll := func(project ProjectID, rows string) {
		t.Helper()
		x := s.take("conversations")
		if x.req.body().Project != project {
			t.Fatal(x.req.body())
		}
		x.reply([]byte(`{"result":{"items":` + rows + `}}`))
	}
	poll("p", `[{"conversation":2,"state":"failed"},{"conversation":1,"state":"failed"}]`)
	a, b := s.take("open"), s.take("open")
	poll("q", `[{"conversation":1,"state":"failed"}]`)
	q := s.take("open")
	s.advance(10 * time.Second)
	poll("p", `[{"conversation":1,"state":"running"}]`)
	if !a.cancelled || !b.cancelled || q.cancelled {
		t.Fatal("poll didn't cancel only superseded probes")
	}
	prior, commits := s.model.Conversations, s.commits
	a.emit(readResult{value: Stopped})
	b.emit(readResult{value: Stopped})
	if s.commits != commits || !slices.Equal(prior, s.model.Conversations) || polledState(&s.model, ConvRef{"p", 1}) != Running || polledState(&s.model, ConvRef{"p", 2}) != UnknownRunState {
		t.Fatal("late probe changed a newer poll", s.model.Conversations)
	}
	q.emit(readResult{value: Stopped})
	if polledState(&s.model, ConvRef{"q", 1}) != Stopped || polledState(&s.model, ConvRef{"p", 1}) != Running {
		t.Fatal("other project's classification was lost", s.model.Conversations)
	}
	poll("q", `[{"conversation":1,"state":"failed"}]`)
	s.none("open")
	if polledState(&s.model, ConvRef{"q", 1}) != Stopped {
		t.Fatal("an unchanged poll lost a confirmed stop")
	}
	s.advance(10 * time.Second)
	poll("p", `[{"conversation":1,"state":"failed"}]`)
	x := s.take("open")
	s.Close()
	commits = s.commits
	x.emit(readResult{value: Stopped})
	s.advance(time.Minute)
	if !x.cancelled || s.commits != commits || polledState(&s.model, ConvRef{"p", 1}) != Failed {
		t.Fatal("a probe outlived Close", s.model.Conversations)
	}
}

func TestFM8_StableFailureProbeBudget(t *testing.T) {
	s := sessionHarness(t)
	inbox := s.ready()
	inbox.frame(t, []byte(`{"ops":[["r",{}]]}`))
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	var rows [40]struct {
		ID    ConversationID `json:"conversation"`
		State RunState       `json:"state"`
	}
	want := func(id ConversationID) RunState {
		if id%2 == 0 {
			return Stopped
		}
		return Failed
	}
	for i := range rows {
		rows[i].ID, rows[i].State = ConversationID(i+1), Failed
	}
	poll := func() int {
		t.Helper()
		inbox.emit(streamHeartbeat{})
		s.advance(10 * time.Second)
		body, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		s.take("conversations").reply([]byte(`{"result":{"items":` + string(body) + `}}`))
		count := 0
		for slices.ContainsFunc(s.requests, func(x *exchange) bool { return x.req.name() == "open" }) {
			p := s.take("open")
			p.emit(readResult{value: want(p.req.body().Conversation)})
			count++
		}
		return count
	}
	opens := 0
	for range 6 {
		opens += poll()
		for _, row := range rows {
			if got := polledState(&s.model, ConvRef{"p", row.ID}); got != want(row.ID) {
				t.Fatalf("row %d: got %s, want %s", row.ID, got, want(row.ID))
			}
		}
	}
	t.Logf("stable polls: %d opens / 60s; 20 Failed and 20 Stopped", opens)
	if opens != 40 {
		t.Errorf("stable polls opened %d probes; want 40", opens)
	}
	for _, nonfailure := range []RunState{Running, Idle} {
		rows[1].State = nonfailure
		if n := poll(); n != 0 || polledState(&s.model, ConvRef{"p", 2}) != nonfailure {
			t.Errorf("after observing %s: %d opens, want zero", nonfailure, n)
		}
		rows[1].State = Failed
		n := poll()
		t.Logf("fresh episode after %s: +%d opens", nonfailure, n)
		if n != 1 || polledState(&s.model, ConvRef{"p", 2}) != Stopped {
			t.Errorf("fresh episode after %s: %d opens, want one confirmed stop", nonfailure, n)
		}
	}
}

func TestFM8_InconclusiveProbeRetriesOnlyOnCompletePoll(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	ref := ConvRef{"p", 1}
	poll := func() {
		s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"failed"}]}}`))
	}
	poll()
	probe := s.take("open")
	s.advance(10 * time.Second)
	poll()
	s.none("open")
	if probe.cancelled {
		t.Fatal("unchanged poll canceled the in-flight probe")
	}
	for _, reply := range []readResult{{message: "stream cut"}, {value: Running}, {value: Idle}} {
		probe.emit(reply)
		if !probe.cancelled || polledState(&s.model, ref) != Failed {
			t.Fatalf("inconclusive reply hid the raw Failed state: %+v", reply)
		}
		s.none("open")
		s.advance(10 * time.Second)
		s.none("open")
		poll()
		probe = s.take("open")
	}
	probe.emit(readResult{value: Stopped})
	s.advance(10 * time.Second)
	poll()
	s.none("open")
	if polledState(&s.model, ref) != Stopped {
		t.Fatal("conclusive retry did not stick")
	}
}

func TestFM8_ChangedOrRemovedRawRowInvalidatesFailure(t *testing.T) {
	s := sessionHarness(t)
	inbox := s.ready()
	inbox.frame(t, []byte(`{"ops":[["r",{}]]}`))
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	poll := func(row string) {
		t.Helper()
		inbox.emit(streamHeartbeat{})
		s.take("conversations").reply([]byte(`{"result":{"items":[` + row + `]}}`))
	}
	const initial = `{"conversation":1,"state":"failed","name":"original"}`
	const renamed = `{"conversation":1,"state":"failed","name":"renamed"}`
	const reowned = `{"conversation":1,"state":"failed","name":"renamed","owner":{"conversationId":2,"taskId":3}}`
	const assigned = `{"conversation":1,"state":"failed","name":"renamed","owner":{"conversationId":2,"taskId":3},"model":"provider/one"}`
	const reassigned = `{"conversation":1,"state":"failed","name":"renamed","owner":{"conversationId":2,"taskId":3},"model":"provider/two"}`
	ref := ConvRef{"p", 1}
	poll(initial)
	s.take("open").emit(readResult{value: Stopped})
	s.advance(10 * time.Second)
	poll(renamed)
	old := s.take("open")
	if polledState(&s.model, ref) != Failed {
		t.Fatal("renamed row inherited the old stop")
	}
	s.advance(10 * time.Second)
	poll(reowned)
	current := s.take("open")
	old.emit(readResult{value: Stopped})
	if !old.cancelled || current.cancelled || polledState(&s.model, ref) != Failed {
		t.Fatal("stale probe overwrote the new owner or canceled its probe")
	}
	current.emit(readResult{value: Stopped})
	s.advance(10 * time.Second)
	poll(assigned)
	if polledState(&s.model, ref) != Failed {
		t.Fatal("new model assignment inherited the old stop")
	}
	old = s.take("open")
	s.advance(10 * time.Second)
	poll(reassigned)
	current = s.take("open")
	old.emit(readResult{value: Stopped})
	if !old.cancelled || current.cancelled || polledState(&s.model, ref) != Failed {
		t.Fatal("stale probe overwrote the new model assignment or canceled its probe")
	}
	current.emit(readResult{value: Stopped})
	s.advance(10 * time.Second)
	poll("")
	s.advance(10 * time.Second)
	poll(reassigned)
	s.take("open").emit(readResult{value: Failed})
	if polledState(&s.model, ref) != Failed {
		t.Fatal("reappearing row inherited the previous stop")
	}
}

func TestFM8_WatchedRunSupersedesCachedFailure(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	poll := func() {
		s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"failed"}]}}`))
	}
	ref := ConvRef{"p", 1}
	poll()
	s.take("open").emit(readResult{value: Stopped})
	s.Show(Stage, ref)
	watch := s.take("open")
	watch.frame(t, []byte(fm8Open(1, `{"runFailure":{"reason":"error"}}`)))
	s.advance(10 * time.Second)
	poll()
	s.none("open")
	if polledState(&s.model, ref) != Failed {
		t.Fatal("cached stop overrode a watched failure")
	}
	s.Show(Stage, ConvRef{})
	s.advance(10 * time.Second)
	poll()
	s.none("open")
	if polledState(&s.model, ref) != Failed {
		t.Fatal("leaving the watch lost its conclusive failure")
	}
	s.Show(Stage, ref)
	watch = s.take("open")
	watch.frame(t, []byte(fm8Open(1, `{"run":{"taskId":12}}`)))
	if polledState(&s.model, ref) != Running {
		t.Fatal("cached failure overrode a watched running episode")
	}
	s.Show(Stage, ConvRef{})
	s.advance(10 * time.Second)
	poll()
	s.take("open").emit(readResult{value: Stopped})
	if polledState(&s.model, ref) != Stopped {
		t.Fatal("watched new episode did not permit a new classification")
	}
}

func TestFM8_ProbeRevocationIsTerminal(t *testing.T) {
	s := sessionHarness(t)
	inbox := s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"failed"}]}}`))
	probe := s.take("open")
	probe.emit(streamEnd{reason: wireEndRevoked})
	if !probe.cancelled || !inbox.cancelled || s.model.Link.State != Revoked || polledState(&s.model, ConvRef{"p", 1}) != Failed {
		t.Fatal("authenticated end:revoked was not terminal", s.model.Link, s.model.Conversations)
	}
	s.advance(time.Minute)
	s.none("", "inbox", "open", "conversations")
}

func TestFM8_LiveFrameInvalidatesPendingProbeEvenAfterCut(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"failed"}]}}`))
	probe := s.take("open")
	ref := ConvRef{"p", 1}
	s.Show(Stage, ref)
	x := s.take("open")
	x.frame(t, []byte(fm8Open(1, `{"runFailure":{"reason":"error"}}`)))
	x.emit(streamEnd{})
	probe.emit(readResult{value: Stopped})
	if !probe.cancelled || polledState(&s.model, ref) != Failed {
		t.Fatal("stale probe overwrote the authoritative frame", s.model.Conversations)
	}
	s.advance(time.Second)
	if retry := s.take("open"); retry.req.body().Conversation != ref.ID {
		t.Fatal("stage did not retry its own stream", retry.req.body())
	}
}
