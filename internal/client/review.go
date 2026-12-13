package client

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

// Review is the frozen readback, including the exact body that confirmation
// would send. Its display accessors cannot mutate that body or its source ranges.
type Review struct {
	decision    Decision
	pick        ChoiceID
	choices     []Choice
	notes       []Note
	attachments [][]SnapshotRef
	captures    []AttachmentSnapshot
	body        string
	stored      WriteID
	storedAt    Stamp
	recorded    bool
}

func (r Review) Decision() Decision { return r.decision }
func (r Review) Pick() ChoiceID     { return r.pick }
func (r Review) Choices() []Choice  { return slices.Clone(r.choices) }
func (r Review) Notes() []Note      { return slices.Clone(r.notes) }
func (r Review) NoteAttachments(i int) []SnapshotRef {
	if i < 0 || i >= len(r.attachments) {
		return nil
	}
	return slices.Clone(r.attachments[i])
}

// WithPick rebuilds a fresh readback from the same pinned decision and drafts.
// No pick opens a readback but never produces an answer body.
func (r Review) WithPick(pick ChoiceID) (Review, bool) {
	if r.recorded || r.stored != "" || !r.decision.HasText || pick != "" && !offers(r.choices, pick) {
		return Review{}, false
	}
	f := answerBody{r.decision.Ref.Project, r.decision.Ref.ID, r.decision.Basis, pick, make([]answerAnnotation, 0, len(r.notes))}
	var snapshots int
	for i, n := range r.notes {
		if (n.Decision != (DecisionRef{}) && n.Decision != r.decision.Ref) || !utf8.ValidString(n.Text) {
			return Review{}, false
		}
		a := answerAnnotation{Text: &n.Text}
		switch n.Scope {
		case WholeNote:
		case PassageNote:
			s, e, ok := utf16Range(r.decision.Text, n.Start, n.End)
			if !ok {
				return Review{}, false
			}
			a.Range = &answerRange{s, e}
		default:
			return Review{}, false
		}
		if len(r.attachments) != 0 {
			refs, ok := attachmentFields(r.attachments[i])
			snapshots += len(refs)
			if !ok || snapshots > maxSnapshots || slices.ContainsFunc(refs, func(ref attachmentBody) bool {
				return !strings.HasSuffix(string(ref.ID), ".png")
			}) {
				return Review{}, false
			}
			a.Attachments = refs
		}
		f.Annotations = append(f.Annotations, a)
	}
	r.pick, r.body = pick, ""
	if pick != "" {
		p, err := finishWriteBody(Pending{Kind: "answer", Conv: r.decision.Conv}, f)
		if err != nil {
			return Review{}, false
		}
		r.body = p.body
	}
	return r, true
}

// Review builds a fresh answer readback, never one for an absent, superseded,
// answered or already-pending request. Draft notes remain owned by the app.
func (m *Model) Review(ref DecisionRef, pick ChoiceID, notes []Note) (Review, bool) {
	return m.ReviewWithAttachments(ref, pick, notes, nil)
}

// ReviewWithCaptures pins local PNGs to notes without uploading. The outer
// slice follows the order of notes, not their Index fields.
func (m *Model) ReviewWithCaptures(ref DecisionRef, pick ChoiceID, notes []Note, files [][]AttachmentSnapshot) (Review, bool) {
	if len(files) == 0 {
		return m.Review(ref, pick, notes)
	}
	if len(files) != len(notes) {
		return Review{}, false
	}
	refs := make([][]SnapshotRef, len(files))
	var selected []AttachmentSnapshot
	for i, group := range files {
		if len(group) > maxSnapshots-len(selected) {
			return Review{}, false
		}
		for _, f := range group {
			if f.Kind() != AttachmentPNG {
				return Review{}, false
			}
		}
		selected = append(selected, group...)
		refs[i] = snapshotRefs(group)
	}
	r, ok := m.ReviewWithAttachments(ref, pick, notes, refs)
	if !ok || checkCaptures(ref.Project, selected) != nil {
		return Review{}, false
	}
	r.captures = selected
	return r, true
}

// NoteAttachments returns validated references in a recorded annotation.
// It needs neither a draft capture nor an answer that can be resubmitted.
func (m *Model) NoteAttachments(ref DecisionRef, index int) []SnapshotRef {
	d, ok := decisionByRef(m.Decisions, ref)
	var notes []answerAnnotation
	if !ok || index < 0 || json.Unmarshal([]byte(d.recordedNotes), &notes) != nil || index >= len(notes) {
		return nil
	}
	var refs []SnapshotRef
	for _, r := range notes[index].Attachments {
		if validSnapshotID(r.ID) && validAttachmentName(r.Name) {
			refs = append(refs, SnapshotRef(r))
		}
	}
	return refs
}

// ReviewWithAttachments retains already-hosted references in the displayed notes.
// The optional outer slice follows the order of notes, not each note's Index.
func (m *Model) ReviewWithAttachments(ref DecisionRef, pick ChoiceID, notes []Note, refs [][]SnapshotRef) (Review, bool) {
	d, ok := decisionByRef(m.Decisions, ref)
	if !ok || !m.openBasis(d) || outstandingAnswer(m, ref) || len(refs) != 0 && len(refs) != len(notes) {
		return Review{}, false
	}
	attachments := make([][]SnapshotRef, len(refs))
	for i, list := range refs {
		attachments[i] = slices.Clone(list)
	}
	return (Review{decision: d, notes: slices.Clone(notes), choices: m.choicesFor(ref), attachments: attachments}).WithPick(pick)
}

// Stored rebuilds the display from the exact recorded request, not the local
// drafts or the current choice. A missing basis must be read with decision
// first. A not-recorded review can supply the original pick/notes to a new
// readback, but cannot itself be confirmed.
func (m *Model) Stored(id WriteID) (Review, bool) {
	p, ok := pendingByID(m, id)
	if !ok || p.Kind != "answer" || p.State != WriteUnknown && p.State != WriteNotRecorded {
		return Review{}, false
	}
	d, ok := decisionByRef(m.Decisions, p.Decision)
	f, valid := parseAnswerBody(p.body)
	if !ok || !valid || !m.compatibleInbox(d) || !m.storedAnswerCompatible(d, f.Choice, p.body) {
		return Review{}, false
	}
	r, ok := reviewFromBody(d, m.choicesFor(d.Ref), f, p.body)
	r.stored, r.storedAt = p.ID, p.At
	return r, ok
}

// Absence is not a refusal. An inconclusive detail read may still allow a
// human to resend the exact stored body; known contradictory facts veto it.
func (m *Model) storedAnswerCompatible(d Decision, pick ChoiceID, body string) bool {
	switch d.Status {
	case "open":
		return true
	case "closed":
		return d.syntheticClosed
	case "answered":
		if d.Choice != "" && d.Choice != pick || d.By != "" && m.writeDevice != "" && d.By != m.writeDevice {
			return false
		}
		var notes []answerAnnotation
		if d.recordedNotes != "" && json.Unmarshal([]byte(d.recordedNotes), &notes) == nil && validAnnotations(notes) {
			return (answerEvidence{read: decisionRead{Row: d}, annotations: notes, hasAnnotations: true}).matches(body)
		}
		return true
	}
	return false
}

// AnswerReceiptMatches reports whether a recovered answer proves that these
// exact drafts were recorded. Callers storing a pick compare Pending.AnswerPick
// separately. The current basis is used to compare passage byte ranges.
func (m *Model) AnswerReceiptMatches(id WriteID, ref DecisionRef, notes []Note, refs [][]SnapshotRef) bool {
	p, ok := pendingByID(m, id)
	if !ok || p.State != WriteDone || !p.AnswerCleared || !p.AnswerRecovered || p.Decision != ref {
		return false
	}
	d, ok := decisionByRef(m.Decisions, ref)
	f, valid := parseAnswerBody(p.body)
	if !ok || !valid || d.Basis != f.Basis || len(notes) != len(f.Annotations) ||
		len(refs) != 0 && len(refs) != len(notes) {
		return false
	}
	for i, n := range notes {
		a := f.Annotations[i]
		if n.Decision != (DecisionRef{}) && n.Decision != ref || n.Text != *a.Text {
			return false
		}
		if a.Range == nil {
			if n.Scope != WholeNote {
				return false
			}
		} else {
			start, end, mapped := byteRange(d.Text, a.Range.Start, a.Range.End)
			if !d.HasText || !mapped || n.Scope != PassageNote || n.Start != start || n.End != end {
				return false
			}
		}
		var attached []SnapshotRef
		if len(refs) != 0 {
			attached = refs[i]
		}
		if !slices.EqualFunc(attached, a.Attachments, func(a SnapshotRef, b attachmentBody) bool { return a == SnapshotRef(b) }) {
			return false
		}
	}
	return true
}

// A faulted task's resend must quote the authoritative record, including any
// snapshot references not projected onto the flat Notes rows.
func (m *Model) recordedReview(e answerEvidence) (Review, bool) {
	d, ok := decisionByRef(m.Decisions, e.read.Row.Ref)
	if !ok || d != e.read.Row || !faultedDecision(d) || outstandingAnswer(m, d.Ref) || !e.hasAnnotations {
		return Review{}, false
	}
	f := answerBody{d.Ref.Project, d.Ref.ID, d.Basis, d.Choice, e.annotations}
	p, err := finishWriteBody(Pending{Kind: "answer", Conv: d.Conv}, f)
	if err != nil {
		return Review{}, false
	}
	r, ok := reviewFromBody(d, m.choicesFor(d.Ref), f, p.body)
	r.recorded = true
	return r, ok
}

func faultedDecision(d Decision) bool {
	return d.Status == "answered" && d.Then.Status == "terminal" && d.Then.Outcome == "faulted"
}

func (m *Model) authorizeReview(r Review) bool {
	d, ok := decisionByRef(m.Decisions, r.decision.Ref)
	if !ok || r.body == "" || r.pick == "" || !sameBasis(d, r.decision) || d.Status != r.decision.Status || !m.compatibleInbox(d) {
		return false
	}
	if r.stored != "" {
		p, ok := pendingByID(m, r.stored)
		return ok && p.Kind == "answer" && p.State == WriteUnknown && p.body == r.body && p.At == r.storedAt &&
			d.Continuation == r.decision.Continuation && m.storedAnswerCompatible(d, r.pick, p.body)
	}
	if outstandingAnswer(m, d.Ref) {
		return false
	}
	if r.recorded {
		return faultedDecision(d) && d.Continuation == r.decision.Continuation && d.Choice == r.pick
	}
	return m.openBasis(d) && offers(m.choicesFor(d.Ref), r.pick)
}

func sameBasis(a, b Decision) bool {
	return a.Ref == b.Ref && a.Conv == b.Conv && a.Subject == b.Subject && a.Basis == b.Basis &&
		a.Text == b.Text && a.HasText == b.HasText && a.Then.Kind == b.Then.Kind
}

func decisionByRef(rows []Decision, ref DecisionRef) (Decision, bool) {
	for _, d := range rows {
		if d.Ref == ref {
			return d, true
		}
	}
	return Decision{}, false
}

func (m *Model) compatibleInbox(d Decision) bool {
	for _, open := range m.Inbox {
		if open.Ref == d.Ref {
			if open.Conv != d.Conv || open.Basis != 0 && open.Basis != d.Basis {
				return false
			}
		} else if d.Subject != "" && open.Ref.Project == d.Ref.Project && open.Subject == d.Subject {
			return false
		}
	}
	return true
}

func (m *Model) openBasis(d Decision) bool {
	_, present := decisionByRef(m.Inbox, d.Ref)
	return present && d.Status == "open" && d.Basis != 0 && d.HasText && m.compatibleInbox(d)
}

func (m *Model) choicesFor(ref DecisionRef) []Choice {
	var out []Choice
	for _, c := range m.Choices {
		if c.Decision == ref {
			out = append(out, c)
		}
	}
	return out
}

func offers(list []Choice, pick ChoiceID) bool {
	return slices.ContainsFunc(list, func(c Choice) bool { return c.ID == pick })
}

func outstandingAnswer(m *Model, ref DecisionRef) bool {
	return slices.ContainsFunc(m.Outbox, func(p Pending) bool {
		return p.Kind == "answer" && p.Decision == ref && (p.State == WriteSending || p.State == WriteUnknown)
	})
}

// UTF-16 is private to the call boundary; the readback always shows bytes
// from the pinned source. Never round across a continuation byte.
func utf16Range(source string, start, end int) (int64, int64, bool) {
	if start < 0 || start >= end || end > len(source) || !utf8.ValidString(source) ||
		!utf8.RuneStart(source[start]) || end < len(source) && !utf8.RuneStart(source[end]) {
		return 0, 0, false
	}
	units := func(s string) int64 {
		var n int64
		for _, r := range s {
			n++
			if r > 0xffff {
				n++
			}
		}
		return n
	}
	s := units(source[:start])
	return s, s + units(source[start:end]), true
}

type answerRange struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}
type answerAnnotation struct {
	Text        *string          `json:"text"`
	Range       *answerRange     `json:"range,omitempty"`
	Attachments []attachmentBody `json:"attachments,omitempty"`
}
type answerBody struct {
	Project     ProjectID          `json:"project"`
	Decision    DecisionID         `json:"decision"`
	Basis       EntryID            `json:"basis"`
	Choice      ChoiceID           `json:"choice"`
	Annotations []answerAnnotation `json:"annotations"`
}

func parseAnswerBody(body string) (answerBody, bool) {
	var f answerBody
	ok := json.Unmarshal([]byte(body), &f) == nil && f.Project != "" && f.Decision != "" && f.Basis != 0 && f.Choice != "" && validAnnotations(f.Annotations)
	return f, ok
}

func validAnnotations(annotations []answerAnnotation) bool {
	return annotations != nil && !slices.ContainsFunc(annotations, func(a answerAnnotation) bool {
		return a.Text == nil || a.Range != nil && (a.Range.Start < 0 || a.Range.End <= a.Range.Start)
	})
}

func reviewFromBody(d Decision, choices []Choice, f answerBody, exact string) (Review, bool) {
	if !d.HasText || f.Project != d.Ref.Project || f.Decision != d.Ref.ID || f.Basis != d.Basis || !offers(choices, f.Choice) {
		return Review{}, false
	}
	r := Review{decision: d, choices: choices, pick: f.Choice, body: exact, attachments: make([][]SnapshotRef, len(f.Annotations))}
	for i, a := range f.Annotations {
		n := Note{Decision: d.Ref, Index: i, Text: *a.Text}
		if a.Range != nil {
			start, end, ok := byteRange(d.Text, a.Range.Start, a.Range.End)
			if !ok {
				return Review{}, false
			}
			n.Scope, n.Start, n.End = PassageNote, start, end
		}
		for _, ref := range a.Attachments {
			r.attachments[i] = append(r.attachments[i], SnapshotRef(ref))
		}
		r.notes = append(r.notes, n)
	}
	return r, true
}
