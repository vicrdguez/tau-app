package main

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/local"
)

func TestDemoDocumentsReopenPhone(t *testing.T) {
	t.Run("Start", func(t *testing.T) {
		o := demoOptions(t)
		p := mountPhone(t, o, 390, 780)
		defer func() { p.Close() }()
		tap(t, p, "New conversation")
		visible(t, p, "Project: render-core", "Workflow: w1")
		phoneDraftValue(t, p, "First message editor", "")
		tap(t, p, "Select start project")
		tap(t, p, "notes-cli")
		visible(t, p, "Model: anthropic/claude-sonnet-4-5")
		const first = "Keep this first message."
		replaceField(t, p, "First message editor", first)
		requirePhoneDocument(t, o.Server, local.Start, `{"lastProject":"render-core","lastWorkflow":{"forecasts":{"workflow":"w2"},"notes-cli":{"model":"anthropic/claude-sonnet-4-5"},"render-core":{"workflow":"w1"}},"startDraft":null,"drafts":{"notes-cli":{"choice":{"model":"anthropic/claude-sonnet-4-5"},"text":"Keep this first message."}}}`)
		p.Close()

		p = mountPhone(t, o, 390, 780)
		tap(t, p, "New conversation")
		phoneDraftValue(t, p, "First message editor", "")
		tap(t, p, "Select start project")
		tap(t, p, "notes-cli")
		phoneDraftValue(t, p, "First message editor", first)
	})

	t.Run("Composer", func(t *testing.T) {
		o := demoOptions(t)
		setPhoneSetting(t, o.Profile, []string{"last_project"}, "notes-cli")
		p := mountPhone(t, o, 390, 780)
		defer func() { p.Close() }()
		tap(t, p, "Conversation notes-cli #4")
		phoneDraftValue(t, p, "Message", "")
		if p.HasText("Couldn't read the saved message") {
			t.Fatal("phone treated the desktop format as a read error")
		}
		p.Close()

		// The stock draft is empty. A nonempty legacy value distinguishes
		// ignoring the desktop draft from silently importing it.
		if err := o.Server.Write(local.ComposerDrafts, []byte(`{"notes-cli/4":"Desktop text"}`)); err != nil {
			t.Fatal(err)
		}
		p = mountPhone(t, o, 390, 780)
		tap(t, p, "Conversation notes-cli #4")
		phoneDraftValue(t, p, "Message", "")
		replaceField(t, p, "Message", "Phone text")
		requirePhoneDocument(t, o.Server, local.ComposerDrafts, `{"drafts":[{"target":{"Project":"notes-cli","ID":4},"text":"Phone text"}]}`)
		p.Close()

		p = mountPhone(t, o, 390, 780)
		tap(t, p, "Conversation notes-cli #4")
		phoneDraftValue(t, p, "Message", "Phone text")
	})

	t.Run("Notes", func(t *testing.T) {
		o := demoOptions(t)
		before := readPhoneNoteFields(t, o.Server)
		p := mountPhone(t, o, 390, 780)
		defer func() { p.Close() }()
		openDemoPhoneNotes(t, p)
		if p.HasText("Your notes · on this phone") {
			t.Fatal("phone adopted the fixture's unbound notes")
		}
		tap(t, p, "Add note")
		tap(t, p, "Whole document")
		typePhoneNote(t, p, "Keep this note on my phone.")
		tap(t, p, "Save note")
		after := readPhoneNoteFields(t, o.Server)
		const unbound = "render-core/w1:3:design#2"
		var compact bytes.Buffer
		if err := json.Compact(&compact, before[unbound]); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after[unbound], compact.Bytes()) || len(after["phoneDrafts"]) == 0 {
			t.Fatalf("phone note did not retain the unbound seed alongside its own draft: %s", after)
		}
		p.Close()

		p = mountPhone(t, o, 390, 780)
		openDemoPhoneNotes(t, p)
		visible(t, p, "Your notes · on this phone", "Keep this note on my phone.")
	})
}

func TestDemoDocumentsPhoneKeepsUnreadableDrafts(t *testing.T) {
	o := demoOptions(t)
	setPhoneSetting(t, o.Profile, []string{"last_project"}, "notes-cli")
	// Valid JSON at the storage boundary, but not the phone's document shapes.
	bad := map[local.Document]string{
		local.Start: `{"drafts":17}`, local.ComposerDrafts: `{"drafts":17}`, local.Notes: `{"phoneDrafts":null}`,
	}
	for doc, raw := range bad {
		if err := o.Server.Write(doc, []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	p := mountPhone(t, o, 390, 780)
	defer p.Close()
	tap(t, p, "New conversation")
	visible(t, p, "Couldn't read your start draft on this phone.")
	replaceField(t, p, "First message editor", "New first message")
	visible(t, p, "Couldn't save your start draft on this phone.")
	p.Key(0, ui.KeyBack)
	tap(t, p, "Conversation notes-cli #4")
	visible(t, p, "Couldn't read the saved message on this phone.")
	replaceField(t, p, "Message", "New message")
	visible(t, p, "Couldn't save your message draft on this phone.")
	p.Key(0, ui.KeyBack)
	openDemoPhoneNotes(t, p)
	visible(t, p, "Couldn't read notes on this phone. Existing drafts haven't been changed.")
	if _, ok := p.Find("Add note"); ok {
		t.Fatal("unreadable notes left the note editor available")
	}
	for doc, raw := range bad {
		requirePhoneDocument(t, o.Server, doc, raw)
	}
}

func phoneDraftValue(t *testing.T, p *ui.Tester, label, want string) {
	t.Helper()
	tap(t, p, label)
	if got := p.TextInputState(); !got.Active || got.Text != want {
		t.Fatalf("%s = %q, want %q (active: %t)", label, got.Text, want, got.Active)
	}
}

func openDemoPhoneNotes(t *testing.T, p *ui.Tester) {
	t.Helper()
	tap(t, p, "Review the design, render-core #3")
	p.Advance(60 * time.Millisecond)
	visible(t, p, "render-core · w1:3:design#2")
}

func readPhoneNoteFields(t *testing.T, server local.Server) map[string]json.RawMessage {
	t.Helper()
	raw, err := server.Read(local.Notes)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func requirePhoneDocument(t *testing.T, server local.Server, doc local.Document, want string) {
	t.Helper()
	if got, err := server.Read(doc); err != nil || string(got) != want {
		t.Fatalf("%s = %q (%v), want %q", doc, got, err, want)
	}
}
