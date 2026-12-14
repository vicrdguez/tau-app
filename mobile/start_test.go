package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tau/internal/local"
)

func TestPhoneStartWithSeededDemoProfile(t *testing.T) {
	o := demoOptions(t)
	p := mountPhone(t, o, 320, 700)
	tap(t, p, "New conversation")
	workChoice(t, p, "Workflow: w1")
	replaceField(t, p, "First message editor", "Investigate cold starts.")
	if p.HasText("Couldn't save") || p.HasText("Couldn't read") {
		t.Fatalf("Demo start didn't accept a draft: %v", p.Texts())
	}
	snapshot(t, p, "320-start-demo")
	p.Close()
	p = mountPhone(t, o, 320, 700)
	defer p.Close()
	tap(t, p, "New conversation")
	visible(t, p, "Workflow: w1")
	tap(t, p, "First message editor")
	if got := p.TextInputState().Text; got != "Investigate cold starts." {
		t.Fatalf("Demo didn't restore the start draft: %q", got)
	}
}

func TestPhoneStartChoiceAndDraft(t *testing.T) {
	h := newWorkPhone(t)
	p := h.mount(t, 320, 700)
	tap(t, p, "New conversation")
	visible(t, p, "Project: alpha")
	tap(t, p, "Start with")
	if p.HasText("Workflow: gone") || p.HasText("Workflow: tool") {
		t.Fatal("picker admitted a missing or non-workflow extension")
	}
	tap(t, p, "Workflow: keel")
	replaceField(t, p, "First message editor", "Inspect startup output.")
	tap(t, p, "Select start project")
	tap(t, p, "forecasts")
	visible(t, p, "Project: forecasts")
	tap(t, p, "Start conversation")
	h.noWrite(t, p)
	workChoice(t, p, "Model: fast")
	replaceField(t, p, "First message editor", "Plot the newest forecast.")
	p.Close()

	p = h.mount(t, 390, 780)
	tap(t, p, "New conversation")
	visible(t, p, "Project: alpha", "Workflow: keel")
	tap(t, p, "First message editor")
	if got := p.TextInputState().Text; got != "Inspect startup output." {
		t.Fatalf("alpha draft = %q", got)
	}
	tap(t, p, "Select start project")
	tap(t, p, "forecasts")
	visible(t, p, "Model: fast")
	tap(t, p, "First message editor")
	if got := p.TextInputState().Text; got != "Plot the newest forecast." {
		t.Fatalf("forecasts draft = %q", got)
	}
	p.SetInsets(26, 8, 275, 10)
	insidePhone(t, target(t, p, "Start conversation"), 390, 780, 275)
	snapshot(t, p, "390-start-keyboard")
	p.SetInsets(26, 8, 24, 10)
	snapshot(t, p, "390-start")
	h.removeModel.Store(true)
	h.client.RefreshCatalogue()
	awaitPhone(t, p, func() bool { return len(h.model.Models) == 1 })
	workAwaitText(t, p, "no longer available")
	tap(t, p, "Start conversation")
	h.noWrite(t, p)
	workChoice(t, p, "Model: other")
	tap(t, p, "Start conversation")
	create := workTake(t, p, h.calls, "create")
	create.check(t, "forecasts", 0, map[string]string{"model": "other", "workflow": ""})
	create.reply <- workRefused
	workAwaitText(t, p, "Start refused")
	tap(t, p, "First message editor")
	if got := p.TextInputState().Text; got != "Plot the newest forecast." {
		t.Fatalf("refusal lost draft: %q", got)
	}
}

func TestPhoneStartHandoffAndRecovery(t *testing.T) {
	for _, outcome := range []string{"accepted", "refused input", "no reply", "left before receipt", "could not save first input", "workflow options refused"} {
		t.Run(outcome, func(t *testing.T) {
			h := newWorkPhone(t)
			p := h.mount(t, 390, 780)
			tap(t, p, "New conversation")
			workChoice(t, p, "Workflow: keel")
			replaceField(t, p, "First message editor", "Do the work.")
			tap(t, p, "Start conversation")
			create := workTake(t, p, h.calls, "create")
			create.check(t, "alpha", 0, map[string]string{"workflow": "keel", "model": ""})
			workAwaitText(t, p, "Creating conversation")
			tap(t, p, "Start conversation") // a repeat tap cannot create a second one
			h.noWrite(t, p)
			if outcome != "no reply" {
				h.created.Store(true)
			}
			switch outcome {
			case "workflow options refused":
				create.reply <- `{"refused":{"code":"options_invalid","message":"workflow not configured","errors":[{"path":"/name","message":"missing"}]}}`
				workAwaitText(t, p, "Workflow options")
				h.noWrite(t, p)
				return
			case "no reply":
				create.reply <- "cut"
				// No reply means unknown, including after closing and reopening.
				workAwaitText(t, p, "No reply to start")
				tap(t, p, "Check project")
				workAwaitText(t, p, "Waiting for a refreshed conversation list")
				tap(t, p, "I checked · allow another start")
				visible(t, p, "Check project") // the pre-create list is not evidence
				h.created.Store(true)
				p.Advance(11 * time.Second)
				workAwaitText(t, p, "Created chat")
				awaitPhone(t, p, func() bool { return !p.HasText("Waiting for a refreshed conversation list") })
				h.noWrite(t, p)
				p.Close()
				p = h.mount(t, 390, 780)
				tap(t, p, "New conversation")
				workAwaitText(t, p, "No reply to start")
				tap(t, p, "Start conversation")
				h.noWrite(t, p)
				tap(t, p, "Check project")
				workAwaitText(t, p, "Created chat")
				workOpen(t, h, p, 77, workIdle)
				h.noWrite(t, p)
				tap(t, p, "Back")
				p.Advance(11 * time.Second)
				awaitPhone(t, p, func() bool { return !p.HasText("Waiting for a refreshed conversation list") })
				tap(t, p, "I checked · allow another start")
				visible(t, p, "Start conversation")
				h.noWrite(t, p) // acknowledgement must not create or resend anything
				return
			case "left before receipt":
				tap(t, p, "Back")
				// Reopen the same form before the receipt; it is not the initiating page.
				tap(t, p, "New conversation")
			case "could not save first input":
				path, saved := workDamageOutbox(t, h.dir)
				create.reply <- `{"result":{"conversation":77}}`
				workAwaitText(t, p, "alpha · #77")
				open := workTake(t, p, h.opens, "open")
				open.reply <- workIdle
				workAwaitText(t, p, "First message was not sent")
				h.noWrite(t, p)
				if err := os.WriteFile(path, saved, 0600); err != nil {
					t.Fatal(err)
				}
				tap(t, p, "Recover first message")
				tap(t, p, "Message")
				if got := p.TextInputState().Text; got != "Do the work." {
					t.Fatalf("recovered = %q", got)
				}
				h.noWrite(t, p)
				tap(t, p, "Send")
				workTake(t, p, h.calls, "input").check(t, "alpha", 77, map[string]string{"text": "Do the work."})
				return
			}
			create.reply <- `{"result":{"conversation":77}}`
			input := workTake(t, p, h.calls, "input")
			input.check(t, "alpha", 77, map[string]string{"text": "Do the work.", "whenBusy": ""})
			if outcome == "left before receipt" {
				visible(t, p, "Project: alpha")
				if p.HasText("alpha · #77") {
					t.Fatal("receipt hijacked another page")
				}
				input.reply <- workAccepted
				return
			}
			workAwaitText(t, p, "alpha · #77")
			open := workTake(t, p, h.opens, "open")
			open.check(t, "alpha", 77, nil)
			open.reply <- workIdle
			workAwaitText(t, p, "Sending message")
			if outcome == "accepted" {
				input.reply <- workAccepted
				workAwaitText(t, p, "Message accepted")
				if p.HasExactText("Queued") {
					t.Fatal("receipt alone was painted as a queue placement")
				}
			} else {
				input.reply <- workRefused
				workAwaitText(t, p, "Message refused")
				tap(t, p, "Open draft")
				tap(t, p, "Message")
				if got := p.TextInputState().Text; got != "Do the work." {
					t.Fatalf("recovered = %q", got)
				}
				h.noWrite(t, p)
				tap(t, p, "Send")
				workTake(t, p, h.calls, "input").check(t, "alpha", 77, map[string]string{"text": "Do the work."})
			}
			h.noWrite(t, p)
		})
	}
}

func workDamageOutbox(t *testing.T, dir string) (string, []byte) {
	t.Helper()
	var found string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == string(local.Outbox) {
			found = path
		}
		return err
	})
	if err != nil || found == "" {
		t.Fatal(fmt.Errorf("find saved outbox: %v (%q)", err, found))
	}
	saved, err := os.ReadFile(found)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(found, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	return found, saved
}
