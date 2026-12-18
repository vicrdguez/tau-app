package client

import "context"

const (
	writeOp operation = readOp + 1 + iota
	answerCheckOp
)

type writeCompleted struct {
	eventTag
	reply writeReply
}

type answerChecked struct {
	eventTag
	evidence answerEvidence
	refusal  Refusal
}

func writeRequest(r request, call func(string, []byte) wireReply) event {
	switch r.op {
	case getAttachmentOp:
		return fetchAttachment(r.attachment, call)
	case writeOp:
		if r.transfer != nil {
			return transferAttachment(r.write.Conv.Project, r.transfer, call)
		}
		reply := call(r.write.Kind, []byte(r.write.body))
		return writeCompleted{reply: decodeWriteReply(r.write, reply)}
	}
	ref := r.check.Decision
	read := request{op: readOp, key: readKey{kind: decisionCall, decision: ref}}
	reply := call(read.name(), read.encode())
	return answerChecked{evidence: readAnswerEvidence(ref.Project, reply, decodeDecisionDetail), refusal: replyRefusal(reply)}
}

// The session's Env.After is the attempt deadline. This worker only performs
// cancellable I/O and protocol decoding; it never touches the store or files.
func (w *wireTransport) writeRequest(ctx context.Context, r request) event {
	return writeRequest(r, func(name string, body []byte) wireReply {
		resp, err := w.post(ctx, name, body)
		if err != nil {
			return wireReply{err: err}
		}
		defer resp.Body.Close()
		if err := checkWireProtocol(resp.Header); err != nil {
			return wireReply{err: err}
		}
		return readCallReply(name, resp.Body)
	})
}
