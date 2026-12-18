package client

import (
	"encoding/json"
	"slices"
)

// WriteProblem preserves the server's structured refusal detail, keyed by
// outbox row. Index preserves the order for focusing the first bad option.
type WriteProblem struct {
	ID    WriteID
	Index int
	Problem
}

type bindConflictExtension struct {
	ID WriteID
	ProjectExtension
}

// BindConflict returns the server's existing binding for this refused write,
// not the binding requested in Send or a later project catalogue row.
func (m *Model) BindConflict(id WriteID) (ProjectBinding, bool) {
	p, ok := pendingByID(m, id)
	if !ok || p.bindWorkdir == "" {
		return ProjectBinding{}, false
	}
	binding := ProjectBinding{Project: p.Conv.Project, Workdir: p.bindWorkdir}
	for _, ext := range m.bindExtensions {
		if ext.ID == id {
			binding.Extensions = append(binding.Extensions, ext.ProjectExtension)
		}
	}
	return binding, true
}

// StartedDraft is the first input associated with a successful create. The
// app may transfer its draft if it is still showing that action; this fact
// neither selects a conversation nor sends an input.
func (p Pending) StartedDraft() (InputWrite, bool) {
	if p.Started == (ConvRef{}) {
		return InputWrite{}, false
	}
	return p.RecoveredDraft()
}

// RecoveredDraft also covers a first input that could not be saved after a
// start succeeded. Ordinary refused input goes through Client.OpenDraft.
func (p Pending) RecoveredDraft() (InputWrite, bool) {
	var draft InputWrite
	if p.draft == "" || json.Unmarshal([]byte(p.draft), &draft) != nil {
		return InputWrite{}, false
	}
	var err error
	draft.Snapshots, err = readCaptures(p.Conv.Project, p.captures)
	return draft, err == nil
}

// Recorded offers an exact, authoritative resend only for a recorded answer
// whose continuation faulted. A partial decision or missing annotations
// cannot become a readback. It still takes an explicit Answer to send it.
func (m *Model) Recorded(ref DecisionRef) (Review, bool) {
	d, ok := decisionByRef(m.Decisions, ref)
	if !ok || d.recordedNotes == "" || !faultedDecision(d) {
		return Review{}, false
	}
	var notes []answerAnnotation
	if json.Unmarshal([]byte(d.recordedNotes), &notes) != nil || !validAnnotations(notes) {
		return Review{}, false
	}
	return m.recordedReview(answerEvidence{read: decisionRead{Row: d}, annotations: notes, hasAnnotations: true})
}

func (c *Client) reduceWriteEvent(m *Model, f fact, r request, fx *[]effect) {
	o := c.writes.outbox
	if o == nil {
		*fx = m.apply(f)
		return
	}
	switch v := f.event.(type) {
	case writeCompleted:
		c.finishWrite(m, f.at, r.write, v.reply, fx)
		return
	case attachmentStep:
		c.finishAttachmentStep(m, f.at, r, v, fx)
		return
	case answerChecked:
		if v.refusal.Code == "unauthorized" {
			m.unauthorized(v.refusal, f.at)
		}
		plan, err := o.reconcile(m, r.check, v.evidence, f.at.Millis)
		c.writeEffects(m, f.at, r.check.ID, plan, fx)
		m.writeError(f.at, r.check.ID, publicWriteError(err))
		return
	}

	ready, focused := m.WriteReady(), m.session.focused
	*fx = m.apply(f)
	if cmd, ok := f.event.(command); m.Link.State == Revoked || m.session.closed || ok && cmd.kind == reconnect {
		c.interruptWrites(m, f.at, fx)
	}
	if m.Link.State == Revoked || m.session.closed {
		return
	}
	if v, ok := f.event.(streamFrame); ok && m.acceptedInboxFrame(f.id) {
		plan, err := o.answerInbox(m, f.at.Millis, v.first)
		c.writeEffects(m, f.at, "", plan, fx)
		m.writeError(f.at, "", publicWriteError(err))
		// A new frame that shows a request again invalidates a check for its absence.
		for _, a := range c.attempts {
			if a.op == answerCheckOp {
				if _, present := decisionByRef(m.Inbox, a.check.Decision); present {
					discardAttempt(fx, a.id)
				}
			}
		}
	}
	refocused := !focused && m.session.focused
	if refocused && m.WriteReady() && slices.ContainsFunc(m.Outbox, func(p Pending) bool { return p.Kind == "answer" && p.State == WriteUnknown }) {
		m.renewInbox(f.at, fx)
	}
	if (!ready && m.WriteReady()) || refocused || due(c.writes.wake, f.at) {
		c.resumeWrites(m, f.at, fx)
	}
}

func (c *Client) finishWrite(m *Model, at Stamp, call writeCall, reply writeReply, fx *[]effect) {
	if reply.outcome == callRefused {
		m.projectOptionRefusal(call, &reply.refused)
	}
	if reply.refused.Refusal.Code == "unauthorized" {
		m.unauthorized(reply.refused.Refusal, at)
	}
	if call.Conv.IsServerChat() {
		code := reply.refused.Refusal.Code
		if call.Conv == m.ServerChat.Ref && (code == "unknown_conversation" || code == "unknown_model" && call.Kind != "setModel") {
			// No exact status was returned, but the last ready status can no
			// longer authorize fresh text even if we lose the link now.
			m.ServerChat.ModelStatus = ""
		}
		if call.Kind == "setModel" || serverChatLookupRefusal(code) {
			m.refreshServerChat(at, fx)
		}
	}
	if call.Kind == "answer" {
		m.invalidateRead(readKey{kind: decisionCall, decision: call.Decision}, fx)
	}
	plan, err := c.writes.outbox.complete(m, call, reply, at.Millis, m.WriteReady())
	c.writeEffects(m, at, call.ID, plan, fx)
	m.writeError(at, call.ID, publicWriteError(err))
	m.startReads(at, fx)
}

// Closing/replacing a session makes an in-flight write uncertain, not refused
// or done. No subsequent callback from those generations can settle it.
func (c *Client) interruptWrites(m *Model, at Stamp, fx *[]effect) {
	for _, a := range c.attempts {
		switch a.op {
		case writeOp:
			discardAttempt(fx, a.id)
			if a.transfer != nil {
				c.finishAttachmentStep(m, at, a.request, attachmentStep{}, fx)
			} else {
				c.finishWrite(m, at, a.write, writeReply{}, fx)
			}
		case answerCheckOp:
			discardAttempt(fx, a.id)
			// An empty result releases this check but is not evidence about
			// the answer. A future inbox generation can ask again.
			_, _ = c.writes.outbox.reconcile(m, a.check, answerEvidence{}, at.Millis)
		case getAttachmentOp:
			// Publication detaches callbacks; also stop the I/O if the
			// download started after its callback was already detached.
			discardAttempt(fx, a.id)
		}
	}
}

func (c *Client) writeEffects(m *Model, at Stamp, id WriteID, plan []writeEffect, fx *[]effect) {
	for _, e := range plan {
		switch v := e.(type) {
		case writeCall:
			c.planWriteAttempt(m, at, v, fx)
		case writeWake:
			c.writes.wake = earlier(c.writes.wake, Stamp{v.At, true})
		case startedConversation:
			ref := v.Draft.Conv
			updateWriteRow(m, id, func(p *Pending) {
				p.Started = ref
				p.StartModel, p.StartWorkflow = v.Selection.Model, v.Selection.Workflow
				p.draft = draftValue(v.Draft)
			})
			if indexBy(m.Conversations, ref, func(r ConvRow) ConvRef { return r.Ref }) < 0 {
				m.Conversations = withRow(m.Conversations, -1, ConvRow{Ref: ref})
			}
		case keepInputDraft:
			updateWriteRow(m, id, func(p *Pending) {
				if p.Kind != "input" {
					p.draft, p.captures = draftValue(v.InputWrite), captureValue(v.Snapshots)
				}
			})
		case blockedStartOptions:
			m.WriteFailure.Project, m.WriteFailure.Option = v.Project, v.Problem
		case clearAnswerDraft:
			d, _ := decisionByRef(m.Decisions, v.Decision)
			updateWriteRow(m, v.ID, func(p *Pending) {
				p.AnswerCleared, p.AnswerRecovered, p.AnswerPick = true, v.Lost, v.Pick
				p.Continuation = d.Continuation
			})
		case writeReceipt:
			updateWriteRow(m, v.ID, func(p *Pending) {
				p.Submission, p.Attachment, p.Repeated = v.Submission, v.Attachment, v.Repeated
			})
			if v.Kind == "setOptions" {
				m.applyOptionsReceipt(v, at, fx)
			} else {
				m.refreshOwnWrite(v.Kind, v.Conv.Project, v.Decision, at, fx)
			}
		case refusedWrite:
			m.noteWriteRefusal(v, at, fx)
		case wakeAnswerReads:
			m.renewInbox(at, fx)
		case answerCheck:
			// The evidence may be inconclusive. It does not replace decision detail.
			*fx = append(*fx, effect{run: request{id: m.nextID(), at: at, op: answerCheckOp, check: v}})
		case answerSettled:
			m.settleDecisionRead(v.Decision, v.HasText, at, fx)
		}
	}
}

func (m *Model) answerWasSuperseded(ref DecisionRef) bool {
	d, ok := decisionByRef(m.Decisions, ref)
	return ok && d.Status == "superseded"
}

func (m *Model) noteWriteRefusal(v refusedWrite, at Stamp, fx *[]effect) {
	p, ok := pendingByID(m, v.ID)
	if !ok {
		return
	}
	m.WriteProblems = filterRows(m.WriteProblems, func(p WriteProblem) bool { return p.ID != v.ID })
	for i, problem := range v.Read.Problems {
		m.WriteProblems = withRow(m.WriteProblems, -1, WriteProblem{v.ID, i, problem})
	}
	if stored := v.Read.Project; v.Kind == "bind" && v.Read.Refusal.Code == "conflict" &&
		stored.ID == p.Conv.Project && stored.Workdir != "" {
		updateWriteRow(m, v.ID, func(p *Pending) { p.bindWorkdir = stored.Workdir })
		for _, ext := range stored.Extensions {
			m.bindExtensions = withRow(m.bindExtensions, -1, bindConflictExtension{v.ID, ext})
		}
	}
	if v.Kind == "answer" && v.Read.Refusal.Code == "not_open" {
		replacement := v.Read.Open.Row.Ref
		if validDecision(replacement) && replacement != p.Decision {
			updateWriteRow(m, p.ID, func(p *Pending) { p.Replacement = replacement })
			if old, ok := decisionByRef(m.Decisions, p.Decision); ok {
				old.ReplacedBy = replacement
				m.Decisions = putDecision(m.Decisions, old)
			}
		}
	}
	if v.Kind == "answer" && v.Read.Refusal.Code != "unauthorized" {
		m.renewWatchedDecision(p.Decision, at, fx)
	}
	switch v.Read.Refusal.Code {
	case "unknown_model":
		m.renewRead(readKey{kind: modelsRead}, at, fx)
	case "options_invalid":
		m.renewRead(readKey{kind: optionsCall, project: p.Conv.Project}, at, fx)
		if v.Kind == "create" && len(v.Read.Problems) != 0 {
			updateWriteRow(m, p.ID, func(p *Pending) {
				p.OptionProblem = OptionError{Extension: p.StartWorkflow, Problem: v.Read.Problems[0]}
			})
		}
	}
}

// A newer write to the same extension owns its display, even if the
// older write later settles or runs another exact-body attempt.
func (m *Model) noteOptionsWrite(id WriteID, w SetOptions) {
	for i, p := range m.Outbox {
		if p.Conv.Project == w.Project && p.OptionExtension == w.Extension &&
			(p.State == WriteSending || p.State == WriteUnknown) && !p.optionSuperseded {
			p.optionSuperseded = true
			m.Outbox = withRow(m.Outbox, i, p)
		}
	}
	diagnostics := m.optionDiagnostics(w.Project, w.Extension)
	for name := range w.Patch {
		_, known := diagnostics.fields[name]
		diagnostics.private = diagnostics.private || !known
	}
	updateWriteRow(m, id, func(p *Pending) {
		p.OptionExtension, p.optionPrivate = w.Extension, diagnostics.private
	})
}

func (m *Model) applyOptionsReceipt(v writeReceipt, at Stamp, fx *[]effect) {
	row, ok := pendingByID(m, v.ID)
	if !ok || row.optionSuperseded {
		return
	}
	if v.Options != nil && row.OptionExtension != "" {
		m.updateProject(v.Conv.Project, func(p *Project) {
			var options []Option
			for i, field := range p.Options {
				// Use the held schema: unknown fields could be secrets.
				if field.Key.Extension != row.OptionExtension {
					continue
				}
				value := optionValue(field.Format, v.Options[field.Key.Name])
				if field.Value != value {
					if options == nil {
						options = slices.Clone(p.Options)
					}
					options[i].Value = value
				}
			}
			if options != nil {
				p.Options = options
			}
		})
	}
	m.renewRead(readKey{kind: optionsCall, project: v.Conv.Project}, at, fx)
}

// For stream-owned state (input/continue/stop/setModel), only the accepted
// stream may update live settings or the queue. The calls below own other
// records; renew them after the write so a pre-write poll cannot win.
func (m *Model) refreshOwnWrite(kind string, project ProjectID, decision DecisionRef, at Stamp, fx *[]effect) {
	switch kind {
	case "create":
		m.renewRead(readKey{kind: conversationsRead, project: project}, at, fx)
	case "bind", "addExtensions", "removeExtensions":
		m.renewRead(readKey{kind: projectsRead}, at, fx)
		m.renewRead(readKey{kind: optionsCall, project: project}, at, fx)
	case "answer":
		// The receipt settled the decision but doesn't carry its then state.
		// finishWrite already invalidated any detail request from before it.
		m.queueDecisionOnce(decision, later(at, 1_000))
	}
}
