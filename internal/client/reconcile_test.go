package client

import (
	"encoding/json"
	"testing"
)

func TestFA5_LostAnswerRequiresTheSameNotesFromThisDevice(t *testing.T) {
	for _, tc := range []struct {
		name, by, text, state string
	}{
		{"same device and annotations", "laptop", "my note", WriteDone},
		{"same choice but different notes", "laptop", "other note", WriteRefused},
		{"equal answer by another device", "phone", "my note", WriteRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := writeTestServer(t)
			ref := DecisionRef{"forecasts", "w2:2:pi-durable-2#1"}
			m := fixtureReviewModel(t, ref)
			o := newWriteOutbox(s)
			r, ok := m.Review(ref, "no", []Note{{Decision: ref, Text: "my note"}})
			if !ok {
				t.Fatal("no review")
			}
			id, es, err := o.answer(m, r, writeTestTime, true)
			if err != nil {
				t.Fatal(err)
			}
			first := persistedCall(t, s, es, "answer")
			// Restore an answer that was in flight. This must never auto-send.
			o = newWriteOutbox(s)
			if err := o.restore(m, writeTestTime+1); err != nil {
				t.Fatal(err)
			}
			noOutgoing(t)(o.resume(m, writeTestTime+1, true))
			noOutgoing(t)(o.retry(m, id, writeTestTime+1, true))
			stored, ok := m.Stored(id)
			if !ok || stored.Notes()[0].Text != "my note" || stored.body != first.body {
				t.Fatal("restored answer no longer has the original body")
			}
			m.Inbox = nil
			es = mustDecode[[]writeEffect](t)(o.answerInbox(m, writeTestTime+2, true))
			check := es[0].(answerCheck)
			record := parseWireReply(fixtureAt(t, "calls", "answer forecasts/w2:2:pi-durable-2#1 (resent after no reply)"))
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(record.result, &fields); err != nil {
				t.Fatal(err)
			}
			var d map[string]json.RawMessage
			if err := json.Unmarshal(fields["decision"], &d); err != nil {
				t.Fatal(err)
			}
			d["by"] = mustDecode[[]byte](t)(json.Marshal(tc.by))
			d["annotations"] = mustDecode[[]byte](t)(json.Marshal([]map[string]string{{"text": tc.text}}))
			fields["decision"] = mustDecode[[]byte](t)(json.Marshal(d))
			record.result = mustDecode[[]byte](t)(json.Marshal(fields))
			es = mustDecode[[]writeEffect](t)(o.reconcile(m, check, decodeAnswerEvidence(ref.Project, record), writeTestTime+3))
			p, _ := pendingByID(m, id)
			if p.State != tc.state || hasClearedDraft(es) != (tc.state == WriteDone) {
				t.Fatalf("wrong outcome %s / %v", p.State, es)
			}
		})
	}
}
