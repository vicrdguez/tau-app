//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

// A workflow inbox row is not enough: the real window must render its basis
// and readback, keep focus as the server changes, and record exactly the pick
// confirmed in that readback. A raw answer request cannot satisfy this test.
func TestNativeWorkflowReadback(t *testing.T) {
	s := sharedServer
	wire := observe(t, s.URL)
	a := dial(t, s, s.URL, "watcher")
	a.until("authenticated watcher", func(m *client.Model) bool { return m.InboxLive() && m.WriteReady() })
	const project = "decision-journey"
	a.write(client.Bind{Project: project, Workdir: s.Home, Extensions: []client.ExtensionID{"w2"}})
	a.until("bound project is loaded", func(m *client.Model) bool {
		for _, p := range m.Projects {
			if p.ID == project {
				return true
			}
		}
		return false
	})
	a.ReadOptions(project)
	a.until("initial workflow option schema", func(m *client.Model) bool {
		for _, p := range m.Projects {
			if p.ID == project && p.OptionsAt.Present {
				return true
			}
		}
		return false
	})
	a.write(client.SetOptions{Project: project, Extension: "w2", Patch: map[string]client.Scalar{
		"model": {Kind: client.StringScalar, Text: fauxModel},
	}})
	a.until("refreshed W2 options show faux model and no validation errors", func(m *client.Model) bool {
		for _, p := range m.Projects {
			if p.ID != project || !p.OptionsAt.Present || len(p.OptionErrors) != 0 {
				continue
			}
			for _, option := range p.Options {
				if option.Key == (client.OptionKey{Extension: "w2", Name: "model"}) && option.Value.Text == fauxModel {
					return true
				}
			}
		}
		return false
	})
	const basis = "The acceptance run produces an answer."
	s.Script(t, forecast("acceptance", basis))
	ref := a.write(client.Start{Project: project, Workflow: "w2", Text: "Record the acceptance forecast."}).Started
	var decision client.Decision
	a.until("real W2 decision in live inbox", func(m *client.Model) bool {
		for _, d := range m.Inbox {
			if d.Conv == ref && d.Title == "Resolve forecast" && d.Status == "open" {
				decision = d
				return true
			}
		}
		return false
	})
	a.Watch(decision.Ref)
	a.until("Watch reads the W2 decision basis and choices", func(m *client.Model) bool {
		for _, d := range m.Decisions {
			if d.Ref == decision.Ref && d.Basis != 0 && d.HasText && strings.Contains(d.Text, basis) {
				decision = d
				return true
			}
		}
		return false
	})

	// Use the real motion preference to avoid tying this test to the float
	// spring. Readback still has to paint and wait its full 400 ms arm.
	w := launchPairedWindow(t, s, wire.URL, "window", local.SettingEdit{Path: []string{"motion"}, Value: false})
	w.Run("press", w.Element(`[button] "Home"`), "--settle")
	w.Wait("Resolve forecast")
	w.Run("click", w.Element(`[listItem] "Resolve forecast ·`), "--settle")
	w.Wait(basis)
	w.Key("Space", "a", "d")
	w.Wait("◆ ANSWER")
	w.Key("1")
	w.Visible(`[text] "send this answer"`)
	focus := w.Focused()
	s.Script(t, forecast("second", "Another forecast arrived during readback."))
	a.write(client.Start{Project: project, Workflow: "w2", Text: "Record the second forecast."})
	a.until("the watcher receives the new inbox frame while readback is open", func(m *client.Model) bool {
		return len(m.Inbox) == 2
	})
	w.Wait("2 open decisions") // the same live update reached the window
	w.Visible(`[text] "◆ ANSWER"`)
	if got := w.Focused(); focus == "" || got != focus {
		t.Fatalf("readback focus changed while server advanced: before %q, after %q", focus, got)
	}
	w.Key("Enter") // not a confirmation, even after the paint/arm
	// Start from the visible readback, not mere existence in the tree.
	// Allow the 400 ms arm and any erroneous Enter request time to arrive.
	time.Sleep(500 * time.Millisecond)
	wire.assertNoAnswer(t)
	w.Key("y")
	a.until("Watch reads back the same decision answered yes by the window", func(m *client.Model) bool {
		for _, d := range m.Decisions {
			if d.Ref == decision.Ref && d.Status == "answered" && d.By == "window" && d.Choice == "yes" && d.Basis == decision.Basis {
				return true
			}
		}
		return false
	})
	wire.assertAnswer(t, decision, "yes")
}

func forecast(key, basis string) map[string]any {
	return map[string]any{"tool": "record_forecast", "arguments": map[string]any{
		"key": key, "text": basis, "p": 0.75,
		"resolveBy": time.Now().Add(-time.Second).UnixMilli(), "rule": "A fresh confirmation records yes.",
	}}
}
