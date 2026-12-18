package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

// Failure cases: a cold or partial open masquerades as welcome, an example
// sends, native Enter submits, a shared model is silently chosen or reads as
// ready before it agrees with the stream, input picks up project/attachment
// context, a drawn action retargets the next run, Back stops the run or loses
// the draft, and a paused reader returns to the latest message instead.
var assistantTestRef = client.ConvRef{Project: "@tau", ID: 812}

const assistantTestSummary = `{"result":{"project":"@tau","conversation":812,"state":"idle",%s}}`

type assistantTestWrite struct {
	kind string
	body map[string]any
}

type assistantTest struct {
	historyReaderHarness // reuse the native event/HTTP pump
	server               local.Server
	view                 Route
	frames               chan string
	writes               chan assistantTestWrite
	closed               atomic.Int32
	summary              atomic.Value
}

func mountAssistantTest(t *testing.T, capable bool) *assistantTest {
	t.Helper()
	return mountAssistantTestWithHistory(t, capable, 0)
}

func mountAssistantTestWithHistory(t *testing.T, capable bool, before int, entries ...string) *assistantTest {
	t.Helper()
	m := &assistantTest{frames: make(chan string, 8), writes: make(chan assistantTestWrite, 8)}
	m.store, m.posts = ui.NewStore(client.Model{}), make(chan func(), 64)
	m.history = make(chan historyReaderCall, 8)
	m.summary.Store(`"modelStatus":"unset"`)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		kind := strings.TrimPrefix(r.URL.Path, "/v1/")
		switch kind {
		case "":
			calls := `"inbox","open","history","projects","models","putAttachment","getAttachment"`
			if capable {
				calls += `,"serverChat"`
			}
			fmt.Fprintf(w, `{"refused":{"code":"unknown_call","message":"","calls":[%s]}}`, calls)
		case "serverChat":
			if !capable {
				t.Error("called unsupported serverChat")
			}
			fmt.Fprintf(w, assistantTestSummary, m.summary.Load().(string))
		case "open", "inbox":
			w.Header().Set("Content-Type", "text/event-stream")
			send := func(s string) {
				fmt.Fprintf(w, "data: %s\n\n", s)
				w.(http.Flusher).Flush()
			}
			if kind == "inbox" {
				send(`{"ops":[["r",{}]]}`)
				<-r.Context().Done()
				return
			}
			var address struct {
				Project           string
				Conversation      int
				InitialEntryLimit *int
				EntryView         string
			}
			if err := json.NewDecoder(r.Body).Decode(&address); err != nil || address.Project != "@tau" || address.Conversation != 812 || address.EntryView != "compact" || m.closed.Load() == 0 && (address.InitialEntryLimit == nil || *address.InitialEntryLimit != 6) {
				t.Errorf("did not open the exact compact assistant ref: %+v, %v", address, err)
			}
			defer m.closed.Add(1)
			send(fmt.Sprintf(`{"ops":[["r",{"conversation":{"id":812},"before":%d,"entries":[%s],"docs":{}}]]}`, before, assistantFullSlots(entries...)))
			for {
				select {
				case frame := <-m.frames:
					send(frame)
				case <-r.Context().Done():
					return
				}
			}
		case "history":
			call := historyReaderCall{reply: make(chan string, 1)}
			var address struct {
				historyReaderRequest
				Project string
			}
			if err := json.NewDecoder(r.Body).Decode(&address); err != nil || address.Project != "@tau" || address.Conversation != 812 {
				t.Errorf("history request did not address @tau/812: %+v, %v", address, err)
			}
			call.historyReaderRequest = address.historyReaderRequest
			select {
			case m.history <- call:
			case <-r.Context().Done():
				return
			}
			select {
			case reply := <-call.reply:
				fmt.Fprint(w, reply)
			case <-r.Context().Done():
			}
		case "projects", "extensions", "telemetry":
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		case "models":
			fmt.Fprint(w, `{"result":{"items":[{"model":"faux/a","name":"First model","imageInput":true},{"model":"faux/b","name":"Second model"}]}}`)
		case "input", "setModel", "stop", "continue":
			call := assistantTestWrite{kind: kind}
			if err := json.NewDecoder(r.Body).Decode(&call.body); err != nil {
				t.Error(err)
			}
			m.writes <- call
			if kind == "input" && call.body["text"] == "Reject and restore" {
				fmt.Fprint(w, `{"refused":{"code":"bad_input","message":"Example refusal"}}`)
			} else if kind == "input" {
				fmt.Fprint(w, `{"result":{"submission":{"id":43}}}`)
			} else {
				fmt.Fprint(w, `{"result":{}}`)
			}
		default:
			t.Errorf("assistant made an unexpected call: %s", kind)
			fmt.Fprint(w, `{"refused":{"code":"unknown_call"}}`)
		}
	}))
	t.Cleanup(host.Close)
	profile := local.Memory()
	var err error
	m.server, err = profile.Remember(host.URL, "reader", "tau.reader.secret")
	if err != nil {
		t.Fatal(err)
	}
	keymap, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatal(err)
	}
	m.view = Route{Kind: RouteAssistant}
	m.Tester = ui.NewTester(func() {
		ctx := ui.Current()
		c := client.Dial(client.Env{Local: m.server, Now: ctx.Now, After: ctx.After,
			Post: func(f func()) { m.posts <- f }, Commit: m.store.Update})
		ui.OnCleanup(c.Close)
		shell := ShellOptions{Model: m.store, Keys: keymap, ReduceMotion: true, Initial: m.view,
			Pages: Pages{Assistant: AssistantScreen(ConversationOptions{Client: c, Drafts: LoadConversationDrafts(m.server.ComposerDraftsFile()), Now: func() time.Time {
				if !m.frozenAt.IsZero() {
					return m.frozenAt
				}
				return ctx.Now()
			}}),
				Home: Screen{Ctx: keys.List, View: func(*App, Route) { ui.Text("Home") }}},
		}
		InstallCommands(&shell, profile)
		m.app = Mount(shell)
	}, 1280, 800)
	t.Cleanup(m.Close)
	return m
}

func (m *assistantTest) click(t *testing.T, label string) {
	t.Helper()
	if err := m.Click(label); err != nil {
		t.Fatal(err)
	}
	m.Frame()
}

func (m *assistantTest) take(t *testing.T, kind string) map[string]any {
	t.Helper()
	var got assistantTestWrite
	m.await(t, func() bool {
		select {
		case got = <-m.writes:
			return true
		default:
			return false
		}
	})
	if got.kind != kind || got.body["project"] != "@tau" || got.body["conversation"] != float64(812) {
		t.Fatalf("wanted %s for @tau/812, got %+v", kind, got)
	}
	return got.body
}

func (m *assistantTest) model(t *testing.T, id, name string) {
	t.Helper()
	m.summary.Store(fmt.Sprintf(`"modelStatus":"ready","model":"faux/%s"`, id))
	m.frames <- fmt.Sprintf(`{"ops":[["s",["docs","pi.agent"],{"model":{"provider":"faux","modelId":%q}}]]}`, id)
	m.await(t, func() bool {
		state := m.store.Peek()
		return state.ServerChatInputReady() && m.HasText(name)
	})
}

func (m *assistantTest) draft(t *testing.T) string {
	t.Helper()
	return LoadConversationDrafts(m.server.ComposerDraftsFile()).forRef(assistantTestRef).Peek().Text
}

func TestAssistantWelcomeNativeInput(t *testing.T) {
	m := mountAssistantTest(t, true)
	if m.HasText("What’s on your mind?") {
		t.Fatal("showed welcome before resolving the chat")
	}
	m.await(t, func() bool { return m.HasText("What’s on your mind?") })
	conversationTexts(t, m.Tester, "All paired devices share this chat", "Choose a shared model")
	if active, noIME := m.TextInputActive(); !active || noIME {
		t.Fatal("welcome field did not focus native Insert with IME")
	}
	const example = "Why do walks help me think?"
	m.click(t, example)
	m.Key(0, ui.KeyEnter)
	m.Compose("に", 1)
	m.Type("日本語")
	m.Key(ui.Cmd, ui.KeyEnter)
	if got := m.draft(t); got != example+"\n日本語" || len(m.store.Peek().Outbox) != 0 {
		t.Fatalf("example, Enter, or unready send did not preserve the unsent draft: %q", got)
	}
	m.click(t, "Choose a shared model")
	m.await(t, func() bool { return m.HasText("First model") })
	m.Key(0, ui.KeyEnter)
	if got := m.take(t, "setModel")["model"]; got != "faux/a" {
		t.Fatal(got)
	}
	m.model(t, "a", "First model")
	m.model(t, "b", "Second model") // a peer change must redraw the selector
	m.Key(0, ui.KeyEscape)
	m.Key(0, ui.KeyI)
	m.Key(ui.Cmd, ui.KeyEnter)
	body := m.take(t, "input")
	if len(body) != 4 || body["text"] != example+"\n日本語" || body["requestId"] == "" || body["requestId"] == nil || m.draft(t) != "" {
		t.Fatalf("send was not one exact text-only durable submission: %+v, draft=%q", body, m.draft(t))
	}
	if active, noIME := m.TextInputActive(); !active || noIME {
		t.Fatal("sending moved the keys away from the assistant composer")
	}
	m.Type("The next message")
	if got := m.draft(t); got != "The next message" {
		t.Fatalf("next message did not type into the still-focused composer: %q", got)
	}
}

func TestAssistantUnsupportedAndReaderCommands(t *testing.T) {
	m := mountAssistantTest(t, false)
	m.await(t, func() bool { return m.HasText("Update the server to use Tau Assistant") })
	for _, k := range []ui.Key{ui.KeyI, ui.KeyEscape, ui.KeyEnter, ui.KeyV, ui.KeySlash, ui.KeyJ, ui.KeyY} {
		m.Key(0, k)
	}
	if m.HasText("What’s on your mind?") || m.HasText("Search conversation") || m.HasText("Choose a shared model") || len(m.store.Peek().Open) != 0 {
		t.Fatalf("unsupported assistant operated as an open conversation: %s", m.Texts())
	}
}

func TestAssistantBusyAndBack(t *testing.T) {
	m := mountAssistantTest(t, true)
	m.await(t, func() bool { return m.HasText("What’s on your mind?") })
	m.model(t, "a", "First model")
	m.frames <- `{"ops":[["s",["docs","pi.live"],{"run":{"taskId":23}}],["s",["docs","pi.inbox"],{"items":[{"id":44,"mode":"followUp","content":"Queued by a peer"}]}]]}`
	m.await(t, func() bool {
		return m.HasText("Queued by a peer") && m.HasText("Add now") && m.HasText("Send after reply")
	})
	if m.HasText("What’s on your mind?") {
		t.Fatal("busy or queued chat masquerades as welcome")
	}
	m.Type("Add this to the run")
	m.Key(ui.Cmd, ui.KeyEnter)
	if got := m.take(t, "input"); got["whenBusy"] != "steer" {
		t.Fatal(got)
	}
	m.Type("After the run")
	m.Key(ui.Alt, ui.KeyEnter)
	if got := m.take(t, "input"); got["whenBusy"] != "followUp" {
		t.Fatal(got)
	}
	m.Type("Preserve me on Back")
	m.app.Show(Route{Kind: RouteHome})
	m.await(t, func() bool { return m.closed.Load() == 1 && m.HasText("Home") })
	if got := m.draft(t); got != "Preserve me on Back" || len(m.writes) != 0 {
		t.Fatalf("Back lost the draft or submitted work: %q", got)
	}
	m.app.Show(m.view)
	m.await(t, func() bool { active, noIME := m.TextInputActive(); return active && !noIME })
	m.Type(".")
	if got := m.draft(t); got != "Preserve me on Back." {
		t.Fatalf("return moved the insertion caret: %q", got)
	}
	m.model(t, "a", "First model")
	m.frames <- `{"ops":[["s",["docs","pi.live"],{"run":{"taskId":41}}]]}`
	m.await(t, func() bool { return m.HasText("Stop") })
	m.click(t, "Stop")
	if got := m.take(t, "stop"); len(got) != 2 {
		t.Fatal(got)
	}
}

func TestAssistantRefusedTextRestoreAndUnavailable(t *testing.T) {
	m := mountAssistantTest(t, true)
	m.await(t, func() bool { return m.HasText("What’s on your mind?") })
	m.model(t, "a", "First model")
	m.Type("Reject and restore")
	m.Key(ui.Cmd, ui.KeyEnter)
	m.take(t, "input")
	m.await(t, func() bool { return m.HasText("restore draft") })
	if m.HasText("What’s on your mind?") {
		t.Fatal("refused work was presented as an empty chat")
	}
	m.summary.Store(`"modelStatus":"unavailable","model":"faux/b"`)
	m.frames <- `{"ops":[["s",["docs","pi.agent"],{"model":{"provider":"faux","modelId":"b"}}]]}`
	m.await(t, func() bool { return m.HasText("Second model") && m.HasText("unavailable") })
	m.click(t, "restore draft")
	m.Key(0, ui.KeyI)
	m.Key(ui.Cmd, ui.KeyEnter)
	if got := m.draft(t); got != "Reject and restore" || len(m.store.Peek().Outbox) != 0 {
		t.Fatalf("blocked send lost the restored draft: %q", got)
	}
}

func TestAssistantPausedReadingAcrossBack(t *testing.T) {
	m := mountAssistantTest(t, true)
	m.await(t, func() bool { return m.HasText("What’s on your mind?") })
	var paragraphs []string
	for i := 1; i <= 42; i++ {
		paragraphs = append(paragraphs, fmt.Sprintf("A place to pause while reading (%d).", i))
	}
	m.frames <- assistantHistoryFrame(assistantHistoryEntry(91, "pi.assistant", strings.Join(append(paragraphs, "Original end"), "\n\n"), time.Time{}))
	m.await(t, func() bool { return m.HasText("Original end") })
	viewport := pageScrollViewport(t, m.Tester)
	m.Scroll(viewport.Center(), 0, -10000)
	if got := pageScrollPaint(t, m.Tester, paragraphs[:1]); len(got) != 1 {
		t.Fatalf("did not scroll to the first paragraph: %v", got)
	}
	m.app.Show(Route{Kind: RouteHome})
	m.await(t, func() bool { return m.closed.Load() == 1 })
	m.frames <- assistantHistoryFrame(assistantHistoryEntry(92, "pi.assistant", "New end while away", time.Time{}))
	m.app.Show(m.view)
	m.await(t, func() bool {
		_, paused := m.AccessByRole(ui.RoleButton, "Follow latest")
		return len(pageScrollPaint(t, m.Tester, paragraphs[:1])) == 1 && paused
	})
	if got := pageScrollPaint(t, m.Tester, []string{"New end while away"}); len(got) != 0 {
		t.Fatalf("returning to a paused reader jumped to the new end: %v", got)
	}
	m.model(t, "a", "First model")
	m.Type("Resume by sending")
	m.Key(ui.Cmd, ui.KeyEnter)
	m.take(t, "input")
	m.await(t, func() bool { return len(pageScrollPaint(t, m.Tester, []string{"New end while away"})) == 1 })
}

func TestAssistantResponsiveColumn(t *testing.T) {
	m := mountAssistantTest(t, true)
	m.await(t, func() bool { return m.HasText("What’s on your mind?") })
	for _, w := range []float32{1280, 800, 520} {
		m.Resize(w, 720)
		ed, found := m.AccessByRole(ui.RoleTextField, "Message tau")
		if !found || ed.Bounds.W < min(400, w-190) || ed.Bounds.W > 696 || ed.Bounds.X < 0 || ed.Bounds.X+ed.Bounds.W > w {
			t.Errorf("field not in responsive reading column at %.0f: %+v, %t", w, ed.Bounds, found)
		}
		if _, found := m.AccessByRole(ui.RoleButton, "Send message"); !found {
			t.Error("round send button is not exposed to accessibility")
		}
	}
	m.Type(strings.Repeat("A soft-wrapped draft with room to grow.\n", 25))
	if got := m.draft(t); !strings.HasPrefix(got, "A soft-wrapped") || len(got) < 500 {
		t.Fatalf("long draft did not stay editable: %q", got)
	}
}
