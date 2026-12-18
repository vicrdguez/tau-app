package main

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

func answerStatusText(p client.Pending) string {
	switch p.State {
	case client.WriteSending:
		return "Sending answer…"
	case client.WriteUnknown:
		return "No reply to answer"
	case client.WriteNotRecorded:
		return "Answer not recorded"
	case client.WriteRefused:
		return "Answer refused"
	case client.WriteDone:
		return "Answer sent"
	default:
		return "Answer status unavailable"
	}
}

type answerSummary struct {
	ref                  client.DecisionRef
	label, title, status string
}

func (a *app) pendingAnswers() {
	rows := ui.NewMemoFunc(func() []answerSummary {
		m := a.model.Get()
		var result []answerSummary
		seen := make(map[client.DecisionRef]bool)
		for _, pending := range slices.Backward(m.Outbox) {
			if pending.Kind != "answer" || seen[pending.Decision] {
				continue
			}
			ref := pending.Decision
			seen[ref] = true
			label := string(ref.Project) + " · " + string(ref.ID)
			title := decisionRowFrom(m.Decisions, ref).Title
			if title == "" {
				title = label
			}
			result = append(result, answerSummary{ref, "Answer status, " + label, title, answerStatusText(pending)})
		}
		return result
	}, slices.Equal)
	ui.Dynamic(func() {
		items := rows.Get()
		if len(items) != 0 {
			titleText("Answers")
		}
		for _, row := range items {
			summaryRow(row.label, row.title, row.status, "", "", func() {
				a.open(decisionRoute{ref: row.ref})
			})
		}
	})
	ui.Dynamic(a.drafts.receiptNotice)
}

func (p *decisionReader) answerStatus() {
	ui.Dynamic(func() {
		if msg := p.answerProblem.Get(); msg != "" {
			noticeText(msg)
		}
		p.drafts.receiptNotice()
		m := p.a.model.Get()
		for _, pending := range slices.Backward(m.Outbox) {
			if pending.Kind != "answer" || pending.Decision != p.ref {
				continue
			}
			ui.Text(answerStatusText(pending)).Role(ui.RoleStatus).Style(style.FontSize(16), style.FontWeight(style.Semibold))
			switch pending.State {
			case client.WriteUnknown:
				noticeText("The server may already have your answer. Check the conversation. Tau won't send it again by itself.")
				if p.a.active.Get() {
					if r := p.storedReview(m, pending.ID); r != nil {
						decisionAction("Review stored answer", func() { p.openAnswerReview(r) }).Style(style.Justify(style.Start))
					}
				}
				p.checkAnswerConversation(pending.Conv)
			case client.WriteRefused:
				if pending.Refusal.Code == "conflict" {
					noticeText("The server recorded a different answer. Your drafts are still on this phone.")
				} else {
					noticeText("The server didn't accept this answer. Your drafts are still on this phone.")
				}
				p.checkAnswerConversation(pending.Conv)
			case client.WriteNotRecorded:
				noticeText("The request is still open. Choose an answer to review it again.")
			}
			break
		}
	})
}

func (p *decisionReader) checkAnswerConversation(ref client.ConvRef) {
	if ref.ID != 0 {
		decisionAction("Open conversation", func() { p.a.open(conversationRoute{ref: ref}) }).Style(style.Justify(style.Start))
	}
}

func (s *decisionDrafts) receiptNotice() {
	if s.receiptProblem.Get() {
		noticeText("Couldn't update which drafts were sent. Check the answer status; your notes may still be on this phone.")
	}
}
