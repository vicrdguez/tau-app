package app

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/local"
)

func TestStartClipboardPhysical(t *testing.T) {
	profile, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	tt := startTester(t, profile, func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) })
	tt.Advance(150 * time.Millisecond)
	wantCopy := func(text string) {
		t.Helper()
		tt.SetClipboard("unchanged")
		editorTypeKey(tt, 0, ui.KeySpace, " ", false)
		editorTypeKey(tt, 0, ui.KeyY, "y", false)
		if got := tt.Clipboard(); got != text {
			t.Errorf("clipboard = %q, want %q", got, text)
		}
	}
	before, err := server.Read(local.Outbox)
	if err != nil {
		t.Fatal(err)
	}
	// In Insert the physical keys must type, not copy. Seed a draft
	// via native input, with a line above and below the yank target.
	tt.Type("αβ\né界🙂x\n終")
	wantCopy("unchanged")
	draft := "αβ\né界🙂x\n終 y"
	assertStartField(t, tt, draft)
	tt.Key(0, ui.KeyEscape)
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	editorTypeKey(tt, 0, ui.Key0, "0", false)
	editorTypeKey(tt, 0, ui.KeyL, "l", false) // on 界, not at the start or end of the line
	wantCopy("é界🙂x\n")
	// Select backwards from 界 to é; exact directed character range.
	editorTypeKey(tt, 0, ui.KeyV, "v", false)
	editorTypeKey(tt, 0, ui.KeyH, "h", false)
	wantCopy("é界")
	// Extend the same selection after copying, across a line boundary.
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	wantCopy("αβ\né界")
	tt.Key(0, ui.KeyEscape)
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	editorTypeKey(tt, ui.Shift, ui.KeyV, "V", false)
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	wantCopy("é界🙂x\n終 y\n")
	assertStartField(t, tt, draft)
	assertStartDraft(t, server, "render-core", draft)

	// A float owns the keys from the first press; it cannot copy the
	// Start draft behind it. Nothing above should have sent a write.
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Alt, ui.KeyP)
	if !tt.Focused("Filter projects") {
		t.Fatal("Start project picker did not take the keyboard")
	}
	wantCopy("unchanged")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(time.Second)
	assertStartField(t, tt, draft)
	if after, err := server.Read(local.Outbox); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("Start yank changed the persistent outbox: %v", err)
	}
}

func assertStartField(t *testing.T, tt *ui.Tester, value string) {
	t.Helper()
	f, ok := tt.AccessByRole(ui.RoleTextField, startPrompt)
	if !ok || !tt.Focused(startPrompt) || f.Value != value {
		t.Fatalf("expected focused Start field with %q, got %+v", value, f)
	}
}
