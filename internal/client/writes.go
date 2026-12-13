package client

import (
	"encoding/json"
	"errors"
	"slices"
)

// These values leave the main-thread reducer. Only the runtime executes a
// call, posts its decoded completion, or schedules an After callback. It
// must publish the Model before handing any returned writeCall to transport.
type writeEffect interface{ writeEffect() }

type writeCall struct {
	ID           WriteID
	Attempt      uint64
	Kind         string
	Conv         ConvRef
	Decision     DecisionRef
	body         string
	confirmation *attachmentConfirmation
}

type writeWake struct{ At int64 }
type keepInputDraft struct{ InputWrite }
type startedConversation struct {
	Selection Start
	Draft     InputWrite // transfer before clearing the start page's draft
}
type blockedStartOptions struct {
	Project ProjectID
	Problem OptionError
}
type clearAnswerDraft struct {
	ID       WriteID
	Decision DecisionRef
	Pick     ChoiceID
	Lost     bool
}
type wakeAnswerReads struct{ Decision DecisionRef }
type writeReceipt struct {
	ID         WriteID
	Kind       string
	Conv       ConvRef
	Decision   DecisionRef
	Submission SubmissionID
	Attachment SnapshotID
	Repeated   bool
	Options    map[string]Scalar
}
type refusedWrite struct {
	ID   WriteID
	Kind string
	Read refusalRead
}

func (writeCall) writeEffect()           {}
func (writeWake) writeEffect()           {}
func (keepInputDraft) writeEffect()      {}
func (startedConversation) writeEffect() {}
func (blockedStartOptions) writeEffect() {}
func (clearAnswerDraft) writeEffect()    {}
func (wakeAnswerReads) writeEffect()     {}
func (writeReceipt) writeEffect()        {}
func (refusedWrite) writeEffect()        {}

var (
	errWriteStarting   = errors.New("starting…")
	errStopUnavailable = errors.New("the drawn run is no longer stoppable")
	errReviewChanged   = errors.New("the answer readback is no longer current")
)

// connected means there is a usable stream and writes are authorized. The
// runtime supplies it instead of deriving it from the delayed offline banner.
func canDispatch(m *Model, connected bool) bool { return connected && m.Link.State != Revoked }

func (o *writeOutbox) send(m *Model, w Write, now int64, connected bool) (WriteID, []writeEffect, error) {
	_, input := w.(InputWrite)
	if m.Link.State == Revoked || !input && !connected {
		if _, start := w.(Start); start {
			return "", nil, errors.New("offline · start when connected")
		}
		return "", nil, errWriteOffline
	}
	var meta writeMeta
	switch w := w.(type) {
	case Start:
		if slices.ContainsFunc(m.Outbox, func(p Pending) bool { return p.Kind == "create" && p.State == WriteSending }) {
			return "", nil, errWriteStarting
		}
		for _, p := range m.Projects {
			if p.ID == w.Project && w.Workflow != "" {
				for _, problem := range p.OptionErrors {
					if problem.Extension == w.Workflow {
						return "", []writeEffect{blockedStartOptions{p.ID, problem}}, errors.New("workflow options need attention")
					}
				}
			}
		}
		w.Attachments = slices.Clone(w.Attachments)
		w.Snapshots = slices.Clone(w.Snapshots)
		meta.start = &w
	case InputWrite:
		meta.releaseStart = w.fromStart
	case Stop:
		live := false
		for _, c := range m.Open {
			if c.Ref == w.Conv && c.Live.State == Running && w.Task != 0 && c.Live.Task == w.Task {
				live = true
				break
			}
		}
		if !live || o.stopped[w.Conv] == w.Task {
			return "", nil, errStopUnavailable
		}
	}
	id := newWriteID(now)
	p, err := encodeWrite(w, id, now)
	if err != nil {
		return "", nil, err
	}
	es, err := o.begin(m, p, meta, connected)
	if err != nil {
		return "", nil, err
	}
	if stop, ok := w.(Stop); ok {
		o.stopped[stop.Conv] = stop.Task
	}
	return id, es, nil
}

func (o *writeOutbox) answer(m *Model, r Review, now int64, connected bool) (WriteID, []writeEffect, error) {
	if !canDispatch(m, connected) {
		return "", nil, errors.New("offline · answer when connected")
	}
	if !m.authorizeReview(r) {
		return "", nil, errReviewChanged
	}
	p := Pending{ID: r.stored, Kind: "answer", At: Stamp{now, true}, Conv: r.decision.Conv, Decision: r.decision.Ref, body: r.body}
	var previous Pending
	if p.ID == "" {
		p.ID = newWriteID(now)
		p.captures = captureValue(r.captures)
		p.skipAttachmentTransfer = r.recorded
	} else {
		previous, _ = pendingByID(m, p.ID)
		p.captures = previous.captures
	}
	es, err := o.begin(m, p, o.meta[p.ID], true)
	if err != nil {
		return "", nil, err
	}
	if !r.recorded && slices.ContainsFunc(r.attachments, func(refs []SnapshotRef) bool { return len(refs) != 0 }) {
		call := es[0].(writeCall)
		call.confirmation = &attachmentConfirmation{review: r, prior: previous}
		es[0] = call
	}
	return p.ID, es, nil
}

type writeOutcome uint8

const (
	callUnknown writeOutcome = iota
	callDone
	callRefused
)

// Decoded in the call goroutine. No transport envelope reaches the reducer.
type writeReply struct {
	outcome    writeOutcome
	refused    refusalRead
	answer     answerEvidence
	created    ConversationID
	submission SubmissionID
	attachment SnapshotID
	options    map[string]Scalar
}

func decodeWriteReply(call writeCall, wire wireReply) writeReply {
	var r writeReply
	switch wire.kind {
	case wireRefused:
		raw, _ := json.Marshal(wire.detail)
		r.refused, _ = decodeRefusal(call.Conv.Project, raw)
		r.refused.Refusal = Refusal{wire.code, wire.message}
		if r.refused.Refusal.Code == "conflict" && call.Kind == "answer" {
			annotations, ok := recordedAnnotations(wire.detail["decision"])
			r.answer = answerEvidence{r.refused.Decision, annotations, ok}
		}
		r.outcome = callRefused
	case wireDone:
		// The envelope is decisive, but a missing required result cannot
		// authorize a follow-on call, a draft clear, or an attachment use.
		switch call.Kind {
		case "create", "input", "continue", "putAttachment":
			var data struct {
				Conversation ConversationID
				Submission   struct{ ID SubmissionID }
				ID           SnapshotID
			}
			if wire.decodeResult(&data) != nil {
				return r
			}
			switch call.Kind {
			case "create":
				if data.Conversation == 0 {
					return r
				}
			case "input", "continue":
				if data.Submission.ID == 0 {
					return r
				}
			case "putAttachment":
				var uploaded attachmentUploadBody
				if !validSnapshotID(data.ID) || json.Unmarshal([]byte(call.body), &uploaded) != nil || data.ID != uploadedID(uploaded.attachmentPayload) {
					r.outcome, r.refused.Refusal = callRefused, attachmentRejected(errAttachmentReceipt).refusal
					return r
				}
			}
			r.created, r.submission, r.attachment = data.Conversation, data.Submission.ID, data.ID
		case "setOptions":
			// Acknowledged even if optional display data is unusable. The
			// catalogue renewal can still supply a usable view.
			r.options = decodeOptionValues(wire.result)
		case "answer":
			r.answer = decodeAnswerEvidence(call.Decision.Project, wire)
			if r.answer.read.Row.Ref != call.Decision || !r.answer.matches(call.body) {
				return writeReply{}
			}
		}
		r.outcome = callDone
	}
	return r
}

func (o *writeOutbox) complete(m *Model, c writeCall, r writeReply, now int64, connected bool) ([]writeEffect, error) {
	p, ok := pendingByID(m, c.ID)
	meta := o.meta[c.ID]
	if !ok || p.State != WriteSending || meta.attempt != c.Attempt || p.Kind != c.Kind || p.body != c.body {
		return nil, nil
	}
	start := meta.start
	meta.start = nil
	var effects []writeEffect
	switch r.outcome {
	case callDone:
		p.State, meta.doneAt = WriteDone, Stamp{now, true}
		effects = append(effects, writeWake{now + writeDoneAge}, writeReceipt{
			ID: p.ID, Kind: p.Kind, Conv: p.Conv, Decision: p.Decision,
			Submission: r.submission, Attachment: r.attachment, Repeated: r.answer.read.Repeated, Options: r.options,
		})
		if p.Kind == "answer" {
			applyAnswerDecision(m, p.Decision, r.answer.read.withHeldBasis(m))
			effects = append(effects, clearAnswerDraft{ID: p.ID, Decision: p.Decision, Pick: r.answer.read.Row.Choice})
		}
	case callRefused:
		p.State, p.Refusal = WriteRefused, r.refused.Refusal
		if p.Kind == "answer" {
			if r.refused.Refusal.Code == "conflict" {
				r.refused.Decision = r.answer.read.withHeldBasis(m)
			}
			applyAnswerRefusal(m, p.Decision, r.refused)
		}
		effects = append(effects, refusedWrite{p.ID, p.Kind, r.refused})
		if input, ok := p.InputDraft(); ok {
			effects = append(effects, keepInputDraft{input})
		}
	case callUnknown:
		p.State = WriteUnknown
		if p.Kind == "answer" {
			effects = append(effects, wakeAnswerReads{p.Decision})
		}
		effects = append(effects, o.scheduleRetry(p, &meta, now, connected)...)
	}
	if start != nil && p.Kind == "create" && p.draft != "" && r.outcome == callDone {
		// Save the known destination and unsubmitted input together. Had only
		// create been saved, a crash here would lose its first-input draft.
		p.Started = ConvRef{p.Conv.Project, r.created}
		p.draft = draftValue(start.input(p.Started))
		start.parent = p.ID
	}
	saveErr := o.settle(m, p, meta)
	if start == nil {
		return effects, saveErr
	}

	if p.Kind == "create" {
		if r.outcome != callDone {
			return effects, saveErr // leave the original start draft and never send input
		}
		conv := ConvRef{p.Conv.Project, r.created}
		input := start.input(conv)
		effects = append(effects, startedConversation{*start, input})
		if saveErr != nil {
			return effects, saveErr // startedConversation includes the original draft
		}
		var earlier []WriteID
		for _, row := range m.Outbox {
			if row.Kind == "create" && row.State == WriteUnknown && row.body == p.body {
				earlier = append(earlier, row.ID)
			}
		}
		if err := o.removeWrites(m, earlier); err != nil {
			return effects, err
		}
		if start.Model != "" && start.Thinking != "" && start.Thinking != "off" {
			if m.Link.State == Revoked {
				return effects, errWriteOffline
			}
			level, err := encodeWrite(SetModel{conv, start.Model, start.Thinking}, newWriteID(now), now)
			if err != nil {
				return effects, err
			}
			es, err := o.begin(m, level, writeMeta{start: start}, connected)
			return append(effects, es...), err
		}
		return o.startInput(m, input, now, connected, effects)
	}
	// A thinking-level call releases the input after any outcome, never
	// concurrently with its first attempt. Authorization refusal holds it.
	input := start.input(p.Conv)
	if saveErr != nil {
		return append(effects, keepInputDraft{input}), saveErr
	}
	return o.startInput(m, input, now, connected && p.Refusal.Code != "unauthorized", effects)
}

func (o *writeOutbox) startInput(m *Model, input InputWrite, now int64, connected bool, effects []writeEffect) ([]writeEffect, error) {
	_, es, err := o.send(m, input, now, connected)
	if err != nil {
		effects = append(effects, keepInputDraft{input})
	}
	return append(effects, es...), err
}
