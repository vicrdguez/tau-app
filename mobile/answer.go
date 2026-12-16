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

// A marker belongs to the specific draft saved on this server and is removed
// by editing that draft. The outbox alone holds the pick, body and write state.
func (s *decisionDrafts) markSubmitted(id client.WriteID, key decisionDraftKey, notes []client.Note) {
	rows := slices.Clone(s.rows.Peek())
	changed := false
	for i := range rows {
		draft := &rows[i]
		if draft.Key == key && slices.ContainsFunc(notes, func(n client.Note) bool {
			return n.Text == draft.Text && noteTarget{n.Start, n.End} == draft.Target
		}) {
			draft.SentBy = id
			changed = true
		}
	}
	if changed && s.write(rows) != nil {
		s.receiptProblem.Set(true)
	}
}

func (s *decisionDrafts) receiptNotice() {
	if s.receiptProblem.Get() {
		noticeText("Couldn't update which drafts were sent. Check the answer status; your notes may still be on this phone.")
	}
}

// Observe receipts at the session, not the reader: the user may have left,
// or the client may have recovered a lost reply after reopening the phone.
func (a *app) followAnswerReceipts() {
	s := a.drafts
	ui.WatchFunc(func() []decisionDraft {
		m, drafts := a.model.Get(), s.rows.Get()
		var cleared []decisionDraft
		for _, p := range m.Outbox {
			if p.Kind != "answer" || p.State != client.WriteDone || !p.AnswerCleared {
				continue
			}
			var marked []decisionDraft
			for _, d := range drafts {
				if d.SentBy == p.ID && d.Key.Ref == p.Decision {
					marked = append(marked, d)
				}
			}
			if len(marked) == 0 {
				continue
			}
			if p.AnswerRecovered {
				basis := newDecisionBasis(decisionRowFrom(m.Decisions, p.Decision))
				if basis == nil {
					continue
				}
				marked = slices.DeleteFunc(marked, func(d decisionDraft) bool { return d.Key != basis.key || !basis.has(d.Target) })
				texts := make(map[noteTarget]string, len(marked))
				for _, d := range marked {
					texts[d.Target] = d.Text
				}
				if len(marked) == 0 || !m.AnswerReceiptMatches(p.ID, p.Decision, notesByPassage(basis, texts), nil) {
					continue
				}
			}
			cleared = append(cleared, marked...)
		}
		return cleared
	}, func(cleared, _ []decisionDraft) {
		if len(cleared) == 0 {
			return
		}
		rows := slices.DeleteFunc(slices.Clone(s.rows.Peek()), func(d decisionDraft) bool { return slices.Contains(cleared, d) })
		if s.write(rows) != nil {
			s.receiptProblem.Set(true)
		}
	}, slices.Equal)
}
