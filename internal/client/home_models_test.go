package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Repeated or partially overlapping visibility must not restart work. A
// poll, unmount or blur can obsolete a pending reply, even for a reused ID.
func TestHomeModelsDemandAndFreshness(t *testing.T) {
	s := sessionHarness(t)
	inbox := s.ready()
	inbox.frame(t, []byte(`{"ops":[["r",{}]]}`))
	p, q := ConvRef{"p", 1}, ConvRef{"q", 1}
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"},{"project":"q"}]}}`))
	poll := func(project ProjectID, state RunState) {
		t.Helper()
		x := s.take("conversations")
		if x.req.body().Project != project {
			t.Fatal(x.req.body())
		}
		x.reply([]byte(fmt.Sprintf(`{"result":{"items":[{"conversation":1,"state":%q}]}}`, state)))
	}
	poll("p", Running)
	poll("q", Running)
	s.none("open")
	s.WatchHomeModels([]ConvRef{p, p})
	first := s.take("open")
	s.WatchHomeModels([]ConvRef{q, p})
	other := s.take("open")
	s.WatchHomeModels([]ConvRef{p, q, q})
	s.none("open")
	if first.cancelled || first.req.body().Project != p.Project || other.req.body().Project != q.Project {
		t.Fatal("overlapping demand restarted or mis-keyed a probe")
	}
	first.emit(readResult{value: ModelID("vendor/first")})
	other.emit(readResult{value: ModelID("vendor/other")})
	check := func(a, b ModelID) {
		t.Helper()
		if x, y := s.model.HomeModel(p), s.model.HomeModel(q); x != a || y != b {
			t.Fatalf("Home models: got %q, %q; want %q, %q", x, y, a, b)
		}
	}
	check("vendor/first", "vendor/other")
	s.advance(10 * time.Second)
	poll("p", Running)
	late := s.take("open")
	poll("q", Running)
	s.take("open").emit(readResult{message: "connection cut"})
	check("vendor/first", "")
	s.WatchHomeModels([]ConvRef{q, p})
	s.none("open") // an error waits for a fresh poll, not a repeated declaration
	s.advance(10 * time.Second)
	poll("p", Idle)
	poll("q", Running)
	q2 := s.take("open")
	late.emit(readResult{value: ModelID("vendor/stale")})
	if !late.cancelled || polledState(&s.model, p) != Idle {
		t.Fatal("obsolete probe survived a new run observation")
	}
	check("", "")
	s.SetFocused(false)
	q2.emit(readResult{value: ModelID("vendor/also-stale")})
	check("", "")
	if !q2.cancelled {
		t.Fatal("probe survived blur")
	}
	s.SetFocused(true)
	poll("p", Running)
	poll("q", Running)
	next := s.take("open")
	if next.req.body().Project != "p" {
		t.Fatal(next.req.body())
	}
	q3 := s.take("open")
	q3.emit(readResult{value: ModelID("vendor/refreshed")})
	check("", "vendor/refreshed")
	s.WatchHomeModels(nil)
	next.emit(readResult{value: ModelID("vendor/after-unmount")})
	check("", "")
	if !next.cancelled || len(s.model.Open) != 0 || len(s.model.Labels) != 0 {
		t.Fatal("background hint outlived its demand or published conversation state")
	}
	s.none("open", "history")
}

// Moving or dropping Peek cannot strand a visible row until the next poll
// or bring back the hint the watch replaced (including a missing model).
func TestHomeModelsResumeWhenPeekMoves(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"running"},{"conversation":2,"state":"running"}]}}`))
	a, b := ConvRef{"p", 1}, ConvRef{"p", 2}
	s.WatchHomeModels([]ConvRef{a, b})
	s.take("open").emit(readResult{value: ModelID("provider/old-a")})
	pending := s.take("open")
	s.Show(Peek, a)
	first := s.take("open")
	first.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":1},"entries":[],"docs":{"pi.live":{"run":{"taskId":1}},"pi.agent":{"model":{"provider":"provider","modelId":"watched-a"}}}}]]}`))
	s.Show(Peek, b)
	if !first.cancelled || s.model.HomeModel(a) != "provider/watched-a" {
		t.Fatal("switching Peek dropped the current watched model or resurrected the old hint")
	}
	watch := s.take("open")
	probe := s.take("open")
	checkOpenJSON(t, watch.req.encode(), b, "")
	checkOpenJSON(t, probe.req.encode(), a, `,"initialEntryLimit":0`)
	watch.frame(t, []byte(fm8Open(2, `{"run":{"taskId":2}}`)))
	pending.emit(readResult{value: ModelID("provider/stale-b")})
	s.Show(Peek, ConvRef{})
	if !pending.cancelled || s.model.HomeModel(b) != "" {
		t.Fatal("late pre-watch hint replaced a missing watched model")
	}
	s.take("open").emit(readResult{value: ModelID("provider/refreshed-b")})
	probe.emit(readResult{value: ModelID("provider/refreshed-a")})
	if s.model.HomeModel(a) != "provider/refreshed-a" || s.model.HomeModel(b) != "provider/refreshed-b" {
		t.Fatal("visible rows did not refresh after Peek moved away")
	}
}

func TestHomeModelsShareFM8BudgetButNotForeground(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":8,"state":"failed"},{"conversation":9,"state":"failed"},{"conversation":1,"state":"running"},{"conversation":2,"state":"running"},{"conversation":3,"state":"running"}]}}`))
	failA, failB := s.take("open"), s.take("open")
	a, b, offscreen := ConvRef{"p", 1}, ConvRef{"p", 2}, ConvRef{"p", 3}
	s.WatchHomeModels([]ConvRef{a, b, offscreen})
	held := s.take("open")
	s.none("open")
	if s.wake.Present && s.wake.Millis <= s.now.UnixMilli() {
		t.Fatal("queued probes armed an immediate wake")
	}
	s.WatchHomeModels([]ConvRef{a, b})
	s.Show(Peek, b)
	watch := s.take("open")
	if watch.req.body().Conversation != b.ID || watch.req.body().After != 0 {
		t.Fatal("the foreground open did not bypass the probe budget", watch.req.body())
	}
	watch.frame(t, []byte(fm8Open(2, `{"run":{"taskId":12}}`)))
	failA.emit(readResult{value: Stopped})
	s.none("open") // neither the watched row nor the dropped queued row needs a probe
	held.emit(readResult{value: ModelID("provider/hint")})
	s.Show(Stage, a)
	stage := s.take("open")
	stage.frame(t, []byte(fm8Open(1, `{"run":{"taskId":13}}`)))
	if s.model.HomeModel(a) != "" {
		t.Fatal("a hint beat the watched agent's missing model")
	}
	stage.frame(t, []byte(`{"ops":[["s",["docs","pi.agent"],{"model":{"provider":"provider","modelId":"watched"}}]]}`))
	if s.model.HomeModel(a) != "provider/watched" || !s.open(a).StreamLive || polledState(&s.model, ConvRef{"p", failA.req.body().Conversation}) != Stopped {
		t.Fatalf("watched facts or FM8 classification were lost: model=%q, stream=%v, rows=%+v", s.model.HomeModel(a), s.open(a).StreamLive, s.model.Conversations)
	}
	stage.frame(t, []byte(`{"ops":[["s",["docs","pi.agent"],{}]]}`))
	stage.emit(streamEnd{})
	if s.model.HomeModel(a) != "" {
		t.Fatal("cut resurrected a superseded hint")
	}
	failB.emit(streamEnd{reason: wireEndRevoked})
	if s.model.Link.State != Revoked || !watch.cancelled {
		t.Fatal("FM8 revocation was lost under shared load")
	}
}

func TestMetadataProbesDoNotLiftWriteFence(t *testing.T) {
	s := sessionHarness(t)
	inbox := s.ready()
	inbox.frame(t, []byte(`{"ops":[["r",{}]]}`))
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"running"},{"conversation":2,"state":"failed"}]}}`))
	failure := s.take("open")
	ref := ConvRef{"p", 1}
	s.WatchHomeModels([]ConvRef{ref})
	probe := s.take("open")
	s.take("faults").emit(readResult{refusal: Refusal{Code: "unauthorized"}})
	probe.emit(readResult{value: ModelID("provider/current")})
	failure.emit(readResult{value: Stopped})
	if s.model.HomeModel(ref) != "provider/current" || polledState(&s.model, ConvRef{"p", 2}) != Stopped ||
		s.model.WriteReady() || s.model.Authorization.Code != "unauthorized" {
		t.Fatal("display-only probe lifted the write fence or its result did not appear")
	}
}

func TestHomeModelProbeHTTPFirstReplacementOnly(t *testing.T) {
	const running = `"pi.live":{"run":{"taskId":1}}`
	const model = `"pi.agent":{"model":{"provider":"provider","modelId":"visible"}}`
	for _, tc := range []struct {
		name, first string
		want        ModelID
		refusal     string
	}{
		{"running", `{"conversation":{"id":1},"before":92,"entries":[],"docs":{` + running + "," + model + `}}`, "provider/visible", ""},
		{"stopped", `{"conversation":{"id":1},"entries":[],"docs":{` + model + `}}`, "", ""},
		{"missing", `{"conversation":{"id":1},"entries":[],"docs":{` + running + `}}`, "", ""},
		{"wrong ID", `{"conversation":{"id":2},"entries":[],"docs":{` + running + "," + model + `}}`, "", ""},
		{"unauthorized", "", "", "unauthorized"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			closed := make(chan struct{})
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				checkOpenJSON(t, requestJSON(t, r), ConvRef{"p", 1}, `,"initialEntryLimit":0`)
				if r.Method != http.MethodPost || r.URL.Path != "/v1/open" ||
					r.Header.Get("Authorization") != "Bearer "+pairTestToken {
					t.Errorf("unexpected probe POST: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Tau-Protocol", "1")
				if tc.refusal != "" {
					fmt.Fprintf(w, `{"refused":{"code":%q,"message":"not authorized"}}`, tc.refusal)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, ": heartbeat\n\ndata: {\"ops\":[[\"r\",%s]]}\n\n", tc.first)
				fmt.Fprint(w, "data: "+`{"ops":[["r",{"conversation":{"id":1},"entries":[],"docs":{`+running+`,"pi.agent":{"model":{"provider":"provider","modelId":"too-late"}}}}]]}`+"\n\n")
				fmt.Fprint(w, "data: {\"end\":{\"reason\":\"revoked\"}}\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				close(closed)
			}))
			defer h.Close()
			w, err := newWireTransport(h.URL, pairTestToken)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			s := sessionHarness(t)
			s.ready() // probes only need open, not history
			s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
			s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":1,"state":"running"}]}}`))
			s.WatchHomeModels([]ConvRef{{"p", 1}})
			got, ok := probeRun(ctx, w, s.take("open").req).(readResult)
			hint, _ := got.value.(ModelID)
			if !ok || hint != tc.want || got.refusal.Code != tc.refusal {
				t.Fatalf("unexpected result: %+v", got)
			}
			if tc.refusal == "" {
				select {
				case <-closed:
				case <-ctx.Done():
					t.Fatal("probe did not close the response after its first frame")
				}
			}
		})
	}
}
