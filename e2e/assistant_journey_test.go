//go:build e2e

package e2e

import (
	"testing"

	"tau/internal/client"
	"tau/internal/local"
)

func TestNativeAssistant(t *testing.T) {
	s := newServer(t)
	// Use authenticated discovery, not a binary version or a failed UI lookup,
	// to distinguish an older server from a broken Assistant entry.
	a := dial(t, s, s.URL, "assistant-capabilities")
	a.until("authenticated server handshake", func(m *client.Model) bool {
		return m.HandshakeAt.Present && m.WriteReady()
	})
	supported := a.model.Capabilities.ServerChat
	t.Logf("authenticated server advertises Tau Assistant: %t", supported)

	wire := observe(t, s.URL)
	w := launchPairedWindow(t, s, wire.URL, "assistant-window", local.SettingEdit{Path: []string{"motion"}, Value: false})
	const (
		entry    = `[button] "Tau Assistant"`
		back     = `[button] "Back"`
		composer = `[textField]`
	)
	w.Run("press", w.Element(`[button] "Home"`), "--settle")
	w.Visible(`[heading] "Nothing needs you"`)
	w.Visible("No projects yet")
	wire.requireCalls(t, "pair", "inbox", "projects")
	w.Visible(entry)
	w.Run("press", w.Element(entry), "--settle")

	if !supported {
		w.Visible("Update the server to use Tau Assistant")
		w.Run("press", w.Element(back), "--settle")
		w.Visible(`[heading] "Nothing needs you"`)
		w.Visible("No projects yet")
		wire.assertNoActionAfter(t, 0)
		for _, call := range []string{"serverChat", "open", "history"} {
			if n := wire.callCountAfter(call, 0); n != 0 {
				t.Errorf("unsupported Assistant made %d %s requests, want none", n, call)
			}
		}
		return
	}

	const choose = `[button] "Choose a shared model"`
	w.Visible(choose)
	w.Run("press", w.Element(choose), "--settle")
	w.Visible(fauxModel)
	w.Run("press", w.Element(`[button] "Faux echo"`), "--settle")
	w.Visible("Faux echo")

	const (
		prompt = "Why do walks help me think?"
		reply  = "A change of scene makes room for new ideas."
		draft  = "What about a walk after lunch?"
	)
	s.Script(t, reply)
	w.Visible(composer)
	w.Run("click", w.Element(composer), "--settle")
	w.Run("type", prompt, "--settle")
	w.Key("CmdOrCtrl+Enter")
	w.Visible(reply)

	w.Run("click", w.Element(composer), "--settle")
	w.Run("type", draft, "--settle")
	assertField(t, w, composer, draft, true)
	w.Run("press", w.Element(back), "--settle")
	w.Visible(`[heading] "Nothing needs you"`)
	w.Visible("No projects yet")
	w.noVisible(reply)
	w.Run("press", w.Element(entry), "--settle")
	w.Visible(prompt)
	w.Visible(reply)
	assertField(t, w, composer, draft, true)
	// The transcript and draft can render from cache while the watch opens.
	w.Run("wait", "--text", "Tau Assistant stream is down", "--gone", "--timeout", "6s")

	// The transparent relay watches the desktop only. A kept draft must not
	// produce a second input, and this chat must never bind or create a
	// project conversation or make attachment calls.
	for _, call := range []string{"setModel", "input"} {
		if n := wire.callCountAfter(call, 0); n != 1 {
			t.Errorf("native Assistant made %d %s requests, want one", n, call)
		}
	}
	wire.requireCalls(t, "serverChat", "open")
	wire.mu.Lock()
	var opens []observedCall
	for _, call := range wire.calls {
		if call.name == "open" {
			opens = append(opens, call)
		}
	}
	wire.mu.Unlock()
	if len(opens) == 0 || opens[0].Project != "@tau" || opens[0].Conversation == 0 {
		t.Fatalf("Assistant did not open a resolved @tau address: %+v", opens)
	}
	ref := client.ConvRef{Project: opens[0].Project, ID: opens[0].Conversation}
	view, cold := assertColdOpen(t, ref, opens)
	if len(opens) != cold+1 || opens[cold].Project != ref.Project || opens[cold].Conversation != ref.ID || opens[cold].After == "" || opens[cold].EntryView != view {
		t.Fatalf("re-entry did not resume the same Assistant in the negotiated representation: %+v", opens)
	}
	t.Logf("Assistant cold open: %d attempt(s), entryView=%s (blank means omitted)", cold, view)
	wire.assertNoActionAfter(t, 0, "open", "setModel", "input")
	if n := wire.callCountAfter("getAttachment", 0); n != 0 {
		t.Errorf("native Assistant made %d attachment fetches, want none", n)
	}
}
