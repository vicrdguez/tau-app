package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Failures this exercises: an empty-looking live stream while history is held,
// updates or recent rows waiting for a later page, loading that outlives a page,
// reads kept alive on Home, and cached rows lost on reopen or reconnect.
func TestPhoneRecentHistory(t *testing.T) {
	p, peer, activity := mountRecentReader(t)
	open := peer.enter(t, p, "")
	open.send <- readerWindow(25, "[]")
	page := readerCall(t, p, peer.pages)
	awaitPhone(t, p, func() bool { return p.HasExactText("Loading history…") })
	phoneHistoryAbsent(t, p, "No messages yet.", "Older messages")

	// Keep the first page blocked while two independent stream frames paint.
	open.send <- readerTail("Live before history")
	awaitPhone(t, p, func() bool { return p.HasExactText("Live before history") })
	open.send <- fmt.Sprintf(`{"ops":[["s",["entries"],[%s]],["s",["docs","pi.live","generation","message","content",0,"text"],"Live reply grew"]]}`, readerEntry(31, "Stream commit"))
	awaitPhone(t, p, func() bool { return p.HasExactText("Live reply grew") })
	conversationInReader(t, p, "Stream commit", 320, 700)
	visible(t, p, "Running", "Loading history…")

	page.send <- fmt.Sprintf(`{"result":{"items":[%s],"next":"prompt-page"}}`, readerEntry(25, "First history reply"))
	page = readerCall(t, p, peer.pages)
	awaitPhone(t, p, func() bool { return p.HasExactText("First history reply") })
	conversationInReader(t, p, "First history reply", 320, 700)
	conversationInReader(t, p, "Live reply grew", 320, 700)
	visible(t, p, "Loading history…")

	tap(t, p, "Back")
	awaitPhone(t, p, func() bool { return readerClosed(open) && readerClosed(page) })
	visible(t, p, "Needs you")
	phoneHistoryAbsent(t, p, "First history reply", "Loading history…")
	open = peer.enter(t, p, "31")
	conversationInReader(t, p, "First history reply", 320, 700) // replacement still held
	visible(t, p, "Showing last received output.")
	phoneHistoryAbsent(t, p, "Loading history…")
	open.send <- readerWindow(31, "[]")
	page = readerCall(t, p, peer.pages)
	page.send <- `{"result":{"items":[{"id":24,"conversationId":4,"kind":"pi.user","model":[{"content":"Latest prompt"}]}],"next":"older"}}`
	awaitPhone(t, p, func() bool { return p.HasExactText("Older messages") })
	conversationInReader(t, p, "Latest prompt", 320, 700)
	phoneHistoryAbsent(t, p, "Loading history…")

	// Resuming the app makes a genuine new stream attempt. While its first
	// frame is blocked, cached output must stay visible without looking live.
	activity.setForeground(false)
	p.Frame()
	activity.setForeground(true)
	resumed := readerCall(t, p, peer.opens)
	resumed.wantOpen(t, "31")
	visible(t, p, "Showing last received output.", "Older messages")
	conversationInReader(t, p, "First history reply", 320, 700)
	resumed.send <- readerWindow(31, "["+readerEntry(32, "Reconnected reply")+"]")
	awaitPhone(t, p, func() bool { return p.HasExactText("Reconnected reply") })
	conversationInReader(t, p, "Latest prompt", 320, 700)
	conversationInReader(t, p, "Reconnected reply", 320, 700)
	phoneHistoryAbsent(t, p, "Showing last received output.", "No messages yet.")

	tap(t, p, "Older messages")
	older := readerCall(t, p, peer.pages)
	visible(t, p, "Loading history…")
	older.send <- fmt.Sprintf(`{"result":{"items":[%s]}}`, readerEntry(23, "Earlier reply"))
	awaitPhone(t, p, func() bool { return p.HasExactText("All messages loaded") })
	conversationInReader(t, p, "Earlier reply", 320, 700)
	phoneHistoryAbsent(t, p, "Older messages", "Loading history…")
}

// A failed first page is not empty or still loading. Retry must be accessible
// with zero entries, switch back to pending on tap, and clear on success. An
// authorization refusal instead removes the read action.
func TestPhoneRecentHistoryFailure(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		retry       bool
	}{
		{"recoverable", `{"result":{"items":null}}`, true},
		{"access refused", `{"refused":{"code":"unauthorized","message":"No device"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, peer, _ := mountRecentReader(t)
			open := peer.enter(t, p, "")
			open.send <- readerWindow(25, "[]")
			page := readerCall(t, p, peer.pages)
			awaitPhone(t, p, func() bool { return p.HasExactText("Loading history…") })
			page.send <- tc.reply
			if !tc.retry {
				awaitPhone(t, p, func() bool { return p.HasExactText("Unavailable") })
				phoneHistoryAbsent(t, p, "Older messages", "Loading history…", "No messages yet.")
				return
			}
			awaitPhone(t, p, func() bool { return p.HasText("Couldn't load history.") })
			phoneHistoryAbsent(t, p, "No messages yet.", "Loading history…", "All messages loaded")
			tap(t, p, "Older messages")
			page = readerCall(t, p, peer.pages)
			visible(t, p, "Loading history…")
			phoneHistoryAbsent(t, p, "Couldn't load history.", "No messages yet.")
			page.send <- fmt.Sprintf(`{"result":{"items":[%s]}}`, readerEntry(25, "Recovered history"))
			awaitPhone(t, p, func() bool { return p.HasExactText("Recovered history") })
			visible(t, p, "All messages loaded", "Running")
			phoneHistoryAbsent(t, p, "Couldn't load history.", "Loading history…", "Older messages")
		})
	}
}

func TestPhoneRecentHistoryEmpty(t *testing.T) {
	for _, tc := range []struct {
		name, entries string
		empty         bool
	}{
		{"confirmed empty", "[]", true},
		{"unrendered entries", `[{"id":1,"conversationId":4,"kind":"pi.system"}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, peer, _ := mountRecentReader(t)
			open := peer.enter(t, p, "")
			phoneHistoryAbsent(t, p, "No messages yet.", "Loading history…", "Older messages")
			open.send <- readerWindow(0, tc.entries)
			awaitPhone(t, p, func() bool { return p.HasExactText("Running") })
			if p.HasExactText("No messages yet.") != tc.empty {
				t.Fatalf("empty notice should be visible=%t: %v", tc.empty, p.Texts())
			}
			phoneHistoryAbsent(t, p, "Loading history…", "Older messages", "All messages loaded")
		})
	}
}

// Send and release replies from the mounted test, not from a sleep in the
// handler. awaitPhone supplies only a deadlock guard around event delivery.
type readerExchange struct {
	body map[string]json.RawMessage
	send chan string
	done <-chan struct{}
}

func (call readerExchange) wantOpen(t *testing.T, wantAfter string) {
	t.Helper()
	wantLimit := ""
	if wantAfter == "" {
		wantLimit = "0"
	}
	after, limit := string(call.body["after"]), string(call.body["initialEntryLimit"])
	if after != wantAfter || limit != wantLimit {
		t.Errorf("reader open: got after=%q initialEntryLimit=%q, want after=%q initialEntryLimit=%q (empty means absent)",
			after, limit, wantAfter, wantLimit)
	}
}

type recentReaderPeer struct {
	entered      atomic.Bool
	opens, pages chan readerExchange
}

func mountRecentReader(t *testing.T) (*ui.Tester, *recentReaderPeer, *phoneActivity) {
	t.Helper()
	return mountReaderPeer(t, 320, 720, false)
}

func mountReaderPeer(t *testing.T, w, h float32, compact bool) (*ui.Tester, *recentReaderPeer, *phoneActivity) {
	t.Helper()
	peer := &recentReaderPeer{opens: make(chan readerExchange, 4), pages: make(chan readerExchange, 4)}
	const token = "test-reader-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("reader did not use paired credentials")
		}
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","open","history","projects","conversations"]}}`)
		case "/v1/projects":
			fmt.Fprint(w, `{"result":{"items":[{"project":"reader"}]}}`)
		case "/v1/conversations":
			fmt.Fprint(w, `{"result":{"items":[{"conversation":4,"name":"Live reader","state":"running"}]}}`)
		case "/v1/inbox", "/v1/timeline":
			frame := `{"ops":[["r",{}]]}`
			if r.URL.Path == "/v1/timeline" {
				frame = `{"ops":[["r",{"conversation":{"id":99},"entries":[]}]]}`
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", frame)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1/open", "/v1/history":
			stream := r.URL.Path == "/v1/open"
			calls := peer.pages
			var body map[string]json.RawMessage
			raw, err := io.ReadAll(r.Body) // consume the body so the server observes cancellation
			if err != nil {
				return
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Error(err)
				return
			}
			if stream && !peer.entered.Load() {
				t.Error("Home opened a conversation before the reader was shown")
			}
			// This journey holds the legacy zero + history path open deliberately.
			if !compact && body["entryView"] != nil {
				if !stream || string(body["entryView"]) != `"compact"` || string(body["initialEntryLimit"]) != "6" || body["after"] != nil {
					t.Errorf("unexpected compact attempt: %s", raw)
				}
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"refused":{"code":"bad_request","message":"The body does not fit the call.","errors":[{"path":"/entryView","keyword":"additionalProperties","message":"unknown field"}]}}`)
				return
			}
			if stream {
				calls = peer.opens
				w.Header().Set("Content-Type", "text/event-stream")
			}
			done := r.Context().Done()
			call := readerExchange{body, make(chan string, 1), done}
			select {
			case calls <- call:
			case <-done:
				return
			}
			for {
				select {
				case reply := <-call.send:
					if !stream {
						fmt.Fprint(w, reply)
						return
					}
					fmt.Fprintf(w, "data: %s\n\n", reply)
					w.(http.Flusher).Flush()
				case <-done:
					return
				}
			}
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		}
	}))
	t.Cleanup(server.Close)
	profile, _, _ := privatePhone(t)
	local, err := profile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := local.Remember(server.URL, "reader-phone", token); err != nil {
		t.Fatal(err)
	}
	activity := newPhoneActivity()
	p := mountLivePhone(t, profile, activity, w, h)
	t.Cleanup(p.Close)
	awaitPhone(t, p, func() bool { return p.HasExactText("Connected") && p.HasExactText("Live reader") })
	return p, peer, activity
}

func (peer *recentReaderPeer) enter(t *testing.T, p *ui.Tester, wantAfter string) readerExchange {
	t.Helper()
	peer.entered.Store(true)
	tap(t, p, "Conversation reader #4")
	open := readerCall(t, p, peer.opens)
	open.wantOpen(t, wantAfter)
	return open
}

func readerCall(t *testing.T, p *ui.Tester, calls <-chan readerExchange) readerExchange {
	t.Helper()
	awaitPhone(t, p, func() bool { return len(calls) != 0 })
	return <-calls
}

func readerClosed(call readerExchange) bool {
	select {
	case <-call.done:
		return true
	default:
		return false
	}
}

func readerWindow(before int, entries string) string {
	return fmt.Sprintf(`{"ops":[["r",{"conversation":{"id":4},"before":%d,"entries":%s,"docs":{"pi.live":{"run":{"taskId":7}}}}]]}`, before, entries)
}

func readerEntry(id int, text string) string {
	return fmt.Sprintf(`{"id":%d,"conversationId":4,"kind":"pi.assistant","model":[{"content":[{"type":"text","text":%q}]}]}`, id, text)
}

func readerTail(text string) string {
	return fmt.Sprintf(`{"ops":[["s",["docs","pi.live","generation"],{"message":{"content":[{"type":"text","text":%q}]}}]]}`, text)
}

func phoneHistoryAbsent(t *testing.T, p *ui.Tester, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if p.HasText(text) {
			t.Errorf("unexpected %q; text: %v", text, p.Texts())
		}
	}
}
