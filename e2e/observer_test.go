//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"tau/internal/client"
)

const compactOpenAfter client.EntryID = 9007199254740990

// The relay observes only the fields asserted by these journeys. It never
// saves authorization headers, pairing codes, request bodies or server logs.
// Only the reader goes through it; the peer writes directly to the real host.
type observedCall struct {
	name         string
	Project      client.ProjectID
	Conversation client.ConversationID
	After        client.EntryID
	Min          client.EntryID `json:"minEntryId"`
	Max          client.EntryID `json:"maxEntryId"`
	Order        string
	Limit        int
	Cursor       string
	Decision     client.DecisionID
	Basis        client.EntryID
	Choice       client.ChoiceID
}

type observer struct {
	URL          string
	cut          atomic.Bool
	mu           sync.Mutex
	calls        []observedCall
	frames       map[client.ConvRef]int
	probe        string
	seen         chan struct{}
	history      chan struct{}
	compactRef   client.ConvRef // when set, also hold this ref's descending history
	compactFirst observedWindow
}

func observe(t *testing.T, upstream string, releaseCreate ...<-chan struct{}) *observer {
	t.Helper()
	target, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	o := &observer{frames: make(map[client.ConvRef]int), history: make(chan struct{})}
	transport := &http.Transport{}
	proxy := &httputil.ReverseProxy{
		Transport:    transport,
		ErrorLog:     log.New(io.Discard, "", 0), // expected EOF on the deliberate crash
		Rewrite:      func(r *httputil.ProxyRequest) { r.SetURL(target) },
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) },
		ModifyResponse: func(resp *http.Response) error {
			c, _ := resp.Request.Context().Value(observedKey{}).(observedCall)
			if c.name == "create" && len(releaseCreate) == 1 && resp.StatusCode == http.StatusOK {
				// Hold a genuine host response so the native pending state
				// is observable without racing the server or inventing a receipt.
				select {
				case <-releaseCreate[0]:
				case <-resp.Request.Context().Done():
					return resp.Request.Context().Err()
				}
			}
			if c.name == "open" && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
				ref := client.ConvRef{Project: c.Project, ID: c.Conversation}
				resp.Body = &frameReader{ReadCloser: resp.Body, line: func(line []byte) {
					if !bytes.HasPrefix(line, []byte("data:")) {
						return
					}
					o.mu.Lock()
					defer o.mu.Unlock()
					o.frames[ref]++
					if ref == o.compactRef && o.frames[ref] == 1 && c.After == compactOpenAfter {
						o.compactFirst = firstWindow(bytes.TrimSpace(line[len("data:"):]))
					}
					if o.probe != "" && bytes.Contains(line, []byte(o.probe)) {
						close(o.seen)
						o.probe = ""
					}
				}}
			}
			return nil
		},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.cut.Load() {
			// Do not let retries reach the restarted server until the peer
			// has advanced it. A cut produces no fabricated tau response.
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		call := observedCall{name: strings.TrimPrefix(r.URL.Path, "/v1/")}
		switch call.name {
		case "open", "history", "answer":
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if err != nil || json.Unmarshal(body, &call) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		o.mu.Lock()
		o.calls = append(o.calls, call)
		holdRecent := o.compactRef.ID != 0 && call.Order == "descending" && o.compactRef == (client.ConvRef{Project: call.Project, ID: call.Conversation})
		o.mu.Unlock()
		if call.name == "history" && (holdRecent || call.Order == "ascending" && call.Min != 0) {
			select {
			case <-o.history:
			case <-r.Context().Done():
				return
			}
		}
		proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), observedKey{}, call)))
	}))
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
		transport.CloseIdleConnections()
	})
	o.URL = server.URL
	return o
}

func (o *observer) allowHistory() { close(o.history) }

func (o *observer) assertReconnect(t *testing.T, ref client.ConvRef, after client.EntryID) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	var opens []client.EntryID
	history := false
	for _, c := range o.calls {
		if c.Project != ref.Project || c.Conversation != ref.ID {
			continue
		}
		switch c.name {
		case "open":
			opens = append(opens, c.After)
		case "history":
			history = history || c.Order == "ascending" && c.Min == after+1
		}
	}
	if after == 0 || after >= compactOpenAfter || len(opens) < 2 || opens[0] != compactOpenAfter || opens[1] != after || !history || o.frames[ref] < 2 {
		t.Fatalf("real requests for %v: open.after %v (want compact %d then held entry %d), matching ascending history=%v, SSE data frames=%d",
			ref, opens, compactOpenAfter, after, history, o.frames[ref])
	}
	t.Logf("real requests for %v: open.after=%v, ascending history minEntryId=%d, SSE data frames=%d", ref, opens, after+1, o.frames[ref])
}

func (o *observer) requireCalls(t *testing.T, names ...string) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, name := range names {
		if !slices.ContainsFunc(o.calls, func(c observedCall) bool { return c.name == name }) {
			t.Errorf("did not observe a real %s request", name)
		}
	}
}

func (o *observer) assertNoAnswer(t *testing.T) {
	t.Helper()
	if n := len(o.answers()); n != 0 {
		t.Fatalf("sent %d answer requests before confirmation", n)
	}
}

func (o *observer) assertAnswer(t *testing.T, d client.Decision, choice client.ChoiceID) {
	t.Helper()
	calls := o.answers()
	if len(calls) != 1 || calls[0].Project != d.Ref.Project || calls[0].Decision != d.Ref.ID || calls[0].Basis != d.Basis || calls[0].Choice != choice {
		t.Fatalf("answer requests = %+v; want exactly one for %v basis %d choice %q", calls, d.Ref, d.Basis, choice)
	}
	t.Logf("native window sent one answer for %v basis %d choice %q", d.Ref, d.Basis, choice)
}

func (o *observer) answers() []observedCall {
	o.mu.Lock()
	defer o.mu.Unlock()
	var calls []observedCall
	for _, call := range o.calls {
		if call.name == "answer" {
			calls = append(calls, call)
		}
	}
	return calls
}

func (o *observer) watchFrame(text string) <-chan struct{} {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.probe, o.seen = text, make(chan struct{})
	return o.seen
}

func waitFrame(t *testing.T, seen <-chan struct{}) {
	t.Helper()
	select {
	case <-seen:
	case <-time.After(10 * time.Second):
		t.Fatal("the relay did not receive the expected real stream frame")
	}
}

type observedKey struct{}

type frameReader struct {
	io.ReadCloser
	pending []byte
	line    func([]byte)
}

func (r *frameReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.pending = append(r.pending, p[:n]...)
	for {
		line, rest, found := bytes.Cut(r.pending, []byte{'\n'})
		if !found {
			break
		}
		r.line(line)
		r.pending = rest
	}
	return n, err
}
