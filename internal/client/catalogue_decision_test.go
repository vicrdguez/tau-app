package client

import (
	"encoding/json"
	"testing"
	"time"
)

func TestFA9_FixtureFaultRefreshesShownContinuationAndStopsPeriodicReadAtTerminal(t *testing.T) {
	s := sessionHarness(t)
	inbox := s.ready()
	inbox.frame(t, fixture(t, "streams", "inbox", "first"))
	// One project keeps the expected faults read unambiguous; use the
	// recorded project's id and its exact faults / decision envelopes.
	s.take("projects").reply([]byte(`{"result":{"items":[{"project":"render-core"}]}}`))
	s.take("faults").reply([]byte(`{"result":{"items":[]}}`))

	ref := DecisionRef{"render-core", "w1:6:design#1"}
	terminal := fixture(t, "calls", "decision", "render-core/w1:6:design#1")
	var active struct{ Result map[string]json.RawMessage }
	if err := json.Unmarshal(terminal, &active); err != nil {
		t.Fatal(err)
	}
	active.Result["then"] = json.RawMessage(`{"status":"running"}`)
	running, err := json.Marshal(active)
	if err != nil {
		t.Fatal(err)
	}
	takeShown := func() *exchange {
		t.Helper()
		x := s.take("decision")
		if x.req.key.decision != ref {
			t.Fatalf("read %v, not shown decision %v", x.req.key.decision, ref)
		}
		return x
	}

	s.Watch(ref)
	takeShown().reply(running)
	s.SetFocused(false)
	s.SetFocused(true)
	s.take("faults").reply(fixture(t, "calls", "faults render-core"))
	// The fault response names exactly this shown decision, before
	// the 30-second continuation timer has advanced at all.
	takeShown().reply(running)

	s.advance(29*time.Second + 999*time.Millisecond)
	s.none("decision")
	inbox.emit(streamHeartbeat{})
	s.advance(time.Millisecond)
	takeShown().reply(terminal)
	d, ok := decisionByRef(s.model.Decisions, ref)
	if !ok || d.Then.Status != "terminal" || d.Then.Outcome != "faulted" {
		t.Fatalf("continuation detail did not follow the real fixture: %+v", d.Then)
	}
	s.advance(30 * time.Second)
	s.none("decision")
}
