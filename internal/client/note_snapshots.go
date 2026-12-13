package client

import "encoding/json"

// NoteSnapshots returns detached references from the authoritative annotation
// at its original Note.Index. ok distinguishes a known text-only annotation
// from an absent or unusable recording. A corrupt sibling does not hide a
// valid annotation. No authority to send or fetch comes with the references.
func (d Decision) NoteSnapshots(index int) ([]SnapshotRef, bool) {
	if d.Status != "answered" || d.recordedNotes == "" || index < 0 {
		return nil, false
	}
	var notes []json.RawMessage
	if json.Unmarshal([]byte(d.recordedNotes), &notes) != nil || index >= len(notes) {
		return nil, false
	}
	var note answerAnnotation
	if json.Unmarshal(notes[index], &note) != nil || note.Text == nil {
		return nil, false
	}
	var refs []SnapshotRef
	for _, a := range note.Attachments {
		refs = append(refs, SnapshotRef{ID: a.ID, Name: a.Name})
	}
	if _, ok := attachmentFields(refs); !ok {
		return nil, false
	}
	return refs, true
}
