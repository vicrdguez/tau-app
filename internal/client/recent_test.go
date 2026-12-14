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
	s.take("").emit(handshakeResult{ready: true, compactOpen: true})
	return s.take("inbox")
}

func recentWindow(t *testing.T, s *sessionTest, ref ConvRef, after, before EntryID) *exchange {
	t.Helper()
	x := s.take("open")
	if got := x.req.body(); got != (readBody{Project: ref.Project, Conversation: ref.ID, After: after}) {
		t.Fatalf("open body = %+v, want ref=%v after=%d", got, ref, after)
	}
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
			recentWindow(t, s, ref, 9007199254740990, 60)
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
	stage := recentWindow(t, s, ref, 9007199254740990, 60)
	first := recentRequest(s, 60, 6, "")
	peek := recentWindow(t, s, ref, 9007199254740990, 60)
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
	x := recentWindow(t, s, ref, 9007199254740990, 60)
	first := recentRequest(s, 60, 6, "")
	x.emit(streamEnd{})
	s.advance(time.Second)
	// There is still no held entry: this is not a real resume. But the newer
	// snapshot suppressed entries past the original anchor, so FC5 repairs it.
	recentWindow(t, s, ref, 9007199254740990, 63)
	gap := s.take("history")
	if b := gap.req.body(); b.Min != 61 || b.Max != 63 || b.Order != "ascending" {
		t.Fatalf("wrong gap: %+v", b)
	}
	gap.reply([]byte(`{"result":{"items":[{"id":61,"conversationId":4,"kind":"pi.assistant"},{"id":63,"conversationId":4,"kind":"pi.assistant"}]}}`))
	pageBack(t, first, 60, 55, 59, "older")
	if c := s.open(ref); c.Gap.Pending || c.OlderPending || !slices.Equal(entryIDs(c), []EntryID{55, 56, 57, 58, 59, 60, 61, 63}) {
		t.Fatalf("lost the compact boundary or the resumed entries: %+v", c)
	}
	s.none("history")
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
			x := recentWindow(t, s, ref, 9007199254740990, 60)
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
	recentWindow(t, s, ref, 9007199254740990, 60)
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
	for _, tc := range []string{"ordinary window", "empty", "old open rejects filter", "history unimplemented", "revoked with pending page"} {
		t.Run(tc, func(t *testing.T) {
			s := sessionHarness(t)
			readyRecent(s)
			ref := ConvRef{"p", 4}
			s.Show(Stage, ref)
			const ordinary = `{"ops":[["r",{"conversation":{"id":4},"before":55,"entries":[{"id":60,"conversationId":4,"kind":"pi.assistant"}]}]]}`
			switch tc {
			case "ordinary window":
				s.take("open").frame(t, []byte(ordinary))
			case "empty":
				recentWindow(t, s, ref, 9007199254740990, 0)
				if c := s.open(ref); !c.OlderDone || c.OlderPending || c.OlderError != "" {
					t.Fatalf("an empty transcript looked unresolved: %+v", c)
				}
			case "old open rejects filter", "history unimplemented":
				if tc == "old open rejects filter" {
					s.take("open").emit(streamEnd{refusal: Refusal{"bad_request", "The body does not fit the call."}})
				} else {
					x := recentWindow(t, s, ref, 9007199254740990, 60)
					x.frame(t, []byte(`{"ops":[["s",["entries"],[{"id":61,"conversationId":4,"kind":"pi.assistant"}]]]}`))
					recentRequest(s, 60, 6, "").reply([]byte(`{"refused":{"code":"unknown_call","message":"No history call"}}`))
				}
				x := s.take("open")
				if x.req.body().After != 0 {
					t.Fatal("fallback did not request the ordinary first window")
				}
				x.frame(t, []byte(ordinary))
				if c := s.open(ref); c.OlderError != "" || c.OlderPending || !slices.Contains(entryIDs(c), 60) {
					t.Fatalf("ordinary fallback did not recover: %+v", c)
				}
			case "revoked with pending page":
				x := recentWindow(t, s, ref, 9007199254740990, 60)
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
