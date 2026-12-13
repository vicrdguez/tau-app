package client

import (
	"strings"
	"testing"
)

func TestWriteCallShapesAndExplicitOptionReset(t *testing.T) {
	ref := ConvRef{"notes-cli", 4}
	cases := []struct {
		write Write
		call  string
		body  string
	}{
		{InputWrite{Conv: ref, Text: "name\n", Mode: Steer}, "input", `{"project":"notes-cli","conversation":4,"text":"name\n","requestId":"r-REQUEST","whenBusy":"steer"}`},
		{Continue{Conv: ref}, "continue", `{"project":"notes-cli","conversation":4,"requestId":"r-REQUEST"}`},
		{SetOptions{Project: ref.Project, Extension: "x", Patch: map[string]Scalar{"unset": {Kind: NullScalar}, "off": {Kind: BoolScalar}, "n": {Kind: NumberScalar, Number: "9007199254740993"}, "name": {Kind: StringScalar, Text: "café"}}}, "setOptions", `{"project":"notes-cli","extension":"x","patch":{"n":9007199254740993,"name":"café","off":false,"unset":null}}`},
		{Bind{Project: "scratch", Workdir: "/work/notes-cli"}, "bind", `{"project":"scratch","workdir":"/work/notes-cli","extensions":[]}`},
		{AddExtensions{Project: ref.Project, Extensions: []ExtensionID{"x", "y"}}, "addExtensions", `{"project":"notes-cli","extensions":["x","y"]}`},
		{RemoveExtensions{Project: ref.Project, Extensions: []ExtensionID{"x"}}, "removeExtensions", `{"project":"notes-cli","extensions":["x"]}`},
	}
	for _, tc := range cases {
		t.Run(tc.call, func(t *testing.T) {
			p := mustDecode[Pending](t)(encodeWrite(tc.write, "w-REQUEST", writeTestTime))
			if p.Kind != tc.call || p.body != tc.body {
				t.Fatalf("expected %s %s, got %s %s", tc.call, tc.body, p.Kind, p.body)
			}
		})
	}
}

func TestFA6_FaultedRecordedAnswerRequiresNewReadbackAndPinnedContinuation(t *testing.T) {
	s, _ := writeTestServer(t)
	ref := DecisionRef{"render-core", "w1:6:design#1"}
	m := fixtureReviewModel(t, ref)
	o := newWriteOutbox(s)
	raw := fixtureAt(t, "calls", "decision", "render-core/w1:6:design#1")
	review, ok := m.recordedReview(decodeAnswerEvidence(ref.Project, parseWireReply(raw)))
	if !ok || review.Decision().Then.Outcome != "faulted" || review.Pick() != "approve" {
		t.Fatal("did not pin the faulted record's exact answer")
	}
	m.Decisions[0].Continuation++
	if _, es, err := o.answer(m, review, writeTestTime, true); err == nil || len(es) != 0 {
		t.Fatal("stale fault confirmation restarted work")
	}
	m.Decisions[0] = review.Decision()
	_, es, err := o.answer(m, review, writeTestTime, true)
	if err != nil {
		t.Fatal(err)
	}
	c := persistedCall(t, s, es, "answer")
	if !strings.Contains(c.body, `"choice":"approve","annotations":[]`) {
		t.Fatalf("did not resend original record: %s", c.body)
	}
}
