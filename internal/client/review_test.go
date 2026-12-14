package client

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func fixtureReviewModel(t *testing.T, ref DecisionRef) *Model {
	t.Helper()
	in := mustDecode[[]Decision](t)(decodeInbox(fixtureAt(t, "streams", "inbox", "first", "ops", 0, 1)))
	key := string(ref.Project) + "/" + string(ref.ID)
	d := mustDecode[decisionRead](t)(decodeDecision(ref.Project, fixtureAt(t, "calls", "decision", key, "result")))
	return &Model{Inbox: in, Decisions: []Decision{d.Row}, Choices: d.Choices, Notes: d.Notes}
}

func TestFA3_ReviewPinsTheDrawnBasisAndRejectsInboxReplacement(t *testing.T) {
	s, _ := writeTestServer(t)
	ref := DecisionRef{"render-core", "w1:3:design#2"}
	m := fixtureReviewModel(t, ref)
	o := newWriteOutbox(s)
	notes := []Note{{Decision: ref, Text: "my original note"}}
	r, ok := m.Review(ref, "revise", notes)
	if !ok || r.Decision().Basis != 34 || r.Pick() != "revise" {
		t.Fatal("review did not pin the drawn decision")
	}
	notes[0].Text = "not read back"
	r.Notes()[0].Text = "also not read back"
	if r.Notes()[0].Text != "my original note" {
		t.Fatal("readback is mutable")
	}
	m.Decisions[0].Text += " new basis text"
	if id, es, err := o.answer(m, r, writeTestTime, true); id != "" || len(es) != 0 || err == nil {
		t.Fatal("changed basis did not veto confirmation")
	}
	m.Decisions[0] = r.Decision()
	var doc wireDocument
	for _, raw := range [][]byte{fixtureAt(t, "streams", "inbox", "first"), fixtureAt(t, "streams", "inbox", "later", 2, "frame")} {
		f := mustDecode[wireFrame](t)(parseWireFrame(raw))
		mustDecode[wireUpdate](t)(doc.apply(f.ops))
	}
	m.Inbox = mustDecode[[]Decision](t)(decodeInbox(mustDecode[[]byte](t)(json.Marshal(doc.root))))
	if id, es, err := o.answer(m, r, writeTestTime, true); id != "" || len(es) != 0 || err == nil {
		t.Fatal("superseded decision reached transport")
	}
}

func TestReviewKeepsChoiceRowsInSnapshotOrder(t *testing.T) {
	ref := DecisionRef{"render-core", "w1:3:design#2"}
	m := fixtureReviewModel(t, ref)
	want := []Choice{{Decision: ref, ID: "revise", Index: 1}, {Decision: ref, ID: "approve", Index: 0}}
	otherProject := DecisionRef{"notes-cli", ref.ID}
	m.Choices = []Choice{want[0], {Decision: otherProject, ID: "unrelated", Index: 0}, want[1]}
	r, ok := m.Review(ref, "revise", nil)
	if !ok || !slices.Equal(r.Choices(), want) {
		t.Fatalf("review choices = %+v, want %+v", r.Choices(), want)
	}
	if _, ok := m.Review(ref, "unrelated", nil); ok {
		t.Fatal("another project's choice was accepted")
	}
}

func TestReviewAfterEmojiUsesUTF16OnlyInAnswer(t *testing.T) {
	s, _ := writeTestServer(t)
	ref := DecisionRef{"render-core", "w1:3:design#2"}
	m := fixtureReviewModel(t, ref)
	m.Decisions[0].Text = "a😀later"
	o := newWriteOutbox(s)
	bad := []Note{{Decision: ref, Text: "bad boundary", Scope: PassageNote, Start: 2, End: 6}}
	if _, ok := m.Review(ref, "revise", bad); ok {
		t.Fatal("accepted the interior of a UTF-8 rune")
	}
	notes := []Note{{Decision: ref, Text: "the l", Scope: PassageNote, Start: 5, End: 6}, {Decision: ref, Text: "all"}}
	r, ok := m.Review(ref, "revise", notes)
	if !ok || r.Notes()[0].Start != 5 || r.Notes()[0].End != 6 {
		t.Fatal("readback lost its source byte selection")
	}
	notes[0].Text = "changed"
	_, es, err := o.answer(m, r, writeTestTime, true)
	if err != nil {
		t.Fatal(err)
	}
	c := persistedCall(t, s, es, "answer")
	want := `{"project":"render-core","decision":"w1:3:design#2","basis":34,"choice":"revise","annotations":[{"text":"the l","range":{"start":3,"end":4}},{"text":"all"}]}`
	if c.body != want {
		t.Fatalf("answer differs from readback: %s", c.body)
	}
}

func TestFA4_ConflictShowsTheActualDecisionAndKeepsTheDraft(t *testing.T) {
	s, _ := writeTestServer(t)
	ref := DecisionRef{"render-core", "w1:3:design#2"}
	m := fixtureReviewModel(t, ref)
	o := newWriteOutbox(s)
	draft := []Note{{Decision: ref, Text: "keep my note"}}
	r, _ := m.Review(ref, "revise", draft)
	id, es, err := o.answer(m, r, writeTestTime, true)
	if err != nil {
		t.Fatal(err)
	}
	call := persistedCall(t, s, es, "answer")
	reply := parseWireReply(fixtureAt(t, "refusals", "conflict (answer w1:3:design#2 after the phone answered approve)", "reply"))
	es = mustDecode[[]writeEffect](t)(o.complete(m, call, decodeWriteReply(call, reply), writeTestTime+1, true))
	p, _ := pendingByID(m, id)
	if p.State != WriteRefused || p.Refusal.Code != "conflict" || m.Decisions[0].Choice != "approve" || m.Decisions[0].By != "phone" || m.Decisions[0].Status != "answered" {
		t.Fatalf("actual conflicting decision is not displayed: %+v %+v", p, m.Decisions)
	}
	if !strings.Contains(p.body, "keep my note") || draft[0].Text != "keep my note" || hasClearedDraft(es) {
		t.Fatal("conflict discarded the losing draft")
	}
	if _, ok := m.Review(ref, "revise", draft); ok {
		t.Fatal("Answer stayed on after conflict")
	}
	for _, row := range m.Inbox {
		if row.Ref == ref {
			t.Fatal("answered decision still has its inbox diamond")
		}
	}
}

func hasClearedDraft(es []writeEffect) bool {
	for _, e := range es {
		if _, ok := e.(clearAnswerDraft); ok {
			return true
		}
	}
	return false
}

func TestFA5_LostAnswerWaitsForInboxAndDecisionProof(t *testing.T) {
	s, _ := writeTestServer(t)
	ref := DecisionRef{"forecasts", "w2:2:pi-durable-2#1"}
	m := fixtureReviewModel(t, ref)
	o := newWriteOutbox(s)
	r, ok := m.Review(ref, "no", nil)
	if !ok {
		t.Fatal("fixture has no open decision to review")
	}
	id, es, err := o.answer(m, r, writeTestTime, true)
	if err != nil {
		t.Fatal(err)
	}
	call := persistedCall(t, s, es, "answer")
	es = mustDecode[[]writeEffect](t)(o.complete(m, call, decodeWriteReply(call, wireReply{}), writeTestTime+20000, true))
	if p, _ := pendingByID(m, id); p.State != WriteUnknown || hasClearedDraft(es) {
		t.Fatal("lost reply was treated as success")
	}
	if _, ok := m.Review(ref, "yes", nil); ok {
		t.Fatal("fresh answer is available while its result is unknown")
	}
	if stored, ok := m.Stored(id); !ok || stored.Pick() != "no" || stored.Decision().Ref != ref {
		t.Fatal("stored readback is not the submitted answer")
	}
	record := parseWireReply(fixtureAt(t, "calls", "answer forecasts/w2:2:pi-durable-2#1 (resent after no reply)"))
	noOutgoing(t)(o.answerInbox(m, writeTestTime+20001, false))
	// The next authoritative inbox omits the lost answer’s decision.
	m.Inbox = slices.DeleteFunc(slices.Clone(m.Inbox), func(d Decision) bool { return d.Ref == ref })
	es = mustDecode[[]writeEffect](t)(o.answerInbox(m, writeTestTime+20002, false))
	var proof answerCheck
	for _, e := range es {
		if c, ok := e.(answerCheck); ok {
			proof = c
		}
	}
	if proof.Decision != ref {
		t.Fatalf("missing proof request to decision: %v", es)
	}
	es = mustDecode[[]writeEffect](t)(o.reconcile(m, proof, decodeAnswerEvidence(ref.Project, record), writeTestTime+20003))
	if p, _ := pendingByID(m, id); p.State != WriteDone || !hasClearedDraft(es) || m.Decisions[0].Status != "answered" {
		t.Fatalf("authoritative evidence did not settle the write: %s, %v, %v", p.State, es, m.Decisions)
	}
	noOutgoing(t)(o.reconcile(m, proof, decodeAnswerEvidence(ref.Project, record), writeTestTime+20004))
}

func TestFA6_OnlyHumanStoredReadbackCanResendAnswerAndLateProofCannotWin(t *testing.T) {
	s, _ := writeTestServer(t)
	ref := DecisionRef{"render-core", "w1:3:design#2"}
	m := fixtureReviewModel(t, ref)
	o := newWriteOutbox(s)
	r, _ := m.Review(ref, "revise", []Note{{Decision: ref, Text: "exact notes"}})
	id, es, err := o.answer(m, r, writeTestTime, true)
	if err != nil {
		t.Fatal(err)
	}
	first := persistedCall(t, s, es, "answer")
	noOutgoing(t)(o.complete(m, first, decodeWriteReply(first, wireReply{}), writeTestTime+1, true))
	in := m.Inbox
	m.Inbox = nil
	es = mustDecode[[]writeEffect](t)(o.answerInbox(m, writeTestTime+2, true))
	if len(es) != 1 {
		t.Fatalf("expected a decision proof request: %v", es)
	}
	check := es[0].(answerCheck)
	noOutgoing(t)(o.resume(m, writeTestTime+70000, true))
	noOutgoing(t)(o.retry(m, id, writeTestTime+70000, true))
	stored, ok := m.Stored(id)
	if !ok || stored.Notes()[0].Text != "exact notes" {
		t.Fatal("no stored readback after unknown")
	}
	id2, es, err := o.answer(m, stored, writeTestTime+70001, true)
	if id2 != id || err != nil {
		t.Fatalf("stored review did not reissue this answer: %v", err)
	}
	second := persistedCall(t, s, es, "answer")
	if second.body != first.body || second.Attempt == first.Attempt {
		t.Fatal("readback resend changed the request")
	}
	conflict := parseWireReply(fixtureAt(t, "refusals", "conflict (answer w1:3:design#2 after the phone answered approve)", "reply"))
	noOutgoing(t)(o.reconcile(m, check, decodeAnswerEvidence(ref.Project, conflict), writeTestTime+70002))
	if p, _ := pendingByID(m, id); p.State != WriteSending {
		t.Fatal("late proof won against a new explicit send")
	}
	noOutgoing(t)(o.complete(m, second, decodeWriteReply(second, wireReply{}), writeTestTime+70003, true))
	m.Inbox = in
	noOutgoing(t)(o.answerInbox(m, writeTestTime+70004, false))
	if p, _ := pendingByID(m, id); p.State != WriteUnknown {
		t.Fatal("an ordinary open inbox frame proved too much")
	}
	es = mustDecode[[]writeEffect](t)(o.answerInbox(m, writeTestTime+70005, true))
	if p, _ := pendingByID(m, id); p.State != WriteNotRecorded || hasClearedDraft(es) {
		t.Fatal("fresh open inbox did not unblock fresh review, or discarded drafts")
	}
	if _, ok := m.Review(ref, "revise", stored.Notes()); !ok {
		t.Fatal("fresh answer stayed blocked after proof of non-delivery")
	}
}
