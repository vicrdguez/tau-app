package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testWire(t *testing.T, base string) *wireTransport {
	t.Helper()
	w, err := newWireTransport(base, "tau.laptop.test")
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func wireTestServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return s
}

func TestFC1CallOutcomesComeFromEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   wireOutcome
		code   string
	}{
		{"proxy conflict", 409, "<html>proxy</html>", wireUnknown, ""},
		{"proxy timeout", 408, "upstream timeout", wireUnknown, ""},
		{"unrecognized object", 200, `{"message":"done"}`, wireUnknown, ""},
		{"empty", 200, "", wireUnknown, ""},
		{"trailing junk", 200, `{"result":{}} {}`, wireUnknown, ""},
		{"invalid UTF-8", 200, "{\"result\":\"\xff\"}", wireUnknown, ""},
		{"bad code", 409, `{"refused":{"code":null,"message":"busy"}}`, wireUnknown, ""},
		{"bad message", 409, `{"refused":{"code":"busy","message":1}}`, wireUnknown, ""},
		{"unrecognized key case", 200, `{"Result":{}}`, wireUnknown, ""},
		{"ambiguous", 200, `{"result":{},"refused":{"code":"busy","message":""}}`, wireUnknown, ""},
		{"done despite status", 409, `{"result":{"id":9007199254740993}}`, wireDone, ""},
		{"null result", 500, `{"result":null}`, wireDone, ""},
		{"refused despite status", 200, `{"refused":{"code":"future_code","message":"server sentence","open":{"id":42}}}`, wireRefused, "future_code"},
		{"unknown despite status", 200, `{"unknown":{"code":"storage_failed","message":"did not settle"}}`, wireUnknown, "storage_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Tau-Protocol", "1")
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			reply := testWire(t, s.URL).call(t.Context(), "input", []byte("{}"))
			if reply.kind != tc.want || reply.code != tc.code {
				t.Fatalf("kind = %v, code = %q, err = %v; want %v, %q", reply.kind, reply.code, reply.err, tc.want, tc.code)
			}
			switch tc.name {
			case "done despite status":
				var decoded struct{ ID uint64 }
				if err := reply.decodeResult(&decoded); err != nil || decoded.ID != 9007199254740993 {
					t.Fatalf("decoded %+v, err %v", decoded, err)
				}
			case "refused despite status":
				var detail struct{ ID int }
				if ok, err := reply.decodeDetail("open", &detail); !ok || err != nil || detail.ID != 42 || reply.message != "server sentence" {
					t.Fatalf("detail %+v, present %v, err %v; message %q", detail, ok, err, reply.message)
				}
			case "unknown despite status":
				if reply.message != "did not settle" {
					t.Fatalf("unknown lost server message: %q", reply.message)
				}
			}
		})
	}
}

func TestWireCallSendsExactBodyAndPairSendsNoToken(t *testing.T) {
	type seen struct {
		method, path, authorization, contentType, origin, body string
	}
	requests := make(chan seen, 2)
	s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- seen{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("Content-Type"), r.Header.Get("Origin"), string(body)}
		w.Header().Set("Tau-Protocol", "1")
		io.WriteString(w, `{"result":{}}`)
	})
	transport := testWire(t, s.URL+"/proxy%2Fprefix///")
	for _, tc := range []struct {
		name, body, auth string
	}{
		{"input", " { \"requestId\" : \"r-id\", \"text\": \"a\\u2714\" }\n", "Bearer tau.laptop.test"},
		{"pair", `{"code":"ABCD-1234"}`, ""},
	} {
		if reply := transport.call(t.Context(), tc.name, []byte(tc.body)); reply.kind != wireDone {
			t.Fatalf("%s: %v", tc.name, reply.err)
		}
		want := seen{"POST", "/proxy%2Fprefix/v1/" + tc.name, tc.auth, "application/json", "", tc.body}
		if got := <-requests; got != want {
			t.Fatalf("request = %+v; want %+v", got, want)
		}
	}
}

func TestWireHandshake(t *testing.T) {
	const discovery = `{"refused":{"code":"unknown_call","message":"No call","calls":["open","inbox"]}}`
	for _, tc := range []struct {
		name      string
		protocols []string
		body      string
		want      []string
		code      string
	}{
		{"good", []string{"1"}, discovery, []string{"open", "inbox"}, "unknown_call"},
		{"missing header", nil, discovery, nil, ""},
		{"downgrade", []string{"0"}, discovery, nil, ""},
		{"upgrade", []string{"2"}, discovery, nil, ""},
		{"mixed versions", []string{"1", "2"}, discovery, nil, ""},
		{"hostile version", []string{pairTestToken}, discovery, nil, ""},
		{"auth", []string{"1"}, `{"refused":{"code":"unauthorized","message":"No"}}`, nil, "unauthorized"},
		{"no calls", []string{"1"}, `{"refused":{"code":"unknown_call","message":"No"}}`, nil, "unknown_call"},
		{"not array", []string{"1"}, `{"refused":{"code":"unknown_call","message":"No","calls":"open"}}`, nil, "unknown_call"},
		{"null calls", []string{"1"}, `{"refused":{"code":"unknown_call","message":"No","calls":null}}`, nil, "unknown_call"},
		{"non-string calls", []string{"1"}, `{"refused":{"code":"unknown_call","message":"No","calls":[null]}}`, nil, "unknown_call"},
		{"result not proof", []string{"1"}, `{"result":{"calls":["open"]}}`, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				body, err := io.ReadAll(r.Body)
				if r.URL.RequestURI() != "/v1/" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer tau.laptop.test" || err != nil || string(body) != "{}" {
					t.Errorf("wrong handshake request: %s %s, body %q, err %v", r.Method, r.URL.RequestURI(), body, err)
				}
				for _, p := range tc.protocols {
					w.Header().Add("Tau-Protocol", p)
				}
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, tc.body)
			})
			calls, reply := testWire(t, s.URL).handshake(t.Context())
			if (calls == nil) != (tc.want == nil) || !slices.Equal(calls, tc.want) || reply.code != tc.code || requests.Load() != 1 {
				t.Fatalf("calls %v, reply %+v, requests %d", calls, reply, requests.Load())
			}
			if !slices.Equal(tc.protocols, []string{"1"}) {
				var version wireProtocolError
				if reply.kind != wireUnknown || !errors.As(reply.err, &version) {
					t.Fatal("protocol mismatch not reported")
				}
				if strings.Contains(fmt.Sprintf("%v %#v", version, version), pairTestToken) {
					t.Fatal("wire protocol error retained a raw header")
				}
			}
		})
	}
}

func TestWireNeverFollowsRedirects(t *testing.T) {
	var hits atomic.Int32
	dest := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Tau-Protocol", "1")
		io.WriteString(w, `{"result":{}}`)
	})
	for _, code := range []int{301, 302, 303, 307, 308} {
		for _, location := range []string{"/sink", dest.URL + "/sink"} {
			t.Run(fmt.Sprintf("%d %s", code, location), func(t *testing.T) {
				s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/sink" {
						hits.Add(1)
						return
					}
					w.Header().Set("Location", location)
					w.WriteHeader(code)
				})
				w := testWire(t, s.URL)
				if reply := w.call(t.Context(), "input", []byte(`{"requestId":"r-id"}`)); reply.kind != wireUnknown {
					t.Fatalf("redirect accepted as outcome %v", reply.kind)
				}
				end := w.stream(t.Context(), "open", []byte("{}"), func(wireUpdate) error {
					t.Error("redirect produced an update")
					return nil
				}, func() { t.Error("redirect produced a heartbeat") })
				if end.kind != wireStreamRejected || end.reply.kind != wireUnknown {
					t.Fatalf("redirect opened a stream: %+v", end)
				}
				if got := hits.Load(); got != 0 {
					t.Fatalf("redirect target was contacted %d times", got)
				}
			})
		}
	}
}

func TestWireRequiresSystemTrust(t *testing.T) {
	var hits atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Tau-Protocol", "1")
		io.WriteString(w, `{"result":{}}`)
	}))
	t.Cleanup(s.Close)
	reply := testWire(t, s.URL).call(t.Context(), "input", []byte("{}"))
	if reply.kind != wireUnknown || reply.err == nil || hits.Load() != 0 {
		t.Fatalf("untrusted TLS reached HTTP handler: kind %v, err %v, hits %d", reply.kind, reply.err, hits.Load())
	}
}

func TestWireBaseURLHasNoCredentialsOrQuery(t *testing.T) {
	for _, base := range []string{
		"ftp://server", "server", "http://:6283", "https://",
		"https://name:secret@server", "http://server?secret=x", "http://server/#secret",
	} {
		if _, err := newWireTransport(base, "tau.laptop.test"); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("invalid URL accepted or echoed: %v", err)
		}
	}
}

func TestWireCutCallIsUnknownAndIsNotRepeated(t *testing.T) {
	var sends atomic.Int32
	s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Tau-Protocol", "1")
		if r.URL.Path == "/v1/input" {
			sends.Add(1)
			w.Header().Set("Content-Length", "100")
		}
		io.WriteString(w, `{"result":{}}`)
	})
	w := testWire(t, s.URL)
	if reply := w.call(t.Context(), "projects", []byte("{}")); reply.kind != wireDone {
		t.Fatal(reply.err)
	}
	reply := w.call(t.Context(), "input", []byte("{}"))
	if reply.kind != wireUnknown || !errors.Is(reply.err, io.ErrUnexpectedEOF) || sends.Load() != 1 {
		t.Fatalf("kind %v, err %v, sends %d", reply.kind, reply.err, sends.Load())
	}
}

func TestWireContextCancelsCallAfterHeaders(t *testing.T) {
	wrote := make(chan struct{})
	closed := make(chan struct{})
	s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Tau-Protocol", "1")
		io.WriteString(w, `{"result":`)
		w.(http.Flusher).Flush()
		close(wrote)
		<-r.Context().Done()
		close(closed)
	})
	w := testWire(t, s.URL)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan wireReply, 1)
	go func() { done <- w.call(ctx, "input", []byte("{}")) }()
	awaitWire(t, wrote)
	cancel()
	reply := awaitWire(t, done)
	if reply.kind != wireUnknown || !errors.Is(reply.err, context.Canceled) {
		t.Fatalf("canceled: kind %v, err %v", reply.kind, reply.err)
	}
	awaitWire(t, closed)
}

func awaitWire[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for wire activity")
		var zero T
		return zero
	}
}
