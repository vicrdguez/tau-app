package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

var viewedEntryRef = ConvRef{"p", 4}

func entryFrame(before EntryID, slots ...string) []byte {
	return fmt.Appendf(nil, `{"ops":[["r",{"conversation":{"id":4},"before":%d,"entries":[%s],"docs":{}}]]}`, before, strings.Join(slots, ","))
}

func entryBody(id EntryID, origin ConversationID, kind, text string) []byte {
	return fmt.Appendf(nil, `{"result":{"items":[{"id":%d,"conversationId":%d,"kind":%q,"model":[{"content":[{"type":"text","text":%q}]}]}]}}`, id, origin, kind, text)
}

func takeEntryLoad(s *sessionTest, ref ConvRef, id EntryID) *exchange {
	s.Helper()
	x := s.take("history")
	var got map[string]any
	if err := json.Unmarshal(x.req.encode(), &got); err != nil {
		s.Fatal(err)
	}
	if len(got) != 4 || got["project"] != string(ref.Project) || got["conversation"] != float64(ref.ID) || got["minEntryId"] != float64(id) || got["maxEntryId"] != float64(id) {
		s.Fatalf("wanted one ordinary history read for %v entry %d, got %s", ref, id, x.req.encode())
	}
	return x
}

func openEntrySlots(t *testing.T, slot Slot, frame []byte) (*sessionTest, *exchange) {
	t.Helper()
	s := sessionHarness(t)
	readyCompact(s)
	s.Show(slot, viewedEntryRef)
	open := s.take("open")
	open.frame(t, frame)
	return s, open
}

func TestLoadEntryExpandsInheritedPositionImmutably(t *testing.T) {
	s, open := openEntrySlots(t, Stage, entryFrame(0,
		deferredSlot(50, 2), fullSlot(57, 4, "pi.user", "prompt"), fullSlot(58, 4, "pi.assistant", "fixture 58"), deferredSlot(59, 4)))
	s.none("history") // the newer tool must not compete with the readable answer
	first := s.open(viewedEntryRef)
	s.LoadEntry(viewedEntryRef, 0)
	s.LoadEntry(viewedEntryRef, 58)
	s.LoadEntry(viewedEntryRef, 400)
	s.LoadEntry(ConvRef{"other", 4}, 50)
	s.none("history")
	s.LoadEntry(viewedEntryRef, 50)
	x := takeEntryLoad(s, viewedEntryRef, 50)
	loading := s.open(viewedEntryRef)
	s.LoadEntry(viewedEntryRef, 50)
	s.none("history")
	x.reply(entryBody(50, 2, "pi.user", "inherited prompt"))
	open.frame(t, entryFrame(0, deferredSlot(50, 2), fullSlot(58, 4, "pi.assistant", "fixture 58"), deferredSlot(59, 4)))
	got := s.open(viewedEntryRef)
	if e := got.Entries[0]; e.Kind != Input || e.Conv != (ConvRef{"p", 2}) || e.Loading || e.LoadError != "" || e.StoredBytes != 0 || got.Blocks[0].Text != "inherited prompt" || len(got.Entries) != len(first.Entries) || len(got.Blocks) != len(first.Blocks)+1 {
		t.Fatalf("expansion changed the wrong position or was lost on fold: %+v", got)
	}
	if label, ok := s.model.FirstInput(viewedEntryRef); !ok || label != "inherited prompt" {
		t.Fatalf("expansion did not unblock the first prompt label: %q, %t", label, ok)
	}
	if first.Entries[0].Loading || first.Entries[0].Kind != Deferred || first.Entries[0].StoredBytes != 1400030 || !loading.Entries[0].Loading || loading.Entries[0].Kind != Deferred || len(loading.Blocks) != 2 {
		t.Fatal("published snapshots were mutated")
	}
	s.LoadEntry(viewedEntryRef, 50)
	s.none("history")
}

func TestLoadEntryRejectsInexactRepliesAndRetries(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{"missing", `{"result":{"items":[]}}`},
		{"wrong id", string(entryBody(11, 2, "pi.assistant", "wrong"))},
		{"wrong origin", string(entryBody(10, 4, "pi.assistant", "wrong"))},
		{"extra row", `{"result":{"items":[{"id":10,"conversationId":2,"kind":"pi.reset"},null]}}`},
		{"still deferred", string(compactPage("", deferredSlot(10, 2)))},
		{"invalid kind", `{"result":{"items":[{"id":10,"conversationId":2,"kind":5}]}}`},
		{"invalid model", `{"result":{"items":[{"id":10,"conversationId":2,"kind":"pi.assistant","model":42}]}}`},
		{"cursor", `{"result":{"items":[{"id":10,"conversationId":2,"kind":"pi.reset"}],"next":"more"}}`},
		{"invalid page", `{"result":{"items":{}}}`},
		{"unknown call", `{"refused":{"code":"unknown_call","calls":["open"]}}`},
		{"transport failure", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := openEntrySlots(t, Peek, entryFrame(0, deferredSlot(10, 2)))
			s.LoadEntry(viewedEntryRef, 10)
			x := takeEntryLoad(s, viewedEntryRef, 10)
			if tc.raw != "" {
				x.reply([]byte(tc.raw))
			} else {
				x.answer(func(request) wireReply { return wireReply{err: errors.New("connection cut")} })
			}
			failed := s.open(viewedEntryRef)
			if e := failed.Entries[0]; e.Kind != Deferred || e.Conv.ID != 2 || e.StoredBytes != 1400030 || e.Loading || e.LoadError == "" || len(failed.Blocks) != 0 || failed.OlderError != "" {
				t.Fatalf("expansion failure did not leave a retryable slot: %+v", failed)
			}
			s.none("history", "open")
			s.LoadEntry(viewedEntryRef, 10)
			x = takeEntryLoad(s, viewedEntryRef, 10)
			if e := s.open(viewedEntryRef).Entries[0]; !e.Loading || e.LoadError != "" {
				t.Fatalf("retry did not clear the error: %+v", e)
			}
			x.reply(entryBody(10, 2, "extension.note", "")) // ordinary extension kinds are valid
			if e := s.open(viewedEntryRef).Entries[0]; e.Kind != Record || e.RecordKind != "extension.note" || e.Loading || e.LoadError != "" || failed.Entries[0].LoadError == "" {
				t.Fatalf("retry did not merge exact response: %+v", e)
			}
		})
	}
}

func TestLoadEntryCancelsObsoleteAttempts(t *testing.T) {
	for _, reason := range []string{"switch", "reconnect", "stream cut", "close", "wire upgrade", "older upgrade"} {
		t.Run(reason, func(t *testing.T) {
			before := EntryID(0)
			slots := []string{fullSlot(25, 4, "pi.user", "prompt"), fullSlot(30, 4, "pi.assistant", "answer")}
			if reason == "older upgrade" {
				before = 20
			} else {
				slots = append([]string{deferredSlot(20, 4)}, slots...)
			}
			s, open := openEntrySlots(t, Stage, entryFrame(before, slots...))
			if reason == "older upgrade" {
				s.Older(viewedEntryRef)
				s.take("history").reply(compactPage("older-cursor", deferredSlot(20, 4)))
			}
			s.LoadEntry(viewedEntryRef, 20)
			stale := takeEntryLoad(s, viewedEntryRef, 20)
			switch reason {
			case "switch":
				s.Show(Stage, ConvRef{"p", 5})
				s.take("open")
			case "reconnect":
				s.Reconnect()
				readyCompact(s)
				s.take("open").frame(t, entryFrame(0, deferredSlot(20, 4), fullSlot(30, 4, "pi.assistant", "answer")))
			case "stream cut":
				open.emit(streamEnd{})
			case "close":
				s.Close()
			case "wire upgrade":
				open.frame(t, entryFrame(0, fullSlot(20, 4, "pi.tool-result", "from stream")))
			case "older upgrade":
				s.Older(viewedEntryRef)
				s.take("history").answer(func(r request) wireReply {
					if !r.compact {
						return parseWireReply(entryBody(20, 4, "pi.tool-result", "from history"))
					}
					reply := parseWireReply([]byte(compactRefusal))
					reply.status = 400
					return reply
				})
			}
			if e := s.open(viewedEntryRef).Entries[0]; !stale.cancelled || e.Loading || e.LoadError != "" {
				t.Fatalf("obsolete work not cancelled: cancelled=%t, entry=%+v", stale.cancelled, e)
			}
			// A late completion must not publish, including over a new attempt for the same key.
			var current *exchange
			if reason == "reconnect" {
				s.LoadEntry(viewedEntryRef, 20)
				current = takeEntryLoad(s, viewedEntryRef, 20)
			}
			commits := s.commits
			stale.reply(entryBody(20, 4, "pi.assistant", "stale text"))
			if s.commits != commits {
				t.Fatal("obsolete completion reached the store")
			}
			if current != nil {
				current.reply(entryBody(20, 4, "pi.tool-result", "from retry"))
				if got := s.open(viewedEntryRef).Blocks[0].Text; got != "from retry" {
					t.Fatalf("fresh attempt did not win: %q", got)
				}
			}
			s.none("history")
		})
	}
}

func TestLoadEntryKeepsExplicitRequestForSharedReader(t *testing.T) {
	s, _ := openEntrySlots(t, Peek, entryFrame(0, deferredSlot(20, 4)))
	s.Show(Stage, viewedEntryRef)
	s.take("open")
	s.LoadEntry(viewedEntryRef, 20)
	x := takeEntryLoad(s, viewedEntryRef, 20)
	s.Show(Peek, ConvRef{})
	if x.cancelled || !s.open(viewedEntryRef).Entries[0].Loading {
		t.Fatal("releasing one of two readers dropped explicit load")
	}
	s.Show(Stage, ConvRef{})
	if !x.cancelled || s.open(viewedEntryRef).Entries[0].Loading {
		t.Fatal("last reader did not release explicit load")
	}
	s.LoadEntry(viewedEntryRef, 20)
	s.none("history")
}

func TestLoadEntryCancelsWhenEventSnapshotUpgradesOpenAlias(t *testing.T) {
	s := sessionHarness(t)
	s.take("").emit(handshakeResult{ready: true, projectActivity: true, compactOpen: true, compactEntries: true})
	a := s.take("projectActivity")
	s.take("projects").reply(directoryReply("p"))
	a.frame(t, activitySnapshot("epoch", map[string]string{"p": "one"}))
	s.Show(Peek, viewedEntryRef)
	s.take("open").frame(t, entryFrame(0, deferredSlot(10, 4)))
	s.LoadEntry(viewedEntryRef, 10)
	x := takeEntryLoad(s, viewedEntryRef, 10)
	release := s.WatchEvents("p")
	defer release()
	s.take("timeline").frame(t, activityEventFrame(4, 0, 10))
	if e := s.open(viewedEntryRef).Entries[0]; e.Kind != Record || e.Loading || !x.cancelled || !s.model.ConversationWriteReady(viewedEntryRef) {
		t.Fatalf("event snapshot did not supersede the load without disturbing the live reader: %+v, cancelled=%t", e, x.cancelled)
	}
	commits := s.commits
	x.reply(entryBody(10, 4, "pi.assistant", "late reply"))
	if s.commits != commits {
		t.Fatal("superseded alias load reached the store")
	}
}

func TestLoadEntryDoesNotConsumePendingGap(t *testing.T) {
	s, open := openEntrySlots(t, Peek, entryFrame(0, deferredSlot(10, 4)))
	s.LoadEntry(viewedEntryRef, 10)
	x := takeEntryLoad(s, viewedEntryRef, 10)
	open.frame(t, entryFrame(20, fullSlot(21, 4, "pi.assistant", "after gap")))
	gap := s.take("history")
	if b := gap.req.body(); b.Min != 11 || b.Max != 20 || b.EntryView != "compact" {
		t.Fatalf("wanted independent compact gap repair, got %+v", b)
	}
	x.reply(entryBody(10, 4, "pi.user", "expanded before gap"))
	if c := s.open(viewedEntryRef); !c.Gap.Pending || c.Entries[0].Kind != Input || gap.cancelled {
		t.Fatalf("targeted read interfered with gap repair: %+v", c)
	}
	gap.reply(compactPage("", deferredSlot(20, 4)))
	if c := s.open(viewedEntryRef); c.Gap.Pending || len(c.Entries) != 3 || c.Entries[0].Kind != Input || c.Entries[1].Kind != Deferred {
		t.Fatalf("gap did not merge independently of the expansion: %+v", c)
	}
	s.none("history")
}

func TestLoadEntryPrioritizesExplicitAndDoesNotChain(t *testing.T) {
	s, open := openEntrySlots(t, Stage, entryFrame(0,
		fullSlot(8, 4, "pi.assistant", "previous reply"), fullSlot(10, 4, "pi.user", "latest prompt"), deferredSlot(15, 4), deferredSlot(20, 4)))
	auto := takeEntryLoad(s, viewedEntryRef, 20)
	s.LoadEntry(viewedEntryRef, 15)
	explicit := takeEntryLoad(s, viewedEntryRef, 15)
	if !auto.cancelled || s.open(viewedEntryRef).Entries[3].Loading {
		t.Fatal("automatic load competed with a different explicit request")
	}
	explicit.reply(entryBody(15, 4, "pi.tool-result", "wanted tool"))
	open.frame(t, entryFrame(0, deferredSlot(20, 4), deferredSlot(22, 4)))
	s.none("history")
	open.frame(t, entryFrame(0, fullSlot(25, 4, "pi.user", "next prompt"), deferredSlot(30, 4), deferredSlot(35, 4)))
	auto = takeEntryLoad(s, viewedEntryRef, 35)
	s.LoadEntry(viewedEntryRef, 35) // promote the in-flight attempt instead of restarting it
	if auto.cancelled {
		t.Fatal("explicit request restarted the same load")
	}
	s.none("history")
	auto.reply(entryBody(35, 4, "pi.tool-result", "not an answer"))
	open.frame(t, entryFrame(0, deferredSlot(30, 4), deferredSlot(35, 4)))
	s.none("history")
}

func TestLoadEntryStopsAutomaticallyWhenReplyBecomesReadable(t *testing.T) {
	s, open := openEntrySlots(t, Stage, entryFrame(0, fullSlot(10, 4, "pi.user", "prompt"), deferredSlot(15, 4), deferredSlot(20, 4)))
	x := takeEntryLoad(s, viewedEntryRef, 20)
	open.frame(t, entryFrame(0, fullSlot(15, 4, "pi.assistant", "answer now inline"), deferredSlot(20, 4)))
	if !x.cancelled || s.open(viewedEntryRef).Entries[2].Loading {
		t.Fatal("inline answer did not make the speculative load obsolete")
	}
	s.none("history")
}

func TestLoadEntryDoesNotFetchDeferredPromptAtRunStart(t *testing.T) {
	s, open := openEntrySlots(t, Stage, entryFrame(0, fullSlot(10, 4, "pi.assistant", "previous answer")))
	open.frame(t, []byte(`{"ops":[["p",["entries"],1,0,[{"type":"deferred","id":12,"conversationId":4,"storedBytes":72111}]],["s",["docs","pi.live"],{"run":{"taskId":7,"inputs":[3],"turns":0,"first":12}}]]}`))
	s.none("history")
	open.frame(t, fmt.Appendf(nil, `{"ops":[["p",["entries"],2,0,[%s]],["d",["docs","pi.live","run"]]]}`, fullSlot(14, 4, "pi.assistant", "inline answer")))
	s.none("history")
	c := s.open(viewedEntryRef)
	if c.Entries[1].Kind != Deferred || c.Entries[1].Loading || c.Blocks[len(c.Blocks)-1].Text != "inline answer" {
		t.Fatalf("wanted deferred prompt and readable answer: entries=%+v, blocks=%+v", c.Entries, c.Blocks)
	}
}

func TestLoadEntryColdStageDuringFirstTurn(t *testing.T) {
	const firstTurn = `"taskId":7,"inputs":[3,4],"turns":0,"first":12`
	frame := func(run string, before EntryID, entries ...string) []byte {
		return fmt.Appendf(nil, `{"ops":[["r",{"conversation":{"id":4},"before":%d,"entries":[%s],"docs":{"pi.live":{"run":{%s}}}}]]}`, before, strings.Join(entries, ","), run)
	}
	t.Run("multiple prompts placed", func(t *testing.T) {
		s, _ := openEntrySlots(t, Stage, frame(firstTurn, 0, deferredSlot(12, 4), deferredSlot(14, 4)))
		s.none("history")
		s.LoadEntry(viewedEntryRef, 14)
		x := takeEntryLoad(s, viewedEntryRef, 14)
		x.reply(entryBody(14, 4, "pi.user", "chosen prompt"))
		if got := s.open(viewedEntryRef).Entries[1].Kind; got != Input {
			t.Fatalf("explicit load during startup produced %v, want Input", got)
		}
	})
	t.Run("automatic recent continuation", func(t *testing.T) {
		s, _ := openEntrySlots(t, Stage, frame(firstTurn, 14, fullSlot(16, 4, "pi.system", "")))
		recent := s.take("history")
		if b := recent.req.body(); b.EntryView != "compact" || b.Max != 14 {
			t.Fatalf("wrong recent continuation: %+v", b)
		}
		recent.reply(compactPage("", deferredSlot(14, 4), deferredSlot(12, 4)))
		s.none("history")
	})
	for name, run := range map[string]string{
		"answer held for afterRun": `"taskId":7,"inputs":[],"turns":0,"first":12,"afterRun":{"tasks":[8]}`,
		"answer held at yield":     firstTurn + `,"yield":{"answer":16,"tasks":[8]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := openEntrySlots(t, Stage, frame(run, 0, fullSlot(12, 4, "pi.user", "prompt"), deferredSlot(16, 4)))
			x := takeEntryLoad(s, viewedEntryRef, 16)
			x.reply(entryBody(16, 4, "pi.assistant", "committed answer"))
			if got := s.open(viewedEntryRef).Blocks[1].Text; got != "committed answer" {
				t.Fatalf("cold Stage did not load the held answer: %q", got)
			}
		})
	}
}

func TestLoadEntryPromotesJustStreamedReplyDespitePriorAnswer(t *testing.T) {
	s, open := openEntrySlots(t, Stage, []byte(compactFrame(0, deferredSlot(8, 4), fullSlot(10, 4, "pi.assistant", "previous answer"))))
	s.LoadEntry(viewedEntryRef, 8)
	explicit := takeEntryLoad(s, viewedEntryRef, 8)
	open.frame(t, []byte(`{"ops":[["a",["docs","pi.live","generation","message","content",0,"text"]," prefix"]]}`))
	s.none("history")
	// The same commit can place a queued prompt and start its next run.
	open.frame(t, fmt.Appendf(nil, `{"ops":[["p",["entries"],2,0,[%s,%s]],["s",["docs","pi.live"],{"run":{"taskId":8,"inputs":[4],"turns":0,"first":14}}]]}`, deferredSlot(12, 4), deferredSlot(14, 4)))
	x := takeEntryLoad(s, viewedEntryRef, 12)
	s.none("history")
	if got := s.open(viewedEntryRef); got.Live.Writing || !got.Entries[2].Loading || got.Entries[3].Loading || explicit.cancelled || !got.Entries[0].Loading {
		t.Fatalf("streamed answer was not prioritized at commit: %+v", got)
	}
	x.reply(entryBody(12, 4, "pi.assistant", "live prefix and ending"))
	if got := s.open(viewedEntryRef).Blocks[1].Text; got != "live prefix and ending" {
		t.Fatalf("did not publish committed answer: %q", got)
	}
	s.Reconnect()
	readyCompact(s)
	s.take("open").frame(t, entryFrame(0, deferredSlot(8, 4), deferredSlot(12, 4), deferredSlot(15, 4)))
	s.none("history")
}

func TestLoadEntryCanFindCurrentReplyInAutomaticRecentContinuation(t *testing.T) {
	s, open := openEntrySlots(t, Stage, entryFrame(15,
		fullSlot(17, 4, "pi.system", ""), fullSlot(18, 4, "extension.note", ""), fullSlot(19, 4, "pi.system", ""),
		fullSlot(20, 4, "extension.note", ""), fullSlot(22, 4, "pi.system", ""), fullSlot(23, 4, "extension.note", "")))
	recent := s.take("history")
	if b := recent.req.body(); b.EntryView != "compact" || b.Max != 15 || b.Limit != 6 {
		t.Fatalf("did not receive bounded recent continuation: %+v", b)
	}
	recent.reply(compactPage("next", deferredSlot(15, 4), deferredSlot(14, 4), fullSlot(12, 4, "pi.user", "current prompt")))
	x := takeEntryLoad(s, viewedEntryRef, 15)
	x.reply([]byte(`{"result":{"items":[]}}`))
	open.frame(t, entryFrame(15, fullSlot(23, 4, "extension.note", "")))
	s.none("history")
	s.Older(viewedEntryRef)
	s.take("history").reply(compactPage("", deferredSlot(2, 4)))
	s.none("history")
}

func TestLoadEntryDoesNotSpeculateFromBacklogOrLegacy(t *testing.T) {
	t.Run("past newer prompt", func(t *testing.T) {
		s, open := openEntrySlots(t, Stage, entryFrame(15, fullSlot(17, 4, "pi.user", "newer prompt")))
		s.none("history") // the prompt in the inline frame stops the automatic walk
		s.Older(viewedEntryRef)
		s.take("history").reply(compactPage("", deferredSlot(15, 4), fullSlot(12, 4, "pi.user", "old prompt")))
		open.frame(t, entryFrame(15, fullSlot(17, 4, "pi.user", "newer prompt")))
		s.none("history")
	})
	t.Run("gap", func(t *testing.T) {
		s, open := openEntrySlots(t, Stage, entryFrame(0, fullSlot(10, 4, "pi.user", "prompt")))
		open.frame(t, entryFrame(15, fullSlot(20, 4, "pi.system", "")))
		x := s.take("history")
		if b := x.req.body(); b.EntryView != "compact" || b.Min != 11 || b.Max != 15 {
			t.Fatalf("wrong gap request: %+v", b)
		}
		x.reply(compactPage("", deferredSlot(15, 4)))
		s.none("history")
	})
	t.Run("peek", func(t *testing.T) {
		s, _ := openEntrySlots(t, Peek, entryFrame(0, fullSlot(6, 4, "pi.user", "prompt"), deferredSlot(7, 4)))
		s.none("history")
	})
	t.Run("legacy", func(t *testing.T) {
		s := sessionHarness(t)
		s.ready()
		s.Show(Stage, viewedEntryRef)
		s.take("open").frame(t, []byte(`{"ops":[["r",{"conversation":{"id":4},"entries":[{"id":8,"conversationId":4,"kind":"pi.assistant","model":[{"content":[{"type":"text","text":"legacy"}]}]}]}]]}`))
		s.LoadEntry(viewedEntryRef, 8)
		s.none("history")
		if got := s.open(viewedEntryRef).Blocks[0].Text; got != "legacy" {
			t.Fatalf("legacy reader lost text: %q", got)
		}
	})
}

func TestLoadEntryKeepsAuthorizationFences(t *testing.T) {
	for _, mode := range []string{"refused expansion", "refused sibling read", "revocation"} {
		t.Run(mode, func(t *testing.T) {
			s := sessionHarness(t)
			s.take("").emit(handshakeResult{ready: true, compactOpen: true, compactEntries: true})
			inbox := s.take("inbox")
			inbox.frame(t, []byte(`{"ops":[["r",{}]]}`))
			s.Show(Peek, viewedEntryRef)
			s.take("open").frame(t, entryFrame(0, deferredSlot(10, 4), deferredSlot(20, 4)))
			s.LoadEntry(viewedEntryRef, 10)
			x := takeEntryLoad(s, viewedEntryRef, 10)
			s.LoadEntry(viewedEntryRef, 20)
			other := takeEntryLoad(s, viewedEntryRef, 20)
			switch mode {
			case "refused expansion":
				x.reply([]byte(`{"refused":{"code":"unauthorized","message":"authorization refused"}}`))
				if e := s.open(viewedEntryRef).Entries[0]; e.Loading || e.LoadError == "" {
					t.Fatalf("refused load did not show failure: %+v", e)
				}
			case "refused sibling read":
				s.take("projects").reply([]byte(`{"refused":{"code":"unauthorized","message":"authorization refused"}}`))
			case "revocation":
				inbox.emit(streamEnd{reason: wireEndRevoked})
			}
			if !other.cancelled || s.open(viewedEntryRef).Entries[1].Loading {
				t.Fatal("fence did not cancel outstanding loads")
			}
			other.reply(entryBody(20, 4, "pi.assistant", "late success"))
			s.LoadEntry(viewedEntryRef, 20)
			s.none("history")
			if s.model.WriteReady() || s.model.Authorization.Code == "" && s.model.Link.State != Revoked || s.open(viewedEntryRef).Entries[1].Kind != Deferred {
				t.Fatalf("late success bypassed fence: auth=%+v link=%+v", s.model.Authorization, s.model.Link)
			}
		})
	}
}
