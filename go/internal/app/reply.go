package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/keys"
)

type readbackVeto struct {
	reason   string
	decision client.Decision
	replaced client.DecisionRef
	closed   bool
}

func readbackClosed(m *client.Model, pinned client.Decision) readbackVeto {
	d := recoveryDecision(m, pinned.Ref)
	v := readbackVeto{reason: "the basis or answer changed · read it again", decision: d, replaced: d.ReplacedBy}
	open := false
	for _, row := range m.Inbox {
		if row.Ref.Project != pinned.Ref.Project {
			continue
		}
		if row.Ref == pinned.Ref {
			open = true
		} else if pinned.Subject != "" && row.Subject == pinned.Subject {
			v.replaced = row.Ref
		}
	}
	if v.replaced.ID != "" {
		v.reason, v.closed = "superseded by "+replacementName(v.replaced), true
	} else if d.Status != pinned.Status || (!open && pinned.Status == "open") {
		v.reason, v.closed = "this request is no longer open", true
	}
	return v
}

func replacementName(ref client.DecisionRef) string {
	if n := decisionNumber(ref.ID); n != "" {
		return n
	}
	return content.Plain(string(ref.ID))
}

func (r *Recovery) replaceWithVeto(a *App, f *answerReadback, v readbackVeto) {
	m := a.Model.Peek()
	p := client.Pending{Refusal: client.Refusal{Code: "not_open"}}
	if !v.closed {
		p.Refusal = client.Refusal{Code: "stale_basis", Message: "The basis or answer changed. Read it again."}
	}
	// An authoritative decision can also arrive while the user is reading.
	// It vetoes the old payload; it is never substituted into the readback.
	if v.decision.Status == "answered" && f.review.Decision().Status == "open" {
		p.Refusal = client.Refusal{Code: "conflict"}
	}
	r.answerReply(a, f, p, &m, v.replaced, false)
}

type replyRow struct{ label, text string }

func (r *Recovery) answerReply(a *App, f *answerReadback, p client.Pending, m *client.Model, replaced client.DecisionRef, attempted bool) {
	if !f.active(a) {
		return // a reply never opens a float on a different page or keyboard owner
	}
	d := f.review.Decision()
	current := recoveryDecision(m, d.Ref)
	meta := decisionMeta(d)
	if current.Ref == d.Ref {
		meta = decisionMeta(current)
	}
	reply := "Not recorded. This request is no longer open."
	var more []replyRow
	switch p.Refusal.Code {
	case "conflict":
		if current.Status == "answered" {
			by := content.Plain(string(current.By))
			if by == "" {
				by = "Another device"
			}
			pick := content.Plain(string(current.Choice))
			reply = fmt.Sprintf("Not recorded. %s answered %s", by, pick)
			if at := recoveryClock(current.AnsweredAt); at != "" {
				reply += " at " + at
			}
			reply += "."
			for i, choice := range f.choices {
				if choice.ID == current.Choice {
					pick = fmt.Sprintf("%d %s", i+1, pick)
					break
				}
			}
			n := 0
			for _, note := range m.Notes {
				if note.Decision == d.Ref {
					n++
				}
			}
			more = append(more, replyRow{"their choice", pick}, replyRow{"their notes", noteCount(n)})
		} else {
			reply = "Not recorded. The decision was answered with other fields."
		}
	case "not_open":
		if replaced.ID != "" {
			reply += " Replaced by " + replacementName(replaced) + "."
		}
	case "extension_not_loaded":
		extension, _, _ := strings.Cut(string(d.Ref.ID), ":")
		name := content.Plain(extension)
		if f.kind == readbackFaulted {
			reply = "Not sent again. The server has no code for " + name + " now; the answer stays recorded and its work is not started."
		} else {
			reply = "Not recorded. The server has no code for " + name + " now; the decision stays open."
		}
	case "too_large":
		reply = "Over 1 MiB · the server refused it · nothing was done"
	default:
		reply = "Not recorded. The server refused it: " + recoveryMessage(p.Refusal.Message)
		if !attempted {
			reply = "Not recorded. The basis or answer changed. Read it again."
		}
	}
	if f.kind == readbackAnswer || f.kind == readbackLost {
		pick := content.Plain(string(f.review.Pick()))
		yours := "your notes were not recorded; they stay on this device"
		if pick != "" {
			yours = fmt.Sprintf("your choice %s and your %s were not sent; they stay on this device",
				pick, noteCount(len(f.review.Notes())))
		}
		more = append(more, replyRow{"yours", yours})
	}
	rows := append([]replyRow{{"reply", reply}}, more...)
	a.CloseFloat()
	a.Float(Float{Ctx: keys.Reply, Title: recoveryTitle(d), Keep: f.keep,
		Head: func() { a.answerHead(d, "◇ NOT RECORDED", meta, false) },
		Body: func() {
			ui.Column().Style(style.PaddingX(24), style.MarginTop(6), style.MinWidth(0)).Children(func() {
				for _, row := range rows {
					a.recoveryValue(96, row.label, row.text)
				}
			})
		},
		Foot: func() {
			a.recoveryFoot(func() {
				label := "closes · your notes stay on this device"
				if f.kind == readbackFaulted {
					label = "closes"
				}
				a.recoveryHint("", "Esc", label, nil, "")
			})
		},
	})
}
