//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

func TestNativeDemoDecisionAndSidebar(t *testing.T) {
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	w.Run("press", w.Element(`[button] "Home"`), "--settle")
	w.Visible(`[text] "Needs you"`)
	w.Visible("new for you")
	w.Run("click", w.Element(`[listItem] "Review the design · render-core · #3 · #2`), "--settle")
	w.Visible("NDJSON export of the event log")
	w.Visible("Earlier: #1 revise · 2 notes")
	w.Key("Ctrl+h")
	w.Key("Space", "a", "d")
	if strings.Contains(w.Run("snapshot", "--full"), `"READBACK"`) {
		t.Fatal("sidebar keys opened an answer readback")
	}
	w.Key("Ctrl+l", "Shift+g", "k")
	focus := w.Focused()
	w.Key("Space", "a", "d")
	w.Wait("READBACK")
	w.Key("1")
	w.Visible("send this answer")
	w.Key("Escape")
	w.Run("wait", "--text", "READBACK", "--gone", "--timeout", "6s")
	if focus == "" || w.Focused() != focus {
		t.Fatal("closing readback did not restore the decision reader's focus")
	}
}

func TestNativeProjectAndCommands(t *testing.T) {
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	w.Run("press", w.Element(`[button] "Projects"`), "--settle")
	w.Visible("Projects list")
	w.Run("click", w.Element(`[listItem] "render-core ·`), "--settle")
	w.Visible("· a path on the server")
	w.Visible(`/home/vrod/src/render`)
	w.Visible(`"websearch"`)
	w.Visible(`"designer"`)
	w.Key("Space", "p", "b")
	w.Visible("Bind a project")
	assertField(t, w, `[textField] "name"`, "", true)
	w.Run("type", "native-cancelled-bind", "--settle")
	assertField(t, w, `[textField] "name"`, "native-cancelled-bind", true)
	w.Key("Tab")
	assertField(t, w, `[textField] "working directory"`, "", true)
	w.Key("Escape", "Escape")
	w.Run("wait", "--text", "Bind a project", "--gone", "--timeout", "6s")
	w.Visible(`/home/vrod/src/render`)

	w.Run("press", w.Element(`[button] "Switch to tau-paper"`), "--settle")
	w.Run("press", w.Element(`[button] "Switch to tau-ink"`), "--settle")
	w.Key("CmdOrCtrl+k")
	assertField(t, w, `[textField] "Filter commands"`, "", true)
	w.Run("type", "theme", "--settle")
	w.Visible("cycle theme")
	w.Key("Enter")
	w.Visible("· a path on the server")
	w.Key("CmdOrCtrl+,")
	assertField(t, w, `[textField] "Filter settings"`, "", true)
	w.Visible("tau-paper")
	w.Run("type", "motion", "--settle")
	assertField(t, w, `[textField] "Filter settings"`, "motion", true)
	w.Visible(`"on"`)
	w.Key("Enter")
	w.Visible(`"off"`)
	w.Key("Escape")
	w.Visible("· a path on the server")
	w.Key("Space", "h")
	w.Visible("cycle theme") // which-key is observed, not slept for
	w.Key("Escape")
	w.Visible("· a path on the server")
}
