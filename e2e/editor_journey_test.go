//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

const startField = `[textField] "What do you want to work on?"`

func TestNativeStartEditorFocus(t *testing.T) {
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	assertField(t, w, startField, "", true)
	w.Visible(`[text] "INSERT"`)

	// Insert committed multibyte text through the native text-input path,
	// then split the editor's implicit typing group with a physical arrow.
	w.Run("type", "é猫🙂", "--settle")
	w.Key("Left")
	w.Run("type", "界", "--settle")
	assertField(t, w, startField, "é猫界🙂", true)
	w.Key("Alt+p")
	w.Visible(`[text] "Choose a project"`)
	w.Visible(`[button] "render-core"`)
	assertField(t, w, `[textField] "Filter projects"`, "", true)
	assertField(t, w, startField, "é猫界🙂", false)
	w.Key("Escape")
	w.Visible(`[text] "INSERT"`)
	assertField(t, w, startField, "é猫界🙂", true)
	// The restored caret is between 界 and 🙂, not at either end.
	w.Run("type", "!", "--settle")
	assertField(t, w, startField, "é猫界!🙂", true)
	typeKeySequence(t, w, "jk")
	w.Visible(`[text] "NORMAL"`)
	assertField(t, w, startField, "é猫界!🙂", true)
	w.Key("CmdOrCtrl+z")
	assertField(t, w, startField, "é猫界🙂", true)
	w.Key("CmdOrCtrl+z")
	assertField(t, w, startField, "", true)
	w.Key("CmdOrCtrl+Shift+z")
	assertField(t, w, startField, "é猫界🙂", true)

	// A pending physical j must survive blur, and that Insert group must
	// close independently without hanging or crashing the native window.
	w.Run("type", "A", "--settle")
	w.Run("type", "jk", "--settle") // committed text is literal, not the physical escape chord
	assertField(t, w, startField, "é猫界🙂jk", true)
	typeKeySequence(t, w, "j")
	sidebar := w.Element(`[group] "Sidebar"`)
	w.Run("focus", sidebar, "--settle")
	if w.Focused() != sidebar {
		t.Fatal("native focus did not move from Start to Sidebar")
	}
	assertField(t, w, startField, "é猫界🙂jkj", false)
	w.Run("focus", w.Element(startField), "--settle")
	w.Key("CmdOrCtrl+z")
	assertField(t, w, startField, "é猫界🙂", true)
	w.Run("type", "A", "--settle") // leave an Insert session open for native shutdown
	w.Visible(`[text] "INSERT"`)
}

func TestNativeStartCreateOpensConversation(t *testing.T) {
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	assertField(t, w, startField, "", true)
	const submitted = "Design a `--since <entry>` flag for `tau export --events`, so an export can resume where the last one stopped."
	w.Run("type", submitted, "--settle")
	w.Key("Escape")
	typeKeySequence(t, w, " y")
	typeKeySequence(t, w, "i")
	w.Visible(`[text] "INSERT"`)
	w.Key("CmdOrCtrl+a")
	w.Run("type", "temporary replacement", "--settle")
	assertField(t, w, startField, "temporary replacement", true)
	w.Key("CmdOrCtrl+a", "CmdOrCtrl+v")
	assertField(t, w, startField, submitted+"\n", true)
	// The stock replay's create request matches the prompt without the
	// linewise clipboard separator. Restore those exact request bytes.
	w.Key("CmdOrCtrl+a")
	w.Run("type", submitted, "--settle")
	assertField(t, w, startField, submitted, true)
	w.Key("CmdOrCtrl+Enter")
	// Confirmed create replaces Start with Conversation. The sidebar ID
	// alone isn't proof we mounted that route or displayed its input.
	w.Visible(`[text] "#9"`)
	w.Visible(`[textField] "Composer"`)
	w.Visible("so an export can resume where the last one stopped.")
	w.Run("press", w.Element(`[button] "New"`), "--settle")
	assertField(t, w, startField, "", true)
	w.Visible(`[text] "INSERT"`)
}

// The CLI's key command does not generate text, and its type command does
// not generate key events. For the physical jk path, send both in a single
// documented input request to the same native window.
func typeKeySequence(t *testing.T, w *window, keys string) {
	t.Helper()
	conn, err := net.DialTimeout("unix", w.socket, 3*time.Second)
	if err != nil {
		t.Fatalf("connect to native input: %v", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var events []map[string]string
	for _, k := range keys {
		s, key := string(k), string(k)
		if s == " " {
			key = "Space"
		} else if 'A' <= k && k <= 'Z' {
			key = "Shift+" + strings.ToLower(s)
		}
		events = append(events, map[string]string{"type": "keyDown", "key": key},
			map[string]string{"type": "text", "text": s}, map[string]string{"type": "keyUp", "key": key})
	}
	if err := json.NewEncoder(conn).Encode(map[string]any{
		"id": 1, "method": "input", "params": map[string]any{"events": events},
	}); err != nil {
		t.Fatalf("send native keyboard input: %v", err)
	}
	var res struct{ Error *struct{ Code string } }
	if err := json.NewDecoder(conn).Decode(&res); err != nil || res.Error != nil {
		t.Fatal("native automation did not accept the keyboard sequence")
	}
	w.Run("wait")
}

// These assertions are for non-secret editors only. Connect observations
// deliberately do not include arbitrary snapshot lines in failures.
func assertField(t *testing.T, w *window, label, value string, focused bool) {
	t.Helper()
	for _, line := range strings.Split(w.Run("snapshot", "--full"), "\n") {
		if !strings.Contains(line, label) {
			continue
		}
		hasValue := strings.Contains(line, " value=")
		if strings.Contains(line, " focused") != focused || value == "" && hasValue ||
			value != "" && !strings.Contains(line, fmt.Sprintf(" value=%q", value)) {
			t.Fatalf("expected %s value=%q focused=%t; got %s", label, value, focused, line)
		}
		return
	}
	t.Fatalf("native window has no %s", label)
}
