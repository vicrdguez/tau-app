package client

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

const emptyListReply = `{"result":{"items":[]}}`

func activityReady(s *sessionTest) *exchange {
	s.Helper()
	// Deliberately no open+history advertisement: the features are independent.
	s.take("").emit(handshakeResult{ready: true, projectActivity: true})
	x := s.take("projectActivity")
	if string(x.req.encode()) != "{}" {
		s.Fatal("activity took project or conversation arguments")
	}
	return x
}

func directoryReply(ids ...string) []byte {
	rows := make([]string, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, fmt.Sprintf(`{"project":%q}`, id))
	}
	return []byte(`{"result":{"items":[` + strings.Join(rows, ",") + `]}}`)
}

func activitySnapshot(epoch string, stamps map[string]string) []byte {
	body, _ := json.Marshal(stamps)
	return []byte(fmt.Sprintf(`{"ops":[["r",{"epoch":%q,"stamps":%s}]]}`, epoch, body))
}

func finishStatus(s *sessionTest) (projects []string) {
	s.Helper()
	for {
		i := slices.IndexFunc(s.requests, func(x *exchange) bool { return x.req.name() == "conversations" || x.req.name() == "faults" })
		if i < 0 {
			return projects
		}
		x := s.requests[i]
		if x.req.name() == "conversations" {
			projects = append(projects, string(x.req.body().Project))
		}
		s.requests = slices.Delete(s.requests, i, i+1)
		x.reply([]byte(emptyListReply))
	}
}

func TestActivityReuseAndPostOpEquality(t *testing.T) {
	s := sessionHarness(t)
	a := activityReady(s)
	s.take("inbox").frame(t, []byte(`{"ops":[["r",{}]]}`))
	s.take("projects").reply(directoryReply("p", "constructor", "prototype"))
	s.none("conversations", "faults", "timeline")
	if s.model.ProjectsCurrent() {
		t.Fatal("directory was certified before activity")
	}
	stamps := map[string]string{"p": "z", "constructor": "2", "prototype": "3"}
	a.frame(t, activitySnapshot("epoch", stamps))
	if got := finishStatus(s); len(got) != 3 || !s.model.ProjectsCurrent() || !s.model.ConversationsCurrent("p") || !s.model.FaultsCurrent("p") {
		t.Fatalf("incomplete initial pass: %v, %+v", got, s.model.Projects)
	}
	// The transient value in a batch is not a change. Legal reserved names
	// travel in the map replacement, not in the operation path.
	a.frame(t, []byte(`{"ops":[["s",["stamps","p"],"1"],["s",["stamps"],{"p":"z","constructor":"1","prototype":"3"}]]}`))
	if !s.model.ConversationsCurrent("p") || s.model.FaultsCurrent("constructor") || !s.model.FaultsCurrent("prototype") {
		t.Fatal("did not compare the materialized stamps for equality")
	}
	if got := finishStatus(s); !slices.Equal(got, []string{"constructor"}) {
		t.Fatalf("refresh changed the wrong project: %v", got)
	}
	stamps["constructor"] = "1"
	held := s.model
	s.Reconnect()
	if s.model.ProjectsCurrent() || s.model.ConversationsCurrent("p") || !held.ConversationsCurrent("p") {
		t.Fatal("cut kept freshness, or altered a published snapshot")
	}
	b := activityReady(s)
	a.frame(t, activitySnapshot("late", stamps))
	s.take("projects").reply(directoryReply("p", "constructor", "prototype"))
	b.frame(t, activitySnapshot("epoch", stamps))
	s.advance(30 * time.Second)
	s.none("conversations", "faults", "timeline")
	if !s.model.ConversationsCurrent("p") || !s.model.FaultsCurrent("p") {
		t.Fatal("complete matching results were not reused")
	}
	b.frame(t, activitySnapshot("restarted", stamps))
	if s.model.FaultsCurrent("p") || len(finishStatus(s)) != 3 {
		t.Fatal("new epoch did not trigger a complete pass")
	}
}

func TestActivityBoundedFairPagingAndForce(t *testing.T) {
	s := sessionHarness(t)
	a := activityReady(s)
	var ids []string
	stamps := map[string]string{}
	for i := range 32 {
		id := fmt.Sprintf("p%02d", i)
		ids = append(ids, id)
		stamps[id] = "original"
	}
	s.take("projects").reply(directoryReply(ids...))
	a.frame(t, activitySnapshot("epoch", stamps))
	inFlight := func() int {
		s.Helper()
		seen := map[ProjectID]bool{}
		for _, x := range s.attempts {
			if n := x.name(); n == "conversations" || n == "faults" {
				if id := x.body().Project; seen[id] {
					t.Fatalf("overlapping refresh for %s", id)
				} else {
					seen[id] = true
				}
			}
		}
		return len(seen)
	}
	if n := inFlight(); n != 8 {
		t.Fatalf("expected exactly eight active projects out of 32, got %d", n)
	}
	x := s.take("conversations")
	pid := x.req.body().Project
	s.Show(Stage, ConvRef{pid, 4})
	s.take("open") // no slot needed from the bounded pass
	x.answer(func(page request) wireReply {
		if page.cursor == "" {
			for _, mark := range []string{"second", "third", "final"} {
				a.frame(t, []byte(fmt.Sprintf(`{"ops":[["s",["stamps",%q],%q]]}`, pid, mark)))
				if s.model.ConversationsCurrent(pid) || inFlight() > 8 {
					t.Fatal("paging churn published a current or overlapping result")
				}
			}
			return result(json.RawMessage(`{"items":[{"conversation":1}],"next":"second page"}`))
		}
		if page.cursor != "second page" {
			t.Fatal(page.cursor)
		}
		return result(json.RawMessage(`{"items":[{"conversation":2}]}`))
	})
	if s.model.ConversationsCurrent(pid) || len(s.model.Conversations) != 2 {
		t.Fatal("a stale result was certified, or paging dropped a page")
	}
	order := finishStatus(s)
	if len(order) != 32 || order[len(order)-1] != string(pid) {
		t.Fatalf("the follow-up was not coalesced behind waiting projects: %v", order)
	}
	for _, id := range ids {
		if !s.model.FaultsCurrent(ProjectID(id)) || !s.model.ConversationsCurrent(ProjectID(id)) {
			t.Fatalf("the pass did not finish for %s", id)
		}
	}
	s.RefreshConversations(pid)
	old := s.take("conversations")
	s.RefreshConversations(pid)
	fresh := s.take("conversations")
	old.reply([]byte(`{"result":{"items":[{"conversation":88}]}}`))
	if !old.cancelled || s.model.ConversationsCurrent(pid) || len(s.model.Conversations) != 0 {
		t.Fatal("a pre-recovery attempt escaped invalidation")
	}
	s.jump(time.Millisecond)
	fresh.reply([]byte(`{"result":{"items":[{"conversation":91}]}}`))
	if !s.model.ConversationsCurrent(pid) || s.model.Conversations[0].Ref.ID != 91 || s.model.Projects[s.model.projectIndex(pid)].ConversationsAt.Millis != s.now.UnixMilli() {
		t.Fatal("force on an unchanged stamp did not publish a new authoritative receipt")
	}
	s.none("conversations", "faults")
}

func TestActivityHotProjectContinuesToReadFaults(t *testing.T) {
	s := sessionHarness(t)
	a := activityReady(s)
	s.take("projects").reply(directoryReply("p"))
	a.frame(t, activitySnapshot("epoch", map[string]string{"p": "initial"}))
	convReads, faultReads := 0, 0
	for n := range 8 {
		if len(s.requests) == 0 {
			t.Fatal("hot project stopped refreshing")
		}
		var x *exchange
		for _, probe := range s.requests {
			if probe.req.name() == "conversations" || probe.req.name() == "faults" {
				x = s.take(probe.req.name())
				break
			}
		}
		if x == nil {
			t.Fatal("missing refresh for hot project")
		}
		a.frame(t, []byte(fmt.Sprintf(`{"ops":[["s",["stamps","p"],"%d"]]}`, n)))
		s.jump(time.Millisecond)
		x.reply([]byte(emptyListReply))
		if x.req.name() == "conversations" {
			convReads++
			if s.model.Projects[0].ConversationsAt.Millis != s.now.UnixMilli() || s.model.ConversationsCurrent("p") {
				t.Fatal("stale conversation receipt was lost or certified")
			}
		} else {
			faultReads++
			if s.model.Projects[0].FaultsAt.Millis != s.now.UnixMilli() || s.model.FaultsCurrent("p") {
				t.Fatal("stale fault receipt was lost or certified")
			}
		}
	}
	if convReads != 4 || faultReads != 4 {
		t.Fatalf("starved conversations or faults: %d/%d", convReads, faultReads)
	}
	finishStatus(s)
	s.none("timeline", "projectActivity")
	if !s.model.ConversationsCurrent("p") || !s.model.FaultsCurrent("p") {
		t.Fatal("final stamp never became current")
	}
}

func TestActivitySilenceFailureMembershipAndRevocation(t *testing.T) {
	s := sessionHarness(t)
	a := activityReady(s)
	i := s.take("inbox")
	i.frame(t, []byte(`{"ops":[["r",{}]]}`))
	s.take("projects").reply(directoryReply("p"))
	a.frame(t, activitySnapshot("epoch", map[string]string{"p": "one"}))
	finishStatus(s)
	s.jump(30 * time.Second)
	i.emit(streamHeartbeat{})
	s.advance(15 * time.Second)
	if !a.cancelled || !s.model.InboxLive() || s.model.ProjectsCurrent() || s.model.ConversationsCurrent("p") {
		t.Fatal("activity silence did not stale only activity-derived data")
	}
	s.advance(time.Second)
	b := s.take("projectActivity")
	b.frame(t, activitySnapshot("epoch", map[string]string{"p": "two", "q": "one"}))
	d := s.take("projects")
	x := s.take("conversations")
	x.answer(func(page request) wireReply {
		if page.cursor == "" {
			return result(json.RawMessage(`{"items":[{"conversation":10}],"next":"next"}`))
		}
		return wireReply{err: io.ErrUnexpectedEOF}
	})
	d.reply(directoryReply("p")) // directory read behind the binding notification
	if s.model.ProjectsCurrent() || s.model.ConversationsCurrent("p") || len(s.model.Conversations) != 0 {
		t.Fatal("mismatched membership or a partial list was published as current")
	}
	b.frame(t, []byte(`{"ops":[["d",["stamps","p"]]]}`))
	s.take("projects").reply(directoryReply("q"))
	if got := finishStatus(s); !slices.Equal(got, []string{"q"}) || !s.model.ProjectsCurrent() || s.model.ConversationsCurrent("p") {
		t.Fatalf("activity, not projects, owned membership: %v", got)
	}
	b.frame(t, []byte(`{"ops":[["s",["stamps","q"],"next"]]}`))
	hot := s.take("conversations")
	b.emit(streamEnd{reason: wireEndFailed})
	s.advance(time.Second)
	c := s.take("projectActivity")
	c.frame(t, activitySnapshot("epoch", map[string]string{"q": "next"}))
	// The retry can service faults first; both lists still need this stamp.
	if slices.ContainsFunc(s.requests, func(x *exchange) bool { return x.req.name() == "faults" }) {
		s.take("faults").reply([]byte(emptyListReply))
	}
	need := s.take("conversations")
	if s.model.ConversationsCurrent("q") || !hot.cancelled {
		t.Fatal("recovery reused an incomplete result")
	}
	c.emit(streamEnd{reason: wireEndRevoked})
	need.reply([]byte(emptyListReply))
	b.frame(t, activitySnapshot("other", map[string]string{"q": "late"}))
	s.advance(time.Minute)
	s.none("projectActivity", "inbox", "conversations", "faults", "timeline")
	if s.model.Link.State != Revoked || s.model.ConversationsCurrent("q") {
		t.Fatal("late results after revocation changed authority or freshness")
	}
}

func TestActivityDirectoryAheadAndReadFailuresRetry(t *testing.T) {
	s := sessionHarness(t)
	a := activityReady(s)
	a.frame(t, activitySnapshot("epoch", map[string]string{"p": "one"}))
	s.take("projects").reply(directoryReply("p", "q"))
	if s.model.ProjectsCurrent() || len(s.model.Projects) != 2 || !slices.Equal(finishStatus(s), []string{"p"}) {
		t.Fatal("an authoritative directory reply ahead of the watch was lost or treated as fully observed")
	}
	a.frame(t, []byte(`{"ops":[["s",["stamps","q"],"one"]]}`))
	q := s.take("conversations")
	q.emit(readResult{message: "cut while paging"})
	s.take("faults").reply([]byte(emptyListReply))
	if s.model.ConversationsCurrent("q") || !s.model.FaultsCurrent("q") {
		t.Fatal("failed conversations either looked current or blocked the other list")
	}
	s.advance(time.Second)
	s.take("conversations").reply([]byte(emptyListReply))
	if !s.model.ConversationsCurrent("q") {
		t.Fatal("failed list did not retry without another stamp")
	}
	a.frame(t, []byte(`{"ops":[["d",["stamps","q"]]]}`))
	s.take("projects").emit(readResult{message: "temporary refusal"})
	if s.model.ProjectsCurrent() || len(s.model.Projects) != 2 {
		t.Fatal("failed directory lost its held rows or looked current")
	}
	s.advance(time.Second)
	s.take("projects").reply(directoryReply("p"))
	if !s.model.ProjectsCurrent() || len(s.model.Projects) != 1 || s.model.FaultsCurrent("q") {
		t.Fatal("directory retry did not reconcile membership")
	}
}

func TestActivityReadbackRetainsAuthorizationFence(t *testing.T) {
	s := sessionHarness(t)
	a := activityReady(s)
	i := s.take("inbox")
	i.frame(t, []byte(`{"ops":[["r",{}]]}`))
	s.take("projects").reply(directoryReply("p"))
	a.frame(t, activitySnapshot("epoch", map[string]string{"p": "first"}))
	c := s.take("conversations")
	s.ReadOptions("p")
	s.take("options").reply([]byte(`{"refused":{"code":"unauthorized","message":"denied"}}`))
	c.reply([]byte(emptyListReply))
	if s.model.WriteReady() || s.model.ConversationsCurrent("p") || !s.model.Projects[0].ConversationsAt.Present {
		t.Fatal("a list readback either lost its receipt, or lifted the authorization fence")
	}
	s.RefreshCatalogue()
	s.take("projects").reply(directoryReply("p"))
	s.take("faults").reply([]byte(emptyListReply))
	if !s.model.WriteReady() || !s.model.ConversationsCurrent("p") || !s.model.FaultsCurrent("p") {
		t.Fatal("the existing authenticated catalogue path did not recover")
	}
}

func TestActivityFallbackAndLegacyForce(t *testing.T) {
	for _, advertised := range []bool{false, true} {
		t.Run(fmt.Sprint(advertised), func(t *testing.T) {
			s := sessionHarness(t)
			s.take("").emit(handshakeResult{ready: true, projectActivity: advertised})
			s.take("projects").reply(directoryReply("p"))
			if advertised {
				s.none("timeline", "conversations", "faults")
				s.take("projectActivity").emit(streamEnd{refusal: Refusal{Code: "unknown_call"}})
			}
			s.take("timeline")
			old := s.take("conversations")
			s.SetFocused(false)
			s.RefreshConversations("p")
			x := s.take("conversations")
			x.reply([]byte(emptyListReply))
			if !old.cancelled || !s.model.ProjectsCurrent() || !s.model.ConversationsCurrent("p") {
				t.Fatal("legacy explicit refresh did not preserve receipt semantics")
			}
			s.SetFocused(true)
			finishStatus(s)
			s.advance(10 * time.Second)
			s.take("conversations")
			s.none("projectActivity")
		})
	}
}
