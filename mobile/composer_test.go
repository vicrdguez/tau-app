package main

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

func TestPhoneComposerIMEAndPlacement(t *testing.T) {
	for _, size := range []struct {
		name string
		w, h float32
	}{{"narrow", 320, 700}, {"typical", 390, 780}} {
		t.Run(size.name, func(t *testing.T) {
			h := newWorkPhone(t)
			p := h.mount(t, size.w, size.h)
			x := workOpen(t, h, p, 8, workRunning)
			tap(t, p, "Message")
			p.SetInsets(26, 8, 275, 10)
			if active, disabled := p.TextInputActive(); !active || disabled {
				t.Fatal("composer did not accept IME")
			}
			p.Type("test ")
			p.Compose("e", 1)
			p.Type("é")
			p.Key(0, ui.KeyEnter)
			p.Type("next")
			p.Frame()
			const want = "test é\nnext"
			h.noWrite(t, p)
			insidePhone(t, target(t, p, "Message"), size.w, size.h, 275)
			insidePhone(t, target(t, p, "Steer"), size.w, size.h, 275)
			snapshot(t, p, size.name+"-steer-keyboard")
			p.SetInsets(26, 8, 24, 10)
			snapshot(t, p, size.name+"-steer")
			tap(t, p, "Steer")
			input := workTake(t, p, h.calls, "input")
			input.check(t, "alpha", 8, map[string]string{"text": want, "whenBusy": "steer"})
			workAwaitText(t, p, "Sending message")
			tap(t, p, "Steer")
			h.noWrite(t, p)
			replaceField(t, p, "Message", "A newer draft")
			input.reply <- workAccepted
			workAwaitText(t, p, "Message accepted")
			if p.HasExactText("Queued") {
				t.Fatal("reported queue placement without a stream row")
			}
			x.reply <- workQueue
			workAwaitText(t, p, "Queued")
			if got := p.TextInputState().Text; got != "A newer draft" {
				t.Fatalf("receipt clobbered new edits: %q", got)
			}
			p.Close()

			p = h.mount(t, size.w, size.h)
			workOpen(t, h, p, 7, workIdle)
			tap(t, p, "Message")
			if got := p.TextInputState().Text; got != "" {
				t.Fatalf("draft leaked to #7: %q", got)
			}
			tap(t, p, "Back")
			workOpen(t, h, p, 8, workRunning)
			tap(t, p, "Message")
			if got := p.TextInputState().Text; got != "A newer draft" {
				t.Fatalf("reopened draft = %q", got)
			}
			h.noWrite(t, p)
		})
	}
}

func TestPhoneComposerNoReplyAndDisconnected(t *testing.T) {
	h := newWorkPhone(t)
	p := h.mount(t, 390, 780)
	workOpen(t, h, p, 7, workIdle)
	replaceField(t, p, "Message", "preserve exact body")
	tap(t, p, "Send")
	input := workTake(t, p, h.calls, "input")
	input.check(t, "alpha", 7, map[string]string{"text": "preserve exact body", "whenBusy": ""})
	// Close with the result unresolved. A restored input is manual only.
	p.Close()
	p = h.mount(t, 390, 780)
	tap(t, p, "New conversation")
	tap(t, p, "Recent writes")
	workAwaitText(t, p, "No reply to message")
	visible(t, p, "preserve exact body")
	tap(t, p, "Check conversation")
	x := workTake(t, p, h.opens, "open")
	x.check(t, "alpha", 7, nil)
	x.reply <- workIdle
	workAwaitText(t, p, "No reply to message")
	h.noWrite(t, p)
	tap(t, p, "Retry message")
	retry := workTake(t, p, h.calls, "input")
	if retry.body != input.body {
		t.Fatalf("retry did not preserve request identity/body: %s vs %s", retry.body, input.body)
	}
	retry.reply <- workRefused
	workAwaitText(t, p, "Message refused")
	replaceField(t, p, "Message", "Do not overwrite this")
	tap(t, p, "Open draft")
	tap(t, p, "Message")
	if got := p.TextInputState().Text; got != "Do not overwrite this" {
		t.Fatalf("recovery overwrote newer draft: %q", got)
	}
	replaceField(t, p, "Message", "")
	tap(t, p, "Open draft")
	tap(t, p, "Message")
	if got := p.TextInputState().Text; got != "preserve exact body" {
		t.Fatalf("recovered draft = %q", got)
	}
	x.reply <- `{"end":{"reason":"revoked"}}`
	workAwaitText(t, p, "Unavailable")
	tap(t, p, "Send")
	p.Advance(time.Second)
	h.noWrite(t, p)
	p.Close()
}

func TestPhoneComposerRejectsAttachmentAndStaleRestoreTap(t *testing.T) {
	h := newWorkPhone(t)
	p := h.mount(t, 390, 780)
	workOpen(t, h, p, 7, workIdle)
	ref := client.ConvRef{Project: "alpha", ID: 7}
	file, err := client.NewAttachmentSnapshot(ref.Project, "capture.txt", "snapshot  bytes\n")
	if err != nil {
		t.Fatal(err)
	}
	id, err := h.client.Send(client.InputWrite{Conv: ref, Text: " do not drop the file\n", Mode: client.FollowUp, Snapshots: []client.AttachmentSnapshot{file}})
	if err != nil {
		t.Fatal(err)
	}
	workTake(t, p, h.calls, "input").reply <- workRefused
	workAwaitText(t, p, "Message refused")
	read := func(doc local.Document) []byte {
		t.Helper()
		b, err := h.o.Server.Read(doc)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := read(local.Outbox)
	rows := slices.Clone(h.model.Outbox)
	tap(t, p, "Open draft")
	visible(t, p, "This draft can't be opened on the phone. No message was sent.")
	if !bytes.Equal(read(local.Outbox), before) || !slices.Equal(h.model.Outbox, rows) || read(local.ComposerDrafts) != nil {
		t.Fatal("unsupported attachment changed saved recovery rows or draft")
	}
	h.noWrite(t, p)
	if err := h.client.Forget(id); err != nil {
		t.Fatal(err)
	}
	id, err = h.client.Send(client.InputWrite{Conv: ref, Text: "stale plain text"})
	if err != nil {
		t.Fatal(err)
	}
	workTake(t, p, h.calls, "input").reply <- workRefused
	workAwaitText(t, p, "Message refused")

	// Press on a drawn recovery row, then lose that row before completing
	// the gesture. A stale tap must not restore the drawn text.
	r := target(t, p, "Open draft")
	pt := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	p.FingerDown(pt)
	if err := h.client.Forget(id); err != nil {
		t.Fatal(err)
	}
	p.FingerUp(pt)
	p.Frame()
	tap(t, p, "Message")
	if got := p.TextInputState().Text; got != "" || len(h.model.Outbox) != 0 || read(local.ComposerDrafts) != nil {
		t.Fatalf("stale tap restored %q or altered the outbox", got)
	}
	h.noWrite(t, p)
}

func TestPhoneComposerRejectsStaleSteerTap(t *testing.T) {
	h := newWorkPhone(t)
	p := h.mount(t, 390, 780)
	x := workOpen(t, h, p, 8, workRunning)
	replaceField(t, p, "Message", "target the drawn run mode")
	r := target(t, p, "Steer")
	pt := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	p.FingerDown(pt)
	x.reply <- workIdle
	workAwaitText(t, p, "Send")
	p.FingerUp(pt)
	p.Frame()
	h.noWrite(t, p)
	tap(t, p, "Send")
	workTake(t, p, h.calls, "input").check(t, "alpha", 8, map[string]string{"text": "target the drawn run mode", "whenBusy": ""})
}
