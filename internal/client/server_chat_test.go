package client

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// Failure cases at the read/subscription seam: missing advertisement, refused
// direct discovery, malformed replies, open refusal or cut, stale replies after
// leaving/reconnecting, resumed gaps and loss of the explicit Older cursor.
func TestServerChatDiscovery(t *testing.T) {
	s := sessionHarness(t)
	s.ShowServerChat()
	s.none("serverChat", "open")
	s.take("").emit(handshakeResult{ready: true, compactOpen: true})
	if s.model.ServerChat.Phase != ServerChatUpdateRequired {
		t.Fatalf("old server not distinguished from a failed read: %+v", s.model.ServerChat)
	}
	s.none("serverChat", "open")
	s.Reconnect()
	chatHandshake(s)
	old := s.take("serverChat")
	s.Show(Stage, ConvRef{"p", 6})
	workspace := s.take("open")
	old.reply([]byte(chatSummary(187)))
	if !old.cancelled || workspace.cancelled || s.model.ServerChat.Ref != (ConvRef{}) {
		t.Fatal("late lookup took Stage back from the workspace")
	}
	s.none("open", "serverChat")
	s.ShowServerChat()
	old = s.take("serverChat")
	s.Reconnect()
	old.reply([]byte(chatSummary(187)))
	chatHandshake(s)
	s.none("open")
	s.take("serverChat").reply([]byte(chatSummary(235)))
	checkOpenJSON(t, s.take("open").req.encode(), ConvRef{"@tau", 235}, `,"initialEntryLimit":0`)
	s.Reconnect()
	s.take("").emit(handshakeResult{ready: true})
	if s.model.ServerChat.Phase != ServerChatUpdateRequired || s.model.ServerChatInputReady() {
		t.Fatalf("downgrade kept stale authority: %+v", s.model.ServerChat)
	}
	s.none("serverChat", "open")
}

func TestServerChatDoesNotNeedAnInboxFrame(t *testing.T) {
	s := sessionHarness(t)
	s.take("").emit(handshakeResult{ready: true, compactOpen: true, capabilities: Capabilities{ServerChat: true}})
	s.advance(time.Minute)
	if s.model.Link.State != Offline {
		t.Fatal("test requires an authenticated session with no usable stream")
	}
	// Discovery may bring up the first stream; it must not release other
	// scheduled reads while the authenticated link is still offline.
	s.ReadOptions("p")
	s.ShowServerChat()
	s.take("serverChat").reply([]byte(chatSummary(12)))
	x := s.take("open")
	checkOpenJSON(t, x.req.encode(), ConvRef{"@tau", 12}, `,"initialEntryLimit":0`)
	s.none("options")
	x.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":12},"entries":[]}]]}`))
	s.take("options")
}

func TestServerChatLookupFailures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply wireReply
		phase ServerChatPhase
	}{
		{"wrong scope", result([]byte(`{"project":"p","conversation":12,"modelStatus":"unset","state":"idle"}`)), ServerChatError},
		{"no ID", parseWireReply([]byte(chatSummary(0))), ServerChatError},
		{"unsafe ID", parseWireReply([]byte(chatSummary(9007199254740992))), ServerChatError},
		{"unknown status", result([]byte(`{"project":"@tau","conversation":12,"modelStatus":"busy","state":"idle"}`)), ServerChatError},
		{"ready needs model", result([]byte(`{"project":"@tau","conversation":12,"modelStatus":"ready","state":"idle"}`)), ServerChatError},
		{"unset has model", result([]byte(`{"project":"@tau","conversation":12,"modelStatus":"unset","model":"faux/a","state":"idle"}`)), ServerChatError},
		{"invalid model", result([]byte(`{"project":"@tau","conversation":12,"modelStatus":"ready","model":"a","state":"idle"}`)), ServerChatError},
		{"unknown run state", result([]byte(`{"project":"@tau","conversation":12,"modelStatus":"unset","state":"stopped"}`)), ServerChatError},
		{"forbidden", wireReply{kind: wireRefused, code: "unauthorized", message: "Send a valid device token."}, ServerChatError},
		{"missing call", wireReply{kind: wireRefused, code: "unknown_call"}, ServerChatUpdateRequired},
		{"no reply", wireReply{}, ServerChatError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sessionHarness(t)
			chatHandshake(s)
			s.ShowServerChat()
			s.take("serverChat").answer(func(request) wireReply { return tc.reply })
			if got := s.model.ServerChat; got.Phase != tc.phase || got.Ref != (ConvRef{}) || got.Message == "" || s.model.ServerChatInputReady() {
				t.Fatalf("failed lookup supplied authority or lost the error: %+v", got)
			}
			if tc.reply.code == "unauthorized" && s.model.Authorization.Code != tc.reply.code {
				t.Fatalf("lost device refusal: %+v", s.model.Authorization)
			}
			s.none("open")
			s.Show(Stage, ConvRef{})
			s.ShowServerChat()
			s.take("serverChat").reply([]byte(chatSummary(109)))
			checkOpenJSON(t, s.take("open").req.encode(), ConvRef{"@tau", 109}, `,"initialEntryLimit":0`)
		})
	}
}

func TestServerChatReentryAndHistory(t *testing.T) {
	s := sessionHarness(t)
	s.take("").emit(handshakeResult{ready: true, compactOpen: true, compactEntries: true, capabilities: Capabilities{ServerChat: true}})
	s.take("inbox").frame(t, []byte(`{"ops":[["r",{}]]}`))
	s.Show(Stage, ConvRef{"@tau", 235}) // even a correct guess is not discovery
	s.none("open", "serverChat")
	s.ShowServerChat()
	s.take("serverChat").reply([]byte(chatSummary(235)))
	ref := ConvRef{"@tau", 235}
	x := s.take("open")
	checkOpenJSON(t, x.req.encode(), ref, `,"initialEntryLimit":6,"entryView":"compact"`)
	// The server can advertise serverChat without supporting entryView.
	x.emit(streamEnd{refusal: Refusal{Code: "bad_request"}, compactRejected: true})
	x = s.take("open")
	checkOpenJSON(t, x.req.encode(), ref, `,"initialEntryLimit":0`)
	x.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":235},"before":21,"entries":[]}]]}`))
	page := s.take("history")
	if b := page.req.body(); b != (readBody{Project: "@tau", Conversation: 235, Max: 21, Order: "descending", Limit: 6}) {
		t.Fatalf("compact window not anchored in history: %+v", b)
	}
	page.reply([]byte(`{"result":{"items":[{"id":21,"conversationId":235,"kind":"pi.user","model":[{"content":"recent"}]}],"next":"older"}}`))
	s.Older(ref)
	page = s.take("history")
	if b := page.req.body(); b != (readBody{Project: "@tau", Conversation: 235, Max: 21, Order: "descending", Cursor: "older", Limit: 100}) {
		t.Fatalf("Older lost its anchor/cursor: %+v", b)
	}
	page.reply([]byte(`{"result":{"items":[{"id":15,"conversationId":235,"kind":"pi.user","model":[{"content":"first"}]}]}}`))
	if c := s.open(ref); !c.OlderDone || !slices.Equal(entryIDs(c), []EntryID{15, 21}) {
		t.Fatalf("Older failed to merge: %+v", c)
	}
	if _, got := s.model.FirstInput(ref); got {
		t.Fatal("the assistant acquired a project conversation label")
	}
	// Leaving neither cuts the inbox nor stops the run. Reenter by resolving
	// again, then resume from what is held, not from a guessed newest entry.
	s.Show(Stage, ConvRef{})
	if !x.cancelled || s.open(ref).StreamLive {
		t.Fatal("leaving retained a live assistant watch")
	}
	s.ShowServerChat()
	s.none("open")
	s.take("serverChat").reply([]byte(chatSummary(235)))
	x = s.take("open")
	checkOpenJSON(t, x.req.encode(), ref, `,"after":21`)
	x.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":235},"before":28,"entries":[{"id":34,"conversationId":235,"kind":"pi.assistant"}]}]]}`))
	gap := s.take("history")
	if b := gap.req.body(); b != (readBody{Project: "@tau", Conversation: 235, Min: 22, Max: 28, Order: "ascending", Limit: 100}) {
		t.Fatalf("resumed open did not repair its gap: %+v", b)
	}
	gap.reply([]byte(`{"result":{"items":[{"id":28,"conversationId":235,"kind":"pi.user"}]}}`))
	if c := s.open(ref); c.Gap.Pending || !slices.Equal(entryIDs(c), []EntryID{15, 21, 28, 34}) {
		t.Fatalf("gap was not merged: %+v", c)
	}
	s.none("serverChat", "conversations", "faults", "timeline", "history", "open")

	// Stream cuts retain a readable transcript; recovery renews the summary
	// even if the model assignment did not change (the registry may have).
	x.emit(streamEnd{reason: wireEndStopping})
	if s.open(ref).StreamLive || s.model.ConversationWriteReady(ref) {
		t.Fatal("cut chat still writable")
	}
	s.advance(time.Duration(retryMS(0)) * time.Millisecond)
	x = s.take("open")
	checkOpenJSON(t, x.req.encode(), ref, `,"after":34`)
	x.frame(t, []byte(`{"ops":[["r",{"conversation":{"id":235},"entries":[]}]]}`))
	s.take("serverChat").reply([]byte(chatSummary(235)))
	x.emit(streamEnd{refusal: Refusal{Code: "unknown_conversation", Message: "the address changed"}})
	s.take("serverChat").reply([]byte(chatSummary(310)))
	checkOpenJSON(t, s.take("open").req.encode(), ConvRef{"@tau", 310}, `,"initialEntryLimit":0`)
}

func chatHandshake(s *sessionTest) {
	s.Helper()
	s.take("").emit(handshakeResult{ready: true, compactOpen: true, probeOpen: true, capabilities: Capabilities{ServerChat: true}})
	s.take("inbox").frame(s.T, []byte(`{"ops":[["r",{}]]}`))
}

func chatSummary(id ConversationID) string {
	return fmt.Sprintf(`{"result":{"project":"@tau","conversation":%d,"modelStatus":"unset","state":"idle"}}`, id)
}
