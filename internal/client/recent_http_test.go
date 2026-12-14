package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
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
			var b readBody
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b != (readBody{Project: "p", Conversation: 4, After: 9007199254740990}) {
				t.Errorf("not a compact open: %+v (%v)", b, err)
			}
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

func entryIDs(c Conv) []EntryID {
	ids := make([]EntryID, 0, len(c.Entries))
	for _, e := range c.Entries {
		ids = append(ids, e.ID)
	}
	return ids
}
