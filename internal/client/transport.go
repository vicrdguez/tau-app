package client

import (
	"context"
	"errors"
	"mime"
)

type wireStreamEndKind uint8

const (
	wireStreamCut wireStreamEndKind = iota
	wireStreamEnded
	wireStreamRejected
	wireStreamBadFrame
)

const (
	wireEndStopping = "stopping"
	wireEndRevoked  = "revoked"
	wireEndFailed   = "failed"
)

var errSnapshotComplete = errors.New("received the first stream frame")

type wireStreamEnd struct {
	kind   wireStreamEndKind
	reason string    // ended, including unrecognized reasons from newer servers
	reply  wireReply // rejected, before SSE
	err    error     // cut (including cancellation) or bad frame
}

// stream blocks and owns the document until it returns. Callbacks run
// synchronously in that goroutine. Decode every needed part before posting
// the domain facts; never post the update or use it asynchronously.
// The session owns cancellation, stream generations and reconnect policy.
func (w *wireTransport) stream(ctx context.Context, name string, body []byte, onUpdate func(wireUpdate) error, onHeartbeat func()) wireStreamEnd {
	resp, err := w.post(ctx, name, body)
	if err != nil {
		return wireStreamEnd{kind: wireStreamCut, err: err}
	}
	defer resp.Body.Close()
	if err := checkWireProtocol(resp.Header); err != nil {
		return wireStreamEnd{kind: wireStreamRejected, reply: wireReply{err: err}}
	}
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if media != "text/event-stream" {
		reply := readWireReply(resp.Body)
		if reply.kind == wireDone {
			reply = wireReply{err: errors.New("Tau returned a result instead of a stream")}
		}
		reply.status = resp.StatusCode
		return wireStreamEnd{kind: wireStreamRejected, reply: reply}
	}

	var doc wireDocument
	reader := newSSEReader(resp.Body)
	for {
		event, err := reader.next()
		if ctx.Err() != nil {
			return wireStreamEnd{kind: wireStreamCut, err: ctx.Err()}
		}
		if err != nil {
			return wireStreamEnd{kind: wireStreamCut, err: err}
		}
		if event.heartbeat {
			if onHeartbeat != nil {
				onHeartbeat()
			}
			continue
		}
		update, end, err := doc.applyFrame(event.data)
		if err != nil {
			return wireStreamEnd{kind: wireStreamBadFrame, err: err}
		}
		if end != "" {
			return wireStreamEnd{kind: wireStreamEnded, reason: end}
		}
		if err := onUpdate(update); err != nil {
			return wireStreamEnd{kind: wireStreamBadFrame, err: err}
		}
	}
}
