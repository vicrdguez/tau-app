package main

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/content"
)

// The same minimum exposure as desktop, followed by a separate phone press.
var phoneReadbackArm = func() time.Duration {
	var tokens struct {
		Tau struct {
			Client struct {
				ReadbackArm int `json:"readback_arm"`
			} `json:"client_ms"`
		}
	}
	if err := json.Unmarshal(design.Tokens, &tokens); err != nil || tokens.Tau.Client.ReadbackArm <= 0 {
		panic("missing readback_arm design token")
	}
	return time.Duration(tokens.Tau.Client.ReadbackArm) * time.Millisecond
}()

type phoneAnswerReview struct {
	frozen client.Review
	basis  *decisionBasis // fresh reviews only; stored answers do not adopt drafts
}

func phoneChoices(m client.Model, ref client.DecisionRef) []client.Choice {
	var choices []client.Choice
	for _, choice := range m.Choices {
		if choice.Decision == ref {
			choices = append(choices, choice)
		}
	}
	return choices
}

func (p *decisionReader) answerChoices() {
	if p.choosing.Get() || !p.a.active.Get() || !p.canEdit() {
		return
	}
	m := p.a.model.Get()
	row, basis := p.detail.Get(), p.basis.Get()
	choices := phoneChoices(m, p.ref)
	_, ok := m.Review(p.ref, "", nil)
	if !m.WriteReady() || !ok || basis == nil || len(choices) == 0 {
		return
	}
	ui.Box().Style(line)
	ui.Text("Choose an answer").Style(metaText)
	for _, choice := range choices {
		label := noteProse(string(choice.ID))
		painted := false
		phoneButton("Choose "+string(choice.ID), func() {
			if !painted || p.basis.Peek() != basis {
				return
			}
			m := p.a.model.Peek()
			if decisionRowFrom(m.Decisions, p.ref) != row || !slices.Equal(phoneChoices(m, p.ref), choices) {
				return
			}
			frozen, ok := m.Review(p.ref, choice.ID, p.drafts.orderedNotes(basis))
			if ok && frozen.Decision() == row {
				p.openAnswerReview(&phoneAnswerReview{frozen, basis})
			}
		}).Style(style.Width(style.Fill), style.Padding(8, 14), style.Background(style.Palette.Surface), style.Justify(style.Start)).
			DrawOver(func(p *ui.Painter, r ui.Rect) { painted = painted || visibleReadbackPaint(p, r) }).
			Children(func() {
				ui.Text(label).Style(style.Grow(1), style.MinWidth(0))
				ui.Text("›").Style(metaText).AccessHidden(true)
			})
	}
}

func (p *decisionReader) storedReview(m client.Model, id client.WriteID) *phoneAnswerReview {
	frozen, ok := m.Stored(id)
	if !ok || !m.CanAnswer(frozen) {
		return nil
	}
	basis := p.basis.Get()
	for _, draft := range p.drafts.rows.Get() {
		if draft.SentBy == id && draft.Key.Ref == p.ref && (basis == nil || draft.Key != basis.key) {
			return nil // the saved passage quotes don't belong to this source
		}
	}
	// Phone drafts are text only. Never resend a payload with attachments
	// that this readback cannot show (e.g. an imported desktop outbox).
	for i := range frozen.Notes() {
		if len(frozen.NoteAttachments(i)) != 0 {
			return nil
		}
	}
	return &phoneAnswerReview{frozen: frozen}
}

func (p *decisionReader) canConfirm(r *phoneAnswerReview, m client.Model, active bool, current *page) bool {
	if !active || current != p.page || !m.CanAnswer(r.frozen) {
		return false
	}
	d := decisionRowFrom(m.Decisions, p.ref)
	return d == r.frozen.Decision() && slices.Equal(phoneChoices(m, p.ref), r.frozen.Choices())
}

func (p *decisionReader) openAnswerReview(r *phoneAnswerReview) {
	if p.review.Peek() == nil && p.canConfirm(r, p.a.model.Peek(), p.a.active.Peek(), p.a.page.Peek()) {
		p.answerProblem.Set("")
		p.review.Set(r)
	}
}

func (p *decisionReader) confirmAnswer(r *phoneAnswerReview) {
	a := p.a
	if p.review.Peek() != r || a.client == nil || !p.canConfirm(r, a.model.Peek(), a.active.Peek(), a.page.Peek()) {
		return
	}
	// Consume the confirmation before Answer can synchronously publish a
	// model change. No callback can submit this sheet twice, even on failure.
	p.review.Set(nil)
	id := a.client.Answer(r.frozen)
	if id == "" {
		p.answerProblem.Set("Answer not sent. Check your connection and this phone's storage, then review again.")
		return
	}
	if r.basis != nil {
		p.drafts.markSubmitted(id, r.basis.key, r.frozen.Notes())
	}
}

func visibleReadbackPaint(p *ui.Painter, r ui.Rect) bool {
	return !r.Intersect(p.Visible()).Empty()
}

func (p *decisionReader) answerSheet(r *phoneAnswerReview, panel ui.Element) {
	c := ui.Current()
	armed := ui.NewSignal(false)
	var stopArm func()
	var pick ui.Element
	ui.OnCleanup(func() {
		if stopArm != nil {
			stopArm()
		}
	})
	paintPick := func(painter *ui.Painter, bounds ui.Rect) {
		if stopArm == nil && visibleReadbackPaint(painter, bounds) {
			stopArm = c.After(phoneReadbackArm, func() { armed.Set(true) })
		}
	}
	close := func() { p.review.Set(nil) }
	heading, send := "Review answer", "Send answer"
	if r.basis == nil {
		heading, send = "Review stored answer", "Send answer again"
	}
	d := r.frozen.Decision()
	title := d.Title
	if title == "" {
		title = "Request"
	}
	phoneDecisionSheet(panel, heading, 510, close).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Text(heading).Role(ui.RoleHeading).Style(style.FontSize(23), style.FontWeight(style.Light), style.Grow(1), style.MinWidth(0))
			decisionAction("Cancel", close)
		})
		ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 6), style.Gap(8)).Children(func() {
				ui.Text(content.Escape(string(d.Ref.Project) + " · " + string(d.Ref.ID))).Style(metaText)
				ui.Text(content.Plain(title)).Style(style.FontWeight(style.Semibold))
				ui.Box().Style(line)
				ui.Text("Answer").Style(metaText)
				pick = ui.Text(noteProse(string(r.frozen.Pick()))).Style(style.FontSize(18), style.FontWeight(style.Semibold)).DrawOver(paintPick)
				if r.basis == nil {
					noticeText("No reply to this answer. Check the conversation if you're unsure.")
				}
				for _, note := range r.frozen.Notes() {
					ui.Box().Style(line)
					if note.Scope == client.PassageNote {
						ui.Text("Note on block").Role(ui.RoleHeading).Style(metaText)
						ui.Text(noteProse(d.Text[note.Start:note.End])).Style(style.FontSize(15), style.TextColor(style.Palette.TextMuted),
							style.Padding(2, 8), style.BorderWidth(0, 0, 0, 2), style.BorderColor(style.Palette.Accent))
					} else {
						ui.Text("Whole document note").Role(ui.RoleHeading).Style(metaText)
					}
					ui.Text(noteProse(note.Text)).Style(style.FontSize(16))
				}
			})
		})
		// The fixed footer also keeps down events out of mygo's deferred
		// scroll gesture recognition. An early down hits a disabled button;
		// arming before that finger lifts cannot turn it into a click.
		phoneButton(send, func() {
			if armed.Peek() {
				p.confirmAnswer(r)
			}
		}).Disabled(func() bool { return !armed.Get() }).
			OnKey(func(k ui.KeyEvent) bool { return k.Key == ui.KeyEnter || k.Key == ui.KeySpace }).
			Style(style.Width(style.Fill), style.NoShrink(true), style.MinHeight(52),
				style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText),
				style.Pressed(style.Background(style.Palette.AccentPressed)),
				style.Disabled(style.Background(style.Palette.Surface), style.TextColor(style.Palette.TextMuted))).
			Children(func() { ui.Text(send).Style(style.FontWeight(style.Semibold)) })
	})
	// Insets can cover the review before the initial exposure completes.
	// Count from a new paint after a change, not time behind the keyboard.
	type viewport struct {
		safe ui.Insets
		size ui.Size
	}
	safe, size := c.SafeArea(), c.Size()
	ui.Watch(func() viewport { return viewport{safe.Get(), size.Get()} }, func(_, _ viewport) {
		if stopArm != nil && !armed.Peek() {
			stopArm()
			stopArm = nil
			pick.Repaint()
		}
	})
}
