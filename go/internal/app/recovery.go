package app

import (
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/keys"
)

// Recovery is owned by one paired shell. Construct it before Mount to supply
// Commands, then call Observe once in the same scope as Mount. The client
// owns all persisted state; Recovery only keeps the presentation of sends
// initiated by this shell until the client reports their outcomes.
type Recovery struct {
	client *client.Client
	device string
	sent   map[client.WriteID]sentReadback

	// RestoreInput durably puts a refused input into an empty or already
	// equal draft. It must preserve a different existing draft and return
	// an error without navigating. Outbox removal is a separate local step.
	RestoreInput func(client.InputWrite) error
	// RecoveredDraft is for a lost-reply receipt without a local readback
	// (such as after restoring a profile). Use Model.AnswerReceiptMatches
	// on the persisted notes and images before clearing. If the draft
	// owner also persists a pick, it must equal the receipt's AnswerPick.
	RecoveredDraft func(client.DecisionRef, client.WriteID)
	// FaultRestarted receives the task pinned by the local faulted-answer
	// resend, not its new continuation. It runs only on authoritative done.
	FaultRestarted func(a *App, ref client.DecisionRef, previous client.TaskID)
}

type sentReadback struct {
	view        *answerReadback
	review      client.Review
	faultResend bool
	oldTask     client.TaskID
}

func NewRecovery(c *client.Client, device string) *Recovery {
	return &Recovery{client: c, device: device, sent: make(map[client.WriteID]sentReadback)}
}

func (r *Recovery) Commands() map[keys.CommandID]Handler {
	return map[keys.CommandID]Handler{
		"recover.outbox":    func(a *App, _ Run) { r.OpenOutbox(a) },
		"recover.reconnect": func(_ *App, _ Run) { r.client.Reconnect() },
	}
}

func (r *Recovery) Observe(a *App) {
	rows := a.Model.Field(func(m *client.Model) *[]client.Pending { return &m.Outbox })
	ui.WatchFunc(rows.Get, func(rows, previous []client.Pending) {
		for _, p := range rows {
			if p.Kind != "answer" || p.State == client.WriteSending {
				continue
			}
			if old, ok := pendingWrite(previous, p.ID); ok && old.State == p.State {
				continue
			}
			r.answerOutcome(a, p)
		}
		for id := range r.sent {
			if _, ok := pendingWrite(rows, id); !ok {
				delete(r.sent, id)
			}
		}
	}, slices.Equal)
}

func (r *Recovery) answerOutcome(a *App, p client.Pending) {
	sent, tracked := r.sent[p.ID]
	active := tracked && sent.view.active(a)
	route := a.page.Peek().route
	onBasis := route.Kind == RouteDecision && route.Decision == p.Decision
	m := a.Model.Peek()
	d := recoveryDecision(&m, p.Decision)
	switch p.State {
	case client.WriteUnknown:
		if active {
			a.CloseFloat()
			a.Say("? " + unknownAnswerStatus(p.At))
		}
		return // lost reply may yet be proved; keep the pinned draft until then
	case client.WriteDone:
		if p.AnswerCleared && (!p.AnswerRecovered || d.Status == "answered" && d.Choice == p.AnswerPick) {
			if tracked && sent.view.kind != readbackFaulted && sent.view.options.ClearDrafts != nil {
				if !p.AnswerRecovered || recoveredReadbackMatches(&m, p, sent.review) {
					sent.view.options.ClearDrafts(sent.review)
				}
			} else if !tracked && p.AnswerRecovered && r.RecoveredDraft != nil {
				r.RecoveredDraft(p.Decision, p.ID)
			}
		}
		restarted := tracked && sent.faultResend && p.AnswerOutcome == client.AnswerRecorded &&
			p.Continuation != 0 && p.Continuation != sent.oldTask && (p.Repeated || p.AnswerRecovered)
		if restarted && r.FaultRestarted != nil {
			r.FaultRestarted(a, p.Decision, sent.oldTask)
		}
		if active {
			a.CloseFloat()
		}
		if active || p.AnswerRecovered && onBasis && a.top.Peek() == nil {
			a.Say(r.answerReceipt(p, d, restarted))
		}
	case client.WriteNotRecorded:
		if active {
			a.CloseFloat()
		}
		if onBasis && a.top.Peek() == nil {
			a.Say("Not recorded · this request is still open")
		}
	case client.WriteRefused:
		if active {
			replaced := p.Replacement
			if replaced.ID == "" {
				replaced = readbackClosed(&m, sent.review.Decision()).replaced
			}
			r.answerReply(a, sent.view, p, &m, replaced, true)
		}
	}
	delete(r.sent, p.ID)
}

func recoveredReadbackMatches(m *client.Model, p client.Pending, rv client.Review) bool {
	if p.AnswerPick != rv.Pick() {
		return false
	}
	notes, refs := reviewDrafts(rv)
	return m.AnswerReceiptMatches(p.ID, p.Decision, notes, refs)
}

func (r *Recovery) answerReceipt(p client.Pending, d client.Decision, faulted bool) string {
	pick := content.Plain(string(p.AnswerPick))
	kind := content.Plain(d.Then.Kind)
	if faulted {
		if kind != "" {
			return fmt.Sprintf("Sent again · %s runs again in #%d", kind, d.Conv.ID)
		}
		return "Sent again"
	}
	if p.AnswerRecovered {
		return "Answered " + pick + " · the reply was lost, but it was recorded"
	}
	if p.Repeated {
		if d.By != "" && string(d.By) != r.device {
			return "Already recorded · by " + content.Plain(string(d.By))
		}
		return "Already recorded"
	}
	if kind != "" {
		return fmt.Sprintf("Answered %s · %s runs in #%d", pick, kind, d.Conv.ID)
	}
	return "Answered " + pick
}

// AnswerStatus is the optional decision facts line for an outstanding answer.
// Its empty value leaves the Decision screen's own status copy in place.
func (r *Recovery) AnswerStatus(a *App, ref client.DecisionRef) string {
	return a.Model.Select(func(m *client.Model) string {
		p := answerPending(m, ref)
		switch p.State {
		case client.WriteUnknown:
			return "? " + unknownAnswerStatus(p.At)
		case client.WriteSending:
			return "sending…"
		case client.WriteNotRecorded:
			if recoveryDecision(m, ref).Status == "open" {
				return "not recorded · still open"
			}
		}
		return ""
	}).Get()
}

// RetryWhy/RetryWrite also serve the conversation and project recovery chips.
// The ID is pinned by the caller. Even if a client row's flags are wrong, this
// route has no answer (nor create or stop) authority.
func (r *Recovery) RetryWhy(a *App, id client.WriteID) string {
	return a.Model.Select(func(m *client.Model) string {
		p, ok := pendingWrite(m.Outbox, id)
		if !ok {
			return "no write to retry"
		}
		return retryWhy(m, p)
	}).Get()
}

func retryWhy(m *client.Model, p client.Pending) string {
	switch p.Kind {
	case "answer":
		return "open the decision to send it again"
	case "create":
		return "try again from the start page"
	case "stop":
		return "the run may have stopped · stop is never retried"
	}
	if p.RetryMode == client.RetrySetAgain {
		return "may not have been applied · set it again"
	}
	if p.RetryMode != client.RetryAutomatic && p.RetryMode != client.RetryManual {
		return "this write cannot be retried"
	}
	if !m.WriteReady() {
		return "offline · retry when connected"
	}
	if !p.CanRetry {
		return "this write cannot be retried"
	}
	return ""
}

func (r *Recovery) RetryWrite(a *App, id client.WriteID) {
	if why := r.RetryWhy(a, id); why != "" {
		a.Say(why)
		return
	}
	if err := r.client.Retry(id); err != nil {
		a.Say("could not retry · check the connection and local outbox")
	}
}

func (r *Recovery) deviceLabel() string {
	if r.device == "" {
		return "this device"
	}
	return "this device, " + content.Plain(r.device)
}

func recoveryDecision(m *client.Model, ref client.DecisionRef) client.Decision {
	for _, d := range m.Decisions {
		if d.Ref == ref {
			return d
		}
	}
	return client.Decision{}
}

func answerPending(m *client.Model, ref client.DecisionRef) client.Pending {
	for i := len(m.Outbox) - 1; i >= 0; i-- {
		p := m.Outbox[i]
		if p.Kind == "answer" && p.Decision == ref {
			return p
		}
	}
	return client.Pending{}
}

func pendingWrite(rows []client.Pending, id client.WriteID) (client.Pending, bool) {
	for _, p := range rows {
		if p.ID == id {
			return p, true
		}
	}
	return client.Pending{}, false
}

func recoveryClock(at client.Stamp) string {
	if !at.Present {
		return ""
	}
	return time.UnixMilli(at.Millis).Local().Format("15:04")
}

func nonempty(parts ...string) []string {
	return slices.DeleteFunc(parts, func(s string) bool { return s == "" })
}

// Display only client-projected domain fields. Diagnostic copy may quote a
// server sentence; do not reproduce protocol submission IDs or an auth header
// if one was included in that sentence.
var recoveryPrivate = regexp.MustCompile(`(?i)\b(?:client:[^\s:]+:)?r-[0-9a-hjkmnp-tv-z]{12,26}\b|\bBearer[ \t]+[^\s,;]+`)

func recoveryMessage(s string) string {
	return content.Escape(recoveryPrivate.ReplaceAllString(s, "[redacted]"))
}
