package app

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
)

// ReadbackOptions comes from the mounted Decision screen. Basis is the last
// basis drawn by that page, not a new lookup at command time. A zero Basis
// means the page has not drawn it. ShownPercent informs the reader, not the
// send gate. Captures are immutable device bytes in note order. Attachments
// can name already-hosted snapshots. KnownImage is cache only; it never fetches.
//
// ClearDrafts runs on authoritative recording, including a recovered reply.
// Use the sent Review to clear only the corresponding local draft revision.
type ReadbackOptions struct {
	Basis        client.Decision
	ShownPercent int
	FoldedBasis  bool // informational only: the exact basis is unchanged
	ChangesView  bool
	Notes        []client.Note
	Attachments  [][]client.SnapshotRef
	Captures     [][]client.AttachmentSnapshot
	KnownImage   func(client.SnapshotRef) *ui.Bitmap
	ClearDrafts  func(client.Review)
}

type readbackKind uint8

const (
	readbackAnswer readbackKind = iota
	readbackLost
	readbackFaulted
)

var readbackArm = func() time.Duration {
	var t struct {
		Tau struct {
			Client struct {
				Arm int `json:"readback_arm"`
			} `json:"client_ms"`
		}
	}
	decodeToken(design.Tokens, &t)
	return time.Duration(t.Tau.Client.Arm) * time.Millisecond
}()

// ReadbackWhy is the Decision screen's Why for auth.answer and auth.again.
// It does not check input ownership: the shell does that for chip lighting
// and dispatch. OpenReadback also checks ownership, so palette invocation or
// another caller cannot use this predicate as permission to send.
func (r *Recovery) ReadbackWhy(a *App, run Run, basis client.Decision) string {
	if run.Command != "auth.answer" && run.Command != "auth.again" {
		return "" // this portion of Screen.Why does not own other commands
	}
	if why := readbackRouteWhy(a, run); why != "" {
		return why
	}
	return a.Model.Select(func(m *client.Model) string { return readbackWhy(m, run, basis) }).Get()
}

func readbackRouteWhy(a *App, run Run) string {
	route := a.Route()
	if route.Kind != RouteDecision || run.Route != route || route.Decision.ID == "" ||
		(run.Target.Decision != (client.DecisionRef{}) && run.Target.Decision != route.Decision) ||
		(run.Command != "auth.answer" && run.Command != "auth.again") {
		return "open a decision first"
	}
	return ""
}

func readbackLinkWhy(m *client.Model) string {
	switch {
	case m.Link.State == client.Revoked:
		return "revoked · nothing is sent"
	case m.Authorization.Code != "":
		return "not authorized · nothing is sent"
	case !m.WriteReady():
		return "offline · answer when connected"
	case !m.InboxLive():
		return "waiting for the decision inbox"
	}
	return ""
}

func sameDrawnBasis(a, b client.Decision) bool {
	return a.Ref == b.Ref && a.Conv == b.Conv && a.Subject == b.Subject && a.Basis == b.Basis &&
		a.HasText && b.HasText && a.Text == b.Text
}

func readbackWhy(m *client.Model, run Run, basis client.Decision) string {
	ref := run.Route.Decision
	if why := readbackLinkWhy(m); why != "" {
		return why
	}
	d := recoveryDecision(m, ref)
	if d.Ref != ref || !d.HasText || basis.Ref != ref || !basis.HasText {
		return "read the basis first"
	}
	if !sameDrawnBasis(d, basis) {
		return "the basis changed · read it again"
	}
	p := answerPending(m, ref)
	if p.State == client.WriteSending {
		return "answer sending…"
	}
	if run.Command == "auth.again" {
		if p.State == client.WriteUnknown {
			if rv, ok := m.Stored(p.ID); ok && m.CanAnswer(rv) {
				return ""
			}
			return "the stored answer no longer matches this decision"
		}
		if rv, ok := m.Recorded(ref); ok && m.CanAnswer(rv) {
			return ""
		}
		if d.Status == "answered" && d.Then.Outcome == "faulted" {
			return "the recorded answer is not available"
		}
		return "no lost reply or faulted answer to send again"
	}
	if p.State == client.WriteUnknown {
		return unknownAnswerStatus(p.At)
	}
	if _, ok := m.Review(ref, "", nil); !ok {
		if d.Status == "answered" {
			return "this request was already answered"
		}
		return readbackClosed(m, d).reason
	}
	return ""
}

// OpenReadback is the shared opener for the Decision key, header chip and
// palette (after it returns keys to the stage). Only the stage's own pinned
// route may open it. No opener sends anything.
func (r *Recovery) OpenReadback(a *App, run Run, opt ReadbackOptions) {
	if run.Repeat {
		return
	}
	if why := readbackRouteWhy(a, run); why != "" {
		a.Say(why)
		return
	}
	page := a.page.Peek()
	if a.active() != page || page.scope.Peek() != (keyScope{keys.Decision, keys.Normal}) {
		a.Say("return to the decision in Normal mode")
		return
	}
	if !page.host.Valid() || page.host.Bounds().Empty() {
		a.Say("read the basis first")
		return
	}
	m := a.Model.Peek()
	if why := readbackWhy(&m, run, opt.Basis); why != "" {
		a.Say(why)
		return
	}
	f := &answerReadback{options: opt, route: run.Route, keep: run.Target}
	ref := run.Route.Decision
	p := answerPending(&m, ref)
	var rv client.Review
	var ok bool
	switch {
	case run.Command == "auth.again" && p.State == client.WriteUnknown:
		f.kind, f.stored, f.lostAt = readbackLost, p.ID, p.At
		rv, ok = m.Stored(p.ID)
	case run.Command == "auth.again":
		f.kind = readbackFaulted
		rv, ok = m.Recorded(ref)
	case p.State == client.WriteNotRecorded:
		// A fresh inbox proved the previous attempt did not land. Offer its
		// exact pick and notes as a new, editable answer, not a resend.
		if previous, found := m.Stored(p.ID); found {
			notes, refs := reviewDrafts(previous)
			rv, ok = m.ReviewWithAttachments(ref, previous.Pick(), notes, refs)
		}
	default:
		if len(opt.Captures) != 0 {
			rv, ok = m.ReviewWithCaptures(ref, run.Target.Choice, opt.Notes, opt.Captures)
		} else if len(opt.Attachments) == 0 {
			rv, ok = m.Review(ref, run.Target.Choice, opt.Notes)
		} else {
			rv, ok = m.ReviewWithAttachments(ref, run.Target.Choice, opt.Notes, opt.Attachments)
		}
	}
	if !ok || rv.Pick() != "" && !m.CanAnswer(rv) {
		a.Say("the pick or notes could not be read back · nothing was sent")
		return
	}
	// The view and all subsequent picks use only this Review, never the
	// caller's draft slices or a later record from the server.
	f.review, f.choices = rv, rv.Choices()
	f.options.Notes, f.options.Attachments, f.options.Captures = nil, nil, nil
	f.pick = ui.NewSignal(readbackPick{rv.Pick(), 1})
	f.details, f.sending = ui.NewSignal(false), ui.NewSignal(false)
	r.mountReadback(a, f)
}

func reviewDrafts(rv client.Review) ([]client.Note, [][]client.SnapshotRef) {
	notes := rv.Notes()
	refs := make([][]client.SnapshotRef, len(notes))
	for i := range refs {
		refs[i] = rv.NoteAttachments(i)
	}
	return notes, refs
}

type readbackPick struct {
	id      client.ChoiceID
	version uint64
}

type answerReadback struct {
	kind    readbackKind
	options ReadbackOptions
	route   Route
	keep    Target
	modal   *modal
	stored  client.WriteID
	lostAt  client.Stamp
	review  client.Review
	choices []client.Choice
	pick    *ui.Signal[readbackPick]
	details *ui.Signal[bool]
	sending *ui.Signal[bool]
	first   time.Time
	painted uint64
}

func (f *answerReadback) active(a *App) bool {
	return f.modal != nil && a.top.Peek() == f.modal && a.page.Peek().route == f.route
}

func (r *Recovery) mountReadback(a *App, f *answerReadback) {
	d := f.review.Decision()
	tag, instruction, meta := "◆ ANSWER", "send this answer", decisionMeta(d)
	if f.kind != readbackAnswer {
		tag, instruction = "◆ SEND AGAIN", "send it again"
	}
	if f.kind == readbackLost {
		meta = "? " + unknownAnswerStatus(f.lostAt)
	}
	a.Float(Float{
		Ctx: keys.Readback, Title: recoveryTitle(d), Keep: f.keep, SolidBadge: true,
		Head: func() { a.answerHead(d, tag, meta, true) },
		Body: func() {
			r.readbackBody(a, f)
			ui.Watch(func() readbackVeto {
				_ = f.pick.Get() // recheck the exact Review when a user picks
				if f.sending.Get() {
					return readbackVeto{}
				}
				return a.Model.Select(func(m *client.Model) readbackVeto { return f.veto(m) }).Get()
			}, func(v readbackVeto, _ readbackVeto) {
				if v.reason != "" && f.active(a) {
					r.replaceWithVeto(a, f, v)
				}
			})
		},
		Foot: func() { f.foot(a, instruction) },
		Why: func(_ *App, run Run) string {
			if run.Command == "readback.details" && f.sending.Get() {
				return "sending…"
			}
			return ""
		},
		Run: map[keys.CommandID]Handler{
			"readback.confirm": func(a *App, run Run) { r.confirmReadback(a, f, run) },
			"readback.pick":    func(_ *App, run Run) { f.movePick(run) },
			"readback.details": func(_ *App, _ Run) {
				if !f.sending.Peek() && len(f.review.Notes()) != 0 {
					f.details.Set(!f.details.Peek())
				}
			},
		},
	})
	f.modal = a.top.Peek()
}

func (f *answerReadback) movePick(run Run) {
	if f.sending.Peek() || run.Click || f.kind != readbackAnswer || len(run.Keys) != 1 || len(f.choices) == 0 {
		return
	}
	at := slices.IndexFunc(f.choices, func(c client.Choice) bool { return c.ID == f.review.Pick() })
	switch k := run.Keys[0]; k {
	case "j":
		at = min(at+1, len(f.choices)-1)
	case "k":
		at = max(at-1, 0)
	default:
		if len(k) != 1 || k[0] < '1' || k[0] > '9' || len(f.choices) > 9 || int(k[0]-'1') >= len(f.choices) {
			return
		}
		at = int(k[0] - '1')
	}
	pick := f.choices[at].ID
	state := f.pick.Peek()
	if pick == state.id {
		return
	}
	if rv, ok := f.review.WithPick(pick); ok {
		f.review = rv
		f.pick.Set(readbackPick{pick, state.version + 1})
	}
}

func (f *answerReadback) veto(m *client.Model) readbackVeto {
	pinned := f.review.Decision()
	d := recoveryDecision(m, pinned.Ref)
	closed := readbackClosed(m, pinned)
	if closed.replaced.ID != "" || !sameDrawnBasis(d, pinned) || d.Status != pinned.Status ||
		f.kind == readbackAnswer && closed.closed {
		return closed
	}
	// A disconnected link is not proof that the decision was changed. Its
	// own disabled reason gates y until the client receives usable evidence.
	if readbackLinkWhy(m) != "" {
		return readbackVeto{}
	}
	if f.review.Pick() != "" {
		if m.CanAnswer(f.review) {
			return readbackVeto{}
		}
	} else if _, ok := m.Review(pinned.Ref, "", nil); ok {
		return readbackVeto{}
	}
	return closed
}

func (r *Recovery) confirmReadback(a *App, f *answerReadback, run Run) {
	if !f.active(a) || run.Route != f.route || f.sending.Peek() || run.Click || run.Repeat || run.Count > 1 ||
		!slices.Equal(run.Keys, []keys.Key{"y"}) {
		return
	}
	if f.first.IsZero() || a.ctx.Now().Sub(f.first) < readbackArm || f.painted != f.pick.Peek().version {
		a.Say("read it first")
		return
	}
	if f.review.Pick() == "" {
		a.Say("pick a choice first")
		return
	}
	m := a.Model.Peek()
	if v := f.veto(&m); v.reason != "" {
		r.replaceWithVeto(a, f, v)
		return
	}
	if why := readbackLinkWhy(&m); why != "" {
		a.Say(why)
		return
	}
	rv := f.review
	if f.kind == readbackLost {
		// The pinned Review passed CanAnswer, including equality with the
		// exact stored bytes. Read the retained request now; no draft, wire
		// fields or choice is rebuilt for an unknown-outcome resend.
		var ok bool
		rv, ok = m.Stored(f.stored)
		if !ok {
			a.Say("the stored answer changed · nothing was sent")
			return
		}
	}
	f.sending.Set(true) // protect this flow from its own synchronous sending row
	id := r.client.Answer(rv)
	if id == "" {
		f.sending.Set(false)
		now := a.Model.Peek()
		message := recoveryMessage(now.WriteFailure.Message)
		if message == "" {
			message = "answer not sent · check the connection and local outbox"
		}
		a.Say(message)
		return
	}
	sent := r.sent[id]
	sent.view, sent.review = f, rv
	if f.kind == readbackFaulted {
		sent.faultResend, sent.oldTask = true, rv.Decision().Continuation
	}
	r.sent[id] = sent
}

func (f *answerReadback) paintSummary(p *ui.Painter, bounds ui.Rect) {
	if bounds.Empty() || bounds.Intersect(p.Visible()) != bounds {
		return
	}
	if f.first.IsZero() {
		f.first = p.Now()
	}
	pick := f.pick.Peek()
	if f.kind != readbackAnswer || pick.id == "" {
		f.painted = pick.version
	}
}

func (f *answerReadback) paintChoice(id client.ChoiceID, p *ui.Painter, bounds ui.Rect) {
	pick := f.pick.Peek()
	if pick.id == id && !bounds.Empty() && bounds.Intersect(p.Visible()) == bounds {
		f.painted = pick.version
	}
}

func (f *answerReadback) foot(a *App, instruction string) {
	a.recoveryFoot(func() {
		ui.Show(f.sending.Get, func() { a.text("sending…", "ui.small", "fg.muted") })
		ui.Show(func() bool { return !f.sending.Get() }, func() {
			a.recoveryHint("Press Y to "+instruction, "y", instruction, func() { a.Say("press y to " + instruction) }, "")
			a.recoveryHint("", "n Esc q", "cancel", nil, "")
		})
	})
}

func unknownAnswerStatus(at client.Stamp) string {
	if !at.Present {
		return "answer sent · no reply"
	}
	return fmt.Sprintf("answer sent %s · no reply", recoveryClock(at))
}
