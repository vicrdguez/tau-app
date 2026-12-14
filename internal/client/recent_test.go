package client

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"
)

// Failure cases: a cold open blocks on the full window, an ordinary or empty
// window triggers needless history, pages overshoot the turn/cap, or a stale
// slot/session shifts the anchor or loses newer commits. Invalid/refused pages
// must not report the start, start a retry loop, or disable explicit Older.
func readyRecent(s *sessionTest) *exchange {
	s.take("").emit(handshakeResult{ready: true, compactOpen: true, probeOpen: true})
	return s.take("inbox")
}

func recentWindow(t *testing.T, s *sessionTest, ref ConvRef, after, before EntryID) *exchange {
	t.Helper()
	x := s.take("open")
	fields := `,"initialEntryLimit":0`
	if after != 0 {
		fields = fmt.Sprintf(`,"after":%d`, after)
	}
	checkOpenJSON(t, x.req.encode(), ref, fields)
	x.frame(t, []byte(fmt.Sprintf(`{"ops":[["r",{"conversation":{"id":%d},"before":%d,"entries":[]}]]}`, ref.ID, before)))
	return x
}

func recentRequest(s *sessionTest, max EntryID, limit int, cursor string) *exchange {
	s.Helper()
	x := s.take("history")
	if b := x.req.body(); b != (readBody{Project: "p", Conversation: 4, Max: max, Order: "descending", Limit: limit, Cursor: cursor}) {
		s.Fatalf("history body = %+v, want max=%d limit=%d cursor=%q", b, max, limit, cursor)
	}
	return x
}

func pageBack(t *testing.T, x *exchange, top, bottom, prompt EntryID, next string) {
	t.Helper()
	type row struct {
		ID             EntryID        `json:"id"`
		ConversationID ConversationID `json:"conversationId"`
		Kind           string         `json:"kind"`
	}
	items := []row{}
	for i := top; i >= bottom; i-- {
		kind := "pi.tool-result"
		if i == prompt {
			kind = "pi.user"
		}
		items = append(items, row{i, 2, kind})
	}
	body, err := json.Marshal(map[string]any{"items": items, "next": next})
	if err != nil {
		t.Fatal(err)
	}
	x.answer(func(request) wireReply { return result(body) })
}

func TestRecentStopsAtPromptOrFiftyThenOlder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prompt EntryID
		pages  int
		oldest EntryID
	}{{"prompt on second page", 49, 2, 49}, {"cap", 0, 9, 11}} {
		t.Run(tc.name, func(t *testing.T) {
			s := sessionHarness(t)
			readyRecent(s)
			ref := ConvRef{"p", 4}
			s.Show(Stage, ref)
			recentWindow(t, s, ref, 0, 60)
			cursor, top := "", EntryID(60)
			for i := range tc.pages {
				size := 6
				if i == 8 {
					size = 2
				}
				x := recentRequest(s, 60, size, cursor)
				cursor = fmt.Sprintf("next-%d", i+1)
				pageBack(t, x, top, top-EntryID(size)+1, tc.prompt, cursor)
				if c := s.open(ref); c.Entries[0].ID != top-EntryID(size)+1 || c.newest() != 60 {
					t.Fatalf("page was not visible before the next reply: %v", entryIDs(c))
				}
				top -= EntryID(size)
			}
			s.none("history")
			if c := s.open(ref); c.OlderPending || c.OlderDone || c.Entries[0].ID != tc.oldest || c.Entries[0].Conv.ID != 2 {
				t.Fatalf("stopped at the wrong boundary: %+v", c)
			}
			if _, ok := s.model.FirstInput(ref); ok {
				t.Fatal("a recent prompt is not necessarily the first input")
			}
			s.Show(Stage, ConvRef{})
			s.Show(Peek, ref)
			recentWindow(t, s, ref, 60, 60)
			s.none("history")
			if c := s.open(ref); len(c.Entries) != int(61-tc.oldest) {
				t.Fatalf("reopen lost history: %v", entryIDs(c))
			}
			s.Older(ref)
			pageBack(t, recentRequest(s, 60, 100, cursor), tc.oldest-1, 1, 1, "")
			if c := s.open(ref); len(c.Entries) != 60 || !c.OlderDone || c.OlderPending {
				t.Fatalf("explicit Older did not finish: %+v", c)
			}
		})
	}
}

func TestRecentSharesDemandAndDiscardsOldAttempts(t *testing.T) {
	s := sessionHarness(t)
	readyRecent(s)
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	s.Show(Peek, ref)
	stage := recentWindow(t, s, ref, 0, 60)
	first := recentRequest(s, 60, 6, "")
	peek := recentWindow(t, s, ref, 0, 60)
	s.none("history")
	s.Show(Stage, ConvRef{"other", 4})
	_ = s.take("open")
	if !stage.cancelled || first.cancelled || !s.open(ref).OlderPending {
		t.Fatal("changing one slot interrupted history still visible in the other")
	}
	peek.frame(t, []byte(`{"ops":[["s",["entries"],[{"id":62,"conversationId":4,"kind":"pi.assistant"}]]]}`))
	s.Show(Peek, ConvRef{})
	if !first.cancelled || s.open(ref).OlderPending {
		t.Fatal("leaving the last slot did not cancel history")
	}
	pageBack(t, first, 60, 55, 55, "stale")
	if got := entryIDs(s.open(ref)); !slices.Equal(got, []EntryID{62}) {
		t.Fatalf("canceled history published: %v", got)
	}
	s.Show(Peek, ref)
	recentWindow(t, s, ref, 62, 62)
	second := recentRequest(s, 60, 6, "")
	s.Reconnect()
	if !second.cancelled || s.open(ref).OlderPending {
		t.Fatal("reconnect did not invalidate history")
	}
	readyRecent(s)
	_ = s.take("open") // the other Stage conversation
	recentWindow(t, s, ref, 62, 62)
	third := recentRequest(s, 60, 6, "")
	pageBack(t, second, 60, 55, 59, "stale")
	pageBack(t, third, 60, 55, 0, "next")
	if got := entryIDs(s.open(ref)); !slices.Equal(got, []EntryID{55, 56, 57, 58, 59, 60, 62}) {
		t.Fatalf("page rebased on a new commit or accepted stale results: %v", got)
	}
	x := recentRequest(s, 60, 6, "next")
	pageBack(t, x, 54, 49, 54, "older")
	s.none("history")
}

func TestRecentRepairsNewGapWithoutMovingOlderBoundary(t *testing.T) {
	s := sessionHarness(t)
	readyRecent(s)
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	x := recentWindow(t, s, ref, 0, 60)
	first := recentRequest(s, 60, 6, "")
	x.emit(streamEnd{})
	s.advance(time.Second)
	recentWindow(t, s, ref, 0, 63)
	// A newer before is not held. Keep the first six-entry page and don't
	// start an ascending scan until it supplies a real lower bound.
	s.none("history")
	s.Reconnect()
	readyRecent(s)
	x = recentWindow(t, s, ref, 0, 66)
	second := recentRequest(s, 60, 6, "")
	x.frame(t, []byte(`{"ops":[["s",["entries"],[{"id":70,"conversationId":4,"kind":"pi.assistant"}]]]}`))
	pageBack(t, first, 60, 55, 55, "stale")
	s.none("history")
	if !first.cancelled || !slices.Equal(entryIDs(s.open(ref)), []EntryID{70}) {
		t.Fatal("stale page was accepted or the live commit was lost")
	}
	s.Reconnect()
	readyRecent(s)
	recentWindow(t, s, ref, 0, 70) // 70 is held, but only above the deferred gap
	third := recentRequest(s, 60, 6, "")
	pageBack(t, second, 60, 55, 55, "stale")
	s.none("history")
	pageBack(t, third, 60, 55, 59, "older")
	gap := s.take("history")
	if b := gap.req.body(); b != (readBody{Project: "p", Conversation: 4, Min: 61, Max: 66, Order: "ascending", Limit: 100}) {
		t.Fatalf("wrong gap: %+v", b)
	}
	gap.reply([]byte(`{"result":{"items":[{"id":61,"conversationId":4,"kind":"pi.assistant"},{"id":66,"conversationId":4,"kind":"pi.assistant"}]}}`))
	if c := s.open(ref); c.Gap.Pending || c.OlderPending || !slices.Equal(entryIDs(c), []EntryID{55, 56, 57, 58, 59, 60, 61, 66, 70}) {
		t.Fatalf("lost the compact boundary or the resumed entries: %+v", c)
	}
	s.none("history")
	s.Older(ref)
	pageBack(t, recentRequest(s, 60, 100, "older"), 54, 54, 0, "")
}

func TestRecentReconnectDuringGapUsesContiguousCheckpoint(t *testing.T) {
	s := sessionHarness(t)
	s.ready()
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	first := s.take("open")
	first.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":4},"entries":[{"id":10,"conversationId":4,"kind":"pi.assistant"}]}]]}`))
	s.Reconnect()
	s.ready()
	x := s.take("open")
	checkOpenJSON(t, x.req.encode(), ref, `,"after":10`)
	const window = `{"ops":[["r",{"conversation":{"id":4},"before":30,"entries":[{"id":40,"conversationId":4,"kind":"pi.assistant"}]}]]}`
	x.frame(t, []byte(window))
	stale := s.take("history")
	if c := s.open(ref); !c.Gap.Pending || !slices.Equal(entryIDs(c), []EntryID{10, 40}) {
		t.Fatalf("live entries should remain visible during repair: %+v", c)
	}
	s.Reconnect()
	s.ready()
	x = s.take("open")
	checkOpenJSON(t, x.req.encode(), ref, `,"after":10`)
	x.frame(t, []byte(window))
	gap := s.take("history")
	if b := gap.req.body(); b != (readBody{Project: "p", Conversation: 4, Min: 11, Max: 30, Order: "ascending", Limit: 100}) {
		t.Fatalf("reconnect shifted the pending range: %+v", b)
	}
	x.frame(t, []byte(`{"ops":[["s",["before"],45],["s",["entries"],[{"id":52,"conversationId":4,"kind":"pi.assistant"}]]]}`))
	s.none("history")
	const filled = `{"result":{"items":[{"id":22,"conversationId":4,"kind":"pi.assistant"},{"id":30,"conversationId":4,"kind":"pi.assistant"}]}}`
	stale.reply([]byte(filled))
	if !stale.cancelled || !s.open(ref).Gap.Pending || !slices.Equal(entryIDs(s.open(ref)), []EntryID{10, 40, 52}) {
		t.Fatal("late history from the previous connection was accepted")
	}
	gap.reply([]byte(filled))
	next := s.take("history")
	if b := next.req.body(); b.Min != 41 || b.Max != 45 || b.Order != "ascending" {
		t.Fatalf("trim during repair didn't queue a bounded follow-up: %+v", b)
	}
	next.reply([]byte(`{"result":{"items":[{"id":45,"conversationId":4,"kind":"pi.assistant"}]}}`))
	if c := s.open(ref); c.Gap.Pending || !slices.Equal(entryIDs(c), []EntryID{10, 22, 30, 40, 45, 52}) {
		t.Fatalf("gap merges lost or duplicated entries: %+v", c)
	}
	s.Reconnect()
	s.ready()
	checkOpenJSON(t, s.take("open").req.encode(), ref, `,"after":52`)
	s.none("history")
}

func TestRecentGapAfterEmptyWindowOmitsLowerBound(t *testing.T) {
	s := sessionHarness(t)
	readyRecent(s)
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	x := recentWindow(t, s, ref, 0, 0)
	s.none("history")
	x.frame(t, []byte(`{"ops":[["s",["before"],30],["s",["entries"],[{"id":51,"conversationId":4,"kind":"pi.assistant"}]]]}`))
	gap := s.take("history")
	var body map[string]json.RawMessage
	if err := json.Unmarshal(gap.req.encode(), &body); err != nil || body["minEntryId"] != nil || string(body["maxEntryId"]) != "30" || string(body["order"]) != `"ascending"` {
		t.Fatalf("repair after proven-empty history must omit the lower bound: %s", gap.req.encode())
	}
	gap.reply([]byte(`{"result":{"items":[{"id":30,"conversationId":4,"kind":"pi.assistant"}]}}`))
	if c := s.open(ref); c.Gap.Pending || !slices.Equal(entryIDs(c), []EntryID{30, 51}) {
		t.Fatalf("lost history after an empty first window: %+v", c)
	}
}

func TestLiveOnlyStreamRefusalScope(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  streamEnd
		live bool
	}{
		{"authorization", streamEnd{refusal: Refusal{Code: "unauthorized"}}, false},
		{"other refusal", streamEnd{refusal: Refusal{Code: "unknown_conversation"}}, false},
		{"transport", streamEnd{message: "No reply from the server."}, false},
		{"after first frame", streamEnd{refusal: Refusal{Code: "bad_request"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sessionHarness(t)
			readyRecent(s)
			ref, other := ConvRef{"p", 4}, ConvRef{"p", 5}
			s.Show(Stage, ref)
			x := s.take("open")
			if tc.live {
				x.frame(t, []byte(fm8Open(4, "{}")))
			}
			x.emit(tc.end)
			s.none("open")
			if tc.end.refusal.Code == "unauthorized" && s.model.Authorization.Code != "unauthorized" {
				t.Fatal("authorization refusal did not reach the session")
			}
			s.Show(Peek, other)
			checkOpenJSON(t, s.take("open").req.encode(), other, `,"initialEntryLimit":0`)
		})
	}
	t.Run("resume bad_request does not downgrade", func(t *testing.T) {
		s := sessionHarness(t)
		readyRecent(s)
		ref := ConvRef{"p", 4}
		s.Show(Stage, ref)
		x := recentWindow(t, s, ref, 0, 0)
		x.frame(t, []byte(`{"ops":[["s",["entries"],[{"id":10,"conversationId":4,"kind":"pi.assistant"}]]]}`))
		x.emit(streamEnd{})
		s.advance(time.Second)
		x = s.take("open")
		checkOpenJSON(t, x.req.encode(), ref, `,"after":10`)
		x.emit(streamEnd{refusal: Refusal{Code: "bad_request"}})
		s.none("open")
		cold := ConvRef{"p", 5}
		s.Show(Peek, cold)
		checkOpenJSON(t, s.take("open").req.encode(), cold, `,"initialEntryLimit":0`)
	})
	t.Run("ordinary bad_request backs off", func(t *testing.T) {
		s := sessionHarness(t)
		readyRecent(s)
		ref := ConvRef{"p", 4}
		s.Show(Stage, ref)
		bad := streamEnd{refusal: Refusal{Code: "bad_request"}}
		s.take("open").emit(bad)
		x := s.take("open")
		checkOpenJSON(t, x.req.encode(), ref, "")
		x.emit(bad)
		s.none("open")
		s.advance(time.Second)
		checkOpenJSON(t, s.take("open").req.encode(), ref, "")
	})
}

func TestLiveOnlyProbeRefusalScope(t *testing.T) {
	for _, tc := range []struct{ name, code string }{
		{"authorization", "unauthorized"}, {"transport", ""}, {"other refusal", "unknown_conversation"},
		{"canceled option", "bad_request"}, {"ordinary rejection", "bad_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sessionHarness(t)
			readyRecent(s)
			s.take("projects").reply([]byte(`{"result":{"items":[{"project":"p"}]}}`))
			s.take("conversations").reply([]byte(`{"result":{"items":[{"conversation":4,"state":"running"}]}}`))
			ref, cold := ConvRef{"p", 4}, ConvRef{"p", 5}
			s.WatchHomeModels([]ConvRef{ref})
			x := s.take("open")
			checkOpenJSON(t, x.req.encode(), ref, `,"initialEntryLimit":0`)
			if tc.name == "canceled option" {
				s.SetFocused(false)
				if !x.cancelled {
					t.Fatal("blur didn't cancel Home probe")
				}
			}
			refusal := readResult{refusal: Refusal{Code: tc.code}}
			x.emit(refusal)
			fields := `,"initialEntryLimit":0`
			if tc.name == "ordinary rejection" {
				x = s.take("open")
				checkOpenJSON(t, x.req.encode(), ref, "")
				x.emit(refusal)
				fields = ""
			}
			s.none("open", "history")
			s.Show(Stage, cold)
			checkOpenJSON(t, s.take("open").req.encode(), cold, fields)
		})
	}
}

func TestRecentFailureAndExplicitRetry(t *testing.T) {
	for _, tc := range []struct{ name, reply, auth string }{
		{"malformed", `{"result":{"items":null}}`, ""},
		{"unexpected empty", `{"result":{"items":[]}}`, ""},
		{"unauthorized", `{"refused":{"code":"unauthorized","message":"No device"}}`, "unauthorized"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sessionHarness(t)
			readyRecent(s)
			ref := ConvRef{"p", 4}
			s.Show(Stage, ref)
			x := recentWindow(t, s, ref, 0, 60)
			recentRequest(s, 60, 6, "").reply([]byte(tc.reply))
			x.frame(t, []byte(`{"ops":[["s",["name"],"still live"]]}`))
			if c := s.open(ref); c.OlderDone || c.OlderPending || c.OlderError == "" || !c.StreamLive || s.model.Authorization.Code != tc.auth || s.model.Link.State == Revoked {
				t.Fatalf("failed history looked empty, pending, or revoked: %+v, auth=%+v", c, s.model.Authorization)
			}
			s.none("history", "open")
			s.Older(ref)
			pageBack(t, recentRequest(s, 60, 100, ""), 60, 59, 59, "older")
			if c := s.open(ref); c.OlderError != "" || c.OlderPending || len(c.Entries) != 2 || s.model.Authorization.Code != "" {
				t.Fatalf("Older did not recover: %+v", c)
			}
		})
	}
}

func TestRecentCursorCannotLoopOrRestartAtNewest(t *testing.T) {
	s := sessionHarness(t)
	readyRecent(s)
	ref := ConvRef{"p", 4}
	s.Show(Stage, ref)
	recentWindow(t, s, ref, 0, 60)
	pageBack(t, recentRequest(s, 60, 6, ""), 60, 55, 0, "next")
	x := recentRequest(s, 60, 6, "next")
	calls := 0
	x.answer(func(r request) wireReply {
		calls++
		if calls == 1 {
			return parseWireReply([]byte(`{"refused":{"code":"bad_cursor","message":"invalid"}}`))
		}
		if b := r.body(); calls != 2 || b.Max != 54 || b.Cursor != "" || b.Limit != 6 {
			t.Fatalf("bad cursor restart: %+v", b)
		}
		return result([]byte(`{"items":[{"id":54,"conversationId":4,"kind":"pi.tool-result"}],"next":"new"}`))
	})
	pageBack(t, recentRequest(s, 54, 6, "new"), 54, 54, 0, "new")
	if c := s.open(ref); c.OlderError == "" || c.OlderPending || c.OlderDone || len(c.Entries) != 7 {
		t.Fatalf("history reported success without progressing: %+v", c)
	}
	s.none("history")
	s.Older(ref)
	pageBack(t, recentRequest(s, 54, 100, "new"), 53, 53, 53, "")
	if c := s.open(ref); c.Entries[0].ID != 53 || !c.OlderDone || c.OlderError != "" {
		t.Fatalf("could not continue after an invalid page: %+v", c)
	}
}

func TestRecentCompatibilityAndRevocation(t *testing.T) {
	for _, tc := range []string{"no history support", "option ignored", "empty", "old open rejects option", "history unimplemented", "revoked with pending page"} {
		t.Run(tc, func(t *testing.T) {
			s := sessionHarness(t)
			if tc == "no history support" {
				s.ready() // open but no history advertised
			} else {
				readyRecent(s)
			}
			ref := ConvRef{"p", 4}
			s.Show(Stage, ref)
			const ordinary = `{"ops":[["r",{"conversation":{"id":4},"before":55,"entries":[{"id":60,"conversationId":4,"kind":"pi.assistant"}]}]]}`
			switch tc {
			case "no history support", "option ignored":
				x := s.take("open")
				fields := ""
				if tc == "option ignored" {
					fields = `,"initialEntryLimit":0`
				}
				checkOpenJSON(t, x.req.encode(), ref, fields)
				x.frame(t, []byte(ordinary))
			case "empty":
				recentWindow(t, s, ref, 0, 0)
				if c := s.open(ref); !c.OlderDone || c.OlderPending || c.OlderError != "" {
					t.Fatalf("an empty transcript looked unresolved: %+v", c)
				}
			case "old open rejects option", "history unimplemented":
				if tc == "old open rejects option" {
					s.take("open").emit(streamEnd{refusal: Refusal{"bad_request", "The body does not fit the call."}})
				} else {
					x := recentWindow(t, s, ref, 0, 60)
					x.frame(t, []byte(`{"ops":[["s",["entries"],[{"id":61,"conversationId":4,"kind":"pi.assistant"}]]]}`))
					recentRequest(s, 60, 6, "").reply([]byte(`{"refused":{"code":"unknown_call","message":"No history call"}}`))
				}
				x := s.take("open")
				checkOpenJSON(t, x.req.encode(), ref, "")
				x.frame(t, []byte(ordinary))
				if c := s.open(ref); c.OlderError != "" || c.OlderPending || !slices.Contains(entryIDs(c), 60) {
					t.Fatalf("ordinary fallback did not recover: %+v", c)
				}
			case "revoked with pending page":
				x := recentWindow(t, s, ref, 0, 60)
				p := recentRequest(s, 60, 6, "")
				x.emit(streamEnd{reason: "revoked"})
				pageBack(t, p, 60, 55, 0, "stale")
				s.Older(ref)
				if c := s.open(ref); !p.cancelled || c.OlderPending || len(c.Entries) != 0 || s.model.Link.State != Revoked {
					t.Fatalf("revocation did not invalidate history: %+v", c)
				}
			}
			s.none("open", "history")
		})
	}
}
