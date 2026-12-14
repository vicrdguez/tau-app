package client

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tau 4943ca60, docs/examples/colour-review-2.json. Keep the original
// preamble, supplementary character and CRLF: all participate in offsets.
const colourText = `"# Colour · review 2\n\n> Guidance: playbook feature, chosen at Ground. The designer read no playbooks. Principles read: none.\n\n> Changes\n> Changed: Middle\n\n## Start\n\nKeep.\n\n## Middle\n\n🌳\r\nBlue.\n\n## End\n\nDone."`
const colourPublication = `{"document":"keel:design:42","number":2,"body":{"start":154,"end":206},"previous":{"decision":"keel:42:design#1","basis":72}}`
const colourDecision = `{"id":"keel:42:design#2","subject":"keel:42:design","title":"Colour · review 2","basis":88,"choices":["approve","revise","decline","send to backlog"],"conversation":42,"then":{"task":"keel.answer"},"requestedAt":1700000002000,"status":"open"}`

var colourRef = DecisionRef{"p", "keel:42:design#2"}

func readPublicationDetail(t *testing.T, decision, source, fields string) decisionRead {
	t.Helper()
	data := fmt.Sprintf(`{"decision":%s,"text":%s%s}`, decision, source, fields)
	r := fetchRead(request{key: readKey{kind: decisionCall, decision: colourRef}}, func(request) wireReply {
		return wireReply{kind: wireDone, result: []byte(data)}
	})
	d, ok := r.value.(decisionRead)
	if !ok || d.Row.Ref != colourRef || len(d.Choices) != 4 || d.Choices[0].ID != "approve" {
		t.Fatalf("lost ordinary decision/choices: %+v", r)
	}
	return d
}

func TestDecisionPublicationExactBasis(t *testing.T) {
	d := readPublicationDetail(t, colourDecision, colourText, `,"publication":`+colourPublication).Row
	p, ok := d.Publication()
	if !ok || p != (DecisionPublication{Document: "keel:design:42", Number: 2, Start: 155, End: 209,
		Previous: DecisionRef{"p", "keel:42:design#1"}, PreviousBasis: 72}) ||
		d.Text[p.Start:p.End] != "## Start\n\nKeep.\n\n## Middle\n\n🌳\r\nBlue.\n\n## End\n\nDone." || d.Basis != 88 {
		t.Fatalf("wrong evidence: %+v for %+v", p, d)
	}
	// A public row can be copied and edited, but the evidence was not for that row.
	for _, change := range []func(*Decision){
		func(x *Decision) { x.Ref.ID = "other#2" },
		func(x *Decision) { x.Ref.Project = "q" },
		func(x *Decision) { x.Basis++ },
		func(x *Decision) { x.Text = strings.Replace(x.Text, "Blue", "Teal", 1) },
		func(x *Decision) { x.HasText = false },
	} {
		changed := d
		change(&changed)
		if _, ok := changed.Publication(); ok {
			t.Errorf("evidence survived changing its source: %+v", changed)
		}
	}
	// Annotation offsets still address the original entire basis, not the body.
	m := Model{Inbox: []Decision{d}, Decisions: []Decision{d}, Choices: []Choice{{Decision: d.Ref, ID: "approve"}}}
	r, ok := m.Review(d.Ref, "approve", []Note{{Scope: PassageNote, Start: 189, End: 194, Text: "about Blue"}})
	if !ok || !strings.Contains(r.body, `"basis":88,"choice":"approve","annotations":[{"text":"about Blue","range":{"start":186,"end":191}}]`) {
		t.Fatalf("publication changed the original answer range: %s", r.body)
	}
}

func TestDecisionPublicationValidWireValues(t *testing.T) {
	for _, tc := range []struct{ name, text, publication, document, body string }{
		{"explicit first; opaque document; negative zero", `"x"`, `{"document":" \ufeffx ","number":9007199254740991,"body":{"start":-0,"end":1},"previous":null}`, " \ufeffx ", "x"},
		{"genuine replacement scalar and escaped pair", `"\ufffd\uD83C\uDF33"`, `{"document":"x","number":1,"body":{"start":0,"end":3},"previous":null}`, "x", "�🌳"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := readPublicationDetail(t, colourDecision, tc.text, `,"publication":`+tc.publication).Row
			p, ok := d.Publication()
			if !ok || p.Document != tc.document || p.Previous != (DecisionRef{}) || p.PreviousBasis != 0 || d.Text[p.Start:p.End] != tc.body {
				t.Fatalf("wrong first publication: %+v (%v), text %q", p, ok, d.Text)
			}
		})
	}
}

func TestDecisionPublicationRefreshAndStaleDetail(t *testing.T) {
	s := sessionHarness(t)
	s.ready().frame(t, []byte(`{"ops":[["r",{}]]}`))
	detail := func(suffix string) []byte {
		return []byte(fmt.Sprintf(`{"result":{"decision":%s%s}}`, colourDecision, suffix))
	}
	withText := `,"text":` + colourText
	published := detail(withText + `,"publication":` + colourPublication)
	row := func(want bool) Decision {
		t.Helper()
		d, found := decisionByRef(s.model.Decisions, colourRef)
		if p, ok := d.Publication(); !found || !d.HasText || ok != want {
			t.Fatalf("detail lost its ordinary text or publication=%t (want %t): %+v", ok, want, p)
		}
		return d
	}
	watch := func() *exchange {
		s.Watch(DecisionRef{})
		s.Watch(colourRef)
		return s.take("decision")
	}
	for _, fresh := range [][]byte{
		detail(withText), detail(withText + `,"publication":{}`), detail(`,"publication":` + colourPublication),
		[]byte(`{"refused":{"code":"unknown_decision","message":"gone"}}`),
	} {
		watch().reply(published)
		old := row(true)
		watch().reply(fresh)
		if d := row(false); d.Text != old.Text {
			t.Fatal("refresh changed ordinary basis")
		}
		if _, ok := old.Publication(); !ok {
			t.Fatal("refresh mutated the old snapshot")
		}
	}
	stale := watch()
	s.Reconnect()
	s.ready().frame(t, []byte(`{"ops":[["r",{}]]}`))
	s.take("decision").reply(detail(withText))
	stale.reply(published)
	row(false)
}

func TestDecisionPublicationEarlierReadCannotLiftWriteFence(t *testing.T) {
	s := sessionHarness(t)
	inbox := s.ready()
	inbox.frame(t, []byte(`{"ops":[["r",{"p":{"keel:42:design":`+colourDecision+`}}]]}`))
	s.Watch(colourRef)
	current := []byte(`{"result":{"decision":` + colourDecision + `,"text":` + colourText + `,"publication":` + colourPublication + `}}`)
	s.take("decision").reply(current)
	review, ok := s.model.Review(colourRef, "approve", nil)
	if !ok || !s.model.CanAnswer(review) {
		t.Fatal("fixture did not start with answer authority")
	}
	earlier := DecisionRef{"p", "keel:42:design#1"}
	s.ReadDecision(earlier)
	s.ReadDecision(earlier)
	s.advance(0)
	x := s.take("decision")
	s.none("decision")
	s.ReadDecision(DecisionRef{"p", "other#1"})
	s.advance(0)
	s.take("decision").reply([]byte(`{"refused":{"code":"unauthorized","message":"denied"}}`))
	if s.model.CanAnswer(review) {
		t.Fatal("refusal did not fence writes")
	}
	// Navigate to this ref while its one-shot read is in flight. Completion
	// belongs to the original display-only acquisition, not the new watch.
	s.Watch(earlier)
	old := []byte(`{"result":{"decision":{"id":"keel:42:design#1","conversation":42,"status":"answered","basis":72},"text":"Red.","publication":{"document":"keel:design:42","number":1,"body":{"start":0,"end":4},"previous":null}}}`)
	x.reply(old)
	d, _ := decisionByRef(s.model.Decisions, earlier)
	if _, ok := d.Publication(); !ok || s.model.Authorization.Code != "unauthorized" || s.model.CanAnswer(review) {
		t.Fatalf("earlier detail was not cached read-only: %+v / %+v", d, s.model.Authorization)
	}
	if _, ok := s.model.Review(earlier, "approve", nil); ok {
		t.Fatal("earlier detail provided answer authority")
	}
	// A subsequent real watched refresh retains its original behavior.
	s.Watch(colourRef)
	s.take("decision").reply(current)
	if !s.model.CanAnswer(review) {
		t.Fatal("watched read no longer restores original authority")
	}
	s.advance(time.Millisecond)
	s.none("decision")
}

func TestDecisionPublicationMalformedIsOrdinaryDetail(t *testing.T) {
	swap := func(old, new string) string { return strings.Replace(colourPublication, old, new, 1) }
	for _, tc := range []struct{ name, decision, text, fields string }{
		{name: "legacy"},
		{name: "nested", decision: colourDecision[:len(colourDecision)-1] + `,"publication":` + colourPublication + `}`},
		{name: "null", fields: "null"},
		{name: "missing previous", fields: strings.Split(colourPublication, `,"previous"`)[0] + `}`},
		{name: "previous is not null or a link", fields: swap(`{"decision":"keel:42:design#1","basis":72}`, `false`)},
		{name: "blank document", fields: swap(`"keel:design:42"`, `" \t\ufeff"`)},
		{name: "nonstring document", fields: swap(`"keel:design:42"`, `1`)},
		{name: "unsafe display number", fields: swap(`"number":2`, `"number":9007199254740992`)},
		{name: "missing display number", fields: swap(`"number":2,`, ``)},
		{name: "fractional display number", fields: swap(`"number":2`, `"number":1.5`)},
		{name: "zero display number", fields: swap(`"number":2`, `"number":0`)},
		{name: "missing body", fields: swap(`"body":{"start":154,"end":206},`, ``)},
		{name: "missing start", fields: swap(`"start":154,`, ``)},
		{name: "missing end", fields: swap(`,"end":206`, ``)},
		{name: "string endpoint", fields: swap(`154`, `"154"`)},
		{name: "negative start", fields: swap(`154`, `-1`)},
		{name: "empty body", fields: swap(`206`, `154`)},
		{name: "overflowing body", fields: swap(`206`, `207`)},
		{name: "unsafe endpoint", fields: swap(`206`, `9007199254740992`)},
		{name: "split start surrogate", fields: swap(`154`, `183`)},
		{name: "split end surrogate", fields: swap(`206`, `183`)},
		{name: "noncanonical id", fields: swap(`design#1`, `design#01`)},
		{name: "missing subject", fields: swap(`keel:42:design#1`, `#1`)},
		{name: "missing suffix", fields: swap(`design#1`, `design`)},
		{name: "unsafe id suffix", fields: swap(`design#1`, `design#9007199254740992`)},
		{name: "id with NUL", fields: swap(`design#1`, `design\u0000#1`)},
		{name: "id with lone surrogate", fields: swap(`design#1`, `design\uD800#1`)},
		{name: "id with final newline", fields: swap(`design#1`, `design#1\n`)},
		{name: "id with subject newline", fields: swap(`design#1`, `design\u2028x#1`)},
		{name: "missing previous basis", fields: swap(`,"basis":72`, ``)},
		{name: "unsafe previous basis", fields: swap(`72`, `9007199254740992`)},
		{name: "zero previous basis", fields: swap(`72`, `0`)},
		{name: "zero basis", decision: strings.Replace(colourDecision, `88`, `0`, 1), fields: colourPublication},
		{name: "unsafe basis", decision: strings.Replace(colourDecision, `88`, `9007199254740992`, 1), fields: colourPublication},
		{name: "no string text", text: `null`, fields: colourPublication},
		{name: "lone surrogate outside body", text: strings.Replace(colourText, `Colour`, `\ud800olour`, 1), fields: colourPublication},
		{name: "lone surrogate inside body", text: strings.Replace(colourText, `Blue`, `\uDFFFlue`, 1), fields: colourPublication},
		{name: "invalid raw UTF-8", text: strings.Replace(colourText, `Blue`, "\xfflue", 1), fields: colourPublication},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decision, source, fields := tc.decision, tc.text, tc.fields
			if decision == "" {
				decision = colourDecision
			}
			if source == "" {
				source = colourText
			}
			if fields != "" {
				fields = `,"publication":` + fields
			}
			d := readPublicationDetail(t, decision, source, fields).Row
			if p, ok := d.Publication(); ok || d.HasText != (source != "null") || d.Status != "open" {
				t.Fatalf("malformed evidence changed the ordinary detail: %+v (%v), row %+v", p, ok, d)
			}
			if d.HasText && d.Basis != 0 {
				m := Model{Inbox: []Decision{d}, Decisions: []Decision{d}, Choices: []Choice{{Decision: d.Ref, ID: "approve"}}}
				if _, ok := m.Review(d.Ref, "approve", nil); !ok {
					t.Fatal("optional field changed ordinary answer eligibility")
				}
			}
		})
	}
}
