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
	i := indexBy(m.streams, f.id, func(s streamState) uint64 { return s.id })
	inbox := f.id != 0 && i >= 0 && m.streams[i].key.kind == inboxStream
	*fx = m.apply(f)
	if cmd, ok := f.event.(command); m.Link.State == Revoked || m.session.closed || ok && cmd.kind == reconnect {
		c.interruptWrites(m, f.at, fx)
	}
	if m.Link.State == Revoked || m.session.closed {
		return
	}
	if v, ok := f.event.(streamFrame); inbox && ok && i < len(m.streams) && m.streams[i].id == f.id && m.streams[i].live {
		plan, err := o.answerInbox(m, f.at.Millis, v.first)
		c.writeEffects(m, f.at, "", plan, fx)
		m.writeError(f.at, "", publicWriteError(err))
		// A new frame that shows a request again invalidates a check for its absence.
		for gen, r := range c.writes.attempts {
			if r.op == answerCheckOp {
				if _, present := decisionByRef(m.Inbox, r.check.Decision); present {
					cancelWritePlan(fx, gen)
				}
			}
		}
	}
	refocused := !focused && m.session.focused
	if refocused && m.WriteReady() && slices.ContainsFunc(m.Outbox, func(p Pending) bool { return p.Kind == "answer" && p.State == WriteUnknown }) {
		m.renewAnswerInbox(f.at, fx)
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
	if call.Kind == "answer" {
		m.invalidateWriteRead(readKey{kind: decisionCall, decision: call.Decision}, fx)
	}
	plan, err := c.writes.outbox.complete(m, call, reply, at.Millis, m.WriteReady())
	c.writeEffects(m, at, call.ID, plan, fx)
	m.writeError(at, call.ID, publicWriteError(err))
	if m.session.ready && m.Link.State != Offline && m.Link.State != Revoked {
		m.startReads(at, fx)
	}
}

// Closing/replacing a session makes an in-flight write uncertain, not refused
// or done. No subsequent callback from those generations can settle it.
func (c *Client) interruptWrites(m *Model, at Stamp, fx *[]effect) {
	for gen, r := range c.writes.attempts {
		cancelWritePlan(fx, gen)
		switch r.op {
		case writeOp:
			if r.transfer != nil {
				c.finishAttachmentStep(m, at, r, attachmentStep{}, fx)
			} else {
				c.finishWrite(m, at, r.write, writeReply{}, fx)
			}
		case answerCheckOp:
			// An empty result releases this check but is not evidence about
			// the answer. A future inbox generation can ask again.
			_, _ = c.writes.outbox.reconcile(m, r.check, answerEvidence{}, at.Millis)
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
			m.renewAnswerInbox(at, fx)
		case answerCheck:
			// The evidence may be inconclusive. It does not replace decision detail.
			*fx = append(*fx, effect{run: request{id: m.nextID(), at: at, op: answerCheckOp, check: v}})
		case answerSettled:
			key := readKey{kind: decisionCall, decision: v.Decision}
			previous := m.invalidateWriteRead(key, fx)
			if !v.HasText {
				if previous.once {
					m.queueDecisionOnce(v.Decision, at)
				} else if m.session.decision == v.Decision {
					m.queue(key, at)
				}
				if m.session.ready && m.Link.State != Offline && m.Link.State != Revoked {
					m.startReads(at, fx)
				}
			}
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
	if v.Kind == "answer" && p.Decision == m.session.decision && v.Read.Refusal.Code != "unauthorized" {
		m.renewWriteRead(readKey{kind: decisionCall, decision: p.Decision}, at, fx)
	}
	switch v.Read.Refusal.Code {
	case "unknown_model":
		m.renewWriteRead(readKey{kind: modelsRead}, at, fx)
	case "options_invalid":
		m.renewWriteRead(readKey{kind: optionsCall, project: p.Conv.Project}, at, fx)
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
	m.renewWriteRead(readKey{kind: optionsCall, project: v.Conv.Project}, at, fx)
}

// For stream-owned state (input/continue/stop/setModel), only the accepted
// stream may update live settings or the queue. The calls below own other
// records; renew them after the write so a pre-write poll cannot win.
func (m *Model) refreshOwnWrite(kind string, project ProjectID, decision DecisionRef, at Stamp, fx *[]effect) {
	switch kind {
	case "create":
		m.renewWriteRead(readKey{kind: conversationsRead, project: project}, at, fx)
	case "bind", "addExtensions", "removeExtensions":
		m.renewWriteRead(readKey{kind: projectsRead}, at, fx)
		m.renewWriteRead(readKey{kind: optionsCall, project: project}, at, fx)
	case "answer":
		// The receipt settled the decision but doesn't carry its then state.
		// finishWrite already invalidated any detail request from before it.
		m.queueDecisionOnce(decision, later(at, 1_000))
	}
}

func (m *Model) renewWriteRead(key readKey, at Stamp, fx *[]effect) {
	m.invalidateWriteRead(key, fx)
	m.queue(key, at)
}

func (m *Model) invalidateWriteRead(key readKey, fx *[]effect) readTask {
	i := indexBy(m.reads, key, func(r readTask) readKey { return r.key })
	if i < 0 {
		return readTask{}
	}
	r := m.reads[i]
	if r.id != 0 {
		cancelWritePlan(fx, r.id)
	}
	m.reads = without(m.reads, i)
	return r
}

func (m *Model) renewAnswerInbox(at Stamp, fx *[]effect) {
	if !m.session.ready {
		return
	}
	i := indexBy(m.streams, streamKey{kind: inboxStream}, func(s streamState) streamKey { return s.key })
	if i >= 0 {
		s := m.streams[i]
		if s.id != 0 {
			cancelWritePlan(fx, s.id)
		}
		s.id, s.live, s.due = 0, false, at
		m.streams = withRow(m.streams, i, s)
		m.noteDownSince(at)
		m.maintainLink(at, fx)
	}
}

func cancelWritePlan(fx *[]effect, id uint64) {
	if i := slices.IndexFunc(*fx, func(e effect) bool { return e.run.id == id }); i >= 0 {
		*fx = slices.Delete(*fx, i, i+1)
	} else {
		*fx = append(*fx, effect{cancel: id})
	}
}
