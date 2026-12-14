package client_test

import (
	"strings"
	"testing"

	"tau/internal/client"
)

const publicationField = `,"publication":{"document":"doc","number":2,"body":{"start":0,"end":9},"previous":{"decision":"subject#1","basis":7}}`

func withPublication(reply string) string { return reply[:len(reply)-2] + publicationField + `}}` }

func expectHeldPublication(t *testing.T, l *writeLoop, want bool) {
	t.Helper()
	for _, d := range l.m.Decisions {
		if d.Ref == writeDecision {
			p, ok := d.Publication()
			if ok != want || ok && (p.Document != "doc" || p.End != 9 || d.Text != "Read this" || d.Basis != 8) {
				t.Fatalf("publication=%+v (%t, want %t), detail=%+v", p, ok, want, d)
			}
			return
		}
	}
	t.Fatal("missing ordinary detail")
}

func TestDecisionPublicationReceiptsDoNotMint(t *testing.T) {
	const conflict = `{"refused":{"code":"conflict","message":"already answered","decision":{"id":"review","conversation":7,"status":"answered","basis":8,"choice":"yes","by":"phone","choices":["yes","no"],"annotations":[]},"text":"Read this"` + publicationField + `}}`
	for _, tc := range []struct {
		name, inbox, detail, receipt, state string
		want                                bool
	}{
		{"matching receipt preserves", openInbox, withPublication(openDecision), answerReply, client.WriteDone, true},
		{"matching conflict preserves", openInbox, withPublication(openDecision), conflict, client.WriteRefused, true},
		{"textless mismatched conflict clears", openInbox, withPublication(openDecision), strings.Replace(conflict, `"basis":8`, `"basis":9`, 1), client.WriteRefused, false},
		{"answer with text cannot mint", openInbox, openDecision, withPublication(answerReply[:len(answerReply)-2] + `,"text":"Read this"}}`), client.WriteDone, false},
		{"inbox and conflict cannot mint", strings.Replace(openInbox, `"requestedAt":5`, `"requestedAt":5`+publicationField, 1), openDecision, conflict, client.WriteRefused, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := liveWrites(t, false, "answer", "decision")
			l.inbox(tc.inbox)
			if _, ok := l.m.Inbox[0].Publication(); ok {
				t.Fatal("inbox provided publication evidence")
			}
			r := l.review(tc.detail, []client.Note{{Text: "confirmed note"}}, nil)
			id := l.c.Answer(r)
			l.take("answer").reply <- tc.receipt
			l.posted()()
			writeRow(t, &l.m, id, tc.state)
			expectHeldPublication(t, l, tc.want)
		})
	}
}

func TestDecisionPublicationRecoveryUsesRealDetail(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		want         bool
	}{
		{"published", publicationField, true},
		{"legacy", "", false},
		{"malformed", `,"publication":{"document":"doc"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := liveWrites(t, false, "answer", "decision")
			l.inbox(openInbox)
			r := l.review(withPublication(openDecision), []client.Note{{Text: "confirmed note"}}, nil)
			id := l.c.Answer(r)
			l.take("answer").reply <- lostAnswer
			l.posted()()
			writeRow(t, &l.m, id, client.WriteUnknown)
			inbox := l.take("inbox")
			// Keep an ordinary detail reply posted but undelivered until the
			// genuine recovery detail has settled the answer and its basis.
			l.c.ReadDecision(writeDecision)
			old := l.take("decision")
			old.reply <- strings.Replace(withPublication(openDecision), `"document":"doc"`, `"document":"stale"`, 1)
			late := l.posted()
			inbox.reply <- emptyInbox
			l.take("decision").reply <- answerReply[:len(answerReply)-2] + `,"text":"Read this"` + tc.fields + `}}`
			l.posted()()
			row := writeRow(t, &l.m, id, client.WriteDone)
			if !row.AnswerRecovered || !row.AnswerCleared {
				t.Fatalf("optional metadata affected recovery: %+v", row)
			}
			late()
			expectHeldPublication(t, l, tc.want)
			l.assertRecordedNote()
		})
	}
}
