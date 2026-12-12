//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

func TestNativeReadbackClosedBasisVeto(t *testing.T) {
	s := newServer(t)
	wire := observe(t, s.URL)
	peer := dial(t, s, s.URL, "peer-veto") // distinct profile, outside the relay
	peer.until("live peer with write authority", func(m *client.Model) bool { return m.InboxLive() && m.WriteReady() })
	const project = "veto-journey"
	peer.write(client.Bind{Project: project, Workdir: s.Home, Extensions: []client.ExtensionID{"w2"}})
	peer.until("the veto project appears in the live catalogue", func(m *client.Model) bool {
		for _, p := range m.Projects {
			if p.ID == project {
				return true
			}
		}
		return false
	})
	peer.ReadOptions(project)
	peer.until("the initial W2 schema", func(m *client.Model) bool {
		for _, p := range m.Projects {
			if p.ID == project && p.OptionsAt.Present {
				return true
			}
		}
		return false
	})
	peer.write(client.SetOptions{Project: project, Extension: "w2", Patch: map[string]client.Scalar{
		"model": {Kind: client.StringScalar, Text: fauxModel},
	}})
	peer.until("the refreshed W2 options accept the faux model", func(m *client.Model) bool {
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
	const basis = "Keep the drawn basis until a person confirms."
	s.Script(t, forecast("veto", basis))
	ref := peer.write(client.Start{Project: project, Workflow: "w2", Text: "Record the forecast for the veto journey."}).Started
	var d client.Decision
	peer.until("the forecast's live decision", func(m *client.Model) bool {
		for _, row := range m.Inbox {
			if row.Conv == ref && row.Title == "Resolve forecast" && row.Status == "open" {
				d = row
				return true
			}
		}
		return false
	})
	peer.Watch(d.Ref)
	var review client.Review
	peer.until("the peer can review a real basis", func(m *client.Model) bool {
		var ok bool
		review, ok = m.Review(d.Ref, "no", nil)
		return ok && review.Decision().Basis > 0 && strings.Contains(review.Decision().Text, basis)
	})

	open := func(t *testing.T, device string) *window {
		t.Helper()
		w := launchPairedWindow(t, s, wire.URL, device, local.SettingEdit{Path: []string{"motion"}, Value: false})
		w.Run("press", w.Element(`[button] "Home"`), "--settle")
		w.Visible(`[listItem] "Resolve forecast ·`)
		w.Run("click", w.Element(`[listItem] "Resolve forecast ·`), "--settle")
		w.Visible(basis)
		return w
	}
	t.Run("note remains a local draft", func(t *testing.T) {
		w := open(t, "window-note")
		w.Key("Shift+g")
		reader := w.Focused()
		w.Key("Space", "m", "w")
		const base = "A note on this device only."
		const note = "A note on this device only café界🙂."
		assertField(t, w, `[textField] "Note"`, "", true)
		w.Run("type", base, "--settle")
		w.Key("Left")
		w.Run("type", " café界🙂", "--settle") // committed text, not OS preedit
		assertField(t, w, `[textField] "Note"`, note, true)
		w.Key("Escape") // Note Normal, still editing the same bound note
		from := w.paintRow("button", "not yet", "note-before")
		mark := wire.callMark()
		typeKeySequence(t, w, "gs")
		w.Visible(`[text] "HINT"`)
		from.mustChange(t, w.paintRow("button", "not yet", "note-labels"), "choice label did not paint while Note held focus")
		w.Key("Escape")
		w.noVisible(`[text] "HINT"`)
		assertField(t, w, `[textField] "Note"`, note, true)
		typeKeySequence(t, w, "gs")
		w.Visible(`[text] "HINT"`)
		typeKeySequence(t, w, "a")
		w.noVisible(`[text] "HINT"`)
		from.mustChange(t, w.paintRow("button", "not yet", "note-landed"), "painted hint did not move the reader cursor while editing a note")
		assertField(t, w, `[textField] "Note"`, note, true)
		wire.assertNoActionAfter(t, mark)
		w.Key("Escape")
		if reader == "" || w.Focused() != reader {
			t.Fatal("closing the note did not return native focus to Decision")
		}
		w.Visible("not sent")
		w.Visible(note)
		w.Run("press", w.Element(`[button] "Home"`), "--settle")
		w.Run("click", w.Element(`[listItem] "Resolve forecast ·`), "--settle")
		w.Visible(note)
		w.Visible("not sent")
		wire.assertNoAnswer(t)
	})
	t.Run("hint moves the Decision cursor without answering", func(t *testing.T) {
		w := open(t, "window-decision-hint")
		w.Key("Shift+g")
		w.Visible(`[button] "not yet"`)
		from := w.paintRow("button", "not yet", "decision-before")
		focus := w.Focused()
		mark := wire.callMark()
		w.Key("g", "s")
		w.Visible(`[text] "HINT"`)
		from.mustChange(t, w.paintRow("button", "not yet", "decision-labels"), "Decision choice label did not paint")
		w.Key("Enter", "y")
		w.Visible(`[text] "HINT"`)
		typeKeySequence(t, w, "a") // first Decision stop, away from the last choice
		w.noVisible(`[text] "HINT"`)
		w.noVisible(`[text] "◆ ANSWER"`)
		w.Visible(basis)
		from.mustChange(t, w.paintRow("button", "not yet", "decision-landed"), "hint did not move away from the last choice")
		w.Key("Ctrl+o")
		from.mustMatch(t, w.paintRow("button", "not yet", "decision-back"), "Ctrl+o did not restore the Decision choice")
		if focus == "" || w.Focused() != focus {
			t.Fatal("hint and return jump moved native focus from Decision")
		}
		wire.assertNoActionAfter(t, mark)
	})
	w := open(t, "window-veto")
	focus := w.Focused()
	w.Key("Space", "a", "d")
	w.Wait("◆ ANSWER")
	// The choice and y arrive in one native input burst. The new pick
	// hasn't been painted. This checks the actual veto, not OS timing.
	w.Run("key", "1", "y", "--settle")
	w.Visible("read it first")
	w.Visible(`[text] "◆ ANSWER"`)
	w.Visible(fmt.Sprintf("entry %d ·", review.Decision().Basis))
	w.Key("Enter")
	w.Run("click", w.Element(`[group] "Press Y to send this answer"`), "--settle")
	w.Visible("press y to send this answer")
	wire.assertNoAnswer(t)

	// Independently record the conflicting pick at the genuine host. Once
	// the veto is visible, even a fresh y is powerless in the reply float.
	if id := peer.Answer(review); id == "" {
		t.Fatal("the other paired device could not send its reviewed answer")
	}
	peer.until("the conflicting answer was recorded", func(m *client.Model) bool {
		for _, row := range m.Decisions {
			if row.Ref == d.Ref && row.Status == "answered" && row.Choice == "no" && row.By == "peer-veto" {
				return true
			}
		}
		return false
	})
	w.Visible("◇ NOT RECORDED")
	w.Visible("your choice yes and your 0 notes were not sent")
	w.Key("y", "Escape")
	w.Visible(basis)
	if focus == "" || w.Focused() != focus {
		t.Fatal("closing the vetoed readback did not restore native Decision focus")
	}
	wire.assertNoAnswer(t)
}
