package client

import "fmt"

const getAttachmentOp operation = answerCheckOp + 1

type attachmentFetched struct {
	eventTag
	data AttachmentData
	err  error
}

// GetAttachment starts an authenticated, project+content-ID-only read.
// The callback runs once on the client thread unless cancelled or the
// session is replaced. Check its result before rendering or inspecting.
func (c *Client) GetAttachment(project ProjectID, id SnapshotID, done func(AttachmentData, error)) (func(), error) {
	if c.closed {
		return nil, errWriteClosed
	}
	if !validAttachmentProject(project) || !validSnapshotID(id) || done == nil {
		return nil, errWriteFields
	}
	var generation uint64
	var err error
	c.transact(func(m *Model, at Stamp, fx *[]effect) {
		switch {
		case !m.WriteReady():
			err = errWriteOffline
		case !m.Capabilities.GetAttachment:
			err = errAttachmentRead
		default:
			generation = m.nextID()
			if c.fetchAttachments == nil {
				c.fetchAttachments = make(map[uint64]func(AttachmentData, error))
			}
			c.fetchAttachments[generation] = done
			*fx = append(*fx, effect{run: request{
				id: generation, at: at, op: getAttachmentOp, attachment: attachmentKey{project, id},
			}})
		}
	})
	if err != nil {
		return nil, err
	}
	return func() { c.cancel(generation) }, nil
}

func fetchAttachment(key attachmentKey, call func(string, []byte) wireReply) attachmentFetched {
	reply := requestAttachment(key, call)
	if reply.kind == wireRefused {
		return attachmentFetched{err: fmt.Errorf("%w: %s", errAttachmentRead, replyRefusal(reply).Code)}
	}
	data, err := checkedAttachment(key, reply)
	return attachmentFetched{data: data, err: err}
}
