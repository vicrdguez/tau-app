package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"unicode/utf8"
)

const wireProtocol = "1"

type wireOutcome uint8

const (
	wireUnknown wireOutcome = iota
	wireDone
	wireRefused
)

// A reply stays in the calling goroutine. Decode the result or any needed
// refusal details there, then post domain values instead of this envelope.
type wireReply struct {
	kind          wireOutcome
	status        int    // HTTP status, unset for Demo and injected replies
	code, message string // supplied by the server for refused and unknown
	err           error  // local transport, protocol or unreadable reply
	result        json.RawMessage
	detail        map[string]json.RawMessage
}

var errWireEnvelope = errors.New("unrecognized Tau reply envelope")

func readWireReply(body io.Reader) wireReply {
	return readBoundedReply(body, 64<<20)
}

func readCallReply(name string, body io.Reader) wireReply {
	switch name {
	case "getAttachment":
		return readBoundedReply(body, attachmentWireLimit)
	case "putAttachment":
		return readBoundedReply(body, maxWriteBody)
	default:
		return readWireReply(body)
	}
}

func readBoundedReply(body io.Reader, limit int64) wireReply {
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return wireReply{err: err}
	}
	if int64(len(raw)) > limit {
		return wireReply{err: fmt.Errorf("Tau reply exceeds %d MiB", limit>>20)}
	}
	return parseWireReply(raw)
}

func parseWireReply(raw []byte) wireReply {
	var envelope map[string]json.RawMessage
	if !utf8.Valid(raw) || json.Unmarshal(raw, &envelope) != nil {
		return wireReply{err: errWireEnvelope}
	}
	result, refused, unknown := envelope["result"], envelope["refused"], envelope["unknown"]
	switch {
	case result != nil && refused == nil && unknown == nil:
		return wireReply{kind: wireDone, result: result}
	case result == nil && refused != nil && unknown == nil:
		return parseWireProblem(refused, wireRefused)
	case result == nil && refused == nil && unknown != nil:
		return parseWireProblem(unknown, wireUnknown)
	default:
		return wireReply{err: errWireEnvelope}
	}
}

func parseWireProblem(raw json.RawMessage, kind wireOutcome) wireReply {
	var problem map[string]json.RawMessage
	if json.Unmarshal(raw, &problem) != nil {
		return wireReply{err: errWireEnvelope}
	}
	var code, message *string
	if json.Unmarshal(problem["code"], &code) != nil || code == nil ||
		json.Unmarshal(problem["message"], &message) != nil || message == nil {
		return wireReply{err: errWireEnvelope}
	}
	return wireReply{kind: kind, code: *code, message: *message, detail: problem}
}

// Only a diagnostic for the exact additional property means the peer
// doesn't recognize the feature. Other bad requests must remain visible.
func (r wireReply) rejectsField(path string) bool {
	if r.status != http.StatusBadRequest || r.kind != wireRefused || r.code != "bad_request" {
		return false
	}
	var problems []Problem
	found, err := r.decodeDetail("errors", &problems)
	return found && err == nil && slices.ContainsFunc(problems, func(p Problem) bool {
		return p.Path == path && p.Keyword == "additionalProperties"
	})
}

func (r wireReply) decodeResult(dst any) error {
	if r.kind != wireDone {
		return errors.New("Tau reply has no result")
	}
	return json.Unmarshal(r.result, dst)
}

func (r wireReply) decodeDetail(key string, dst any) (bool, error) {
	raw, ok := r.detail[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, dst)
}

// Exactly one of ops (even if empty) or end is present.
type wireFrame struct {
	ops []any
	end string
}

var errWireFrame = errors.New("unrecognized Tau stream frame")

func parseWireFrame(raw []byte) (wireFrame, error) {
	if !utf8.Valid(raw) {
		return wireFrame{}, errWireFrame
	}
	value, err := decodeWireFrameValue(raw)
	envelope, ok := value.(map[string]any)
	if err != nil || !ok {
		return wireFrame{}, errWireFrame
	}
	ops, hasOps := envelope["ops"]
	end, hasEnd := envelope["end"]
	switch {
	case hasOps && !hasEnd:
		if list, ok := ops.([]any); ok {
			return wireFrame{ops: list}, nil
		}
	case hasEnd && !hasOps:
		if record, ok := end.(map[string]any); ok {
			if reason, ok := wireDisplayText(record["reason"]); ok && reason != "" {
				return wireFrame{end: reason}, nil
			}
		}
	}
	return wireFrame{}, errWireFrame
}
