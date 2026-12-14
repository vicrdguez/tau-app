package client

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"tau/internal/local"
)

func activityEventFrame(log ConversationID, before EntryID, ids ...EntryID) []byte {
	entries := ""
	for _, id := range ids {
		if entries != "" {
			entries += ","
		}
		entries += fmt.Sprintf(`{"id":%d,"conversationId":%d,"kind":"example.event"}`, id, log)
	}
	return []byte(fmt.Sprintf(`{"ops":[["r",{"conversation":{"id":%d},"before":%d,"entries":[%s],"docs":{}}]]}`, log, before, entries))
}

func TestActivityEventsOverlappingDemandGapAndReuse(t *testing.T) {
	s := sessionHarness(t)
	p := s.WatchEvents("p")
	all := s.WatchEvents("")
	a := activityReady(s)
	s.take("projects").reply(directoryReply("p", "q"))
	a.frame(t, activitySnapshot("epoch", map[string]string{"p": "one", "q": "one"}))
	first, second := s.take("timeline"), s.take("timeline")
	if first.req.body().Project == "q" {
		first, second = second, first
	}
	if first.req.body() != (readBody{Project: "p"}) || second.req.body() != (readBody{Project: "q"}) {
		t.Fatal(first.req.body(), second.req.body())
	}
	first.frame(t, activityEventFrame(9, 0, 10))
	second.frame(t, activityEventFrame(7, 0, 8))
	if !first.cancelled || !second.cancelled || !s.model.EventsCurrent("p") || !s.model.EventsCurrent("q") || s.model.Projects[0].Timeline.StreamLive {
		t.Fatal("first-frame snapshots were not closed and kept as snapshots")
	}
	all()
	all() // independent and idempotent
	a.frame(t, []byte(`{"ops":[["s",["stamps","p"],"two"],["s",["stamps","q"],"two"]]}`))
	next := s.take("timeline")
	if next.req.body() != (readBody{Project: "p", After: 10}) || s.model.EventsCurrent("p") || s.model.EventsCurrent("q") {
		t.Fatal("snapshot did not resume from retained events or allowed released demand")
	}
	next.frame(t, activityEventFrame(9, 23, 24))
	gap := s.take("history")
	if s.model.EventsCurrent("p") || gap.req.body().Min != 11 || gap.req.body().Max != 23 {
		t.Fatal("timeline became current before its gap was repaired", gap.req.body())
	}
	gap.reply([]byte(emptyListReply))
	if s.model.EventsCurrent("p") {
		t.Fatal("empty history skipped a known missing position")
	}
	s.advance(time.Second)
	retry := s.take("timeline")
	if retry.req.body().After != 10 {
		t.Fatal("failed gap advanced the resume checkpoint")
	}
	retry.frame(t, activityEventFrame(9, 23, 24))
	s.take("history").reply([]byte(`{"result":{"items":[{"id":23,"conversationId":9,"kind":"example.event"}]}}`))
	if !s.model.EventsCurrent("p") || !slices.Equal(entryIDs(s.model.Projects[0].Timeline), []EntryID{10, 23, 24}) {
		t.Fatal("repair did not retain earlier events")
	}
	p()
	s.Reconnect()
	b := activityReady(s)
	s.take("projects").reply(directoryReply("p", "q"))
	b.frame(t, activitySnapshot("epoch", map[string]string{"p": "two", "q": "two"}))
	release := s.WatchEvents("p")
	defer release()
	if !s.model.EventsCurrent("p") {
		t.Fatal("complete event result was not reusable across reconnect")
	}
	s.none("timeline")
}

func TestActivityTimelineClosesAfterFirstHTTPFrame(t *testing.T) {
	opened, send, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.Header.Get("Authorization") != "Bearer "+pairTestToken {
			t.Error("missing paired authorization")
		}
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["projectActivity"]}}`)
		case "/v1/projects":
			w.Write(directoryReply("p"))
		case "/v1/projectActivity":
			if body := requestJSON(t, r); string(body) != "{}" {
				t.Error(body)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", activitySnapshot("epoch", map[string]string{"p": "one"}))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1/timeline":
			if body := requestJSON(t, r); string(body) != `{"project":"p"}` {
				t.Error(body)
			}
			close(opened)
			select {
			case <-send:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", activityEventFrame(9, 0, 10))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(closed)
		default:
			fmt.Fprint(w, emptyListReply)
		}
	}))
	defer h.Close()
	server, err := local.Memory().Remember(h.URL, "laptop", pairTestToken)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{now: time.Now()}
	posts := make(chan func(), 64)
	var m Model
	c := Dial(Env{Now: func() time.Time { return clock.now }, After: clock.after,
		Post: func(f func()) { posts <- f }, Commit: func(f func(*Model)) { f(&m) }, Local: server})
	defer c.Close()
	defer c.WatchEvents("p")()
	timeout := time.After(5 * time.Second)
opening:
	for {
		select {
		case <-opened:
			break opening
		case post := <-posts:
			post()
		case <-timeout:
			t.Fatal("authenticated discovery did not open the demanded timeline")
		}
	}
	close(send)
	// Closing the HTTP response must not depend on a main-thread tick.
	select {
	case <-closed:
	case <-timeout:
		t.Fatal("snapshot kept the stream open after the first frame")
	}
	for !m.EventsCurrent("p") {
		select {
		case post := <-posts:
			post()
		case <-timeout:
			t.Fatal("closed snapshot did not deliver the first frame")
		}
	}
	if !slices.Equal(entryIDs(m.Projects[0].Timeline), []EntryID{10}) || m.WriteReady() {
		t.Fatal("wrong held timeline or new write authority")
	}
}

func TestActivityEventsBoundAndNoWriteAuthority(t *testing.T) {
	s := sessionHarness(t)
	ids := []string{"p", "q", "r", "s", "t", "u", "v", "w"}
	stamps := map[string]string{}
	for _, id := range ids {
		stamps[id] = "one"
	}
	release := s.WatchEvents("")
	a := activityReady(s)
	s.take("inbox") // no usable authoritative stream
	s.take("projects").reply(directoryReply(ids...))
	a.frame(t, activitySnapshot("epoch", stamps))
	if s.model.WriteReady() {
		t.Fatal("activity alone enabled writes")
	}
	var held []*exchange
	for _, x := range s.requests {
		if x.req.name() == "timeline" {
			held = append(held, x)
		}
	}
	if len(held) == 0 || len(held) > 4 {
		t.Fatalf("unbounded first-frame acquisition: %d", len(held))
	}
	s.ReadOptions("p")
	s.take("options").reply([]byte(`{"refused":{"code":"unauthorized","message":"no"}}`))
	held[0].frame(t, activityEventFrame(3, 0, 7))
	a.frame(t, activitySnapshot("other", stamps))
	if s.model.WriteReady() || s.model.Authorization.Code != "unauthorized" {
		t.Fatal("activity or snapshot lifted the write fence")
	}
	release()
	for _, x := range held {
		if !x.cancelled {
			t.Fatal("release left a first-frame attempt running")
		}
	}
	late := held[len(held)-1]
	late.frame(t, activityEventFrame(3, 0, 8))
	if s.model.Projects[s.model.projectIndex(late.req.body().Project)].Timeline.ReceivedAt.Present {
		t.Fatal("late frame installed a receipt after release")
	}
}

func TestActivityTimelineAliasBeforeAndAfterOpen(t *testing.T) {
	for _, openFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(openFirst), func(t *testing.T) {
			s := sessionHarness(t)
			ref := ConvRef{"p", 9}
			a := activityReady(s)
			s.take("projects").reply(directoryReply("p"))
			a.frame(t, activitySnapshot("epoch", map[string]string{"p": "one"}))
			var o *exchange
			if openFirst {
				s.Show(Stage, ref)
				o = s.take("open")
				o.frame(t, activityEventFrame(ref.ID, 0, 10, 20))
			}
			release := s.WatchEvents("p")
			defer release()
			x := s.take("timeline")
			x.frame(t, activityEventFrame(ref.ID, 0, 10))
			if !openFirst {
				s.Show(Stage, ref)
				o = s.take("open")
				if s.model.ConversationWriteReady(ref) {
					t.Fatal("a prior snapshot supplied open authority")
				}
				o.frame(t, activityEventFrame(ref.ID, 0, 20))
			}
			if !slices.Equal(entryIDs(s.model.Projects[0].Timeline), []EntryID{10, 20}) || !s.model.ConversationWriteReady(ref) {
				t.Fatal("open and timeline did not converge on the same held events")
			}
			a.frame(t, []byte(`{"ops":[["s",["stamps","p"],"two"]]}`))
			s.none("timeline") // the actual open can cover this alias now
			s.Show(Stage, ConvRef{})
			if s.model.ConversationWriteReady(ref) || !o.cancelled {
				t.Fatal("demand retained a released open's authority")
			}
			if got := s.take("timeline").req.body().After; got != 20 {
				t.Fatalf("event demand did not resume from the shared checkpoint: %d", got)
			}
		})
	}
}
