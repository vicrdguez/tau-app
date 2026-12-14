package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"tau/internal/local"
)

const compactRefusal = `{"refused":{"code":"bad_request","message":"schema mismatch","errors":[{"path":"/entryView","keyword":"additionalProperties","message":"not a field"}]}}`

func fullSlot(id EntryID, origin ConversationID, kind, text string) string {
	return fmt.Sprintf(`{"type":"full","entry":{"id":%d,"conversationId":%d,"kind":%q,"model":[{"content":[{"type":"text","text":%q}]}]}}`, id, origin, kind, text)
}

func deferredSlot(id EntryID, origin ConversationID) string {
	return fmt.Sprintf(`{"type":"deferred","id":%d,"conversationId":%d,"storedBytes":1400030}`, id, origin)
}

func compactFrame(before EntryID, slots ...string) string {
	return fmt.Sprintf(`{"ops":[["r",{"conversation":{"id":4},"before":%d,"entries":[%s],"docs":{"pi.live":{"run":{"taskId":7},"generation":{"message":{"content":[{"type":"text","text":"live"}]}}}}}]]}`, before, strings.Join(slots, ","))
}

func compactPage(next string, slots ...string) []byte {
	return []byte(fmt.Sprintf(`{"result":{"items":[%s],"next":%q}}`, strings.Join(slots, ","), next))
}

// Hold project discovery and Older open. The authenticated first frame must
// already contain an inline answer and an inherited deferred position. Wire
// append, trim and replacement can change representation, not the held union.
func TestCompactFirstFrameHTTP(t *testing.T) {
	frames := make(chan string, 4)
	older := make(chan struct{})
	reads := make(chan readBody, 4)
	ref := ConvRef{"p", 4}
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.Header.Get("Authorization") != "Bearer "+pairTestToken {
			t.Error("missing paired authorization")
		}
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","projects","open","history"]}}`)
		case "/v1/projects":
			_ = requestJSON(t, r) // consume the body so cancellation reaches the handler
			<-r.Context().Done()
		case "/v1/open":
			checkOpenJSON(t, requestJSON(t, r), ref, `,"initialEntryLimit":6,"entryView":"compact"`)
			w.Header().Set("Content-Type", "text/event-stream")
			send := func(frame string) {
				fmt.Fprintf(w, "data: %s\n\n", frame)
				w.(http.Flusher).Flush()
			}
			send(compactFrame(17, fullSlot(19, 2, "pi.user", "latest prompt"), fullSlot(23, 4, "pi.assistant", "correct answer"), deferredSlot(28, 2)))
			for {
				select {
				case frame := <-frames:
					send(frame)
				case <-r.Context().Done():
					return
				}
			}
		case "/v1/history":
			var b readBody
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				t.Error(err)
			}
			reads <- b
			select {
			case <-older:
				fmt.Fprint(w, string(compactPage("", deferredSlot(17, 2), fullSlot(10, 2, "pi.user", "first prompt\nsecond line"))))
			case <-r.Context().Done():
			}
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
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
	c.Show(Stage, ref)
	c.WantLabel(ref) // showing a known reader must not wait for a label
	await := func(until func(Conv) bool) Conv {
		t.Helper()
		timeout := time.After(5 * time.Second)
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
	first := await(func(g Conv) bool { return g.StreamLive })
	if !slices.Equal(entryIDs(first), []EntryID{19, 23, 28}) || first.Entries[2].Kind != Deferred || first.Entries[2].Conv != (ConvRef{"p", 2}) || first.Entries[2].StoredBytes != 1400030 || len(first.Blocks) != 2 || first.Blocks[1].Text != "correct answer" || first.OlderPending || first.OlderDone || first.Tail[0].Text != "live" || m.ProjectsAt.Present {
		t.Fatalf("first authenticated frame was not usable: %+v", first)
	}
	c.Older(ref)
	select {
	case b := <-reads:
		if b != (readBody{Project: "p", Conversation: 4, EntryView: "compact", Max: 17, Order: "descending", Limit: 100}) {
			t.Fatalf("wrong Older query: %+v", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing Older request")
	}
	frames <- fmt.Sprintf(`{"ops":[["s",["entries",2],%s],["p",["entries"],3,0,[%s]],["a",["docs","pi.live","generation","message","content",0,"text"]," text"]]}`, fullSlot(28, 2, "pi.tool-result", "upgraded result"), deferredSlot(35, 4))
	upgraded := await(func(g Conv) bool { return len(g.Entries) == 4 && g.Tail[0].Text == "live text" })
	frames <- `{"ops":[["p",["entries"],0,2,[]],["s",["before"],23]]}`
	frames <- compactFrame(23, deferredSlot(28, 2), deferredSlot(35, 4), fullSlot(40, 4, "pi.assistant", "later reply"))
	got := await(func(g Conv) bool { return len(g.Entries) == 5 })
	if !got.OlderPending || got.Gap.Pending || !slices.Equal(entryIDs(got), []EntryID{19, 23, 28, 35, 40}) || got.Entries[2].Kind != Result || len(got.Blocks) != 4 || got.Blocks[2].Text != "upgraded result" || got.Blocks[3].Text != "later reply" || first.Entries[2].Kind != Deferred || len(first.Blocks) != 2 || upgraded.Tail[0].Text != "live text" {
		t.Fatalf("trim/fold downgraded held entries or mutated a published snapshot: %+v", got)
	}
	close(older)
	got = await(func(g Conv) bool { return g.OlderDone })
	if !slices.Equal(entryIDs(got), []EntryID{10, 17, 19, 23, 28, 35, 40}) || got.OlderPending || len(got.Blocks) != 5 {
		t.Fatalf("Older lost held entries or blocks: %+v", got)
	}
	if label, ok := m.FirstInput(ref); !ok || label != "first prompt" {
		t.Fatalf("did not prove first input: %q, %t", label, ok)
	}
}

func readyCompact(s *sessionTest) {
	s.take("").emit(handshakeResult{ready: true, probeOpen: true, compactOpen: true, compactEntries: true})
	s.take("inbox")
}

func TestCompactRecentCountsFirstFrameAndStops(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prompt EntryID
		want   int
	}{{"prompt", 49, 12}, {"limit", 0, 50}} {
		t.Run(tc.name, func(t *testing.T) {
			s := sessionHarness(t)
			ref := ConvRef{"p", 4}
			s.Show(Stage, ref)
			readyCompact(s)
			x := s.take("open")
			checkOpenJSON(t, x.req.encode(), ref, `,"initialEntryLimit":6,"entryView":"compact"`)
			var first []string
			for id := EntryID(55); id <= 60; id++ {
				first = append(first, deferredSlot(id, 2))
			}
			x.frame(t, []byte(compactFrame(54, first...)))
			cursor := ""
			for held := 6; held < tc.want; {
				size := min(6, tc.want-held)
				page := s.take("history")
				if b := page.req.body(); b != (readBody{Project: "p", Conversation: 4, Max: 54, Order: "descending", EntryView: "compact", Limit: size, Cursor: cursor}) {
					t.Fatalf("wrong recent continuation: %+v", b)
				}
				var slots []string
				for i := range size {
					id := EntryID(60 - held - i)
					slot := deferredSlot(id, 2)
					if id == tc.prompt {
						slot = fullSlot(id, 2, "pi.user", "recent, not first")
					}
					slots = append(slots, slot)
				}
				held += size
				cursor = fmt.Sprintf("older-%d", held)
				page.reply(compactPage(cursor, slots...))
				if got := s.open(ref); len(got.Entries) != held || got.Entries[0].ID != EntryID(61-held) {
					t.Fatalf("did not publish each page: %v", entryIDs(got))
				}
			}
			s.none("history")
			if got := s.open(ref); got.OlderPending || got.OlderDone {
				t.Fatalf("wrong state at automatic boundary: %+v", got)
			}
			if _, ok := s.model.FirstInput(ref); ok {
				t.Fatal("recent prompt was used as the first input")
			}
			if tc.prompt == 0 {
				s.WantLabel(ref)
				label := s.take("history")
				if b := label.req.body(); b != (readBody{Project: "p", Conversation: 4, EntryView: "compact", Max: 10, Order: "ascending", Limit: 10}) {
					t.Fatalf("label reread part of the 50 held positions: %+v", b)
				}
				var prefix []string
				for id := EntryID(1); id <= 10; id++ {
					prefix = append(prefix, fullSlot(id, 2, "pi.system", ""))
				}
				label.reply(compactPage("", prefix...))
				s.none("history")
				if _, ok := s.model.FirstInput(ref); ok || len(s.open(ref).Entries) != 50 {
					t.Fatal("label lookup changed the held history or invented a label")
				}
			}
			s.Older(ref)
			if b := s.take("history").req.body(); b.EntryView != "compact" || b.Cursor != cursor || b.Max != 54 || b.Limit != 100 {
				t.Fatalf("Older lost the original compact cursor/bounds: %+v", b)
			}
		})
	}
}

func TestCompactGapResumeAndStaleRepair(t *testing.T) {
	s := sessionHarness(t)
	readyCompact(s)
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	s.take("open").frame(t, []byte(compactFrame(0, deferredSlot(10, 2))))
	reconnect := func(after EntryID) *exchange {
		s.Reconnect()
		readyCompact(s)
		x := s.take("open")
		checkOpenJSON(t, x.req.encode(), ref, fmt.Sprintf(`,"after":%d,"entryView":"compact"`, after))
		return x
	}
	x := reconnect(10)
	x.frame(t, []byte(compactFrame(30, fullSlot(40, 4, "pi.assistant", "reply above gap"))))
	stale := s.take("history")
	x = reconnect(10)
	x.frame(t, []byte(compactFrame(30, deferredSlot(40, 4))))
	gap := s.take("history")
	if b := gap.req.body(); b != (readBody{Project: "p", Conversation: 4, EntryView: "compact", Min: 11, Max: 30, Order: "ascending", Limit: 100}) {
		t.Fatalf("bad bounded gap: %+v", b)
	}
	x.frame(t, []byte(compactFrame(45, deferredSlot(55, 4))))
	stale.reply(compactPage("", deferredSlot(17, 2)))
	if got := s.open(ref); !stale.cancelled || !got.Gap.Pending || !slices.Equal(entryIDs(got), []EntryID{10, 40, 55}) || got.Blocks[0].Text != "reply above gap" {
		t.Fatalf("stale repair or deferred overlap replaced held answer: %+v", got)
	}
	gap.reply(compactPage("", deferredSlot(30, 2)))
	follow := s.take("history")
	if b := follow.req.body(); b.Min != 41 || b.Max != 45 || b.EntryView != "compact" {
		t.Fatalf("trim shifted the wrong boundary: %+v", b)
	}
	follow.reply(compactPage("", deferredSlot(45, 2)))
	if got := s.open(ref); got.Gap.Pending || !slices.Equal(entryIDs(got), []EntryID{10, 30, 40, 45, 55}) {
		t.Fatalf("gap unresolved: %+v", got)
	}
	reconnect(55)
	s.none("history")
}

func TestCompactHistoryCursorDowngradesWithoutReusingCursor(t *testing.T) {
	s := sessionHarness(t)
	readyCompact(s)
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	s.take("open").frame(t, []byte(compactFrame(18, fullSlot(20, 4, "pi.user", "recent prompt"))))
	s.Older(ref)
	s.take("history").reply(compactPage("compact-next", deferredSlot(18, 2)))
	s.Older(ref)
	x := s.take("history")
	calls := 0
	x.answer(func(r request) wireReply {
		calls++
		want := readBody{Project: "p", Conversation: 4, Max: 18, Order: "descending", Limit: 100}
		switch calls {
		case 1:
			want.EntryView, want.Cursor = "compact", "compact-next"
		case 3:
			want.Cursor = "full-next"
		}
		if b := r.body(); b != want {
			t.Fatalf("history attempt %d: %+v, want %+v", calls, b, want)
		}
		switch calls {
		case 1:
			reply := parseWireReply([]byte(compactRefusal))
			reply.status = http.StatusBadRequest
			return reply
		case 2:
			return parseWireReply([]byte(`{"result":{"items":[{"id":18,"conversationId":2,"kind":"pi.assistant","model":[{"content":[{"type":"text","text":"filled body"}]}]}],"next":"full-next"}}`))
		case 3:
			return parseWireReply([]byte(`{"result":{"items":[{"id":13,"conversationId":2,"kind":"pi.user","model":[{"content":"first prompt"}]}]}}`))
		default:
			t.Fatalf("history retried again: %+v", r.body())
			return wireReply{}
		}
	})
	got := s.open(ref)
	if calls != 3 || !got.OlderDone || got.OlderError != "" || !slices.Equal(entryIDs(got), []EntryID{13, 18, 20}) || got.Entries[1].Kind != Agent || got.Blocks[1].Text != "filled body" {
		t.Fatalf("mode switch lost progress, full body or older boundary: %+v", got)
	}
	s.Show(Peek, ConvRef{"p", 5})
	checkOpenJSON(t, s.take("open").req.encode(), ConvRef{"p", 5}, `,"initialEntryLimit":0`)
}

func TestCompactLabelIsBoundedAndWaitsForForeground(t *testing.T) {
	for _, tc := range []string{"blocked predecessor", "budget", "proven input", "complete prefix", "missing boundary", "blocked held"} {
		t.Run(tc, func(t *testing.T) {
			s := sessionHarness(t)
			readyCompact(s)
			ref := ConvRef{"p", 4}
			s.Show(Stage, ref)
			x := s.take("open")
			s.WantLabel(ref)
			s.WantLabel(ref)
			s.none("history")
			oldest := fullSlot(80, 2, "pi.system", "")
			if tc == "blocked held" {
				oldest = deferredSlot(80, 2)
			}
			x.frame(t, []byte(compactFrame(70, oldest, fullSlot(85, 4, "pi.user", "held prompt\nsecond line"))))
			if _, ok := s.model.FirstInput(ref); ok {
				t.Fatal("cached a later input past an unresolved slot")
			}
			label := s.take("history")
			calls := 0
			label.answer(func(r request) wireReply {
				want := readBody{Project: "p", Conversation: 4, EntryView: "compact", Max: 79, Order: "ascending", Limit: 10}
				if calls > 0 {
					want.Cursor = fmt.Sprintf("page-%d", calls)
				}
				if b := r.body(); b != want {
					t.Fatalf("wrong label read: %+v", b)
				}
				calls++
				cursor := fmt.Sprintf("page-%d", calls)
				switch tc {
				case "blocked predecessor":
					return parseWireReply(compactPage(cursor, deferredSlot(1, 2), fullSlot(8, 4, "pi.user", "not first")))
				case "proven input":
					return parseWireReply(compactPage(cursor, fullSlot(1, 2, "pi.user", "inherited first\nsecond line"), deferredSlot(8, 4)))
				case "missing boundary":
					return parseWireReply(compactPage("", fullSlot(1, 2, "pi.system", "")))
				case "complete prefix", "blocked held":
					return parseWireReply(compactPage("", fullSlot(70, 2, "pi.system", "")))
				}
				if calls > 5 {
					t.Fatal("label crawled past its page budget")
				}
				return parseWireReply(compactPage(cursor, fullSlot(EntryID(calls), 2, "pi.system", "")))
			})
			want, pages := "", 1
			switch tc {
			case "budget":
				pages = 5
			case "proven input":
				want = "inherited first"
			case "complete prefix":
				want = "held prompt"
			}
			text, ok := s.model.FirstInput(ref)
			if calls != pages || ok != (want != "") || text != want {
				t.Fatalf("invalid label proof: %q, %t (%d pages), want %q (%d pages)", text, ok, calls, want, pages)
			}
			s.WantLabel(ref)
			s.none("history")
		})
	}
}

func TestCompactLabelDowngradeKeepsBoundedProof(t *testing.T) {
	for _, tc := range []struct {
		name, final, want string
	}{
		{"complete prefix", `{"items":[{"id":70,"conversationId":2,"kind":"pi.system"}]}`, "held prompt"},
		{"missing boundary", `{"items":[]}`, ""},
		{"outside bounds", `{"items":[{"id":85,"conversationId":4,"kind":"pi.user","model":[{"content":"held prompt"}]}]}`, ""},
		{"skipped row", `{"items":[{"id":40,"kind":"pi.user"},{"id":70,"conversationId":2,"kind":"pi.system"}]}`, ""},
		{"overlapping page", `{"items":[{"id":20,"conversationId":2,"kind":"pi.system"},{"id":70,"conversationId":2,"kind":"pi.system"}]}`, ""},
		{"out of order", `{"items":[{"id":50,"conversationId":2,"kind":"pi.system"},{"id":40,"conversationId":2,"kind":"pi.system"},{"id":70,"conversationId":2,"kind":"pi.system"}]}`, ""},
		{"invalid cursor", `{"items":[{"id":70,"conversationId":2,"kind":"pi.system"}],"next":42}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sessionHarness(t)
			readyCompact(s)
			ref := ConvRef{"p", 4}
			s.Show(Stage, ref)
			s.take("open").frame(t, []byte(compactFrame(70, fullSlot(80, 4, "pi.user", "held prompt"))))
			s.WantLabel(ref)
			calls := 0
			s.take("history").answer(func(r request) wireReply {
				calls++
				want := readBody{Project: "p", Conversation: 4, Max: 79, Order: "ascending", Limit: 10}
				switch calls {
				case 1:
					want.EntryView = "compact"
				case 2:
					want.EntryView, want.Cursor = "compact", "compact-next"
				case 4:
					want.Cursor = "full-next"
				}
				if b := r.body(); b != want {
					t.Fatalf("label attempt %d: %+v, want %+v", calls, b, want)
				}
				switch calls {
				case 1:
					return parseWireReply(compactPage("compact-next", fullSlot(70, 2, "pi.system", "")))
				case 2:
					reply := parseWireReply([]byte(compactRefusal))
					reply.status = http.StatusBadRequest
					return reply
				case 3:
					return result(json.RawMessage(`{"items":[{"id":20,"conversationId":2,"kind":"pi.system"}],"next":"full-next"}`))
				case 4:
					return result(json.RawMessage(tc.final))
				default:
					t.Fatalf("unexpected label attempt %d", calls)
					return wireReply{}
				}
			})
			if got, ok := s.model.FirstInput(ref); calls != 4 || got != tc.want || ok != (tc.want != "") {
				t.Fatalf("label after downgrade: %q, %t (%d requests), want %q (4 requests)", got, ok, calls, tc.want)
			}
		})
	}
}

func TestUnboundedV1LabelStillToleratesUnusableRows(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	ref := ConvRef{"p", 4}
	s.WantLabel(ref)
	x := s.take("history")
	if b := x.req.body(); b != (readBody{Project: "p", Conversation: 4, Order: "ascending", Limit: 10}) {
		t.Fatalf("wrong v1 label read: %+v", b)
	}
	x.reply([]byte(`{"result":{"items":[{"id":1,"kind":"pi.system"},{"id":2,"conversationId":4,"kind":"pi.user","model":[{"content":"legacy prompt"}]}]}}`))
	if got, ok := s.model.FirstInput(ref); !ok || got != "legacy prompt" {
		t.Fatalf("v1 label: %q, %t", got, ok)
	}
}

func TestCompactLabelStopsAtGap(t *testing.T) {
	s := sessionHarness(t)
	readyCompact(s)
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	x := s.take("open")
	x.frame(t, []byte(compactFrame(7, fullSlot(10, 2, "pi.system", ""))))
	// The recent walk ends before the start; the next window is above a gap.
	s.take("history").reply(compactPage("older", fullSlot(7, 2, "pi.system", "")))
	s.take("history").reply([]byte(`{"refused":{"code":"busy","message":"try later"}}`))
	x.frame(t, []byte(compactFrame(20, fullSlot(30, 4, "pi.user", "unproven across gap"))))
	gap := s.take("history")
	s.WantLabel(ref)
	label := s.take("history")
	if b := label.req.body(); b.Max != 6 || b.Order != "ascending" || b.EntryView != "compact" {
		t.Fatalf("wrong missing prefix: %+v", b)
	}
	label.reply(compactPage("", fullSlot(3, 2, "pi.system", "")))
	if text, ok := s.model.FirstInput(ref); ok || !s.open(ref).Gap.Pending {
		t.Fatalf("label crossed the gap: %q, %t", text, ok)
	}
	gap.reply(compactPage("", fullSlot(20, 2, "pi.user", "first input in gap")))
	s.Older(ref)
	s.take("history").reply(compactPage("", fullSlot(3, 2, "pi.system", "")))
	if text, ok := s.model.FirstInput(ref); !ok || text != "first input in gap" {
		t.Fatalf("gap and Older did not prove the first input: %q, %t", text, ok)
	}
}

func TestCompactLabelSkipsCompleteReaderBlockedByDeferred(t *testing.T) {
	s := sessionHarness(t)
	readyCompact(s)
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	x := s.take("open")
	s.WantLabel(ref)
	x.frame(t, []byte(compactFrame(0, deferredSlot(3, 2), fullSlot(8, 4, "pi.user", "later input"))))
	s.WantLabel(ref)
	s.none("history")
	if _, ok := s.model.FirstInput(ref); ok {
		t.Fatal("label skipped a deferred predecessor")
	}
	x.frame(t, []byte(compactFrame(0, fullSlot(3, 2, "pi.user", "first input"), fullSlot(8, 4, "pi.user", "later input"))))
	if text, ok := s.model.FirstInput(ref); !ok || text != "first input" {
		t.Fatalf("held upgrade did not prove the first input: %q, %t", text, ok)
	}
	s.none("history")
}

func TestCompactLabelSkipsCompleteReaderWithoutInput(t *testing.T) {
	s := sessionHarness(t)
	readyCompact(s)
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	x := s.take("open")
	s.WantLabel(ref)
	x.frame(t, []byte(compactFrame(0, fullSlot(3, 2, "pi.assistant", "answer"), fullSlot(5, 4, "pi.tool-result", "result"))))
	s.WantLabel(ref)
	s.none("history")
	if _, ok := s.model.FirstInput(ref); ok {
		t.Fatal("absence of a first input was published as a real label")
	}
	if wake := s.model.nextWake(); due(wake, Stamp{Millis: s.now.UnixMilli(), Present: true}) {
		t.Fatalf("duplicate label demand armed a busy wake: %+v", wake)
	}
	// Subsequent commits still prove the label if an input arrives.
	x.frame(t, []byte(compactFrame(0, fullSlot(8, 4, "pi.user", "first prompt"))))
	if text, ok := s.model.FirstInput(ref); !ok || text != "first prompt" {
		t.Fatalf("could not prove first input after an input arrived: %q, %t", text, ok)
	}
	s.none("history")
}

func TestCompactInvalidPageCannotProveStart(t *testing.T) {
	for _, slots := range [][]string{
		{deferredSlot(17, 0)},
		{`{"type":"deferred","id":17,"conversationId":2,"storedBytes":0}`},
		{`{"type":"full","entry":{"id":17,"conversationId":2}}`},
		{deferredSlot(17, 2), fullSlot(17, 2, "pi.user", "duplicate ID")},
		{deferredSlot(16, 2), deferredSlot(17, 2)}, // descending order
		{deferredSlot(16, 2)}, // omitted the actual before position
	} {
		t.Run(strings.Join(slots, ","), func(t *testing.T) {
			s := sessionHarness(t)
			readyCompact(s)
			ref := ConvRef{"p", 4}
			s.Show(Stage, ref)
			s.take("open").frame(t, []byte(compactFrame(17, deferredSlot(19, 2))))
			s.take("history").reply(compactPage("", slots...))
			if got := s.open(ref); got.OlderDone || got.OlderPending || got.OlderError == "" || !slices.Equal(entryIDs(got), []EntryID{19}) {
				t.Fatalf("invalid page changed held proof: %+v", got)
			}
			s.none("history")
		})
	}
}

func TestCompactDoesNotChangeTimelineRequest(t *testing.T) {
	s := sessionHarness(t)
	readyCompact(s)
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
	x := s.take("timeline")
	checkOpenJSON(t, x.req.encode(), ConvRef{Project: "p"}, "")
	x.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":99},"entries":[{"id":22,"conversationId":99,"kind":"pi.user"}]}]]}`))
	s.Reconnect()
	readyCompact(s)
	x = s.take("timeline")
	if b := x.req.body(); b != (readBody{Project: "p", After: 22}) {
		t.Fatalf("timeline picked up open options: %+v", b)
	}
}

func TestCompactRejectionDoesNotConfuseBadRequests(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		reply  string
	}{
		{"wrong HTTP status", http.StatusForbidden, compactRefusal},
		{"message only", http.StatusBadRequest, `{"refused":{"code":"bad_request","message":"unknown field /entryView"}}`},
		{"wrong keyword", http.StatusBadRequest, strings.Replace(compactRefusal, "additionalProperties", "enum", 1)},
		{"wrong path", http.StatusBadRequest, strings.Replace(compactRefusal, "/entryView", "/other", 1)},
		{"bad cursor", http.StatusBadRequest, strings.Replace(compactRefusal, "bad_request", "bad_cursor", 1)},
		{"unauthorized", http.StatusBadRequest, strings.Replace(compactRefusal, "bad_request", "unauthorized", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sessionHarness(t)
			readyCompact(s)
			ref := ConvRef{"p", 4}
			s.Show(Stage, ref)
			s.take("open").frame(t, []byte(compactFrame(24, fullSlot(25, 4, "pi.user", "recent"))))
			s.Older(ref)
			x := s.take("history")
			calls := 0
			x.answer(func(r request) wireReply {
				calls++
				if calls != 1 || r.body().EntryView != "compact" {
					t.Fatal("unrelated refusal retried as full history")
				}
				reply := parseWireReply([]byte(tc.reply))
				reply.status = tc.status
				return reply
			})
			if got := s.open(ref); got.OlderDone || got.OlderPending || got.OlderError == "" {
				t.Fatalf("refused history became a successful page: %+v", got)
			}
			if (s.model.Authorization.Code != "") != (tc.name == "unauthorized") {
				t.Fatalf("incorrect authorization state: %+v", s.model.Authorization)
			}
			other := ConvRef{"p", 5}
			s.Show(Peek, other)
			checkOpenJSON(t, s.take("open").req.encode(), other, `,"initialEntryLimit":6,"entryView":"compact"`)
		})
	}
}
