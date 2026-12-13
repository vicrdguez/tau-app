package client

import (
	"encoding/json"
	"slices"
)

// An upload/read verification is one cancellable attempt on the existing
// write row, not a separate outbox write. The final body gets its own
// deadline after every ordered preflight call has returned.
type attachmentTransfer struct {
	refs  []SnapshotRef
	files []AttachmentSnapshot // empty means verify existing refs with getAttachment
	total int
	index int
}

type attachmentConfirmation struct {
	review Review
	prior  Pending // nonzero only for exact Stored re-confirmation
}

func (a *attachmentConfirmation) current(m *Model, id WriteID) bool {
	if a == nil {
		return true
	}
	copy := *m
	copy.Outbox = filterRows(copy.Outbox, func(p Pending) bool { return p.ID != id })
	if a.prior.ID != "" {
		copy.Outbox = putPending(copy.Outbox, a.prior)
	}
	return copy.CanAnswer(a.review)
}

type attachmentStep struct {
	eventTag
	size    int
	outcome writeOutcome
	refusal Refusal
}

func checkedAttachment(key attachmentKey, reply wireReply) (AttachmentData, error) {
	var f struct {
		MimeType string
		Data     *string
	}
	if !validSnapshotID(key.ID) || reply.decodeResult(&f) != nil || f.Data == nil {
		return AttachmentData{}, errAttachmentRead
	}
	raw, err := decodeAttachmentBytes(*f.Data)
	if err != nil {
		return AttachmentData{}, errAttachmentRead
	}
	data, err := attachmentContent(raw)
	if err != nil || f.MimeType != data.Kind().MIME() || data.ID() != key.ID {
		return AttachmentData{}, errAttachmentRead
	}
	return data, nil
}

func requestAttachment(key attachmentKey, call func(string, []byte) wireReply) wireReply {
	body, _ := json.Marshal(key)
	return call("getAttachment", body)
}

func transferAttachment(project ProjectID, transfer *attachmentTransfer, call func(string, []byte) wireReply) attachmentStep {
	key := attachmentKey{project, transfer.refs[transfer.index].ID}
	var reply wireReply
	if len(transfer.files) != 0 {
		file := transfer.files[transfer.index]
		body, _ := json.Marshal(attachmentUploadBody{project, payloadOf(file.content)})
		reply = call("putAttachment", body)
		if reply.kind == wireDone {
			var receipt struct{ ID SnapshotID }
			if reply.decodeResult(&receipt) != nil || receipt.ID != key.ID {
				return attachmentRejected(errAttachmentReceipt)
			}
			return attachmentStep{outcome: callDone, size: len(file.Bytes())}
		}
	} else {
		reply = requestAttachment(key, call)
		if reply.kind == wireDone {
			content, err := checkedAttachment(key, reply)
			if err != nil {
				return attachmentRejected(err)
			}
			return attachmentStep{outcome: callDone, size: len(content.Bytes())}
		}
	}
	if reply.kind == wireRefused {
		return attachmentStep{outcome: callRefused, refusal: replyRefusal(reply)}
	}
	return attachmentStep{}
}

func attachmentRejected(err error) attachmentStep {
	return attachmentStep{outcome: callRefused, refusal: Refusal{Code: "attachment_not_sent", Message: err.Error()}}
}

func (c *Client) planWriteAttempt(m *Model, at Stamp, v writeCall, fx *[]effect) {
	r := request{at: at, op: writeOp, write: v}
	p, _ := pendingByID(m, v.ID)
	if p.skipAttachmentTransfer && v.Attempt == 1 {
		c.runWriteStep(m, r, fx)
		return
	}
	refs := p.transferRefs()
	var files []AttachmentSnapshot
	if len(refs) != 0 || p.Kind == "create" {
		var err error
		files, err = readCaptures(p.Conv.Project, p.captures)
		if p.Kind == "create" && len(files) != 0 {
			refs = snapshotRefs(files)
		}
		if err != nil || len(files) != 0 && !slices.Equal(refs, snapshotRefs(files)) {
			c.finishAttachmentStep(m, at, r, attachmentRejected(errAttachmentFiles), fx)
			return
		}
	}
	if len(refs) != 0 {
		if !m.Capabilities.PutAttachment || !m.Capabilities.GetAttachment {
			c.finishAttachmentStep(m, at, r, attachmentRejected(errWriteAttachment), fx)
			return
		}
		if _, ok := attachmentFields(refs); !ok || !validAttachmentProject(p.Conv.Project) {
			c.finishAttachmentStep(m, at, r, attachmentRejected(errAttachmentFiles), fx)
			return
		}
		r.transfer = &attachmentTransfer{refs: refs, files: files}
	}
	c.runWriteStep(m, r, fx)
}

func (c *Client) runWriteStep(m *Model, r request, fx *[]effect) {
	r.id = m.nextID()
	*fx = append(*fx, effect{run: r})
}

func (c *Client) finishAttachmentStep(m *Model, at Stamp, r request, step attachmentStep, fx *[]effect) {
	if step.outcome == callDone {
		t := *r.transfer
		t.index++
		t.total += step.size
		switch {
		case t.total > maxSnapshotBytes:
			step = attachmentRejected(errAttachmentFiles)
		case !m.WriteReady():
			step = attachmentStep{}
		case !r.write.confirmation.current(m, r.write.ID):
			step = attachmentRejected(errReviewChanged)
		default:
			r.at = at
			if t.index == len(t.refs) {
				r.transfer = nil // final RPC, not an upload
			} else {
				r.transfer = &t
			}
			c.runWriteStep(m, r, fx)
			return
		}
	}
	// Once an earlier final call may have landed, preflight failure cannot
	// prove that it did not. Input retains its existing resend timetable.
	var reply writeReply
	if r.write.Attempt == 1 {
		if step.outcome == callUnknown && r.write.Kind != "input" {
			step = attachmentRejected(errAttachmentInterrupted)
		}
		reply.outcome, reply.refused.Refusal = step.outcome, step.refusal
	} else if step.refusal.Code == "unauthorized" {
		m.unauthorized(step.refusal, at)
	}
	c.finishWrite(m, at, r.write, reply, fx)
}
