package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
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
				h.created.Store(true)
				tap(t, p, "Check project")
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
				if len(h.model.Outbox) != 0 || p.HasText("Recover first message") {
					t.Fatal("parent-only recovery left an additional recovery copy")
				}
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

func TestPhoneCheckProjectReadsAgainOnUnchangedActivity(t *testing.T) {
	const (
		waiting = "Waiting for a refreshed conversation list"
		allow   = "I checked · allow another start"
	)
	h := serveWorkPhone(t, true)
	// Control the receipt clock and the delivery of one already in-flight read.
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	var holdPost atomic.Bool
	posted := make(chan func(), 1)
	var post func(func())
	dial := h.o.Dial
	h.o.Dial = func(env client.Env) *client.Client {
		post = env.Post
		env.Post = func(fn func()) {
			if holdPost.Swap(false) {
				posted <- fn
			} else {
				post(fn)
			}
		}
		env.Now = func() time.Time { return now }
		return dial(env)
	}
	p := h.mount(t, 390, 780)
	awaitPhone(t, p, func() bool {
		return h.model.ConversationsCurrent("alpha") && h.model.FaultsCurrent("alpha") &&
			h.model.ConversationsCurrent("forecasts") && h.model.FaultsCurrent("forecasts")
	})
	h.holdLists.Store(true)
	tap(t, p, "New conversation")
	workChoice(t, p, "Model: fast")
	replaceField(t, p, "First message editor", "Do the work.")
	tap(t, p, "Start conversation")
	workTake(t, p, h.calls, "create").reply <- "cut"
	workAwaitText(t, p, "No reply to start")

	// No new activity frame. First deliver a prior read between the navigation
	// and any timer for the new screen: FingerUp handles input, drains posts,
	// then runs timers. This later receipt must not count for the check.
	h.client.RefreshConversations("alpha")
	prior := workTake(t, p, h.convLists, "conversations")
	pt := answerCenter(target(t, p, "Check project"))
	p.FingerDown(pt)
	holdPost.Store(true)
	prior.reply <- `{"result":{"items":[{"conversation":41,"name":"Prior list row"}]}}`
	select {
	case fn := <-posted:
		now = now.Add(time.Millisecond)
		post(fn)
	case <-time.After(3 * time.Second):
		t.Fatal("prior list reply was not posted")
	}
	p.FingerUp(pt)
	first := workTake(t, p, h.convLists, "conversations")
	first.check(t, "alpha", 0, nil)
	visible(t, p, waiting, "Prior list row")
	tap(t, p, allow)
	visible(t, p, "Check project", waiting)

	// The new complete read lands at the same time as the prior receipt.
	// It too fails the strict later-receipt gate, even with different rows.
	first.reply <- `{"result":{"items":[{"conversation":77}]}}`
	awaitPhone(t, p, func() bool { return h.model.ConversationsCurrent("alpha") })
	visible(t, p, waiting, "Conversation #77")
	phoneHistoryAbsent(t, p, "Empty conversation")
	tap(t, p, allow)
	visible(t, p, "Check project", waiting)

	tap(t, p, "Back")
	tap(t, p, "Check project")
	second := workTake(t, p, h.convLists, "conversations")
	second.check(t, "alpha", 0, nil)
	visible(t, p, waiting, "Conversation #77")
	now = now.Add(time.Millisecond)
	second.reply <- `{"result":{"items":[{"conversation":77,"name":"Created chat"}]}}`
	awaitPhone(t, p, func() bool { return !p.HasText(waiting) })
	tap(t, p, allow)
	visible(t, p, "Start conversation")
	phoneHistoryAbsent(t, p, "No reply to start")
	h.noWrite(t, p)
}

func TestPhoneStartRecoveryRemovalFailures(t *testing.T) {
	for _, removeChild := range []bool{false, true} {
		name := "parent fails"
		if removeChild {
			name = "child fails after parent"
		}
		t.Run(name, func(t *testing.T) {
			h := newWorkPhone(t)
			var afterCommit func()
			dial := h.o.Dial
			h.o.Dial = func(env client.Env) *client.Client {
				commit := env.Commit
				env.Commit = func(f func(*client.Model)) {
					commit(f)
					if afterCommit != nil {
						afterCommit()
					}
				}
				return dial(env)
			}
			p := h.mount(t, 390, 780)
			h.created.Store(true)
			tap(t, p, "New conversation")
			workChoice(t, p, "Workflow: keel")
			const first = " keep café  \nnew line "
			replaceField(t, p, "First message editor", first)
			tap(t, p, "Start conversation")
			workTake(t, p, h.calls, "create").reply <- `{"result":{"conversation":77}}`
			input := workTake(t, p, h.calls, "input")
			input.check(t, "alpha", 77, map[string]string{"text": first})
			workTake(t, p, h.opens, "open").reply <- workIdle
			input.reply <- workRefused
			workAwaitText(t, p, "Message refused")
			rows := slices.Clone(h.model.Outbox)
			if len(rows) != 2 || rows[0].Kind != "create" || rows[0].State != client.WriteDone || rows[1].State != client.WriteRefused {
				t.Fatalf("expected parent and refused child: %+v", rows)
			}
			path := workOutboxPath(t, h.dir)
			records := func() []json.RawMessage {
				t.Helper()
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var doc struct{ Rows []json.RawMessage }
				if err := json.Unmarshal(b, &doc); err != nil {
					t.Fatal(err)
				}
				return doc.Rows
			}
			want := records()
			block := func() {
				if err := os.Rename(path, path+".before"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if removeChild {
				afterCommit = func() {
					if slices.Equal(h.model.Outbox, rows) {
						afterCommit = nil
						block()
					}
				}
				rows, want = rows[1:], want[1:]
			} else {
				block()
			}
			tap(t, p, "Open draft")
			visible(t, p, "could not save the outbox")
			if f := h.model.WriteFailure; f.ID != rows[0].ID || !f.Persistence || f.Message != "could not save the outbox" || !slices.Equal(h.model.Outbox, rows) {
				t.Fatalf("wrong failed removal or surviving rows: %+v / %+v", f, h.model.Outbox)
			}
			const draft = `{"drafts":[{"target":{"Project":"alpha","ID":77},"text":" keep café  \nnew line "}]}`
			readDraft := func() {
				t.Helper()
				if b, err := h.o.Server.Read(local.ComposerDrafts); err != nil || string(b) != draft {
					t.Fatalf("draft was not durably saved before removal: %s (%v)", b, err)
				}
				tap(t, p, "Message")
				p.SetClipboard("")
				p.Key(ui.Cmd, ui.KeyA)
				p.Key(ui.Cmd, ui.KeyC)
				if got := p.Clipboard(); got != first {
					t.Fatalf("mounted draft = %q", got)
				}
			}
			readDraft()
			h.noWrite(t, p)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path+".before", path); err != nil {
				t.Fatal(err)
			}
			if got := records(); !slices.EqualFunc(got, want, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
				t.Fatalf("wrong durable rows after partial removal: %s", got)
			}
			if removeChild {
				p.Close()
				p = h.mount(t, 390, 780)
				workOpen(t, h, p, 77, workIdle)
				if !slices.Equal(h.model.Outbox, rows) {
					t.Fatalf("restart did not retain just the refused child: %+v", h.model.Outbox)
				}
				readDraft()
			}
			tap(t, p, "Open draft")
			if len(h.model.Outbox) != 0 || len(records()) != 0 || p.HasText("Recover first message") || h.model.WriteFailure != (client.WriteFailure{}) {
				t.Fatal("retry did not finish the local transfer")
			}
			readDraft()
			h.noWrite(t, p)
		})
	}
}

func workOutboxPath(t *testing.T, dir string) string {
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
	return found
}

func workDamageOutbox(t *testing.T, dir string) (string, []byte) {
	t.Helper()
	found := workOutboxPath(t, dir)
	saved, err := os.ReadFile(found)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(found, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	return found, saved
}
