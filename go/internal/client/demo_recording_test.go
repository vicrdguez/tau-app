package client

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"tau/design"
)

func recordedDemo(t *testing.T, fixture []byte) (*fakeClock, *Client, *Model) {
	t.Helper()
	_, server, epoch, err := DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	clock, m := &fakeClock{now: epoch}, new(Model)
	c := Demo(fixture, Env{
		Now: func() time.Time { return clock.now }, After: clock.after, Local: server,
		Post:   func(func()) { t.Fatal("Demo posted outside the timer loop") },
		Commit: func(apply func(*Model)) { apply(m) },
	})
	t.Cleanup(c.Close)
	return clock, c, m
}

func TestDemoRecordedOptionPropertyOrder(t *testing.T) {
	clock, c, m := recordedDemo(t, design.Fixture)
	for range 5 {
		clock.advance(10 * time.Millisecond)
	}
	c.ReadOptions("render-core")
	for range 2 {
		clock.advance(10 * time.Millisecond)
	}
	var got []OptionKey
	for _, p := range m.Projects {
		if p.ID == "render-core" {
			for _, field := range p.Options {
				got = append(got, field.Key)
			}
		}
	}
	want := []OptionKey{{"websearch", "provider"}, {"websearch", "apiKey"}, {"w1", "designer"}, {"w1", "implementer"}, {"w1", "reviewer"}, {"w1", "base"}}
	if !slices.Equal(got, want) {
		t.Fatalf("option property order after the response: got %v, want %v", got, want)
	}
}

func TestDemoRecordedAnswerReadback(t *testing.T) {
	const answerKey = "answer render-core/w1:3:design#2"
	var fixture map[string]json.RawMessage
	var calls, refusals map[string]json.RawMessage
	unmarshalDemo(t, design.Fixture, &fixture)
	unmarshalDemo(t, fixture["calls"], &calls)
	unmarshalDemo(t, fixture["refusals"], &refusals)
	var recording struct {
		Request json.RawMessage
		Result  json.RawMessage
	}
	unmarshalDemo(t, calls[answerKey], &recording)
	body, ok := parseAnswerBody(string(recording.Request))
	if !ok {
		t.Fatal("invalid stock answer request")
	}
	ref := DecisionRef{body.Project, body.Decision}
	want, err := decodeDecision(ref.Project, recording.Result)
	if err != nil || want.Row.Ref != ref || want.Row.Continuation == 0 || len(want.Notes) != 3 {
		t.Fatalf("invalid stock answer result: %+v, %v", want, err)
	}

	for _, tc := range []struct {
		name, refusal, code string
		state               string
	}{
		{name: "recorded", state: WriteDone},
		{name: "unmatched", state: WriteNotRecorded},
		{name: "unknown", refusal: "unknown (storage)", state: WriteNotRecorded},
		{name: "refused", refusal: "extension_not_loaded (answer while the server lacks w1)", code: "extension_not_loaded", state: WriteRefused},
		{name: "conflict", refusal: "conflict (answer w1:3:design#2 after the phone answered approve)", code: "conflict", state: WriteRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := design.Fixture
			if tc.refusal != "" {
				// For these alternative recordings the same write has a different
				// wire reply. The original decision and inbox recordings are held fixed.
				var alternative struct{ Reply json.RawMessage }
				unmarshalDemo(t, refusals[tc.refusal], &alternative)
				var envelope map[string]json.RawMessage
				unmarshalDemo(t, alternative.Reply, &envelope)
				envelope["request"] = recording.Request
				patchedCalls := make(map[string]json.RawMessage, len(calls))
				for k, v := range calls {
					patchedCalls[k] = v
				}
				patchedCalls[answerKey], _ = json.Marshal(envelope)
				fixture["calls"], _ = json.Marshal(patchedCalls)
				raw, _ = json.Marshal(fixture)
			}
			clock, c, m := recordedDemo(t, raw)
			// Observe the actual Demo replies before the reducer can retain any
			// older answer, and count requests without changing their delivery.
			transport := c.transport
			var reads []decisionRead
			var answerSends, inputSends int
			c.transport = func(r request, emit func(event)) func() {
				if r.op == writeOp {
					switch r.write.Kind {
					case "answer":
						answerSends++
					case "input":
						inputSends++
					}
				}
				return transport(r, func(e event) {
					if v, ok := e.(readResult); ok {
						if d, ok := v.value.(decisionRead); ok && d.Row.Ref == ref {
							reads = append(reads, d)
						}
					}
					emit(e)
				})
			}
			advance := func(n int) {
				for range n {
					clock.advance(10 * time.Millisecond)
				}
			}
			c.SetFocused(true)
			c.Watch(ref)
			advance(30)
			open, _ := decisionByRef(m.Decisions, ref)
			if !m.InboxLive() || open.Status != "open" || open.Basis != body.Basis || !open.HasText || len(reads) == 0 {
				t.Fatalf("stock open decision not received: %+v", open)
			}
			var notes []Note
			for i, a := range body.Annotations {
				n := Note{Decision: ref, Index: i, Text: *a.Text, Scope: WholeNote}
				if a.Range != nil {
					n.Scope = PassageNote
					n.Start, n.End, ok = byteRange(open.Text, a.Range.Start, a.Range.End)
					if !ok {
						t.Fatal("recorded passage does not fit the displayed basis")
					}
				}
				notes = append(notes, n)
			}
			if tc.name == "unmatched" {
				notes[0].Text += " Edited before sending."
			}
			review, ok := m.Review(ref, body.Choice, notes)
			if !ok || !m.CanAnswer(review) {
				t.Fatal("fresh Review has no answer authority")
			}
			id := c.Answer(review)
			if id == "" {
				t.Fatal("answer not dispatched")
			}
			advance(1)
			if tc.state == WriteDone {
				// Observe an immediate read without disturbing the runtime's
				// scheduled +1s continuation refresh for the watch.
				before := len(reads)
				c.transport(request{op: readOp, key: readKey{kind: decisionCall, decision: ref}}, func(event) {})
				advance(1)
				if len(reads) != before+1 {
					t.Fatal("no immediate post-answer detail")
				}
				assertDemoAnswer(t, reads[before], want.Row, open.Text, notes)
				advance(98)
				if len(reads) != before+1 {
					t.Fatal("continuation refreshed before +1s")
				}
				advance(2)
				if len(reads) != before+2 {
					t.Fatal("no scheduled continuation read after +1s")
				}
				assertDemoAnswer(t, reads[before+1], want.Row, open.Text, notes)
				d, _ := decisionByRef(m.Decisions, ref)
				assertDemoAnswer(t, decisionRead{Row: d, Notes: m.Notes}, want.Row, open.Text, notes)
				if _, present := decisionByRef(m.Inbox, ref); present {
					t.Error("inbox update listed the answered request again")
				}
			}
			c.Reconnect()
			advance(5)
			if !m.InboxLive() {
				t.Fatal("inbox did not reopen")
			}
			_, present := decisionByRef(m.Inbox, ref)
			if present == (tc.state == WriteDone) {
				t.Errorf("new inbox first frame: target present = %t, answer state expected %v", present, tc.state)
			}
			if tc.state != WriteDone {
				c.Watch(DecisionRef{})
				c.Watch(ref)
				before := len(reads)
				advance(2)
				if len(reads) == before || reads[len(reads)-1].Row.Status != "open" || len(reads[len(reads)-1].Notes) != 0 {
					t.Errorf("non-successful write changed the fixture detail: %+v", reads)
				}
			} else if _, ok := m.Review(ref, body.Choice, notes); ok || c.Answer(review) != "" {
				t.Error("recorded answer regained answer authority")
			}
			p, _ := pendingByID(m, id)
			if p.State != tc.state || p.Refusal.Code != tc.code || p.AnswerCleared != (tc.state == WriteDone) {
				t.Errorf("answer outbox outcome: %+v, want %v", p, tc.state)
			}
			if answerSends != 1 || inputSends != 0 {
				t.Errorf("expected one answer and no example input replay in stock Demo: sends %d/%d, outbox %+v", answerSends, inputSends, m.Outbox)
			}
		})
	}
}

func assertDemoAnswer(t *testing.T, got decisionRead, want Decision, basis string, notes []Note) {
	t.Helper()
	d := got.Row
	if d.Status != "answered" || d.Ref != want.Ref || d.Choice != want.Choice || d.Basis != want.Basis || d.By != want.By || d.AnsweredAt != want.AnsweredAt || d.Continuation != want.Continuation || d.Then != want.Then || d.Text != basis || !slices.Equal(got.Notes, notes) {
		t.Errorf("decision detail should serve the recorded answer and basis: got %s %s by %s, continuation %+v/%d, notes %+v", d.Status, d.Choice, d.By, d.Then, d.Continuation, got.Notes)
	}
}

func unmarshalDemo(t *testing.T, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}
