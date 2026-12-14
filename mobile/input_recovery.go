package main

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

func (a *app) inputReadback(owner *page, ref client.ConvRef, selected client.WriteID, v composerView,
	text, failure *ui.Signal[string], save func(string) bool, composing func() bool) {
	ready := func() bool { return a.page.Peek() == owner && a.client != nil && a.active.Peek() }
	if p := v.row; p.ID != "" {
		ui.Text(inputStatus(p)).Style(metaText, style.Width(style.Fill), style.Padding(4, 0, 0))
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
			if p.CanOpenDraft {
				workLink("Open draft", func() {
					if !ready() || composing() {
						return
					}
					m := a.model.Peek()
					live := writeByID(m, p.ID)
					if !live.CanOpenDraft || live.Conv != ref {
						return
					}
					in, ok := live.InputDraft()
					if !ok || !keepRecovered(in, ref, text, failure, save) {
						return
					}
					// This child owns the draft. Consume any matching in-memory
					// create receipt too, so it can't offer a second copy after
					// OpenDraft removes the child row.
					if parent := startParent(&m, ref); parent.ID != "" {
						if err := a.client.Forget(parent.ID); err != nil {
							failure.Set(err.Error())
							return
						}
					}
					if _, err := a.client.OpenDraft(p.ID); err != nil {
						failure.Set(err.Error())
					}
				})
			}
			if p.State == client.WriteUnknown {
				workLink("Retry message", func() {
					m := a.model.Peek()
					live := writeByID(m, p.ID)
					if !ready() || !m.ConversationWriteReady(ref) || live.Conv != ref || live.State != client.WriteUnknown || !live.CanRetry {
						return
					}
					if err := a.client.Retry(p.ID); err != nil {
						failure.Set(err.Error())
					} else {
						failure.Set("")
					}
				}).Disabled(func() bool { return !p.CanRetry || !v.ready || !a.active.Get() })
			}
			if v.more || p.State == client.WriteUnknown {
				workLink("Message activity", func() { a.open(writeActivityRoute{ref: ref}) })
			}
		})
	} else if p := v.first; p.ID != "" {
		errorLine("First message was not sent. The conversation was created.")
		workLink("Recover first message", func() {
			m := a.model.Peek()
			if !ready() || composing() || readComposer(&m, ref, selected).first.ID != p.ID {
				return
			}
			if in, ok := p.StartedDraft(); ok && keepRecovered(in, ref, text, failure, save) {
				if err := a.client.Forget(p.ID); err != nil {
					failure.Set(err.Error())
				}
			}
		})
	}
	if v.problem != "" {
		errorLine(v.problem)
	}
}

func keepRecovered(in client.InputWrite, ref client.ConvRef, text, failure *ui.Signal[string], save func(string) bool) bool {
	if in.Conv != ref || len(in.Attachments) != 0 || len(in.Snapshots) != 0 {
		failure.Set("This draft can't be opened on the phone. No message was sent.")
		return false
	}
	if current := text.Peek(); current != "" && current != in.Text {
		failure.Set("Clear your current draft before opening this message.")
		return false
	}
	// Save the replacement before consuming the durable recovery row.
	if !save(in.Text) {
		return false
	}
	failure.Set("")
	text.Set(in.Text)
	return true
}
