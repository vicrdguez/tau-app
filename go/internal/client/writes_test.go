package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"tau/go/internal/local"
)

const writeTestTime int64 = 1794674400000
const writeTestToken = "tau.laptop.must-never-be-in-the-outbox"

func writeTestServer(t *testing.T) (local.Server, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "profile")
	p := mustDecode[local.Profile](t)(local.Open(dir, writeTestTokens{}))
	return mustDecode[local.Server](t)(p.Remember("https://tau.test", "laptop", writeTestToken)), dir
}

type writeTestTokens struct{}

func (writeTestTokens) Save(_, _, _ string) error { return nil }
func (writeTestTokens) Delete(_, _ string) error  { return nil }
func (writeTestTokens) Load(_, _ string) (string, error) {
	return "", errors.New("outbox must not access the token store")
}

func outgoing(es []writeEffect) []writeCall {
	var calls []writeCall
	for _, e := range es {
		if c, ok := e.(writeCall); ok {
			calls = append(calls, c)
		}
	}
	return calls
}

// Check disk at the first instant an effect could reach transport, without
// invoking another reducer operation that could write the file in between.
func persistedCall(t *testing.T, s local.Server, es []writeEffect, name string) writeCall {
	t.Helper()
	calls := outgoing(es)
	if len(calls) != 1 || calls[0].Kind != name {
		t.Fatalf("want one %s call, got %+v", name, calls)
	}
	c := calls[0]
	b := mustDecode[[]byte](t)(s.Read(local.Outbox))
	quoted := mustDecode[[]byte](t)(json.Marshal(c.body))
	if !bytes.Contains(b, quoted) || bytes.Contains(b, []byte(writeTestToken)) {
		t.Fatal("outgoing body was not persisted exactly or the snapshot contains a token")
	}
	return c
}

func noOutgoing(t *testing.T) func([]writeEffect, error) {
	t.Helper()
	return func(es []writeEffect, err error) {
		t.Helper()
		if err != nil || len(outgoing(es)) != 0 {
			t.Fatalf("unexpected send or error: %v %v", es, err)
		}
	}
}

func TestFC2_UnknownInputOnDiskRetriesExactFixtureBytes(t *testing.T) {
	s, root := writeTestServer(t)
	fixture := fixtureAt(t, "local", "outbox")
	original := fixtureAt(t, "local", "outbox", 1, "body")
	o, m := newWriteOutbox(s), new(Model)
	seed := (demoFixture{scenario: DemoOutboxReplay}).outboxSeed(fixture)
	if err := o.seedFixture(m, seed, writeTestTime); err != nil {
		t.Fatal(err)
	}
	effects := mustDecode[[]writeEffect](t)(o.resume(m, writeTestTime, true))
	first := persistedCall(t, s, effects, "input")
	if first.body != string(original) {
		t.Fatalf("first connection changed the fixture request: %q", first.body)
	}
	noOutgoing(t)(o.complete(m, first, decodeWriteReply(first, wireReply{}), writeTestTime, true))
	noOutgoing(t)(o.resume(m, writeTestTime+1999, true))
	second := persistedCall(t, s, mustDecode[[]writeEffect](t)(o.resume(m, writeTestTime+2000, true)), "input")
	if second.body != first.body || second.Attempt == first.Attempt || second.ID != first.ID {
		t.Fatal("automatic retry must send the same bytes, on a new attempt of the same write")
	}
	// An old timeout arriving after the next attempt was started cannot change it.
	noOutgoing(t)(o.complete(m, first, decodeWriteReply(first, wireReply{}), writeTestTime+2001, true))
	if p, ok := pendingByID(m, first.ID); !ok || p.State != WriteSending {
		t.Fatal("late completion changed the current attempt")
	}
	// Exit with a call in flight and reopen the actual disk profile.
	p := mustDecode[local.Profile](t)(local.Open(root, writeTestTokens{}))
	reopened, ok, err := p.Current()
	if !ok || err != nil {
		t.Fatalf("cannot reopen: %v", err)
	}
	o, m = newWriteOutbox(reopened), new(Model)
	if err := o.restore(m, writeTestTime+2000); err != nil {
		t.Fatal(err)
	}
	noOutgoing(t)(o.resume(m, writeTestTime+2000, true))
	third := persistedCall(t, reopened, mustDecode[[]writeEffect](t)(o.retry(m, first.ID, writeTestTime+2000, true)), "input")
	if third.body != string(original) || third.Attempt == second.Attempt {
		t.Fatalf("retry after restart changed the body or reused the attempt: %q", third.body)
	}
	// A deduplicating receiver keys on the original requestId, not attempt.
	submissions := map[string]bool{}
	for _, c := range []writeCall{first, second, third} {
		var req struct{ RequestID string }
		if err := json.Unmarshal([]byte(c.body), &req); err != nil || req.RequestID != "r-01JCVB0P4Q8Z" {
			t.Fatalf("request ID changed: %+v %v", req, err)
		}
		submissions["laptop:"+req.RequestID] = true
	}
	if len(submissions) != 1 {
		t.Fatal("retry would create multiple submissions")
	}
}

func TestFC3_CreateWaitsAndUnknownNeverStartsInput(t *testing.T) {
	s, _ := writeTestServer(t)
	var m Model
	o := newWriteOutbox(s)
	start := Start{Project: "render-core", Workflow: "w1", Text: "original draft"}
	for _, text := range []string{" \n\t", strings.Repeat("\x00", 1<<19)} {
		rejected := start
		rejected.Text = text
		if _, es, _ := o.send(&m, rejected, writeTestTime, true); len(es) != 0 || len(m.Outbox) != 0 {
			t.Fatal("invalid input created a conversation")
		}
	}
	id, es, err := o.send(&m, start, writeTestTime, true)
	if err != nil {
		t.Fatal(err)
	}
	first := persistedCall(t, s, es, "create")
	if first.body != `{"project":"render-core","workflow":"w1"}` {
		t.Fatalf("wrong create body: %s", first.body)
	}
	if _, es, err := o.send(&m, start, writeTestTime+50, true); err == nil || len(es) != 0 {
		t.Fatal("a second press made another create")
	}
	noOutgoing(t)(o.complete(&m, first, decodeWriteReply(first, wireReply{}), writeTestTime+20000, true))
	noOutgoing(t)(o.resume(&m, writeTestTime+30000, true))
	noOutgoing(t)(o.retry(&m, id, writeTestTime+30000, true))
	result := parseWireReply(fixtureAt(t, "calls", "create w1 render-core"))
	noOutgoing(t)(o.complete(&m, first, decodeWriteReply(first, result), writeTestTime+30001, true))
	id2, es, err := o.send(&m, start, writeTestTime+30002, true)
	if err != nil || id2 == id {
		t.Fatalf("a new human press must start a distinct create: %v", err)
	}
	second := persistedCall(t, s, es, "create")
	es = mustDecode[[]writeEffect](t)(o.complete(&m, second, decodeWriteReply(second, result), writeTestTime+30010, true))
	input := persistedCall(t, s, es, "input")
	if !strings.Contains(input.body, `"conversation":9,"text":"original draft"`) {
		t.Fatalf("wrong input: %s", input.body)
	}
	if _, ok := pendingByID(&m, id); ok {
		t.Fatal("successful create did not clear the earlier unknown start")
	}
}

func TestStart_ThinkingReplyPrecedesPersistedInputEvenOnRefusalOrUnknown(t *testing.T) {
	for _, raw := range []string{`{"result":{}}`, `{"refused":{"code":"unknown_model","message":"gone"}}`, `{"unknown":{"code":"storage_failed","message":"disk"}}`} {
		t.Run(raw, func(t *testing.T) {
			s, _ := writeTestServer(t)
			o, m := newWriteOutbox(s), new(Model)
			_, es, err := o.send(m, Start{Project: "notes-cli", Model: "provider/model", Thinking: "high", Text: "  original  "}, writeTestTime, true)
			if err != nil {
				t.Fatal(err)
			}
			create := persistedCall(t, s, es, "create")
			if create.body != `{"project":"notes-cli","model":"provider/model"}` {
				t.Fatal(create.body)
			}
			es = mustDecode[[]writeEffect](t)(o.complete(m, create, decodeWriteReply(create, parseWireReply(fixtureAt(t, "calls", "create bare notes-cli"))), writeTestTime+1, true))
			model := persistedCall(t, s, es, "setModel")
			if model.body != `{"project":"notes-cli","conversation":6,"model":"provider/model","thinkingLevel":"high"}` {
				t.Fatal(model.body)
			}
			es = mustDecode[[]writeEffect](t)(o.complete(m, model, decodeWriteReply(model, parseWireReply([]byte(raw))), writeTestTime+2, true))
			input := persistedCall(t, s, es, "input")
			if !strings.Contains(input.body, `"conversation":6,"text":"  original  "`) {
				t.Fatal(input.body)
			}
			es = mustDecode[[]writeEffect](t)(o.complete(m, input, decodeWriteReply(input, parseWireReply([]byte(`{"refused":{"code":"too_large","message":"big"}}`))), writeTestTime+3, true))
			if !slices.ContainsFunc(es, func(e writeEffect) bool {
				draft, ok := e.(keepInputDraft)
				return ok && draft.Conv == (ConvRef{"notes-cli", 6}) && draft.Text == "  original  "
			}) {
				t.Fatal("refused input did not return its original text")
			}
		})
	}
}

func TestStart_DroppedStreamStillWaitsForThinkingBeforeQueuingInput(t *testing.T) {
	s, _ := writeTestServer(t)
	o, m := newWriteOutbox(s), new(Model)
	_, es, err := o.send(m, Start{Project: "notes-cli", Model: "provider/model", Thinking: "high", Text: "keep my draft"}, writeTestTime, true)
	if err != nil {
		t.Fatal(err)
	}
	create := persistedCall(t, s, es, "create")
	result := parseWireReply(fixtureAt(t, "calls", "create bare notes-cli"))
	noOutgoing(t)(o.complete(m, create, decodeWriteReply(create, result), writeTestTime+1, false))
	level := persistedCall(t, s, mustDecode[[]writeEffect](t)(o.resume(m, writeTestTime+2, true)), "setModel")
	noOutgoing(t)(o.resume(m, writeTestTime+3, true))
	refused := parseWireReply([]byte(`{"refused":{"code":"unknown_model","message":"gone"}}`))
	noOutgoing(t)(o.complete(m, level, decodeWriteReply(level, refused), writeTestTime+4, false))
	input := persistedCall(t, s, mustDecode[[]writeEffect](t)(o.resume(m, writeTestTime+5, true)), "input")
	if d, _ := pendingByID(m, input.ID); !strings.Contains(d.body, `"text":"keep my draft"`) {
		t.Fatal("input did not preserve its text across both disconnects")
	}
}

func TestFC4_StopIsOnePressForTheDrawnRunAndNeverRetried(t *testing.T) {
	s, _ := writeTestServer(t)
	ref := ConvRef{"notes-cli", 4}
	m := &Model{Open: []Conv{{Ref: ref, Live: Live{State: Running, Task: 14}}}}
	o := newWriteOutbox(s)
	id, es, err := o.send(m, Stop{Conv: ref, Task: 14}, writeTestTime, true)
	if err != nil {
		t.Fatal(err)
	}
	call := persistedCall(t, s, es, "stop")
	noOutgoing(t)(o.complete(m, call, decodeWriteReply(call, wireReply{}), writeTestTime+1, true))
	if _, es, err := o.send(m, Stop{Conv: ref, Task: 14}, writeTestTime+2, true); err == nil || len(es) != 0 {
		t.Fatal("second stop sent against the same drawn run")
	}
	m.Open[0].Live.Task = 15
	noOutgoing(t)(o.resume(m, writeTestTime+1000, true))
	noOutgoing(t)(o.retry(m, id, writeTestTime+1000, true))
	if _, es, _ := o.send(m, Stop{Conv: ref, Task: 14}, writeTestTime+1001, true); len(es) != 0 {
		t.Fatal("a stop pinned to the old run reached the new one")
	}
	if _, es, err := o.send(m, Stop{Conv: ref, Task: 15}, writeTestTime+1002, true); err != nil || len(outgoing(es)) != 1 {
		t.Fatal("a fresh stop of the newer run should work", err)
	}
}

func TestFC12_OfflineInputAutomaticRetryBudget(t *testing.T) {
	s, _ := writeTestServer(t)
	o, m := newWriteOutbox(s), new(Model)
	ref := ConvRef{"notes-cli", 4}
	id, es, err := o.send(m, InputWrite{Conv: ref, Text: "queued offline"}, writeTestTime, false)
	if err != nil || len(es) != 0 {
		t.Fatal("offline input must queue, not send", err)
	}
	queued, ok := pendingByID(m, id)
	if !ok || queued.State != WriteWaiting {
		t.Fatal("no waiting input in the outbox")
	}
	var req struct{ RequestID string }
	if err := json.Unmarshal([]byte(queued.body), &req); err != nil || req.RequestID == "" {
		t.Fatalf("queued input has no request ID: %q (%v)", queued.body, err)
	}
	checkBody := func(call writeCall) {
		t.Helper()
		if call.ID != id || call.body != queued.body {
			t.Fatalf("dispatch changed the queued write or its request ID/body: %q, %q", call.ID, call.body)
		}
	}

	now := writeTestTime + 8*60_000
	noOutgoing(t)(o.resume(m, now, false))
	call := persistedCall(t, s, mustDecode[[]writeEffect](t)(o.resume(m, now, true)), "input")
	checkBody(call)
	es = mustDecode[[]writeEffect](t)(o.complete(m, call, decodeWriteReply(call, wireReply{}), now, true))
	// Reconnecting was the first automatic try. Each lost reply allows one
	// more at the next delay, starting at 2 s, for six tries in all.
	for _, delay := range []int64{2000, 4000, 8000, 16000, 30000} {
		next := now + delay
		if len(es) != 1 || es[0] != (writeWake{At: next}) {
			t.Fatalf("want only a wake for the %dms retry: %v", delay, es)
		}
		noOutgoing(t)(o.resume(m, next-1, true))
		call = persistedCall(t, s, mustDecode[[]writeEffect](t)(o.resume(m, next, true)), "input")
		checkBody(call)
		es = mustDecode[[]writeEffect](t)(o.complete(m, call, decodeWriteReply(call, wireReply{}), next, true))
		now = next
	}
	if len(es) != 0 {
		t.Errorf("sixth unknown must not schedule another try: %v", es)
	}
	// Still under the age limit: neither a late wake nor another connection
	// may send a seventh automatic attempt.
	now += 30000
	noOutgoing(t)(o.resume(m, now, true))
	noOutgoing(t)(o.resume(m, now+1, false))
	noOutgoing(t)(o.resume(m, now+2, true))
	manual := persistedCall(t, s, mustDecode[[]writeEffect](t)(o.retry(m, id, now+3, true)), "input")
	checkBody(manual)
	noOutgoing(t)(o.complete(m, manual, decodeWriteReply(manual, wireReply{}), now+4, true))
	noOutgoing(t)(o.resume(m, now+30000, true))
}

func TestFC12_AgeAndRestoredOptions(t *testing.T) {
	s, _ := writeTestServer(t)
	o, m := newWriteOutbox(s), new(Model)
	ref := ConvRef{"notes-cli", 4}
	now := writeTestTime
	_, _, err := o.send(m, InputWrite{Conv: ref, Text: "do not start Monday"}, now, false)
	if err != nil {
		t.Fatal(err)
	}
	noOutgoing(t)(o.resume(m, now+11*60_000, true))
	var blocked []WriteID
	for _, w := range []Write{SetModel{Conv: ref, Model: "provider/model"}, SetOptions{Project: ref.Project, Extension: "x", Patch: map[string]Scalar{"k": {Kind: BoolScalar, Bool: true}}}} {
		id, es, err := o.send(m, w, now, true)
		if err != nil || len(outgoing(es)) != 1 {
			t.Fatal("expected live setting change", err)
		}
		blocked = append(blocked, id)
	}
	o, m = newWriteOutbox(s), new(Model)
	if err := o.restore(m, now+1); err != nil {
		t.Fatal(err)
	}
	noOutgoing(t)(o.resume(m, now+60000, true))
	for _, id := range blocked {
		noOutgoing(t)(o.retry(m, id, now+60000, true))
	}
}

func TestOutboxCannotOverwriteAnUnreadSnapshot(t *testing.T) {
	s, _ := writeTestServer(t)
	old, prior := newWriteOutbox(s), new(Model)
	in := InputWrite{Conv: ConvRef{"notes-cli", 4}, Text: "first launch"}
	id, _, err := old.send(prior, in, writeTestTime, false)
	if err != nil {
		t.Fatal(err)
	}
	before := mustDecode[[]byte](t)(s.Read(local.Outbox))
	next, current := newWriteOutbox(s), new(Model)
	in.Text = "second launch"
	if _, es, err := next.send(current, in, writeTestTime+1, true); err == nil || len(es) != 0 || len(current.Outbox) != 0 {
		t.Fatal("an uninitialized writer accepted a write over a snapshot it hadn't restored")
	}
	if after := mustDecode[[]byte](t)(s.Read(local.Outbox)); !bytes.Equal(before, after) {
		t.Fatal("first launch's outbox was overwritten")
	}
	if err := next.restore(current, writeTestTime+1); err != nil {
		t.Fatal(err)
	}
	if p, ok := pendingByID(current, id); !ok || p.State != WriteWaiting {
		t.Fatal("the first launch's queued work didn't survive")
	}
}

func TestWriteDiskFailureDoesNotSendOrConsumeDraft(t *testing.T) {
	s, dir := writeTestServer(t)
	o, m := newWriteOutbox(s), new(Model)
	servers := filepath.Join(dir, "servers")
	if err := os.WriteFile(servers, []byte("block directory creation"), 0600); err != nil {
		t.Fatal(err)
	}
	in := InputWrite{Conv: ConvRef{"notes-cli", 4}, Text: "user draft"}
	if id, es, err := o.send(m, in, writeTestTime, true); id != "" || err == nil || len(es) != 0 || len(m.Outbox) != 0 {
		t.Fatal("disk failure accepted the draft or emitted a call")
	}
	if err := os.Remove(servers); err != nil {
		t.Fatal(err)
	}
	id, es, err := o.send(m, in, writeTestTime, false)
	if err != nil || len(es) != 0 {
		t.Fatal(err)
	}
	if err := os.Chmod(servers, 0755); err != nil {
		t.Fatal(err)
	}
	es, err = o.resume(m, writeTestTime+1, true)
	if len(outgoing(es)) != 0 || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("failed retry save did not block transport: %v %v", es, err)
	}
	if row, _ := pendingByID(m, id); row.State != WriteWaiting {
		t.Fatal("offline input lost its waiting state on disk failure")
	}
	if err := os.Chmod(servers, 0700); err != nil {
		t.Fatal(err)
	}
	persistedCall(t, s, mustDecode[[]writeEffect](t)(o.resume(m, writeTestTime+2, true)), "input")
}
