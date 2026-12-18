package client

import (
	"errors"
	"slices"

	"tau/internal/local"
)

// WriteRetryMode explains an outbox row independently of current connectivity.
// CanRetry also requires a live, authorized session. Answers never use Retry.
type WriteRetryMode uint8

const (
	RetryUnavailable WriteRetryMode = iota
	RetryAutomatic
	RetryManual
	RetrySetAgain
)

// AnswerOutcome is a readback fact, not permission to send another answer.
type AnswerOutcome uint8

const (
	AnswerUnresolved AnswerOutcome = iota
	AnswerStillOpen
	AnswerRecorded
	AnswerConflict
	AnswerSuperseded
	AnswerRefused
)

// WriteFailure reports an unsuccessful local action or save. A save error
// after a wire result does not replace the known outcome in the outbox.
type WriteFailure struct {
	ID          WriteID
	Project     ProjectID
	Option      OptionError
	Message     string
	At          Stamp
	Persistence bool
}

var (
	errWriteClosed       = errors.New("the client is closed")
	errWriteRetry        = errors.New("this write cannot be retried from the outbox")
	errWriteDraft        = errors.New("this write has no refused input draft")
	errWriteSave         = errors.New("could not save the outbox")
	errWriteAttachment   = errors.New("this server does not support attachment uploads")
	errWriteConversation = errors.New("the drawn conversation is not live")
)

type writeRuntime struct {
	outbox *writeOutbox
	wake   Stamp
}

func (c *Client) loadWrites(m *Model, at Stamp, seed []byte, fx *[]effect) {
	if c.env.Local.URL() == "" {
		return
	}
	o := newWriteOutbox(c.env.Local)
	c.writes.outbox = o
	m.writeDevice = DeviceID(c.env.Local.Device())
	if err := o.restore(m, at.Millis); err != nil {
		m.writeError(at, "", errWriteSave)
		return
	}
	if seed != nil {
		raw, err := c.env.Local.Read(local.Outbox)
		if err == nil && raw == nil {
			err = o.seedFixture(m, seed, at.Millis)
		}
		if err != nil {
			m.writeError(at, "", errWriteSave)
			o.loadErr = err // never overwrite a failed bootstrap on this launch
			return
		}
	}
	c.resumeWrites(m, at, fx)
}

// WriteReady is stricter than the offline banner: at least one stream must
// have delivered its first frame, and authorization must not be on hold.
func (m *Model) WriteReady() bool {
	return m.session.ready && !m.session.closed && m.Link.State != Revoked && m.Authorization.Code == "" && m.hasLiveStream()
}

// ConversationWriteReady reports whether a new command can target this exact
// open conversation. Stop also requires the drawn task to still be running.
func (m *Model) ConversationWriteReady(ref ConvRef) bool {
	if ref.IsServerChat() && (ref != m.ServerChat.Ref || !m.session.serverChat || m.ServerChat.Phase == ServerChatUpdateRequired) {
		return false
	}
	return m.WriteReady() && slices.ContainsFunc(m.Open, func(c Conv) bool { return c.Ref == ref && c.StreamLive })
}

// CanAnswer checks the same pinned readback and connection that Answer will
// check again on confirmation. It does not implement the UI's key/timer arm.
func (m *Model) CanAnswer(r Review) bool {
	if !m.WriteReady() || !m.InboxLive() || !m.authorizeReview(r) {
		return false
	}
	if r.recorded {
		current, ok := m.Recorded(r.decision.Ref)
		return ok && current.body == r.body
	}
	d, _ := decisionByRef(m.Decisions, r.decision.Ref)
	hasRefs := slices.ContainsFunc(r.attachments, func(refs []SnapshotRef) bool { return len(refs) != 0 })
	return !hasRefs || m.Capabilities.PutAttachment && m.Capabilities.GetAttachment && (r.stored != "" || d.AnnotationImages)
}

// Send persists the typed write before running any transport effect.
func (c *Client) Send(w Write) (WriteID, error) {
	var id WriteID
	err := c.writeAction("", func(m *Model, at Stamp, fx *[]effect) error {
		connected := m.WriteReady()
		switch v := w.(type) {
		case InputWrite:
			if v.Conv.IsServerChat() {
				if len(v.Snapshots) != 0 || len(v.Attachments) != 0 {
					return errServerChatText
				}
				if v.Conv != m.ServerChat.Ref || !m.CanSendServerChatInput() {
					return errServerChatModel
				}
			}
		case Stop:
			if connected && !m.ConversationWriteReady(v.Conv) {
				return errStopUnavailable
			}
		case Continue:
			if v.Conv.IsServerChat() && (v.Conv != m.ServerChat.Ref || !m.ServerChatInputReady()) {
				return errServerChatModel
			}
			if connected && !m.ConversationWriteReady(v.Conv) {
				return errWriteConversation
			}
		case SetModel:
			if connected && !m.ConversationWriteReady(v.Conv) {
				return errWriteConversation
			}
		}
		prepared, err := m.prepareAttachmentWrite(w)
		if err != nil {
			return err
		}
		var plan []writeEffect
		id, plan, err = c.writes.outbox.send(m, prepared, at.Millis, connected)
		if id != "" {
			switch v := w.(type) {
			case Start:
				updateWriteRow(m, id, func(p *Pending) { p.StartModel, p.StartWorkflow = v.Model, v.Workflow })
			case SetOptions:
				m.noteOptionsWrite(id, v)
			}
		}
		c.writeEffects(m, at, id, plan, fx)
		if err != nil {
			if _, input := w.(InputWrite); !connected && !input || m.WriteFailure.Option != (OptionError{}) {
				return err // planner's offline or blocked-options explanation
			}
			return publicWriteError(err)
		}
		return nil
	})
	return id, err
}

// Answer returns zero on a rejected readback or failed save; the same commit
// publishes WriteFailure. No other write or retry entry point accepts Review.
func (c *Client) Answer(r Review) (id WriteID) {
	_ = c.writeAction(r.stored, func(m *Model, at Stamp, fx *[]effect) error {
		if !m.WriteReady() {
			return errors.New("offline · answer when connected")
		}
		if !m.InboxLive() {
			return errors.New("answer when the inbox is live")
		}
		if !m.CanAnswer(r) {
			return errReviewChanged
		}
		var plan []writeEffect
		var err error
		id, plan, err = c.writes.outbox.answer(m, r, at.Millis, true)
		c.writeEffects(m, at, id, plan, fx)
		return publicWriteError(err)
	})
	return
}

func (c *Client) Retry(id WriteID) error {
	return c.writeAction(id, func(m *Model, at Stamp, fx *[]effect) error {
		p, ok := pendingByID(m, id)
		if !ok || p.RetryMode != RetryAutomatic && p.RetryMode != RetryManual {
			return errWriteRetry
		}
		if !m.WriteReady() {
			return errWriteOffline
		}
		plan, err := c.writes.outbox.retry(m, id, at.Millis, true)
		c.writeEffects(m, at, id, plan, fx)
		return publicWriteError(err)
	})
}

// Forget discards a local row. It cannot undo a write already received by
// the server, and forgetting an answer provides no evidence it failed.
func (c *Client) Forget(id WriteID) error {
	return c.writeAction(id, func(m *Model, at Stamp, fx *[]effect) error {
		if err := c.writes.outbox.forgetWrite(m, id); err != nil {
			return errWriteSave
		}
		for _, a := range c.attempts {
			switch a.op {
			case writeOp, answerCheckOp, getAttachmentOp:
				if a.write.ID == id || a.check.ID == id {
					discardAttempt(fx, a.id)
				}
			}
		}
		m.WriteProblems = filterRows(m.WriteProblems, func(p WriteProblem) bool { return p.ID != id })
		return nil
	})
}

// OpenDraft is the low-level local operation that retrieves and durably
// removes a refused input. UI callers use Restore to save before removal.
func (c *Client) OpenDraft(id WriteID) (draft InputWrite, err error) {
	err = c.writeAction(id, func(m *Model, at Stamp, fx *[]effect) error {
		p, ok := pendingByID(m, id)
		if !ok || !p.CanOpenDraft {
			return errWriteDraft
		}
		in, ok := p.InputDraft()
		if !ok {
			return errWriteDraft
		}
		if err := c.writes.outbox.openedWrite(m, id); err != nil {
			return errWriteSave
		}
		m.WriteProblems = filterRows(m.WriteProblems, func(p WriteProblem) bool { return p.ID != id })
		draft = in
		return nil
	})
	return
}

func (c *Client) writeAction(id WriteID, reduce func(*Model, Stamp, *[]effect) error) error {
	if c.closed {
		return errWriteClosed
	}
	var err error
	c.transact(func(m *Model, at Stamp, fx *[]effect) {
		m.WriteFailure = WriteFailure{}
		if m.session.closed {
			err = errWriteClosed
		} else if c.writes.outbox == nil {
			err = errWriteSave
		} else {
			err = reduce(m, at, fx)
		}
		m.writeError(at, id, err)
	})
	return err
}

// The planner returns both rule and I/O errors. Only known rule messages
// cross this boundary verbatim; disk errors can contain private paths.
func publicWriteError(err error) error {
	switch err {
	case nil, errWriteStarting, errStopUnavailable, errReviewChanged, errWriteFields,
		errWriteEmpty, errWriteSize, errWriteOffline, errAttachmentBytes, errAttachmentFiles, errAttachmentLegacy:
		return err
	default:
		return errWriteSave
	}
}

func (m *Model) writeError(at Stamp, id WriteID, err error) {
	if err != nil {
		m.WriteFailure.ID, m.WriteFailure.At = id, at
		m.WriteFailure.Message, m.WriteFailure.Persistence = err.Error(), err == errWriteSave
	}
}

func (c *Client) resumeWrites(m *Model, at Stamp, fx *[]effect) {
	c.writes.wake = Stamp{}
	plan, err := c.writes.outbox.resume(m, at.Millis, m.WriteReady())
	c.writeEffects(m, at, "", plan, fx)
	m.writeError(at, "", publicWriteError(err))
}

func updateWriteRow(m *Model, id WriteID, edit func(*Pending)) {
	i := indexBy(m.Outbox, id, func(p Pending) WriteID { return p.ID })
	if i >= 0 {
		p := m.Outbox[i]
		edit(&p)
		if p != m.Outbox[i] {
			m.Outbox = withRow(m.Outbox, i, p)
		}
	}
}

func (c *Client) projectWrites(m *Model, at Stamp) {
	o := c.writes.outbox
	if o == nil {
		return
	}
	ready := m.WriteReady()
	for i, p := range m.Outbox {
		switch o.retryState(p, at.Millis) {
		case autoRetry:
			p.RetryMode = RetryAutomatic
		case manualRetry:
			p.RetryMode = RetryManual
		case setAgain:
			p.RetryMode = RetrySetAgain
		default:
			p.RetryMode = RetryUnavailable
		}
		p.CanRetry = ready && (p.RetryMode == RetryAutomatic || p.RetryMode == RetryManual)
		p.CanOpenDraft = !m.session.closed && p.Kind == "input" && p.State == WriteRefused
		p.Queued = false
		if p.Submission != 0 {
			if conv, ok := m.conv(p.Conv); ok {
				p.Queued = slices.ContainsFunc(conv.Queue, func(q QueueItem) bool { return q.ID == p.Submission })
			}
		}
		if p.Kind == "answer" {
			switch p.State {
			case WriteNotRecorded:
				p.AnswerOutcome = AnswerStillOpen
			case WriteDone:
				p.AnswerOutcome = AnswerRecorded
			case WriteRefused:
				switch {
				case p.Refusal.Code == "conflict":
					p.AnswerOutcome = AnswerConflict
				case p.Replacement != (DecisionRef{}) || m.answerWasSuperseded(p.Decision):
					p.AnswerOutcome = AnswerSuperseded
				default:
					p.AnswerOutcome = AnswerRefused
				}
			default:
				p.AnswerOutcome = AnswerUnresolved
			}
		}
		if p != m.Outbox[i] {
			m.Outbox = withRow(m.Outbox, i, p)
		}
	}
	m.WriteProblems = filterRows(m.WriteProblems, func(p WriteProblem) bool {
		_, ok := pendingByID(m, p.ID)
		return ok
	})
	m.bindExtensions = filterRows(m.bindExtensions, func(p bindConflictExtension) bool {
		_, ok := pendingByID(m, p.ID)
		return ok
	})
}
