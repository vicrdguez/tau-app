package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf8"
)

func TestSSEByteSplitsAndLineEndings(t *testing.T) {
	const source = ": hi\r\n\r\nid: 1\rdata: {\"ops\":\r\ndata:[[\"r\",\"✔🙂\"]]}\r\rdata: {\"end\":{\"reason\":\"failed\"}}\n\n"
	want := []string{"heartbeat", "{\"ops\":\n[[\"r\",\"✔🙂\"]]}", `{"end":{"reason":"failed"}}`}
	check := func(r io.Reader) {
		t.Helper()
		p := newSSEReader(r)
		var got []string
		for {
			event, err := p.next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if event.heartbeat {
				got = append(got, "heartbeat")
			} else {
				got = append(got, string(event.data))
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("events = %q; want %q", got, want)
		}
	}
	for i := range len(source) + 1 {
		check(io.MultiReader(strings.NewReader(source[:i]), strings.NewReader(source[i:])))
	}
	check(iotest.OneByteReader(strings.NewReader(source)))
}

func TestWireStreamLargeSnapshotThenSelectiveUpdate(t *testing.T) {
	text := strings.Repeat("✔🙂", 24_000)
	body := `{ "project": "p", "conversation": 42 }`
	s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		got, err := io.ReadAll(r.Body)
		if err != nil || string(got) != body || r.Method != "POST" || r.URL.Path != "/v1/open" ||
			r.Header.Get("Authorization") != "Bearer tau.laptop.test" || r.Header.Get("Content-Type") != "application/json" ||
			r.Header.Get("Origin") != "" {
			t.Errorf("wrong open request: %s %s body %q err %v", r.Method, r.URL.Path, got, err)
		}
		w.Header().Set("Tau-Protocol", "1")
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		fmt.Fprintf(w, "data: {\"ops\":[[\"r\",{\"entries\":[42],\"docs\":{\"pi.live\":{\"tools\":[{\"output\":%q},{\"output\":\"ok\"}]}}}]]}\r\n\r\n", text)
		w.(http.Flusher).Flush()
		io.WriteString(w, ":\r\n\r\ndata: {\"ops\":[[\"a\",[\"docs\",\"pi.live\",\"tools\",1,\"output\"],\"✔\"]]}\n\n")
		io.WriteString(w, "data: {\"end\":{\"reason\":\"revoked\"}}\n\ndata: {\"ops\":[[\"r\",{}]]}\n\n")
		w.(http.Flusher).Flush()
		// An end is terminal immediately, even if the peer keeps the socket open.
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var events []string
	ended := make(chan wireStreamEnd, 1)
	w := testWire(t, s.URL)
	go func() {
		ended <- w.stream(ctx, "open", []byte(body), func(u wireUpdate) error {
			var output string
			i := 1
			if u.first {
				i = 0
				events = append(events, "first")
			} else {
				events = append(events, "later")
				if u.affects("entries") || u.affects("docs", "pi.live", "tools", 0) {
					return errors.New("unrelated parts invalidated")
				}
			}
			ok, err := u.decode(&output, "docs", "pi.live", "tools", i, "output")
			if err != nil || !ok || u.first && output != text || !u.first && output != "ok✔" {
				return fmt.Errorf("bad output: present %v, len %d, err %v", ok, len(output), err)
			}
			return nil
		}, func() { events = append(events, "heartbeat") })
	}()
	end := awaitWire(t, ended)
	if end.kind != wireStreamEnded || end.reason != "revoked" || !slices.Equal(events, []string{"first", "heartbeat", "later"}) {
		t.Fatalf("terminal kind %v reason %q err %v events %v", end.kind, end.reason, end.err, events)
	}
}

func TestWireStreamJoinsSurrogatesAcrossFrames(t *testing.T) {
	closed := make(chan struct{})
	s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range []string{
			`{"ops":[["r",{"text":"✔","tool":"","literal":"\\ud83d \\ude42 \ufffd","paired":"\ud83d\ude42"}]]}`,
			`{"ops":[["a",["text"],"\ud83d"],["s",["tool"],"log:\uD83D"]]}`,
			`{"ops":[["a",["text"],"\ude42 hello"]]}`,
			`{"ops":[["a",["tool"],"\uDE42"],["a",["text"]," \ud83d"],["a",["literal"],"\uDE42"]]}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", frame)
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
		close(closed)
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx, timeout := context.WithTimeout(ctx, wireCallTimeout)
	defer timeout()
	type doc struct{ Text, Tool, Literal, Paired string }
	want := []doc{
		{"✔", "", `\ud83d \ude42 �`, "🙂"},
		{"✔�", "log:�", `\ud83d \ude42 �`, "🙂"},
		{"✔🙂 hello", "log:�", `\ud83d \ude42 �`, "🙂"},
		{"✔🙂 hello �", "log:🙂", `\ud83d \ude42 ��`, "🙂"},
	}
	var updates []wireUpdate
	check := func(u wireUpdate, i int) error {
		var raw json.RawMessage
		if ok, err := u.decode(&raw); !ok || err != nil || !utf8.Valid(raw) {
			return fmt.Errorf("frame %d: expected UTF-8 document, present %v, err %v", i, ok, err)
		}
		var got doc
		if err := json.Unmarshal(raw, &got); err != nil || got != want[i] {
			return fmt.Errorf("frame %d: got %+v (%v), want %+v", i, got, err, want[i])
		}
		var text string
		if ok, err := u.decode(&text, "text"); !ok || err != nil || text != want[i].Text {
			return fmt.Errorf("frame %d: projected text %q, present %v, err %v", i, text, ok, err)
		}
		return nil
	}
	end := testWire(t, s.URL).stream(ctx, "open", []byte("{}"), func(u wireUpdate) error {
		i := len(updates)
		if i == len(want) || u.first != (i == 0) || i == 2 && u.affects("tool") {
			return errors.New("unexpected update or invalidation")
		}
		if err := check(u, i); err != nil {
			return err
		}
		for j, old := range updates {
			if err := check(old, j); err != nil {
				return fmt.Errorf("old snapshot changed: %w", err)
			}
		}
		updates = append(updates, u)
		if len(updates) == len(want) {
			cancel() // one path still contains an unpaired high surrogate
		}
		return nil
	}, nil)
	if end.kind != wireStreamCut || !errors.Is(end.err, context.Canceled) || len(updates) != len(want) {
		t.Fatalf("end kind %v, err %v after %d updates; want canceled after %d", end.kind, end.err, len(updates), len(want))
	}
	awaitWire(t, closed)
}

func TestWireStreamEndsAreNotCutsOrRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, suffix, endReason string
		want                    wireStreamEndKind
	}{
		{"stopping", "data: {\"end\":{\"reason\":\"stopping\"}}\n\n", "stopping", wireStreamEnded},
		{"revoked", "data: {\"end\":{\"reason\":\"revoked\"}}\n\n", "revoked", wireStreamEnded},
		{"failed", "data: {\"end\":{\"reason\":\"failed\"}}\n\n", "failed", wireStreamEnded},
		{"future end", "data: {\"end\":{\"reason\":\"melted\"}}\n\n", "melted", wireStreamEnded},
		{"cut", "", "", wireStreamCut},
		{"cut after end line", "data: {\"end\":{\"reason\":\"revoked\"}}\n", "", wireStreamCut},
		{"bad frame", "data: {nope\n\n", "", wireStreamBadFrame},
		{"bad UTF-8", "data: {\"ops\":[[\"r\",\"\xff\"]]}\n\n", "", wireStreamBadFrame},
		{"missing ops", "data: {}\n\n", "", wireStreamBadFrame},
		{"null ops", "data: {\"ops\":null}\n\n", "", wireStreamBadFrame},
		{"bad end reason", "data: {\"end\":{\"reason\":null}}\n\n", "", wireStreamBadFrame},
		{"ambiguous", "data: {\"ops\":[],\"end\":{\"reason\":\"revoked\"}}\n\n", "", wireStreamBadFrame},
		{"invalid batch", "data: {\"ops\":[[\"s\",[\"name\"],\"new\"],[\"d\",[]]]}\n\n", "", wireStreamBadFrame},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Tau-Protocol", "1")
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "data: {\"ops\":[[\"r\",{\"name\":\"old\"}]]}\n\n"+tc.suffix)
			})
			updates := 0
			end := testWire(t, s.URL).stream(t.Context(), "open", []byte("{}"), func(u wireUpdate) error {
				updates++
				return nil
			}, func() { t.Error("unexpected heartbeat") })
			if end.kind != tc.want || end.reason != tc.endReason || updates != 1 {
				t.Fatalf("end %+v, updates %d; want kind %v reason %q and 1 update", end, updates, tc.want, tc.endReason)
			}
		})
	}
}

func TestWireStreamRefusalBeforeSSE(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, contentType, body string
		status                            int
		want                              wireOutcome
		code                              string
	}{
		{"busy", "1", "application/json", `{"refused":{"code":"busy","message":"Wait"}}`, 200, wireRefused, "busy"},
		{"unauthorized is not revoke", "1", "application/json", `{"refused":{"code":"unauthorized","message":"The device was revoked."}}`, 401, wireRefused, "unauthorized"},
		{"unknown", "1", "application/json", `{"unknown":{"code":"storage_failed","message":"Wait"}}`, 500, wireUnknown, "storage_failed"},
		{"proxy", "1", "text/html", "<html>proxy</html>", 409, wireUnknown, ""},
		{"wrong protocol", "2", "text/event-stream", "data: {\"end\":{\"reason\":\"revoked\"}}\n\n", 200, wireUnknown, ""},
		{"result is not a stream", "1", "application/json", `{"result":{}}`, 200, wireUnknown, ""},
		{"truncated stream", "1", "application/json", `{"refused":{"code":"busy","message":"Wait"}}`, 409, wireUnknown, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Tau-Protocol", tc.protocol)
				w.Header().Set("Content-Type", tc.contentType)
				if tc.name == "truncated stream" {
					w.Header().Set("Content-Length", "100")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			end := testWire(t, s.URL).stream(t.Context(), "inbox", []byte("{}"), func(wireUpdate) error {
				t.Error("unexpected update")
				return nil
			}, func() { t.Error("unexpected heartbeat") })
			if end.kind != wireStreamRejected || end.reason != "" || end.reply.kind != tc.want || end.reply.code != tc.code {
				t.Fatalf("unexpected stream outcome: %+v", end)
			}
		})
	}
}

func TestFC9WireStreamsStartWithAnIndependentSnapshot(t *testing.T) {
	response := make(chan string, 1)
	s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, <-response)
	})
	w := testWire(t, s.URL)
	for _, tc := range []struct {
		parts string
		want  []string
		kind  wireStreamEndKind
	}{
		{"data: {\"ops\":[[\"r\",{\"name\":\"a\"}]]}\n\ndata: {\"ops\":[[\"a\",[\"name\"],\"bc\"]]}\n\n", []string{"a", "abc"}, wireStreamCut},
		{"data: {\"ops\":[[\"a\",[\"name\"],\"wrong\"]]}\n\n", nil, wireStreamBadFrame},
		{"data: {\"ops\":[[\"r\",{}],[\"s\",[\"name\"],\"partial\"]]}\n\n", nil, wireStreamBadFrame},
		{"data: {\"ops\":[[\"r\",{\"name\":\"a\"}]]}\n\n", []string{"a"}, wireStreamCut},
	} {
		response <- tc.parts
		var got []string
		end := w.stream(t.Context(), "open", []byte("{}"), func(u wireUpdate) error {
			if u.first != (len(got) == 0) {
				return errors.New("incorrect first-frame marker")
			}
			var name string
			if _, err := u.decode(&name, "name"); err != nil {
				return err
			}
			got = append(got, name)
			return nil
		}, nil)
		if end.kind != tc.kind || !slices.Equal(got, tc.want) {
			t.Fatalf("terminal %+v, got %v; want %v and %v", end, got, tc.kind, tc.want)
		}
	}
}

func TestWireStreamRejectsDomainDecodeError(t *testing.T) {
	s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"ops\":[[\"r\",{\"name\":42}]]}\n\ndata: {\"end\":{\"reason\":\"revoked\"}}\n\n")
	})
	end := testWire(t, s.URL).stream(t.Context(), "open", []byte("{}"), func(u wireUpdate) error {
		var name string
		_, err := u.decode(&name, "name")
		return err
	}, nil)
	if end.kind != wireStreamBadFrame || end.err == nil || end.reason != "" {
		t.Fatalf("invalid domain part not reported as bad frame: %+v", end)
	}
}

func TestWireContextCancelsIdleStream(t *testing.T) {
	heartbeat := make(chan struct{})
	closed := make(chan struct{})
	s := wireTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, ":\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(closed)
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan wireStreamEnd, 1)
	w := testWire(t, s.URL)
	go func() {
		ended <- w.stream(ctx, "inbox", []byte("{}"), func(wireUpdate) error {
			t.Error("unexpected frame")
			return nil
		}, func() { close(heartbeat) })
	}()
	awaitWire(t, heartbeat)
	cancel()
	end := awaitWire(t, ended)
	if end.kind != wireStreamCut || !errors.Is(end.err, context.Canceled) {
		t.Fatalf("canceled stream: %+v", end)
	}
	awaitWire(t, closed)
}
