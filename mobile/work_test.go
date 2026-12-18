package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

const (
	workIdle     = `{"ops":[["r",{"conversation":{},"entries":[]}]]}`
	workRunning  = `{"ops":[["r",{"conversation":{},"entries":[],"docs":{"pi.live":{"run":{"taskId":29}}}}]]}`
	workRefused  = `{"refused":{"code":"bad_request","message":"Prompt was rejected"}}`
	workAccepted = `{"result":{"submission":{"id":43}}}`
	workQueue    = `{"ops":[["r",{"conversation":{},"entries":[],"docs":{"pi.inbox":{"items":[{"id":43,"mode":"steer","content":"test é\nnext"}]}}}]]}`
)

type workWire struct {
	call  string
	body  string
	reply chan string
}

func (x workWire) check(t *testing.T, project string, conv int, fields map[string]string) {
	t.Helper()
	var b map[string]any
	if err := json.Unmarshal([]byte(x.body), &b); err != nil || b["project"] != project {
		t.Fatalf("wrong destination: %s", x.body)
	}
	if conv != 0 && b["conversation"] != float64(conv) {
		t.Fatalf("wrong conversation: %s", x.body)
	}
	for key, v := range fields {
		if got := b[key]; v == "" && got != nil || v != "" && got != v {
			t.Fatalf("%s = %q, want %q: %s", key, got, v, x.body)
		}
	}
}

type workPhone struct {
	o                    appOptions
	calls, opens         chan workWire
	model                client.Model
	client               *client.Client
	dir                  string
	removeModel, created atomic.Bool
	activity             chan string
	projects, convLists  chan workWire
	holdLists            atomic.Bool
}

// Exercise the mounted Go views and real client, including its durable writes,
// stream authority, and retry planner. The server controls reply order.
func newWorkPhone(t *testing.T) *workPhone {
	t.Helper()
	return serveWorkPhone(t, false)
}

func serveWorkPhone(t *testing.T, activity bool) *workPhone {
	t.Helper()
	h := &workPhone{calls: make(chan workWire, 16), opens: make(chan workWire, 16)}
	if activity {
		h.activity = make(chan string, 1)
		h.projects, h.convLists = make(chan workWire, 4), make(chan workWire, 4)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.Header.Get("Authorization") != "Bearer work-token" {
			t.Error("missing paired device token")
		}
		call := strings.TrimPrefix(r.URL.Path, "/v1/")
		b, _ := io.ReadAll(r.Body)
		var key struct {
			Project      string
			Conversation int
		}
		_ = json.Unmarshal(b, &key)
		stream := func(body string) {
			fmt.Fprintf(w, "data: %s\n\n", body)
			w.(http.Flusher).Flush()
		}
		if h.holdLists.Load() && (call == "projects" || call == "conversations") {
			reads := h.projects
			if call == "conversations" {
				reads = h.convLists
			}
			x := workWire{call: call, body: string(b), reply: make(chan string, 1)}
			select {
			case reads <- x:
			case <-r.Context().Done():
				return
			}
			select {
			case body := <-x.reply:
				fmt.Fprint(w, body)
			case <-r.Context().Done():
			}
			return
		}
		switch call {
		case "":
			calls := `"inbox","open","projects","conversations","extensions","models","options","create","input"`
			if activity {
				calls += `,"projectActivity"`
			}
			fmt.Fprintf(w, `{"refused":{"code":"unknown_call","message":"Select a call","calls":[%s]}}`, calls)
		case "projectActivity":
			if !activity {
				t.Error("legacy phone requested project activity")
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			stream(`{"ops":[["r",{"epoch":"initial","stamps":{"alpha":"1","forecasts":"1"}}]]}`)
			for {
				select {
				case frame := <-h.activity:
					stream(frame)
				case <-r.Context().Done():
					return
				}
			}
		case "projects":
			fmt.Fprint(w, `{"result":{"items":[{"project":"alpha","extensions":["keel","tool","gone"],"missing":["gone"]},{"project":"forecasts"}]}}`)
		case "extensions":
			fmt.Fprint(w, `{"result":{"items":[{"name":"keel","workflow":true},{"name":"gone","workflow":true},{"name":"tool"}]}}`)
		case "models":
			if h.removeModel.Load() {
				fmt.Fprint(w, `{"result":{"items":[{"model":"other"}]}}`)
			} else {
				fmt.Fprint(w, `{"result":{"items":[{"model":"fast"},{"model":"other"}]}}`)
			}
		case "conversations":
			if key.Project == "alpha" {
				rows := `{"conversation":7,"name":"First chat","state":"idle"},{"conversation":8,"name":"Second chat","state":"running"}`
				if h.created.Load() {
					rows += `,{"conversation":77,"name":"Created chat","state":"idle"}`
				}
				fmt.Fprintf(w, `{"result":{"items":[%s]}}`, rows)
			} else {
				fmt.Fprint(w, `{"result":{"items":[]}}`)
			}
		case "open", "inbox":
			w.Header().Set("Content-Type", "text/event-stream")
			if call == "inbox" {
				stream(`{"ops":[["r",{}]]}`)
				<-r.Context().Done()
				return
			}
			x := workWire{call: call, body: string(b), reply: make(chan string, 8)}
			h.opens <- x
			for {
				select {
				case body := <-x.reply:
					stream(strings.Replace(body, `"conversation":{}`, fmt.Sprintf(`"conversation":{"id":%d}`, key.Conversation), 1))
				case <-r.Context().Done():
					return
				}
			}
		case "create", "input":
			x := workWire{call: call, body: string(b), reply: make(chan string, 1)}
			h.calls <- x
			select {
			case body := <-x.reply:
				if body == "cut" {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Close()
					return
				}
				fmt.Fprint(w, body)
			case <-r.Context().Done():
			}
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		}
	}))
	t.Cleanup(s.Close)
	open, _, dir := privatePhone(t)
	h.dir = dir
	p, err := open()
	if err != nil {
		t.Fatal(err)
	}
	server, err := p.Remember(s.URL, "work-device", "work-token")
	if err != nil {
		t.Fatal(err)
	}
	h.o = appOptions{Profile: p, Server: server, Dial: func(env client.Env) *client.Client {
		commit := env.Commit
		env.Commit = func(f func(*client.Model)) {
			commit(func(m *client.Model) { f(m); h.model = *m })
		}
		h.client = client.Dial(env)
		return h.client
	}}
	return h
}

func (h *workPhone) mount(t *testing.T, w, height float32) *ui.Tester {
	t.Helper()
	p := mountPhone(t, h.o, w, height)
	t.Cleanup(p.Close)
	awaitPhone(t, p, func() bool {
		return h.model.WriteReady() && len(h.model.Projects) != 0 && len(h.model.Models) != 0 && len(h.model.Conversations) != 0
	})
	return p
}

func workTake(t *testing.T, p *ui.Tester, ch <-chan workWire, call string) workWire {
	t.Helper()
	var got workWire
	awaitPhone(t, p, func() bool {
		select {
		case got = <-ch:
			return true
		default:
			return false
		}
	})
	if got.call != call {
		t.Fatalf("got %s (%s), want %s", got.call, got.body, call)
	}
	return got
}

func (h *workPhone) noWrite(t *testing.T, p *ui.Tester) {
	t.Helper()
	for until := time.Now().Add(30 * time.Millisecond); time.Now().Before(until); {
		p.Frame()
		select {
		case x := <-h.calls:
			t.Fatalf("unexpected %s: %s", x.call, x.body)
		default:
		}
		time.Sleep(time.Millisecond)
	}
}

func workAwaitText(t *testing.T, p *ui.Tester, text string) {
	t.Helper()
	awaitPhone(t, p, func() bool { return p.HasText(text) })
}

func workOpen(t *testing.T, h *workPhone, p *ui.Tester, id int, frame string) workWire {
	t.Helper()
	tap(t, p, fmt.Sprintf("Conversation alpha #%d", id))
	x := workTake(t, p, h.opens, "open")
	x.check(t, "alpha", id, nil)
	x.reply <- frame
	awaitPhone(t, p, func() bool {
		return h.model.ConversationWriteReady(client.ConvRef{Project: "alpha", ID: client.ConversationID(id)})
	})
	return x
}

func workChoice(t *testing.T, p *ui.Tester, label string) {
	t.Helper()
	tap(t, p, "Start with")
	tap(t, p, label)
}
