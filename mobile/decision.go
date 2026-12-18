package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

type decisionRoute struct{ ref client.DecisionRef }

// The route owns the watch and its local notes for exactly this request.
// Inbox updates supply status, not a new route or replacement editor target.
type decisionReader struct {
	a             *app
	ref           client.DecisionRef
	detail        *ui.Memo[client.Decision]
	inbox         *ui.Memo[client.Decision]
	basis         *ui.Memo[*decisionBasis]
	drafts        *decisionDrafts
	choosing      *ui.Signal[bool]
	late          *ui.Signal[bool]
	editing       *ui.Signal[*noteEdit]
	figure        *ui.Signal[decisionFigure]
	figureReads   map[client.SnapshotID]*figureRead
	page          *page
	review        *ui.Signal[*phoneAnswerReview]
	answerProblem *ui.Signal[string]
}

func (r decisionRoute) view(a *app) {
	p := &decisionReader{
		a: a, ref: r.ref, drafts: a.drafts, page: a.page.Peek(),
		review: ui.NewSignal[*phoneAnswerReview](nil), answerProblem: ui.NewSignal(""),
		choosing: ui.NewSignal(false), late: ui.NewSignal(false), editing: ui.NewSignal[*noteEdit](nil),
		figure: ui.NewSignal(decisionFigure{}),
	}
	p.detail = ui.NewMemo(func() client.Decision { return decisionRowFrom(a.model.Get().Decisions, r.ref) })
	p.inbox = ui.NewMemo(func() client.Decision { return decisionRowFrom(a.model.Get().Inbox, r.ref) })
	// Redraw the document only when the original source changes, never on
	// note edits, connection changes or a superseding request's arrival.
	source := ui.NewMemo(func() client.Decision {
		d := p.detail.Get()
		return client.Decision{Ref: r.ref, Conv: d.Conv, Subject: d.Subject, Basis: d.Basis, Text: d.Text, HasText: d.HasText}
	})
	p.basis = ui.NewMemo(func() *decisionBasis { return newDecisionBasis(source.Get()) })
	c := ui.Current()
	active := true
	c.Post(func() {
		if active && a.client != nil {
			a.client.Watch(r.ref)
		}
	})
	cancelWait := c.After(4*time.Second, func() { p.late.Set(true) })
	ui.OnCleanup(func() {
		active = false
		cancelWait()
		c.Post(func() {
			if a.client != nil {
				a.client.Watch(client.DecisionRef{})
			}
		})
	})
	ui.Shortcut(0, ui.KeyBack, p.back)
	ui.Shortcut(0, ui.KeyEscape, p.back)
	p.mountFigureReads()
	phoneScreen(p.bar, p.body, nil)
	ui.DialogFor(p.editing, p.noteEditor)
	ui.DialogFor(p.figure, p.figureView)
	ui.DialogFor(p.review, p.answerSheet)
	ui.Watch(func() bool {
		r := p.review.Get()
		return r != nil && !p.canConfirm(r, a.model.Get(), a.active.Get(), a.page.Get())
	}, func(invalid, _ bool) {
		if invalid {
			p.review.Set(nil)
			p.answerProblem.Set("The request or connection changed. This review sent nothing.")
		}
	})
}

func decisionRowFrom(rows []client.Decision, ref client.DecisionRef) client.Decision {
	if i := slices.IndexFunc(rows, func(d client.Decision) bool { return d.Ref == ref }); i >= 0 {
		return rows[i]
	}
	return client.Decision{}
}

func (p *decisionReader) back() {
	if p.review.Peek() != nil {
		p.review.Set(nil)
		return
	}
	if p.choosing.Peek() {
		p.choosing.Set(false)
		return
	}
	p.a.back()
}

func (p *decisionReader) inboxLive() bool {
	m := p.a.model.Get()
	return m.InboxLive()
}

func (p *decisionReader) canEdit() bool {
	d, inbox := p.detail.Get(), p.inbox.Get()
	return !p.drafts.readProblem && d.HasText && d.Basis != 0 && d.Status == "open" && d.Refusal.Code == "" &&
		inbox.Ref == p.ref && inbox.Conv == d.Conv && (inbox.Basis == 0 || inbox.Basis == d.Basis) && p.inboxLive()
}

func (p *decisionReader) bar() {
	phoneBar(func() {
		ui.Row().Style(style.Width(88)).Children(func() {
			phoneButton("Back", p.back).Children(func() { ui.Text("‹").Style(style.FontSize(26)) })
		})
		spacer()
		ui.Text("Decision").Style(style.FontSize(16), style.FontWeight(style.Semibold))
		spacer()
		ui.Row().Style(style.Width(88), style.Justify(style.End)).Children(func() {
			ui.Dynamic(func() {
				if p.choosing.Get() {
					decisionAction("Cancel", p.back)
				} else if p.canEdit() {
					decisionAction("Add note", func() { p.choosing.Set(true) })
				}
			})
		})
	})
}

func decisionAction(label string, action func()) ui.Element {
	return phoneButton(label, action).Style(style.Padding(0, 8)).Children(func() {
		ui.Text(label).Style(style.FontSize(14), style.SingleLine(true), style.TextColor(style.Palette.Accent))
	})
}

func (p *decisionReader) body() {
	ui.Text(content.Escape(string(p.ref.Project) + " · " + string(p.ref.ID))).Style(metaText)
	ui.Text(func() string {
		title := p.detail.Get().Title
		if title == "" {
			title = p.inbox.Get().Title
		}
		if title == "" {
			return "Request"
		}
		return content.Plain(title)
	}).Role(ui.RoleHeading).Style(style.FontSize(30), style.FontWeight(style.Light))
	ui.Dynamic(p.requestStatus)
	p.answerStatus()
	if p.drafts.readProblem {
		errorLine("Couldn't read notes on this phone. Existing drafts haven't been changed.")
	}
	p.earlierDrafts()
	ui.DynamicOn(p.basis.Get, func(b *decisionBasis) {
		if b == nil {
			return
		}
		texts := ui.NewMemoFunc(func() map[noteTarget]string { return p.drafts.byTarget(b) }, nil)
		// Pin just the chooser while selecting, with the same in-flow
		// height. Whole document is reachable even far into the request.
		ui.Row().Style(style.Width(style.Fill), style.Height(48), style.NoShrink(true), style.Align(style.Center),
			style.Dynamic(func() style.Attr {
				if p.choosing.Get() && p.canEdit() {
					return style.Of(style.Position(style.Sticky), style.Top(0), style.Background(style.Palette.Background))
				}
				return style.Of()
			})).Children(func() {
			ui.Dynamic(func() {
				if p.choosing.Get() && p.canEdit() {
					ui.Text("Choose a block").Style(style.FontSize(14), style.FontWeight(style.Semibold))
					spacer()
					decisionAction("Whole document", func() { p.editNote(b, noteTarget{}, texts.Peek()[noteTarget{}]) })
				} else if len(texts.Get()) != 0 {
					ui.Text("Your notes · on this phone").Style(metaText)
				}
			})
		})
		for i, block := range b.passages {
			p.passage(b, block, i+1, ui.NewMemo(func() string { return texts.Get()[block.target] }))
		}
		if len(b.passages) == 0 {
			noticeText("This request has no document text.")
		}
		p.savedNote(b, noteTarget{}, 0, ui.NewMemo(func() string { return texts.Get()[noteTarget{}] }))
	})
	ui.Dynamic(p.answerChoices)
}

func (p *decisionReader) requestStatus() {
	d := p.detail.Get()
	switch {
	case d.Refusal.Code != "":
		errorLine("The server refused to open this request.")
	case d.Status == "superseded":
		noticeText("This request was replaced. You're reading the earlier version.")
	case d.Status == "answered":
		noticeText("This request was answered.")
	case d.Status == "closed" || d.Status == "not_open" || d.Status == "withdrawn":
		noticeText("This request is no longer open.")
	case d.Status == "open" && d.HasText:
		if inbox := p.inbox.Get(); inbox.Basis != 0 && inbox.Basis != d.Basis {
			noticeText("The request has changed. You're reading the earlier version.")
		} else if !p.inboxLive() {
			noticeText("Requests aren't up to date. Your saved notes are still on this phone.")
		}
	case d.Ref.ID != "" && d.Status != "" && !d.HasText:
		errorLine("The server didn't include the request text.")
	case p.late.Get():
		noticeText("Still waiting for the request. You can go back and try again.")
	default:
		noticeText("Loading request…")
	}
}
