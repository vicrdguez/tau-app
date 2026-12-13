package client

import (
	"slices"
	"testing"
)

func TestDecisionNoteSnapshotsDetachedAndIndexed(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.png"
	const raw = `{"decision":{"id":"review:3:design#1","conversation":3,"status":"answered","basis":2,"annotations":[{"text":"plain"},{"text":"" ,"attachments":[{"id":"` + id + `","name":"screen.png"}]},{"text":"no other images"}]},"text":"basis"}`
	r, err := decodeDecision("one", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	want := []SnapshotRef{{ID: id, Name: "screen.png"}}
	got, ok := r.Row.NoteSnapshots(1)
	if !ok || !slices.Equal(got, want) {
		t.Fatalf("recorded snapshot: %v, %v", got, ok)
	}
	got[0].Name = "changed"
	if refs, ok := r.Row.NoteSnapshots(1); !ok || !slices.Equal(refs, want) {
		t.Fatalf("mutated detached recording: %v, %v", refs, ok)
	}
	if refs, ok := r.Row.NoteSnapshots(0); !ok || len(refs) != 0 {
		t.Fatalf("text-only record: %v, %v", refs, ok)
	}
	if refs, ok := r.Row.NoteSnapshots(3); ok || len(refs) != 0 {
		t.Fatalf("index outside record: %v, %v", refs, ok)
	}
	absent, err := decodeDecision("one", []byte(`{"decision":{"id":"review:3:design#2","conversation":3,"status":"answered","basis":5}}`))
	if err != nil {
		t.Fatal(err)
	}
	if refs, ok := absent.Row.NoteSnapshots(0); ok || len(refs) != 0 {
		t.Fatalf("a missing annotation recording is not an empty note: %v, %v", refs, ok)
	}
}
