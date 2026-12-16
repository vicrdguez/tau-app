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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"tau/internal/client"
)

// A missing field leaves the token empty, distinct from JSON 0 or null.
type jsonToken string

func (v *jsonToken) UnmarshalJSON(data []byte) error {
	*v = jsonToken(data)
	return nil
}

// The relay observes only the fields asserted by these journeys. It never
// saves authorization headers, pairing codes, request bodies or server logs.
// Only the reader goes through it; the peer writes directly to the real host.
type observedCall struct {
	name              string
	Project           client.ProjectID
	Conversation      client.ConversationID
	After             jsonToken      `json:"after"`
	InitialEntryLimit jsonToken      `json:"initialEntryLimit"`
	Min               client.EntryID `json:"minEntryId"`
	Max               client.EntryID `json:"maxEntryId"`
	Order             string
	Limit             int
	Cursor            string
	Decision          client.DecisionID
	Basis             client.EntryID
	Choice            client.ChoiceID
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
	gapRequested chan observedCall
	compactRef   client.ConvRef // when set, also hold this ref's descending history
	compactFirst observedWindow
}

func observe(t *testing.T, upstream string, releaseCreate ...<-chan struct{}) *observer {
	t.Helper()
	target, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	o := &observer{
		frames:       make(map[client.ConvRef]int),
		history:      make(chan struct{}),
		gapRequested: make(chan observedCall, 1),
	}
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
					if ref == o.compactRef && o.frames[ref] == 1 {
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
		case "open", "history", "answer", "conversations":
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
		holdGap := call.name == "history" && call.Order == "ascending" && call.Min != 0
		if holdGap {
			select {
			case o.gapRequested <- call:
			default:
			}
		}
		if call.name == "history" && (holdRecent || holdGap) {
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

func (o *observer) waitGapHistory(t *testing.T, ref client.ConvRef, gap client.Gap) {
	t.Helper()
	select {
	case c := <-o.gapRequested:
		if c.Project != ref.Project || c.Conversation != ref.ID || c.Min != gap.After+1 || c.Max != gap.Before {
			t.Fatalf("ascending history = %+v, want %v with bounds [%d,%d]", c, ref, gap.After+1, gap.Before)
		}
		t.Logf("relay held ascending history for %v with minEntryId=%d maxEntryId=%d", ref, c.Min, c.Max)
	case <-time.After(10 * time.Second):
		t.Fatalf("relay did not receive the ascending gap history request for %v", ref)
	}
}

func (o *observer) assertReconnect(t *testing.T, ref client.ConvRef, after client.EntryID) {
	t.Helper()
	o.assertReopens(t, ref, after, 1)
}

func (o *observer) assertReopens(t *testing.T, ref client.ConvRef, after client.EntryID, reopens int) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	var opens []observedCall
	history := false
	for _, c := range o.calls {
		if c.Project != ref.Project || c.Conversation != ref.ID {
			continue
		}
		switch c.name {
		case "open":
			opens = append(opens, c)
		case "history":
			history = history || c.Order == "ascending" && c.Min == after+1
		}
	}
	if !history {
		t.Errorf("no ascending history for %v with minEntryId=%d", ref, after+1)
	}
	if after == 0 || len(opens) < 1+reopens || o.frames[ref] < 1+reopens {
		t.Errorf("real requests for %v: held entry=%d, opens=%+v, SSE data frames=%d; want a held entry and at least %d opens and frames",
			ref, after, opens, o.frames[ref], 1+reopens)
		return
	}
	wantAfter := jsonToken(strconv.FormatUint(uint64(after), 10))
	for i, c := range opens[:1+reopens] {
		t.Logf("open %d for %v: after=%q initialEntryLimit=%q (empty means absent)", i+1, ref, c.After, c.InitialEntryLimit)
		if i == 0 {
			if c.After != "" || c.InitialEntryLimit != "0" {
				t.Errorf("cold open: after=%q initialEntryLimit=%q, want absent after and numeric initialEntryLimit:0", c.After, c.InitialEntryLimit)
			}
		} else if c.After != wantAfter || c.InitialEntryLimit != "" {
			t.Errorf("resume %d: after=%q initialEntryLimit=%q, want held contiguous after=%s and absent initialEntryLimit", i, c.After, c.InitialEntryLimit, wantAfter)
		}
	}
}

func (o *observer) assertSummaryCalls(t *testing.T, project client.ProjectID) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	polls := 0
	var opens []observedCall
	for _, c := range o.calls {
		if c.name == "conversations" && c.Project == project {
			polls++
		}
		if c.name == "open" {
			opens = append(opens, c)
		}
	}
	t.Logf("summary reader: /v1/conversations for %s=%d, /v1/open=%d", project, polls, len(opens))
	if polls != 1 || len(opens) != 0 {
		t.Errorf("first complete poll for %s: want one conversations request and zero metadata opens; opens=%+v", project, opens)
	}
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
