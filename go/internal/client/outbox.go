package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"

	"tau/go/internal/local"
)

const (
	WriteWaiting     = "waiting"
	WriteSending     = "sending"
	WriteDone        = "done"
	WriteRefused     = "refused"
	WriteUnknown     = "unknown"
	WriteNotRecorded = "not recorded"
)

// writeOutbox owns execution metadata, not a second copy of Model.Outbox.
// The runtime gives it the current Model only during main-thread reductions.
// Persistence is synchronous; no effect capable of sending leaves a failed save.
type writeOutbox struct {
	server  local.Server
	meta    map[WriteID]writeMeta
	stopped map[ConvRef]TaskID
	loaded  bool
	loadErr error
}

type writeMeta struct {
	attempt      uint64
	resends      int
	autoOff      bool
	restored     bool
	due, doneAt  Stamp
	start        *Start
	releaseStart WriteID // an attachment start hands off to its durably saved first input
	check        uint64
	checking     bool
}

func newWriteOutbox(server local.Server) *writeOutbox {
	return &writeOutbox{server: server, meta: make(map[WriteID]writeMeta), stopped: make(map[ConvRef]TaskID)}
}

type outboxSnapshot struct {
	Device DeviceID       `json:"device"`
	Rows   []outboxRecord `json:"rows"`
}

type outboxRecord struct {
	ID           WriteID        `json:"id"`
	Kind         string         `json:"call"`
	State        string         `json:"state"`
	At           Stamp          `json:"at"`
	DoneAt       Stamp          `json:"doneAt"`
	Conversation ConversationID `json:"conversation,omitempty"` // answer names only its decision on the wire
	Submission   SubmissionID   `json:"submission,omitempty"`
	Attempt      uint64         `json:"attempt,omitempty"`
	Refusal      *Refusal       `json:"refusal,omitempty"`
	Body         string         `json:"body"` // a JSON string to round-trip exact bytes, including whitespace
	Draft        string         `json:"attachmentDraft,omitempty"`
	Captures     string         `json:"captures,omitempty"`
	Started      ConversationID `json:"attachmentStarted,omitempty"`
}

func (o *writeOutbox) persist(rows []Pending, changed WriteID, next writeMeta) error {
	if o.loadErr != nil {
		return o.loadErr
	}
	if !o.loaded {
		// A new writer can initialize an empty profile, but cannot replace a
		// previous launch's snapshot before it has restored it into the Model.
		raw, err := o.server.Read(local.Outbox)
		if err != nil {
			return err
		}
		if raw != nil {
			return errOutbox
		}
	}
	snapshot := outboxSnapshot{Device: DeviceID(o.server.Device()), Rows: make([]outboxRecord, 0, len(rows))}
	for _, p := range rows {
		meta := o.meta[p.ID]
		if p.ID == changed {
			meta = next
		}
		r := outboxRecord{ID: p.ID, Kind: p.Kind, State: p.State, At: p.At, DoneAt: meta.doneAt,
			Conversation: p.Conv.ID, Attempt: meta.attempt, Body: p.body}
		if !p.startTransferred {
			r.Captures = p.captures
			if p.Kind == "input" || p.Kind == "create" {
				r.Draft = p.draft
			}
			if p.holdsStartDraft() {
				r.Started = p.Started.ID
			}
		}
		if p.Refusal != (Refusal{}) {
			r.Refusal = &p.Refusal
		}
		r.Submission = p.Submission
		snapshot.Rows = append(snapshot.Rows, r)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if err := o.server.Write(local.Outbox, raw); err != nil {
		return err
	}
	o.loaded = true
	return nil
}

var errOutbox = errors.New("could not read the outbox for this device")

func (o *writeOutbox) restore(m *Model, now int64) error {
	raw, err := o.server.Read(local.Outbox)
	if err != nil {
		o.loadErr = err
		return err
	}
	var snapshot outboxSnapshot
	if raw != nil && (json.Unmarshal(raw, &snapshot) != nil || snapshot.Rows == nil || snapshot.Device != DeviceID(o.server.Device())) {
		o.loadErr = errOutbox
		return errOutbox
	}
	rows, meta, err := readOutboxRecords(snapshot.Rows, now, true)
	o.loadErr, o.loaded = err, err == nil
	if err == nil {
		o.meta, m.Outbox = meta, rows
	}
	return err
}

// Demo converts its fixture to native records before bootstrap. These
// observations belong to the current session, unlike restored disk rows.
func (o *writeOutbox) seedFixture(m *Model, raw []byte, now int64) error {
	var records []outboxRecord
	if json.Unmarshal(raw, &records) != nil || records == nil {
		return errOutbox
	}
	rows, meta, err := readOutboxRecords(records, now, false)
	if err != nil {
		return err
	}
	next := writeOutbox{server: o.server, meta: meta, loaded: o.loaded, loadErr: o.loadErr}
	if err := next.persist(rows, "", writeMeta{}); err != nil {
		return err
	}
	o.meta, m.Outbox, o.loaded = meta, rows, true
	return nil
}

func readOutboxRecords(records []outboxRecord, now int64, restored bool) ([]Pending, map[WriteID]writeMeta, error) {
	meta := make(map[WriteID]writeMeta, len(records))
	rows := make([]Pending, 0, len(records))
	for _, r := range records {
		p, ok := r.pending()
		if !ok {
			return nil, nil, errOutbox
		}
		if _, duplicate := meta[p.ID]; duplicate {
			return nil, nil, errOutbox
		}
		meta[p.ID] = writeMeta{attempt: r.Attempt, restored: restored, doneAt: r.DoneAt}
		if r.State == WriteDone && !p.holdsStartDraft() && aged(now, r.DoneAt, writeDoneAge) {
			continue
		}
		if p.State == WriteSending {
			p.State = WriteUnknown // a crash cannot tell whether the call went out
		}
		rows = append(rows, p)
	}
	return rows, meta, nil
}

func (r outboxRecord) pending() (Pending, bool) {
	policy, known := resendFor(r.Kind)
	if !known || r.ID == "" || !r.At.Present {
		return Pending{}, false
	}
	switch r.State {
	case WriteDone:
		if !r.DoneAt.Present {
			return Pending{}, false
		}
	case WriteNotRecorded:
		if r.Kind != "answer" {
			return Pending{}, false
		}
	case WriteWaiting:
		if r.Kind != "input" && r.Kind != "setModel" {
			return Pending{}, false
		}
	case WriteSending, WriteUnknown, WriteRefused:
	default:
		return Pending{}, false
	}
	raw := bytes.TrimSpace([]byte(r.Body))
	if len(raw) == 0 || raw[0] != '{' || r.Kind != "putAttachment" && len(r.Body) > maxWriteBody || len(r.Body) > attachmentWireLimit {
		return Pending{}, false
	}
	var ids struct {
		convBody
		Decision  DecisionID `json:"decision"`
		RequestID requestID  `json:"requestId"`
	}
	if json.Unmarshal(raw, &ids) != nil || ids.Project == "" || policy == resendSubmission && ids.RequestID != requestIDFor(r.ID) {
		return Pending{}, false
	}
	p := Pending{ID: r.ID, Kind: r.Kind, State: r.State, At: r.At, body: r.Body,
		Conv: ConvRef{ids.Project, ids.Conversation}}
	if r.State == WriteDone && policy == resendSubmission {
		p.Submission = r.Submission
	}
	if r.Kind == "answer" {
		if _, ok := parseAnswerBody(r.Body); !ok {
			return Pending{}, false
		}
		p.Decision, p.Conv.ID = DecisionRef{ids.Project, ids.Decision}, r.Conversation
	}
	if r.Refusal != nil {
		p.Refusal = *r.Refusal
	}
	p.draft, p.captures = r.Draft, r.Captures
	if r.Draft != "" {
		draft, ok := p.RecoveredDraft()
		if !ok || draft.Conv.Project != ids.Project || (r.Kind != "create" && r.Kind != "input") {
			return Pending{}, false
		}
	}
	if r.Started != 0 {
		if !p.holdsStartDraft() || r.State != WriteDone {
			return Pending{}, false
		}
		var create Start
		if json.Unmarshal(raw, &create) != nil {
			return Pending{}, false
		}
		p.Started, p.StartModel, p.StartWorkflow = ConvRef{ids.Project, r.Started}, create.Model, create.Workflow
	}
	return p, true
}

// Store the new exact body or attempt before publishing its row or returning
// its transport effect. An error leaves both the old Model and attempt intact.
func (o *writeOutbox) begin(m *Model, p Pending, meta writeMeta, dispatch bool) ([]writeEffect, error) {
	p.State, p.Refusal = WriteWaiting, Refusal{}
	if dispatch {
		p.State = WriteSending
		meta.attempt++
		meta.due, meta.checking = Stamp{}, false
	}
	rows := putPending(m.Outbox, p)
	if meta.releaseStart != "" {
		if parent, ok := pendingByID(m, meta.releaseStart); ok && parent.holdsStartDraft() {
			// Publish the child's full durable draft and release the parent's
			// disk copy in one replacement. Keep StartedDraft for the UI.
			parent.startTransferred = true
			rows = putPending(rows, parent)
		}
		meta.releaseStart = ""
	}
	if err := o.persist(rows, p.ID, meta); err != nil {
		return nil, err
	}
	o.meta[p.ID], m.Outbox = meta, rows
	if !dispatch {
		return nil, nil
	}
	return []writeEffect{writeCall{ID: p.ID, Attempt: meta.attempt, Kind: p.Kind, Conv: p.Conv, Decision: p.Decision, body: p.body}}, nil
}

// A disk failure after dispatch does not turn a known server result back into
// unknown in this launch. The old disk row will be conservatively restored
// as unknown, and won't auto-send. Surface the save error to the runtime.
func (o *writeOutbox) settle(m *Model, p Pending, meta writeMeta) error {
	rows := putPending(m.Outbox, p)
	err := o.persist(rows, p.ID, meta)
	o.meta[p.ID], m.Outbox = meta, rows
	return err
}

func (o *writeOutbox) forgetWrite(m *Model, id WriteID) error {
	if _, ok := pendingByID(m, id); !ok {
		return nil
	}
	return o.removeWrites(m, []WriteID{id})
}

func (o *writeOutbox) openedWrite(m *Model, id WriteID) error {
	if p, ok := pendingByID(m, id); !ok || p.State != WriteRefused {
		return nil
	}
	return o.forgetWrite(m, id)
}

func (o *writeOutbox) removeWrites(m *Model, ids []WriteID) error {
	if len(ids) == 0 {
		return nil
	}
	rows := slices.DeleteFunc(slices.Clone(m.Outbox), func(p Pending) bool { return slices.Contains(ids, p.ID) })
	if err := o.persist(rows, "", writeMeta{}); err != nil {
		return err
	}
	m.Outbox = rows
	for _, id := range ids {
		delete(o.meta, id)
	}
	return nil
}

func (p Pending) holdsStartDraft() bool {
	return p.Kind == "create" && p.draft != "" && !p.startTransferred
}

func pendingByID(m *Model, id WriteID) (Pending, bool) {
	for _, p := range m.Outbox {
		if p.ID == id {
			return p, true
		}
	}
	return Pending{}, false
}

func putPending(rows []Pending, p Pending) []Pending {
	if i := slices.IndexFunc(rows, func(r Pending) bool { return r.ID == p.ID }); i >= 0 {
		return slices.Replace(slices.Clone(rows), i, i+1, p)
	}
	return append(slices.Clone(rows), p)
}

// InputDraft exposes the original composer values without exposing JSON or
// the request ID. A caller can offer them again after a refusal.
func (p Pending) InputDraft() (InputWrite, bool) {
	if p.Kind != "input" {
		return InputWrite{}, false
	}
	if p.draft != "" {
		return p.RecoveredDraft()
	}
	var f inputBody
	if json.Unmarshal([]byte(p.body), &f) != nil {
		return InputWrite{}, false
	}
	in := InputWrite{Conv: p.Conv, Text: f.Text, Mode: f.Mode}
	for _, ref := range f.Attachments {
		in.Attachments = append(in.Attachments, SnapshotRef(ref))
	}
	return in, true
}
