package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"tau/internal/local"
)

// Use the actual authenticated HTTP and SSE transports. Hold history open
// until the UI has received a live replacement AND a subsequent commit/tail.
func TestRecentLiveHTTP(t *testing.T) {
	page := make(chan struct{})
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.Header.Get("Authorization") != "Bearer tau.reader.secret" {
			t.Error("missing token")
		}
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","open","history"]}}`)
		case "/v1/open":
			raw := requestJSON(t, r)
			if hasCompactView(t, raw) {
				checkOpenJSON(t, raw, ConvRef{"p", 4}, `,"initialEntryLimit":6,"entryView":"compact"`)
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, compactRefusal)
				return
			}
			checkOpenJSON(t, raw, ConvRef{"p", 4}, `,"initialEntryLimit":0`)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"ops":[["r",{"conversation":{"id":4},"before":25,"entries":[],"docs":{"pi.live":{"run":{"taskId":7},"generation":{"message":{"content":[{"type":"text","text":"live"}]}}}}}]]}`+"\n\n")
			w.(http.Flusher).Flush()
			fmt.Fprint(w, `data: {"ops":[["s",["entries"],[{"id":31,"conversationId":4,"kind":"pi.assistant","model":[{"content":[{"type":"text","text":"later commit"}]}]}]],["s",["docs","pi.live","generation","message","content",0,"text"],"live now"]]}`+"\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1/history":
			var b readBody
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b != (readBody{Project: "p", Conversation: 4, Order: "descending", Max: 25, Limit: 6}) {
				t.Errorf("not the anchored recent page: %+v (%v)", b, err)
			}
			select {
			case <-page:
				fmt.Fprint(w, `{"result":{"items":[{"id":25,"conversationId":4,"kind":"pi.assistant","model":[{"content":[{"type":"text","text":"recent reply"}]}]},{"id":24,"conversationId":2,"kind":"pi.user","model":[{"content":"inherited prompt"}]}]}}`)
			case <-r.Context().Done():
			}
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		}
	}))
	defer h.Close()
	server, err := local.Memory().Remember(h.URL, "reader", "tau.reader.secret")
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{now: time.Now()}
	var m Model
	posts := make(chan func(), 32)
	c := Dial(Env{Now: func() time.Time { return clock.now }, After: clock.after, Post: func(f func()) { posts <- f }, Commit: func(f func(*Model)) { f(&m) }, Local: server})
	defer c.Close()
	ref := ConvRef{"p", 4}
	c.Show(Peek, ref)
	await := func(until func(Conv) bool) Conv {
		t.Helper()
		timeout := time.After(5 * time.Second) // deadlock guard, not a latency assertion
		for {
			if got, ok := m.conv(ref); ok && until(got) {
				return got
			}
			select {
			case post := <-posts:
				post()
			case <-timeout:
				t.Fatalf("did not receive expected HTTP facts: %+v", m.Open)
			}
		}
	}
	got := await(func(g Conv) bool { return len(g.Tail) == 1 && g.Tail[0].Text == "live now" })
	if !got.StreamLive || got.Live.Task != 7 || !got.OlderPending || got.OlderDone || !slices.Equal(entryIDs(got), []EntryID{31}) {
		t.Fatalf("live stream did not progress independently of history: %+v", got)
	}
	close(page)
	got = await(func(g Conv) bool { return len(g.Entries) == 3 })
	if !slices.Equal(entryIDs(got), []EntryID{24, 25, 31}) || got.Entries[0].Conv.ID != 2 || !got.OlderDone || got.OlderPending || got.Tail[0].Text != "live now" || got.Blocks[1].Text != "recent reply" {
		t.Fatalf("recent page did not merge with newer stream facts: %+v", got)
	}
	if label, ok := m.FirstInput(ref); !ok || label != "inherited prompt" {
		t.Fatalf("reaching the start did not establish the label: %q, %v", label, ok)
	}
}

// Exercise refusals from the real HTTP transport with actual legacy row
// demand. Whichever caller learns first, later callers must use one ordinary
// attempt, even after a fresh handshake on an explicit reconnect.
func TestLiveOnlyOldServerHTTP(t *testing.T) {
	watched, home, failed, cold := ConvRef{"p", 4}, ConvRef{"p", 5}, ConvRef{"p", 6}, ConvRef{"p", 7}
	for _, first := range []struct {
		name string
		ref  ConvRef
	}{{"watch", watched}, {"home probe", home}, {"failure probe", failed}} {
		t.Run(first.name, func(t *testing.T) {
			var afterReconnect atomic.Bool
			var opens [8]atomic.Int32
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Tau-Protocol", "1")
				if r.Header.Get("Authorization") != "Bearer "+pairTestToken {
					t.Error("missing token")
				}
				switch r.URL.Path {
				case "/v1/":
					history := ""
					if first.ref == watched || afterReconnect.Load() {
						history = `,"history"`
					}
					fmt.Fprintf(w, `{"refused":{"code":"unknown_call","message":"","calls":["open","projects","conversations"%s]}}`, history)
				case "/v1/projects":
					fmt.Fprint(w, `{"result":{"items":[{"project":"p"}]}}`)
				case "/v1/conversations":
					state, name := "idle", ""
					if first.ref == failed || afterReconnect.Load() {
						state = "failed"
					}
					if afterReconnect.Load() {
						name = "fresh failure" // do not satisfy the new poll from a cached legacy classification
					}
					fmt.Fprintf(w, `{"result":{"items":[{"conversation":5,"state":"running"},{"conversation":6,"state":%q,"name":%q}]}}`, state, name)
				case "/v1/open":
					raw := requestJSON(t, r)
					var b readBody
					if err := json.Unmarshal(raw, &b); err != nil || b.Conversation < 4 || b.Conversation > 7 {
						t.Errorf("unexpected open: %s (%v)", raw, err)
						return
					}
					ref := ConvRef{"p", b.Conversation}
					if hasCompactView(t, raw) {
						fields := `,"entryView":"compact"`
						if !afterReconnect.Load() {
							fields += `,"initialEntryLimit":6`
						} else if ref == watched {
							fields += `,"after":40`
						}
						checkOpenJSON(t, raw, ref, fields)
						w.WriteHeader(http.StatusBadRequest)
						fmt.Fprint(w, compactRefusal)
						return
					}
					n := opens[ref.ID].Add(1)
					if ref == first.ref && n == 1 {
						checkOpenJSON(t, raw, ref, `,"initialEntryLimit":0`)
						w.WriteHeader(http.StatusBadRequest)
						fmt.Fprint(w, `{"refused":{"code":"bad_request","message":"The body does not fit the call."}}`)
						return
					}
					fields := ""
					if ref == watched && afterReconnect.Load() {
						fields = `,"after":40`
					}
					checkOpenJSON(t, raw, ref, fields)
					w.Header().Set("Content-Type", "text/event-stream")
					switch ref {
					case home:
						fmt.Fprint(w, "data: "+`{"ops":[["r",{"conversation":{"id":5},"before":90,"entries":[],"docs":{"pi.live":{"run":{"taskId":1}},"pi.agent":{"model":{"provider":"p","modelId":"legacy"}}}}]]}`+"\n\n")
					case failed:
						fmt.Fprint(w, "data: "+fm8Open(6, `{"runFailure":{"reason":"aborted"}}`)+"\n\n")
					default:
						entries := `[{"id":40,"conversationId":4,"kind":"pi.assistant"}]`
						if ref == cold || afterReconnect.Load() {
							entries = "[]"
						}
						fmt.Fprintf(w, "data: {\"ops\":[[\"r\",{\"conversation\":{\"id\":%d},\"entries\":%s}]]}\n\n", ref.ID, entries)
					}
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				case "/v1/inbox", "/v1/timeline", "/v1/extensions", "/v1/models", "/v1/telemetry", "/v1/faults":
					fmt.Fprint(w, `{"result":{"items":[]}}`)
				default:
					t.Errorf("unexpected call in open/probe journey: %s", r.URL.Path)
				}
			}))
			defer h.Close()
			server, err := local.Memory().Remember(h.URL, "laptop", pairTestToken)
			if err != nil {
				t.Fatal(err)
			}
			clock := &fakeClock{now: time.Now()}
			var m Model
			posts := make(chan func(), 64)
			c := Dial(Env{Now: func() time.Time { return clock.now }, After: clock.after, Post: func(f func()) { posts <- f }, Commit: func(f func(*Model)) { f(&m) }, Local: server})
			defer c.Close()
			await := func(until func() bool) {
				t.Helper()
				timeout := time.After(3 * time.Second)
				for !until() {
					select {
					case post := <-posts:
						post()
					case <-timeout:
						t.Fatalf("waiting for old-server result: watch=%d home=%d failure=%d cold=%d",
							opens[4].Load(), opens[5].Load(), opens[6].Load(), opens[7].Load())
					}
				}
			}
			hasModel := func() bool { return m.HomeModel(home) == "p/legacy" }
			stopped := func() bool { return polledState(&m, failed) == Stopped }
			watchLive := func() bool { v, _ := m.conv(watched); return v.StreamLive }
			switch first.ref {
			case watched:
				c.Show(Stage, watched)
				await(watchLive)
			case home:
				c.WatchHomeModels([]ConvRef{home})
				await(hasModel)
			case failed:
				await(stopped)
			}
			if opens[first.ref.ID].Load() != 2 {
				t.Fatal("legacy fallback did not make exactly two requests")
			}
			c.WatchHomeModels([]ConvRef{home})
			c.Show(Stage, watched)
			await(func() bool { return hasModel() && watchLive() })
			if len(m.Open) != 1 || !slices.Equal(entryIDs(m.Open[0]), []EntryID{40}) {
				t.Fatalf("probe supplied transcript or ordinary window did not arrive: %+v", m.Open)
			}

			afterReconnect.Store(true)
			c.Reconnect()
			c.Show(Peek, cold)
			await(func() bool {
				z, _ := m.conv(cold)
				return watchLive() && z.StreamLive && hasModel() && stopped()
			})
			for _, ref := range []ConvRef{watched, home, failed, cold} {
				want := int32(2)
				if ref == cold || ref == failed && first.ref != failed {
					want = 1
				}
				if ref == first.ref {
					want++
				}
				if got := opens[ref.ID].Load(); got != want {
					t.Errorf("open count for %v = %d, want %d", ref, got, want)
				}
			}
		})
	}
}

func requestJSON(t *testing.T, r *http.Request) []byte {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read request: %v", err)
	}
	return raw
}

func hasCompactView(t *testing.T, raw []byte) bool {
	t.Helper()
	var b struct{ EntryView string }
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Errorf("invalid open JSON: %v", err)
	}
	return b.EntryView == "compact"
}

func checkOpenJSON(t *testing.T, raw []byte, ref ConvRef, fields string) {
	t.Helper()
	if ref.ID != 0 {
		fields = fmt.Sprintf(`,"conversation":%d%s`, ref.ID, fields)
	}
	want := fmt.Sprintf(`{"project":%q%s}`, ref.Project, fields)
	var got, expected map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Errorf("invalid open JSON %q: %v", raw, err)
		return
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Errorf("invalid test expectation %q: %v", want, err)
		return
	}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("open JSON = %s, want %s", raw, want)
	}
}

func entryIDs(c Conv) []EntryID {
	ids := make([]EntryID, 0, len(c.Entries))
	for _, e := range c.Entries {
		ids = append(ids, e.ID)
	}
	return ids
}
