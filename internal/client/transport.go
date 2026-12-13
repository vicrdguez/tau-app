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
		return wireStreamEnd{kind: wireStreamRejected, reply: reply}
	}

	var doc wireDocument
	first := true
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
		frame, err := parseWireFrame(event.data)
		if err != nil {
			return wireStreamEnd{kind: wireStreamBadFrame, err: err}
		}
		if frame.end != "" {
			return wireStreamEnd{kind: wireStreamEnded, reason: frame.end}
		}
		if first && !isWireSnapshot(frame.ops) {
			return wireStreamEnd{kind: wireStreamBadFrame, err: errors.New("Tau stream did not begin with a replacement")}
		}
		update, err := doc.apply(frame.ops)
		if err != nil {
			return wireStreamEnd{kind: wireStreamBadFrame, err: err}
		}
		update.first = first
		first = false
		if err := onUpdate(update); err != nil {
			return wireStreamEnd{kind: wireStreamBadFrame, err: err}
		}
	}
}

func isWireSnapshot(ops []any) bool {
	if len(ops) != 1 {
		return false
	}
	op, ok := ops[0].([]any)
	if !ok || len(op) != 2 {
		return false
	}
	verb, ok := op[0].(string)
	return ok && verb == "r"
}
