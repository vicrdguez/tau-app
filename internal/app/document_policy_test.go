package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

func TestDesktopNotesKeepSessionEditsAndRetry(t *testing.T) {
	s, reopen := identityDisk(t)
	writeIdentityDoc(t, s, local.Notes, `{"render-core/review":[{"text":"old"}]}`)
	ref := client.DecisionRef{Project: "render-core", ID: "review"}
	d := newDecisionDrafts(s.NotesFile())
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(os.Getenv("TAU_TOKEN_DIR")), "profile", "servers", "*", string(local.Notes)))
	if err != nil || len(paths) != 1 {
		t.Fatalf("notes path: %v (%v)", paths, err)
	}
	path := paths[0]
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	d.replace(ref, []noteDraft{{Text: "session edit"}}, false)
	if got := d.notes(ref); len(got) != 1 || got[0].Text != "session edit" || d.err.Peek() == "" {
		t.Fatalf("failed save: notes=%+v, problem=%q", got, d.err.Peek())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	if got := newDecisionDrafts(reopen().NotesFile()).notes(ref); len(got) != 1 || got[0].Text != "old" {
		t.Fatalf("failed save changed disk: %+v", got)
	}
	d.replace(ref, append(d.notes(ref), noteDraft{Text: "next edit"}), false)
	if got := newDecisionDrafts(reopen().NotesFile()).notes(ref); len(got) != 2 || got[0].Text != "session edit" || got[1].Text != "next edit" || d.err.Peek() != "" {
		t.Fatalf("later save: reopened=%+v, problem=%q", got, d.err.Peek())
	}
}

func TestDesktopBadStartAndNotesAreNotOverwritten(t *testing.T) {
	p, s, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	const badStart = `{"startDraft":17}`
	writeIdentityDoc(t, s, local.Start, badStart)
	tt := startTester(t, p, func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) })
	tt.Advance(100 * time.Millisecond)
	workspaceText(t, tt, "Cannot read the saved Start draft.")
	tt.Type("not persisted")
	desktopDraftValue(t, tt, startPrompt, "not persisted")
	requireIdentityDoc(t, s, local.Start, badStart)

	const badNotes = `{"drafts":17}`
	writeIdentityDoc(t, s, local.Notes, badNotes)
	ref := client.DecisionRef{Project: "render-core", ID: "review"}
	d := newDecisionDrafts(s.NotesFile())
	d.replace(ref, []noteDraft{{Text: "not persisted"}}, false)
	if got := d.notes(ref); len(got) != 1 || got[0].Text != "not persisted" || d.err.Peek() == "" {
		t.Fatalf("unreadable notes lost session edit: notes=%+v, problem=%q", got, d.err.Peek())
	}
	requireIdentityDoc(t, s, local.Notes, badNotes)
}

func TestDesktopOptionalDocumentsWithNoServer(t *testing.T) {
	var s local.Server
	d := newDecisionDrafts(s.NotesFile())
	ref := client.DecisionRef{Project: "render-core", ID: "review"}
	d.replace(ref, []noteDraft{{Text: "session only"}}, false)
	if got := d.notes(ref); len(got) != 1 || got[0].Text != "session only" || d.err.Peek() != "" {
		t.Fatalf("unbound notes: notes=%+v, problem=%q", got, d.err.Peek())
	}
	w := readIdentityWorkspace(s)
	w.Track(workA)
	if got := w.itemRoutes(); len(got) != 1 || got[0] != workA || w.problem.Peek() != "" {
		t.Fatalf("unbound workspace: items=%v, problem=%q", got, w.problem.Peek())
	}
	p := NewListPlaces(PlaceOptions{})
	filter := PlaceFilter{Project: "render-core"}
	p.SetPlaceFilter(nil, RouteConversations, filter)
	p.updateHome(nil, homeLocal{Faults: []hiddenTask{{"render-core", 1}}})
	if p.Filter(RouteConversations) != filter || len(p.home.Peek().Faults) != 1 {
		t.Fatalf("unbound preferences did not publish: filter=%+v, home=%+v", p.Filter(RouteConversations), p.home.Peek())
	}
}
