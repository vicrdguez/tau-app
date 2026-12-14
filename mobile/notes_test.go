package main

import (
	"slices"
	"testing"

	"tau/internal/client"
)

func TestDecisionDraftsExactByteOrderAndScope(t *testing.T) {
	o := cleanDecisionDemo(t)
	para := "Same 🪶 paragraph."
	list := "- outer item\r\n  - nested 🧭 item\r\n- last item"
	fence := "```text\r\nSame 🪶 paragraph.\r\n```"
	sep := "\r\n\r\n"
	source := para + sep + para + sep + list + sep + fence + "\r\n"
	row := client.Decision{Ref: phoneDecisionRef, Basis: 34, Text: source, HasText: true}
	basis := newDecisionBasis(row)
	if len(basis.passages) != 4 {
		t.Fatalf("got %d selectable blocks, want 4", len(basis.passages))
	}
	store := newDecisionDrafts(o.Server.NotesFile())
	if err := store.save(basis, noteTarget{1, 2}, "not a whole block"); err == nil {
		t.Fatal("accepted a partial range")
	}
	for _, v := range []struct {
		target noteTarget
		text   string
	}{
		{noteTarget{}, "whole"}, {basis.passages[3].target, "code"}, {basis.passages[1].target, "second"},
		{basis.passages[0].target, "first"}, {basis.passages[2].target, "list"}, {basis.passages[1].target, "edited second"},
	} {
		if err := store.save(basis, v.target, v.text); err != nil {
			t.Fatal(err)
		}
	}
	second := len(para + sep)
	listStart := 2 * second
	fenceStart := listStart + len(list+sep)
	want := []client.Note{
		{Decision: row.Ref, Index: 0, Scope: client.PassageNote, Start: 0, End: len(para), Text: "first"},
		{Decision: row.Ref, Index: 1, Scope: client.PassageNote, Start: second, End: second + len(para), Text: "edited second"},
		{Decision: row.Ref, Index: 2, Scope: client.PassageNote, Start: listStart, End: listStart + len(list), Text: "list"},
		{Decision: row.Ref, Index: 3, Scope: client.PassageNote, Start: fenceStart, End: fenceStart + len(fence), Text: "code"},
		{Decision: row.Ref, Index: 4, Scope: client.WholeNote, Text: "whole"},
	}
	reopened := newDecisionDrafts(o.Server.NotesFile())
	if got := reopened.orderedNotes(basis); !slices.Equal(want, got) {
		t.Fatalf("ordered notes = %+v, want %+v", got, want)
	}
	// The result belongs to its caller, not to the local store.
	modified := reopened.orderedNotes(basis)
	modified[0].Text = "external modification"
	if got := reopened.orderedNotes(basis); !slices.Equal(got, want) {
		t.Fatalf("returned notes alias persisted draft state: %+v", got)
	}
	other, err := o.Profile.Remember("https://different.example.test", "test-phone", "other-token")
	if err != nil {
		t.Fatal(err)
	}
	if got := newDecisionDrafts(other.NotesFile()).orderedNotes(basis); len(got) != 0 {
		t.Fatalf("drafts followed decision IDs across servers: %+v", got)
	}
	row.Ref.Project = "notes-cli"
	if got := reopened.orderedNotes(newDecisionBasis(row)); len(got) != 0 {
		t.Fatalf("drafts followed decision ID across projects: %+v", got)
	}
	row.Ref = client.DecisionRef{Project: phoneDecisionRef.Project, ID: "unrelated"}
	if got := reopened.orderedNotes(newDecisionBasis(row)); len(got) != 0 {
		t.Fatalf("drafts followed basis across decisions: %+v", got)
	}
}
