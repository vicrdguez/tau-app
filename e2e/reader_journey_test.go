//go:build e2e

package e2e

import "testing"

func TestNativeSidebarPeekDoesNotOpenStage(t *testing.T) {
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	w.Key("Escape")
	typeKeySequence(t, w, "K")
	w.Visible("No item to peek")
	w.noVisible(`[text] "PEEK"`)
	assertField(t, w, startField, "", true)
	w.Key("Ctrl+h")
	if w.Focused() != w.Element(`[group] "Sidebar"`) {
		t.Fatal("sidebar did not get the keys from Start Normal mode")
	}
	w.Key("]", "g", "]", "g", "j") // first project heading, then its first conversation
	w.Key("Shift+k")
	w.Visible(`[text] "PEEK"`)
	w.Visible("last agent text")
	w.Visible(startField)
	w.Key("Escape")
	if w.Focused() != w.Element(`[group] "Sidebar"`) {
		t.Fatal("closing Peek did not restore the sidebar focus")
	}
	w.Key("Enter")
	w.Visible(`[textField] "Composer"`)
	w.Visible("Port the config loader from JSON to TOML")
}

func TestNativeConversationRenameAndFold(t *testing.T) {
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	// The recording renames this conversation on its open stream. A
	// stale first-input label must not survive in the sidebar or reader.
	w.Run("press", w.Element(`[button] "Timeline"`), "--settle")
	const event = `[listItem] "The design is ready for review. · render-core · #3"`
	w.Visible(event)
	w.Run("click", w.Element(event), "--settle")
	w.Visible(`[textField] "Composer"`)
	w.Visible(`[button] "NDJSON event log export #3"`)
	w.Visible(`[text] "NDJSON event log export"`)

	w.Key("g", "g")
	w.Key("z", "Shift+r")
	w.Visible("export async function emit")
	w.Key("z", "Shift+m")
	w.Run("wait", "--text", "export async function emit", "--gone", "--timeout", "6s")
	w.Visible(`[textField] "Composer"`)
}
