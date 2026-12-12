//go:build e2e

package e2e

import (
	"fmt"
	"testing"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

func TestNativePairedProjectsHints(t *testing.T) {
	s := newServer(t)
	wire := observe(t, s.URL)
	peer := dial(t, s, s.URL, "hint-project-peer")
	peer.until("paired project setup", func(m *client.Model) bool { return m.WriteReady() })
	for _, project := range []client.ProjectID{"atlas", "boreal"} {
		peer.write(client.Bind{Project: project, Workdir: s.Home})
	}
	w := launchPairedWindow(t, s, wire.URL, "hint-project-window", local.SettingEdit{Path: []string{"motion"}, Value: false})
	w.Run("press", w.Element(`[button] "Projects"`), "--settle")
	w.Visible("Projects list")
	w.Visible(`[listItem] "atlas ·`)
	w.Visible(`[listItem] "boreal ·`)
	w.Key("g", "g")
	const label = "boreal ·"
	from := w.paintRow("listItem", label, "projects-before")
	focus := w.Focused()
	mark := wire.callMark()
	w.Key("g", "s")
	w.Visible(`[text] "HINT"`)
	from.mustChange(t, w.paintRow("listItem", label, "projects-labels"), "boreal's label did not paint")
	w.Key("Enter", "y") // neither may act while the label overlay owns input
	w.Visible(`[text] "HINT"`)
	w.Key("Escape")
	w.noVisible(`[text] "HINT"`)
	from.mustMatch(t, w.paintRow("listItem", label, "projects-cancel"), "cancelling hints moved the cursor")
	w.Key("g", "s")
	w.Visible(`[text] "HINT"`)
	typeKeySequence(t, w, "s") // second painted row, not a click on its accessibility action
	w.noVisible(`[text] "HINT"`)
	w.Visible("Projects list")
	land := w.paintRow("listItem", label, "projects-landed")
	from.mustChange(t, land, "completing the label did not paint the cursor on boreal")
	if focus == "" || w.Focused() != focus {
		t.Fatal("hint selection took focus from the Projects list")
	}
	w.Key("Ctrl+o")
	from.mustMatch(t, w.paintRow("listItem", label, "projects-back"), "Ctrl+o did not return to atlas")
	w.Key("Ctrl+i")
	land.mustMatch(t, w.paintRow("listItem", label, "projects-forward"), "Ctrl+i did not return to boreal")
	w.Visible(`[group] "Peek"`)
	w.Visible(fmt.Sprintf(`[text] %q`, s.Home)) // full path in the settled wide preview
	w.noVisible("· a path on the server")       // still not the Project page
	wire.assertNoActionAfter(t, mark)
	w.Key("Enter")
	w.Visible(`[text] "boreal"`)
	w.Visible("· a path on the server")
}

func TestNativePairedComposerHints(t *testing.T) {
	s := newServer(t)
	releaseCreate := make(chan struct{})
	wire := observe(t, s.URL, releaseCreate)
	peer := dial(t, s, s.URL, "hint-composer-peer")
	peer.until("paired composer setup", func(m *client.Model) bool { return m.WriteReady() })
	peer.write(client.Bind{Project: "hint-editor", Workdir: s.Home})
	w := launchPairedWindow(t, s, wire.URL, "hint-composer-window", local.SettingEdit{Path: []string{"motion"}, Value: false})
	w.Visible(`[button] "bare agent, echo"`)
	const sent = "First native hint turn."
	const reply = "echo: " + sent
	const draft = "Do not send this café draft 🙂."
	const composer = `[textField] "Composer"`
	w.Run("type", sent, "--settle")
	w.Key("CmdOrCtrl+Enter")
	w.Visible("starting…")
	assertField(t, w, startField, sent, false)
	w.noVisible(composer)
	w.Key("CmdOrCtrl+Enter")
	w.Visible("starting…")
	w.noVisible(composer)
	close(releaseCreate)
	w.Visible(reply)
	if n := wire.callCountAfter("create", 0); n != 1 {
		t.Fatalf("native Start sent %d creates; want one confirmed create", n)
	}
	w.Key("Shift+g", "i")
	w.Run("type", draft, "--settle")
	w.Key("Escape")
	w.Visible(`[text] "NORMAL"`)
	assertField(t, w, composer, draft, true)
	mark := wire.callMark()
	focus := w.Focused()
	from := w.paintRow("text", reply, "composer-before")
	typeKeySequence(t, w, "gs")
	w.Visible(`[text] "HINT"`)
	from.mustChange(t, w.paintRow("text", reply, "composer-labels"), "transcript label did not paint")
	w.Key("Escape")
	w.noVisible(`[text] "HINT"`)
	w.Visible(`[text] "NORMAL"`)
	assertField(t, w, composer, draft, true)
	from.mustMatch(t, w.paintRow("text", reply, "composer-cancel"), "Escape moved the transcript cursor")
	typeKeySequence(t, w, "gs")
	w.Visible(`[text] "HINT"`)
	typeKeySequence(t, w, "a") // first transcript stop; the paired reply is the departure
	w.noVisible(`[text] "HINT"`)
	w.Visible(`[text] "NORMAL"`)
	assertField(t, w, composer, draft, true)
	land := w.paintRow("text", reply, "composer-landed")
	from.mustChange(t, land, "physical label did not move from the reply to the first transcript stop")
	w.Key("Ctrl+o")
	from.mustMatch(t, w.paintRow("text", reply, "composer-back"), "Ctrl+o did not restore the reply cursor")
	if focus == "" || w.Focused() != focus {
		t.Fatal("hints and the return jump took focus from the native Composer editor")
	}
	wire.assertNoActionAfter(t, mark)
	w.Key("CmdOrCtrl+Enter")
	w.Visible("echo: " + draft)
	w.Visible(composer)
	if n := wire.callCountAfter("input", mark); n != 1 {
		t.Fatalf("explicit Composer send issued %d input calls; want one", n)
	}
}
