package app

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

// A held response lets the mounted reader see every intermediate frame. The
// regressions to catch are live text gated by history or labels, a cold open
// called empty, implicit paging past the prompt, prepends moving the viewport
// or counted as new, and a failed first page leaving no way to retry.
var historyReaderRef = client.ConvRef{Project: "p", ID: 4}

type historyReaderRequest struct {
	Conversation int
	Cursor       string
	Limit        int
	Min          int `json:"minEntryId"`
	Max          int `json:"maxEntryId"`
	Order        string
	EntryView    string
}

type historyReaderCall struct {
	historyReaderRequest
	reply chan string
}

type historyReaderHarness struct {
	*ui.Tester
	app      *App
	store    *ui.Store[client.Model]
	posts    chan func()
	history  chan historyReaderCall
	stream   chan string
	frozenAt time.Time
}

func mountHistoryReader(t *testing.T, before int, live string, compactEntries ...string) *historyReaderHarness {
	t.Helper()
	m := &historyReaderHarness{store: ui.NewStore(client.Model{}), posts: make(chan func(), 64),
		history: make(chan historyReaderCall, 8), stream: make(chan string, 8)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","open","history"]}}`)
		case "/v1/open":
			var req struct {
				EntryView         string
				InitialEntryLimit *int
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			if req.EntryView != "" && (req.EntryView != "compact" || req.InitialEntryLimit == nil || *req.InitialEntryLimit != 6) {
				t.Errorf("unexpected compact attempt: %+v", req)
			}
			// Existing pagination cases exercise legacy open with history held.
			if req.EntryView != "" && compactEntries == nil {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"refused":{"code":"bad_request","message":"The body does not fit the call.","errors":[{"path":"/entryView","keyword":"additionalProperties","message":"unknown field"}]}}`)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			send := func(frame string) {
				fmt.Fprintf(w, "data: %s\n\n", frame)
				w.(http.Flusher).Flush()
			}
			send(fmt.Sprintf(`{"ops":[["r",{"conversation":{"id":4},"before":%d,"entries":[%s],"docs":{"pi.live":%s}}]]}`, before, strings.Join(compactEntries, ","), live))
			for {
				select {
				case frame := <-m.stream:
					send(frame)
				case <-r.Context().Done():
					return
				}
			}
		case "/v1/history":
			call := historyReaderCall{reply: make(chan string, 1)}
			if err := json.NewDecoder(r.Body).Decode(&call.historyReaderRequest); err != nil {
				t.Error(err)
				return
			}
			if call.Order == "ascending" { // First-input label stays unresolved.
				<-r.Context().Done()
				return
			}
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
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		}
	}))
	t.Cleanup(server.Close)
	profile := local.Memory()
	paired, err := profile.Remember(server.URL, "reader", "tau.reader.secret")
	if err != nil {
		t.Fatal(err)
	}
	keymap, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatal(err)
	}
	m.Tester = ui.NewTester(func() {
		ctx := ui.Current()
		now := func() time.Time {
			if !m.frozenAt.IsZero() {
				return m.frozenAt
			}
			return ctx.Now()
		}
		c := client.Dial(client.Env{Local: paired, Now: now, After: ctx.After,
			Post: func(f func()) { m.posts <- f }, Commit: m.store.Update})
		ui.OnCleanup(c.Close)
		shell := ShellOptions{Model: m.store, Keys: keymap, ReduceMotion: true,
			Initial: Route{Kind: RouteConversation, Conversation: historyReaderRef},
			Pages: Pages{Conversation: ConversationScreen(ConversationOptions{Client: c, Drafts: LoadConversationDrafts(paired.ComposerDraftsFile())}),
				Home: Screen{Ctx: keys.List, View: func(*App, Route) { ui.Text("Home") }}},
		}
		InstallCommands(&shell, profile)
		m.app = Mount(shell)
	}, 1250, 940)
	t.Cleanup(m.Close)
	return m
}

func (m *historyReaderHarness) await(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second) // Deadlock guard, not a latency assertion.
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	m.Frame()
	for !ready() {
		select {
		case post := <-m.posts:
			post()
			m.Frame()
		case <-tick.C:
			m.Frame()
		case <-deadline:
			t.Fatalf("expected UI state not reached: %q", m.Texts())
		}
	}
}

func (m *historyReaderHarness) page(t *testing.T, cursor string, limit int) chan<- string {
	t.Helper()
	var call historyReaderCall
	m.await(t, func() bool {
		select {
		case call = <-m.history:
			return true
		default:
			return false
		}
	})
	if call.Cursor != cursor || call.Limit != limit || call.Order != "descending" {
		t.Fatalf("unexpected history request: %+v", call.historyReaderRequest)
	}
	return call.reply
}

func (m *historyReaderHarness) conv() client.Conv {
	return conversationIn(m.store.Peek().Open, historyReaderRef)
}

func historyReaderEntry(id int, kind, text string) string {
	return fmt.Sprintf(`{"id":%d,"conversationId":4,"kind":%q,"model":[{"content":[{"type":"text","text":%q}]}]}`, id, kind, text)
}

func historyReaderPage(next string, entries ...string) string {
	return fmt.Sprintf(`{"result":{"items":[%s],"next":%q}}`, strings.Join(entries, ","), next)
}

func TestConversationPagedHistoryWhileMounted(t *testing.T) {
	const latest = "Newest held reply"
	m := mountHistoryReader(t, 24, `{"run":{"taskId":7},"generation":{"message":{"content":[{"type":"text","text":"Live start"}]}}}`)
	m.await(t, func() bool { return m.HasText("Live start") })
	first := m.page(t, "", 6)
	conversationTexts(t, m.Tester, "Loading conversation history")
	if !m.HasExactText("Untitled conversation") {
		t.Fatal("pending history did not show the neutral title", m.Texts())
	}
	if m.HasText("No messages") {
		t.Fatal("pending history showed the empty state", m.Texts())
	}
	m.stream <- `{"ops":[["s",["docs","pi.live","generation","message","content",0,"text"],"Live update before history"]]}`
	m.await(t, func() bool { return m.HasText("Live update before history") })
	first <- historyReaderPage("next", historyReaderEntry(24, "pi.assistant", latest),
		historyReaderEntry(23, "pi.assistant", "Held reply twenty-three"),
		historyReaderEntry(22, "pi.assistant", "Held reply twenty-two"),
		historyReaderEntry(21, "pi.assistant", "Held reply twenty-one"),
		historyReaderEntry(20, "pi.assistant", "Held reply twenty"),
		historyReaderEntry(19, "pi.assistant", "First of the six replies"))
	m.await(t, func() bool { return m.HasText(latest) })
	second := m.page(t, "next", 6)
	conversationTexts(t, m.Tester, "Untitled conversation", latest, "First of the six replies", "Live update before history", "Loading conversation history")
	if _, ok := m.AccessByRole(ui.RoleButton, "Follow latest"); ok {
		t.Fatal("initial page knocked the reader out of follow")
	}

	// Make the transcript scrollable before checking its pixel anchor.
	m.Resize(1250, 460)
	m.Key(ui.Shift, ui.KeyG)
	m.Key(0, ui.KeySpace)
	m.Key(0, ui.KeyT)
	m.Key(0, ui.KeyF)
	paint := pageScrollPaint(t, m.Tester, []string{latest})
	if len(paint) != 1 {
		t.Fatal("pause must begin with the latest held reply visible")
	}
	m.stream <- fmt.Sprintf(`{"ops":[["s",["entries"],[%s]]]}`, historyReaderEntry(25, "pi.assistant", "Another paragraph.\n\nMore live text.\n\nNew live commit"))
	m.await(t, func() bool { return m.HasExactText("1 new ↓") })
	if got := pageScrollPaint(t, m.Tester, []string{latest}); len(got) != 1 || math.Abs(float64(got[0].y-paint[0].y)) > .5 {
		t.Fatalf("live commit shifted paused reply: %v → %v", paint, got)
	}
	second <- historyReaderPage("older", historyReaderEntry(18, "pi.user", "Current prompt"))
	m.await(t, func() bool { return len(m.conv().Entries) == 8 })
	if got := pageScrollPaint(t, m.Tester, []string{latest}); len(got) != 1 || math.Abs(float64(got[0].y-paint[0].y)) > .5 {
		t.Fatalf("delayed history shifted paused reply: %v → %v", paint, got)
	}
	conversationTexts(t, m.Tester, "1 new ↓")
	if m.conv().OlderPending || m.HasText("Loading conversation history") {
		t.Fatal("reader should wait for explicit Older after the prompt", m.Texts())
	}
	m.Key(ui.Shift, ui.KeyG)
	if _, ok := m.AccessByRole(ui.RoleButton, "Follow latest"); ok {
		t.Fatal("G did not resume follow")
	}
	if len(pageScrollPaint(t, m.Tester, []string{"New live commit"})) != 1 {
		t.Fatal("G did not reveal the new commit")
	}

	m.Resize(1250, 940)
	m.Key(0, ui.KeySlash)
	m.Type("Current prompt")
	m.Key(0, ui.KeyEnter)
	if got := m.app.Target(StageRegion).Stop; got.Entry != 18 || m.conv().OlderPending {
		t.Fatalf("search did not land on the oldest loaded entry without paging: %+v", got)
	}
	// Clicking the first stop selects it without requesting a page.
	if err := m.Click("input"); err != nil {
		t.Fatal(err)
	}
	if got := m.app.Target(StageRegion).Stop; got != (ReaderStop{Kind: ReaderHead, Entry: 18}) {
		t.Fatalf("click did not select the first stop: %+v", got)
	}
	if m.conv().OlderPending {
		t.Fatal("selection caused an implicit page")
	}
	m.Key(ui.Shift, ui.KeyG)
	m.Key(0, ui.KeyG)
	m.Key(0, ui.KeyG)
	older := m.page(t, "older", 100)
	conversationTexts(t, m.Tester, "Loading conversation history", "Current prompt")
	older <- historyReaderPage("", historyReaderEntry(17, "pi.assistant", "Previous turn"))
	m.await(t, func() bool { return m.conv().OlderDone })
	if got := m.app.Target(StageRegion).Stop; got.Entry != 18 {
		t.Fatalf("explicit Older displaced the selected prompt: %+v", got)
	}

	m.app.Show(Route{Kind: RouteHome})
	m.Frame()
	if m.conv().StreamLive || m.HasText(latest) {
		t.Fatal("leaving the reader kept its stage live or painted")
	}
	m.app.Navigate(Route{Kind: RouteConversation, Conversation: historyReaderRef})
	m.Frame()
	conversationTexts(t, m.Tester, "Previous turn", "Current prompt", latest)
}

func TestConversationWheelRequestsOlder(t *testing.T) {
	const prompt = "Current prompt"
	const latest = "Latest answer"
	const previous = "Previous turn"
	for _, tc := range []struct {
		name   string
		height float32
	}{
		{"six entries fit", 940},
		{"six entries overflow", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := mountHistoryReader(t, 24, `{}`)
			first := m.page(t, "", 6)
			labels := []string{prompt, "First reply", "Second reply", "Third reply", "Fourth reply", latest}
			first <- historyReaderPage("older", historyReaderEntry(24, "pi.assistant", latest),
				historyReaderEntry(23, "pi.assistant", labels[4]),
				historyReaderEntry(22, "pi.assistant", labels[3]),
				historyReaderEntry(21, "pi.assistant", labels[2]),
				historyReaderEntry(20, "pi.assistant", labels[1]),
				historyReaderEntry(19, "pi.user", prompt))
			m.await(t, func() bool { return m.HasText(latest) })
			noPage := func(when string) {
				t.Helper()
				if m.conv().OlderPending {
					t.Fatalf("history requested %s", when)
				}
				select {
				case call := <-m.history:
					t.Fatalf("unexpected history request %s: %+v", when, call.historyReaderRequest)
				default:
				}
			}
			noPage("on load")
			m.Resize(1250, tc.height)
			noPage("on resize")
			view := pageScrollViewport(t, m.Tester)
			fit := tc.height == 940
			if got := pageScrollPaint(t, m.Tester, labels); (len(got) == len(labels)) != fit {
				t.Fatalf("wrong transcript setup: painted %v", got)
			}
			cursor := m.app.Target(StageRegion).Stop
			if cursor.Entry != 24 {
				t.Fatalf("expected cursor on the latest entry: %+v", cursor)
			}
			m.Scroll(view.Center(), 0, 10000)
			noPage("on downward scroll")
			if !fit {
				before, found := m.Find(latest)
				m.Scroll(view.Center(), 0, -12)
				if after, ok := m.Find(latest); !found || !ok || after.Y-before.Y < 10 {
					t.Fatalf("short upward scroll did not move normally: %v → %v", before, after)
				}
				noPage("on upward scroll short of the top")
			}
			dy := float32(-10000)
			if fit {
				dy = -1 // Already at the top; there is nothing to scroll.
			}
			m.Scroll(view.Center(), 0, dy)
			older := m.page(t, "older", 100)
			conversationTexts(t, m.Tester, "Loading conversation history", prompt)
			anchor := pageScrollPaint(t, m.Tester, []string{prompt})
			m.Scroll(pageScrollViewport(t, m.Tester).Center(), 0, -1) // Still pending.
			older <- historyReaderPage("earlier", historyReaderEntry(18, "pi.assistant", previous))
			m.await(t, func() bool { return len(m.conv().Entries) == 7 && !m.conv().OlderPending })
			if got := m.app.Target(StageRegion).Stop; got != cursor {
				t.Fatalf("wheel paging moved the cursor: %+v → %+v", cursor, got)
			}
			if !fit {
				if got := pageScrollPaint(t, m.Tester, []string{prompt}); len(anchor) != 1 || len(got) != 1 || math.Abs(float64(got[0].y-anchor[0].y)) > .5 {
					t.Fatalf("prepend moved the prompt: %v → %v", anchor, got)
				}
			}
			noPage("after prepend")
			if fit {
				if got := pageScrollPaint(t, m.Tester, []string{previous}); len(got) != 1 {
					t.Fatalf("older turn is not visible in the fitting transcript: %v", got)
				}
			} else {
				m.Scroll(pageScrollViewport(t, m.Tester).Center(), 0, -10000)
				if got := pageScrollPaint(t, m.Tester, []string{previous}); len(got) != 1 {
					t.Fatalf("older turn is not accessible by scrolling: %v", got)
				}
				m.page(t, "earlier", 100) <- historyReaderPage("")
				m.await(t, func() bool { return m.conv().OlderDone })
			}
		})
	}
}

func TestConversationHistoryRetryWithNoStops(t *testing.T) {
	m := mountHistoryReader(t, 12, `{}`)
	first := m.page(t, "", 6)
	conversationTexts(t, m.Tester, "Loading conversation history")
	m.Key(0, ui.KeySpace)
	m.Key(0, ui.KeyT)
	m.Key(0, ui.KeyF)
	first <- `{"refused":{"code":"busy","message":"History temporarily unavailable"}}`
	m.await(t, func() bool { return m.HasText("History temporarily unavailable") && m.HasText("Retry history") })
	if !m.HasExactText("Untitled conversation") {
		t.Fatal("failed history did not show the neutral title", m.Texts())
	}
	if len(m.conv().Entries) != 0 || m.HasText("No messages") || m.HasText("Loading conversation history") {
		t.Fatal("history refusal looked empty or pending", m.Texts())
	}
	if _, ok := m.AccessByRole(ui.RoleButton, "Retry history"); !ok {
		t.Fatal("retry is not a discoverable button with zero cursor stops")
	}
	m.Scroll(pageScrollViewport(t, m.Tester).Center(), 0, -10000)
	if m.conv().OlderPending || !m.HasText("Retry history") {
		t.Fatal("wheel retried failed history instead of leaving the retry button", m.Texts())
	}
	if err := m.Click("Retry history"); err != nil {
		t.Fatal(err)
	}
	retry := m.page(t, "", 100)
	conversationTexts(t, m.Tester, "Loading conversation history")
	if m.HasText("Retry history") {
		t.Fatal("retry stayed active with an outstanding page")
	}
	retry <- historyReaderPage("", historyReaderEntry(12, "pi.user", "Recovered first prompt"))
	m.await(t, func() bool { return m.HasText("Recovered first prompt") })
	conversationTexts(t, m.Tester, "↓ latest")
	if m.HasText("1 new ↓") || m.HasText("Retry history") || m.HasText("Loading conversation history") {
		t.Fatal("successful initial backfill counted as new or left a stale status", m.Texts())
	}
}

func TestConversationPausedBeforeFirstHistoryPage(t *testing.T) {
	m := mountHistoryReader(t, 12, `{}`)
	m.Key(0, ui.KeySpace)
	m.Key(0, ui.KeyT)
	m.Key(0, ui.KeyF)
	// Pause before the client delivers any open frame. The first frame's
	// real before is the baseline, not zero or the compact request filter.
	conversationTexts(t, m.Tester, "↓ latest")
	first := m.page(t, "", 6)
	// A stream commit may share a receipt stamp with the compact frame.
	// The counter should still count it, and exclude the delayed page.
	m.frozenAt = time.UnixMilli(m.conv().ReceivedAt.Millis)
	m.stream <- fmt.Sprintf(`{"ops":[["s",["entries"],[%s]]]}`, historyReaderEntry(13, "pi.assistant", "Commit before history"))
	m.await(t, func() bool { return len(m.conv().Entries) == 1 })
	conversationTexts(t, m.Tester, "1 new ↓")
	first <- historyReaderPage("", historyReaderEntry(12, "pi.assistant", "Earlier reply"),
		historyReaderEntry(11, "pi.user", "Earlier prompt"))
	m.await(t, func() bool { return m.conv().OlderDone })
	conversationTexts(t, m.Tester, "1 new ↓")
}

func TestConversationHistoryAuthorizationDisallowsRetry(t *testing.T) {
	m := mountHistoryReader(t, 12, `{}`)
	first := m.page(t, "", 6)
	first <- `{"refused":{"code":"unauthorized","message":"History permission denied"}}`
	m.await(t, func() bool { return m.HasText("History permission denied") })
	if m.HasText("Retry history") {
		t.Fatal("offered retry with authorization refused")
	}
	m.Key(0, ui.KeyG)
	m.Key(0, ui.KeyG)
	if m.conv().OlderPending {
		t.Fatal("gg bypassed the authorization refusal")
	}
}

func TestConversationHistoryProvenEmpty(t *testing.T) {
	m := mountHistoryReader(t, 0, `{}`)
	m.await(t, func() bool { return m.conv().OlderDone })
	conversationTexts(t, m.Tester, "No messages yet")
	if m.HasText("Retry history") || m.HasText("Loading conversation history") {
		t.Fatal("a confirmed empty conversation offered a history action", m.Texts())
	}
}
