package client

import (
	"encoding/json"
	"errors"
	"slices"
)

// Request a decision read for an unknown answer. The runtime tags the read
// with this entire value and separately drops reads from an old session.
type answerCheck struct {
	ID       WriteID
	Attempt  uint64
	Check    uint64
	Decision DecisionRef
}

func (answerCheck) writeEffect() {}

// Only a settled check can supersede an ordinary decision read.
type answerSettled struct {
	Decision DecisionRef
	HasText  bool
}

func (answerSettled) writeEffect() {}

type answerEvidence struct {
	read           decisionRead
	annotations    []answerAnnotation
	hasAnnotations bool
}

func decodeAnswerEvidence(project ProjectID, wire wireReply) answerEvidence {
	return readAnswerEvidence(project, wire, decodeDecision)
}

func readAnswerEvidence(project ProjectID, wire wireReply, decode func(ProjectID, []byte) (decisionRead, error)) answerEvidence {
	if wire.kind != wireDone {
		return answerEvidence{}
	}
	read, err := decode(project, wire.result)
	if err != nil {
		return answerEvidence{}
	}
	var result struct{ Decision json.RawMessage }
	if json.Unmarshal(wire.result, &result) != nil {
		return answerEvidence{}
	}
	annotations, ok := recordedAnnotations(result.Decision)
	return answerEvidence{read, annotations, ok}
}

func recordedAnnotations(decision []byte) ([]answerAnnotation, bool) {
	var record struct{ Annotations []answerAnnotation }
	ok := json.Unmarshal(decision, &record) == nil && validAnnotations(record.Annotations)
	return record.Annotations, ok
}

func (e answerEvidence) matches(body string) bool {
	d := e.read.Row
	f, ok := parseAnswerBody(body)
	return ok && e.hasAnnotations && d.Status == "answered" && d.Ref == (DecisionRef{f.Project, f.Decision}) &&
		d.Basis == f.Basis && d.Choice == f.Choice && slices.EqualFunc(e.annotations, f.Annotations, func(a, b answerAnnotation) bool {
		return *a.Text == *b.Text && (a.Range == nil && b.Range == nil || a.Range != nil && b.Range != nil && *a.Range == *b.Range) &&
			slices.Equal(a.Attachments, b.Attachments)
	})
}

// Call only after accepting an authoritative inbox value. A normal frame can
// prove absence and trigger a decision read; only a fresh post-reconnect
// first frame can prove that an open request was not recorded.
func (o *writeOutbox) answerInbox(m *Model, now int64, first bool) ([]writeEffect, error) {
	var effects []writeEffect
	var errs error
	for _, p := range m.Outbox {
		if p.Kind != "answer" || p.State != WriteUnknown {
			continue
		}
		meta := o.meta[p.ID]
		if d, present := decisionByRef(m.Inbox, p.Decision); present {
			meta.checking = false
			o.meta[p.ID] = meta
			if first && d.Status == "open" {
				p.State = WriteNotRecorded
				errs = errors.Join(errs, o.settle(m, p, meta))
			}
			continue
		}
		if !meta.checking {
			meta.check++
			meta.checking = true
			o.meta[p.ID] = meta
			effects = append(effects, answerCheck{p.ID, meta.attempt, meta.check, p.Decision})
		}
	}
	return effects, errs
}

func (o *writeOutbox) reconcile(m *Model, check answerCheck, e answerEvidence, now int64) ([]writeEffect, error) {
	p, ok := pendingByID(m, check.ID)
	meta := o.meta[check.ID]
	if !ok || p.Kind != "answer" || p.State != WriteUnknown || p.Decision != check.Decision ||
		meta.attempt != check.Attempt || !meta.checking || meta.check != check.Check {
		return nil, nil
	}
	meta.checking = false
	o.meta[p.ID] = meta
	if _, present := decisionByRef(m.Inbox, p.Decision); present {
		return nil, nil
	}
	d := e.read.Row
	if d.Ref != p.Decision {
		return nil, nil
	}
	var effects []writeEffect
	switch d.Status {
	case "answered":
		if d.By == "" || !e.hasAnnotations {
			return nil, nil
		}
		if d.By == DeviceID(o.server.Device()) && e.matches(p.body) {
			p.State, meta.doneAt = WriteDone, Stamp{now, true}
			effects = append(effects, clearAnswerDraft{p.ID, p.Decision, d.Choice, true}, writeWake{now + writeDoneAge})
		} else {
			p.State = WriteRefused
			p.Refusal = Refusal{"conflict", "The decision was answered with other fields or by another device."}
		}
	case "superseded", "withdrawn":
		p.State = WriteRefused
		p.Refusal = Refusal{"not_open", "This request is no longer open."}
	default:
		return nil, nil
	}
	detail := e.read.withHeldBasis(m)
	applyAnswerDecision(m, p.Decision, detail)
	effects = append(effects, answerSettled{p.Decision, detail.Row.HasText})
	return effects, o.settle(m, p, meta)
}

func applyAnswerRefusal(m *Model, ref DecisionRef, r refusalRead) {
	switch r.Refusal.Code {
	case "conflict":
		if r.Decision.Row.Ref == ref && r.Decision.Row.Status == "answered" {
			applyAnswerDecision(m, ref, r.Decision)
		}
	case "not_open":
		if old, ok := decisionByRef(m.Decisions, ref); ok {
			old.Status, old.syntheticClosed = "not_open", false
			if r.Open.Row.Ref != (DecisionRef{}) && r.Open.Row.Ref != ref {
				old.Status = "superseded"
			}
			m.Decisions = putDecision(m.Decisions, old)
		}
		removeInboxDecision(m, ref)
	}
}

// A detail or receipt without text cannot erase an identical held basis.
// Only a receipt may also retain its evidence: a fresh detail speaks for itself.
// Map only the recorded passages supplied by this reply onto the held text.
func (r decisionRead) withHeldBasis(m *Model) decisionRead {
	if r.Row.HasText {
		return r
	}
	old, ok := decisionByRef(m.Decisions, r.Row.Ref)
	if !ok || !old.HasText || old.Basis != r.Row.Basis {
		return r
	}
	r.Row.Text, r.Row.HasText = old.Text, true
	if !r.fromDetail {
		r.Row.publication = old.publication
	}
	var annotations []answerAnnotation
	if r.Row.recordedNotes != "" && json.Unmarshal([]byte(r.Row.recordedNotes), &annotations) == nil && validAnnotations(annotations) {
		r.Notes = slices.Clone(r.Notes)
		for i, n := range r.Notes {
			if span := annotations[n.Index].Range; span != nil {
				if start, end, ok := byteRange(old.Text, span.Start, span.End); ok {
					r.Notes[i].Scope, r.Notes[i].Start, r.Notes[i].End = PassageNote, start, end
				}
			}
		}
	}
	return r
}

func applyAnswerDecision(m *Model, ref DecisionRef, r decisionRead) {
	m.Decisions = putDecision(m.Decisions, r.Row)
	m.Choices = append(slices.DeleteFunc(slices.Clone(m.Choices), func(c Choice) bool { return c.Decision == ref }), r.Choices...)
	m.Notes = append(slices.DeleteFunc(slices.Clone(m.Notes), func(n Note) bool { return n.Decision == ref }), r.Notes...)
	removeInboxDecision(m, ref)
}

func putDecision(rows []Decision, d Decision) []Decision {
	if i := slices.IndexFunc(rows, func(r Decision) bool { return r.Ref == d.Ref }); i >= 0 {
		return slices.Replace(slices.Clone(rows), i, i+1, d)
	}
	return append(slices.Clone(rows), d)
}

func removeInboxDecision(m *Model, ref DecisionRef) {
	m.Inbox = slices.DeleteFunc(slices.Clone(m.Inbox), func(d Decision) bool { return d.Ref == ref })
}
