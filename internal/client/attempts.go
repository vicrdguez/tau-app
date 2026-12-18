package client

import "slices"

// A generation binds the request, cancellation of its I/O and deadline,
// and any direct callback. All access is on the client thread.
type requestAttempt struct {
	request
	stop           func()
	attachmentDone func(AttachmentData, error)
}

func (c *Client) planAttachmentRead(r request, done func(AttachmentData, error), fx *[]effect) {
	// Reserve the callback before publication, when a session replacement
	// can still detach it before the effect starts.
	c.attempts[r.id] = requestAttempt{attachmentDone: done}
	*fx = append(*fx, effect{run: r})
}

func (c *Client) runAttempt(r request) {
	emit := func(e event) { c.deliver(r.id, e) }
	stop := c.transport(r, emit)

	// Reads and handshakes use their transport deadlines; the reducer tracks
	// stream silence. Write steps, answer checks and downloads expire here.
	var expired event
	switch r.op {
	case writeOp:
		if r.transfer != nil {
			expired = attachmentStep{}
		} else {
			expired = writeCompleted{}
		}
	case answerCheckOp:
		expired = answerChecked{}
	case getAttachmentOp:
		expired = attachmentFetched{err: errAttachmentRead}
	}
	if expired != nil {
		stopIO := stop
		stopTimer := c.env.After(wireCallTimeout, func() { emit(expired) })
		stop = func() {
			stopTimer()
			stopIO()
		}
	}
	a := c.attempts[r.id] // may already have a callback for a planned download
	a.request, a.stop = r, stop
	c.attempts[r.id] = a
}

func (c *Client) deliver(id uint64, e event) {
	if c.closed {
		return
	}
	var r request
	if id != 0 {
		a, ok := c.attempts[id]
		if !ok {
			return
		}
		r = a.request
		switch e.(type) {
		case streamFrame, streamHeartbeat:
			// Neither completes its stream.
		default:
			c.cancel(id)
		}
		if f, ok := e.(attachmentFetched); ok {
			// The attempt is detached before consumer code runs.
			if a.attachmentDone != nil {
				a.attachmentDone(f.data, f.err)
			}
			return
		}
	}
	c.transact(func(m *Model, at Stamp, fx *[]effect) {
		c.reduceWriteEvent(m, fact{at: at, id: id, event: e}, r, fx)
	})
}

func (c *Client) cancel(id uint64) {
	a := c.attempts[id]
	delete(c.attempts, id)
	if a.stop != nil {
		a.stop()
	}
}

func (c *Client) cancelAttachmentReads() {
	for id, a := range c.attempts {
		if a.attachmentDone != nil {
			c.cancel(id)
		}
	}
}

// An invalidation within the same transaction removes the pending start
// entirely. Once published, it needs a cancellation effect instead.
func discardAttempt(fx *[]effect, id uint64) {
	if i := slices.IndexFunc(*fx, func(e effect) bool { return e.run.id == id }); i >= 0 {
		*fx = slices.Delete(*fx, i, i+1)
	} else {
		*fx = append(*fx, effect{cancel: id})
	}
}
