package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/keys"
)

const decisionDetailsWidth = 240

type decisionFacts struct {
	row, inbox client.Decision
	pending    client.Pending
	link       client.Link
	inboxAt    client.Stamp
	live       bool
	known      bool
	auth       client.Refusal
}

func selectDecisionFacts(a *App, ref client.DecisionRef) func() decisionFacts {
	return a.Model.Select(func(m *client.Model) decisionFacts {
		f := decisionFacts{link: m.Link, inboxAt: m.InboxAt, auth: m.Authorization, live: m.InboxLive() && m.Link.State == client.LiveLink}
		for _, d := range m.Decisions {
			if d.Ref == ref {
				f.row, f.known = d, d.HasText
				break
			}
		}
		for _, d := range m.Inbox {
			if d.Ref == ref {
				f.inbox = d
				if f.row.Title == "" {
					f.row.Title, f.row.Status, f.row.RequestedAt = d.Title, d.Status, d.RequestedAt
				}
			}
		}
		for _, w := range m.Outbox {
			if w.Kind == "answer" && w.Decision == ref && (w.State == client.WriteUnknown || w.State == client.WriteSending) {
				f.pending = w
			}
		}
		return f
	}).Get
}

type decisionThen struct {
	word, mark, color string
	faulted           bool
}

func describeDecisionThen(t client.ThenTask) decisionThen {
	if t.Status == "blocked" || t.Status == "missing_task" || t.Outcome == "missing_task" {
		return decisionThen{"blocked · its extension is not on the server", "◷", "fg.default", false}
	}
	switch t.Status {
	case "pending":
		return decisionThen{"queued", "◷", "fg.muted", false}
	case "waiting":
		return decisionThen{"waiting", "◷", "fg.muted", false}
	case "running":
		return decisionThen{"running", "▶", "state.stale", false}
	case "completing":
		return decisionThen{"finishing", "▶", "state.stale", false}
	case "sleeping":
		return decisionThen{"sleeping", "◷", "state.stale", false}
	case "terminal":
		switch t.Outcome {
		case "completed":
			return decisionThen{"completed", "✓", "state.ok", false}
		case "aborted":
			return decisionThen{"aborted", "−", "fg.muted", false}
		case "failed", "faulted":
			return decisionThen{t.Outcome, "×", "text.failed", t.Outcome == "faulted"}
		}
	}
	return decisionThen{word: content.Plain(t.Status)}
}

func (f decisionFacts) canShowAgain() bool {
	return f.pending.State == client.WriteUnknown || f.row.Status == "answered" && describeDecisionThen(f.row.Then).faulted
}

func (f decisionFacts) authorityOff(cmd keys.CommandID) string {
	switch {
	case !f.live:
		return "offline"
	case f.auth.Code != "" || f.row.Refusal.Code != "":
		return "the server refused this request"
	case !f.known || f.row.Basis == 0:
		return "show the basis first"
	case f.pending.State == client.WriteSending:
		return "sending…"
	case f.row.Status == "superseded" || f.row.Status == "withdrawn" || f.row.Status == "closed" || f.row.Status == "not_open":
		return "this request is no longer open"
	}
	if cmd == "auth.again" {
		if !f.canShowAgain() {
			return "its work did not fail"
		}
		return ""
	}
	if f.pending.State == client.WriteUnknown {
		return "an answer is waiting for a reply"
	}
	if f.row.Status != "open" || f.inbox.Ref != f.row.Ref || f.inbox.Conv != f.row.Conv || f.inbox.Basis != 0 && f.inbox.Basis != f.row.Basis {
		return "this request is no longer open"
	}
	return ""
}

func decisionClock(at client.Stamp) string {
	if !at.Present {
		return ""
	}
	return time.UnixMilli(at.Millis).Format("15:04")
}

func decisionAge(now time.Time, at client.Stamp) string {
	if !at.Present {
		return ""
	}
	m := int64(now.Sub(time.UnixMilli(at.Millis)) / time.Minute)
	switch {
	case m >= 1440:
		return fmt.Sprintf(" · %d d %d h ago", m/1440, m/60%24)
	case m >= 60:
		return fmt.Sprintf(" · %d h %d m ago", m/60, m%60)
	case m > 0:
		return fmt.Sprintf(" · %d m ago", m)
	default:
		return ""
	}
}

func decisionBy(d client.Decision) string {
	var s string
	if d.By != "" {
		s = " · by " + content.Plain(string(d.By))
	}
	if at := decisionClock(d.AnsweredAt); at != "" {
		s += " " + at
	}
	return s
}

func (f decisionFacts) words(now time.Time) string {
	d := f.row
	var s string
	switch {
	case f.pending.State == client.WriteUnknown:
		s = "? answer sent " + decisionClock(f.pending.At) + " · no reply"
	case f.pending.State == client.WriteSending:
		s = "sending…"
	default:
		switch d.Status {
		case "open":
			s = "open"
			if requested := decisionClock(d.RequestedAt); requested != "" {
				s += " · requested " + requested + decisionAge(now, d.RequestedAt)
			}
		case "answered":
			s = "answered " + content.Plain(string(d.Choice)) + decisionBy(d)
		case "superseded":
			s = "superseded"
			if d.ReplacedBy.ID != "" {
				s += " by " + decisionRequestNumber(d.ReplacedBy.ID)
			}
		case "closed":
			s = "no longer open · asking the server"
		case "not_open":
			s = "no longer open"
		default:
			s = content.Plain(d.Status)
		}
	}
	if !f.live && f.inboxAt.Present {
		s += " · as of " + decisionClock(f.inboxAt)
	}
	return s
}

func (f decisionFacts) notice() string {
	if f.auth.Code != "" {
		return "The server refused this device: " + content.Escape(f.auth.Message)
	}
	if f.row.Refusal.Code != "" {
		return f.emptyCopy()
	}
	switch f.row.Status {
	case "superseded":
		by := decisionRequestNumber(f.row.ReplacedBy.ID)
		if by != "" {
			by = " by " + by
		}
		return "Superseded" + by + " · this request can no longer be answered"
	case "withdrawn":
		return "Withdrawn"
	case "not_open":
		return "This request is no longer open."
	}
	return ""
}

func (f decisionFacts) emptyCopy() string {
	switch f.row.Refusal.Code {
	case "unknown_project", "unknown_decision", "unknown_conversation":
		return "gone from the server · " + content.Escape(f.row.Refusal.Message)
	case "unknown_call":
		return "This server has no call decision; it may be older than this client."
	case "bad_request":
		return "The server did not accept the request: " + content.Escape(f.row.Refusal.Message)
	case "":
		if f.live {
			return "Reading the decision…"
		}
		return "No reply from the server. Asking again."
	default:
		return content.Escape(f.row.Refusal.Message)
	}
}

func decisionRequestNumber(id client.DecisionID) string {
	s := string(id)
	if _, n, ok := strings.Cut(s, "#"); ok {
		return "#" + content.Plain(n)
	}
	return content.Plain(s)
}

func decisionEarlierRefs(ref client.DecisionRef) []client.DecisionRef {
	subject, suffix, ok := strings.Cut(string(ref.ID), "#")
	n, err := strconv.Atoi(suffix)
	if !ok || err != nil || n < 2 {
		return nil
	}
	var refs []client.DecisionRef
	for i := n - 1; i > 0; i-- {
		refs = append(refs, client.DecisionRef{Project: ref.Project, ID: client.DecisionID(subject + "#" + strconv.Itoa(i))})
	}
	return refs
}

func (p *decisionPage) detailsView() {
	a := p.a
	ui.Column().Style(style.Width(decisionDetailsWidth), style.Shrink(0), style.Padding(24), style.Gap(12), style.Overflow(style.Scroll),
		style.BorderWidth(0, 0, 0, 1), style.BorderColor(a.paint("border.hairline"))).Children(func() {
		decisionLabel(a, "group", "kind.you", "About")
		fact := func(label string, value func() string, target Target) {
			ui.Column().Style(style.Gap(4)).Children(func() {
				decisionLabel(a, "ui.small", "kind.you", label)
				el := decisionLabel(a, "ui.small", "fg.default", value)
				if target.Conv.ID != 0 {
					el.Role(ui.RoleLink).OnClick(func() { p.a.Navigate(Route{Kind: RouteConversation, Conversation: target.Conv}) })
					p.registerLink(el, target)
				}
			})
		}
		fact("extension", func() string {
			prefix, _, _ := strings.Cut(string(p.ref.ID), ":")
			return content.Plain(prefix)
		}, Target{})
		ui.DynamicOn(func() client.ConvRef { return p.facts().row.Conv }, func(conv client.ConvRef) {
			fact("conversation", func() string { return fmt.Sprintf("#%d", conv.ID) }, Target{Conv: conv})
		})
		fact("basis", func() string {
			d := p.facts().row
			return fmt.Sprintf("entry %d · %d characters", d.Basis, utf8.RuneCountInString(d.Text))
		}, Target{})
		fact("then", func() string { return content.Plain(p.facts().row.Then.Kind) }, Target{})
	})
}
