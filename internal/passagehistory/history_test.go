package passagehistory_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"tau/internal/client"
	"tau/internal/content"
	history "tau/internal/passagehistory"
)

const context = "# Published review\n\nContext from the decision, not from the document.\n\n"
const notes = "\n\n## Earlier notes\n\nThese are not review text."

func ref(id string) client.DecisionRef {
	return client.DecisionRef{Project: "tau", ID: client.DecisionID(id)}
}

func publication(id string, n int, body string, previous history.Revision) history.Publication {
	status := "answered"
	if n == 4 {
		status = "open"
	}
	row := client.Decision{Ref: ref(id), Basis: client.EntryID(110 + 13*n), HasText: true, Status: status, Text: context + body + notes}
	return history.Publication{Row: row, Document: "draft-recovery", Number: n, Previous: previous,
		Body: &content.ByteSpan{Start: len(context), End: len(context) + len(body)}}
}

func revision(p history.Publication) history.Revision {
	return history.Revision{Ref: p.Row.Ref, Basis: p.Row.Basis}
}

func fixtures(rows ...history.Publication) (client.Model, history.Evidence) {
	var model client.Model
	byRef := make(map[client.DecisionRef]history.Publication)
	for _, p := range rows {
		model.Decisions = append(model.Decisions, p.Row)
		byRef[p.Row.Ref] = p
	}
	return model, func(d client.Decision) (history.Publication, bool) { p, ok := byRef[d.Ref]; return p, ok }
}

func reviews() []history.Publication {
	const before = "## What gets saved\n\nKeep the draft.\n\nKeep its cursor.\n\n"
	const middle = "\n\n## Storage\n\nDrafts stay on this device.\n\n## Attachments\n\nKeep the original files.\n\nShow their names.\n\n## Reopening a conversation\n\nRestore the draft and put the cursor "
	const expiry = "\n\n## Draft expiry\n\nDrafts expire after seven days."
	const after = "\n\n## After sending\n\nClear the draft only after receipt."
	const tail = "\n\n## How to check recovery\n\nRestart Tau."
	var out []history.Publication
	var prev history.Revision
	for i, interval := range []string{"thirty seconds", "thirty seconds", "ten seconds", "two seconds"} {
		reopen, following := "at the start", expiry
		if i == 3 {
			reopen, following = "where you left it", after
		}
		body := before + "## Saving a draft\n\nSave the draft " + interval + " after the last edit." + middle + reopen + ". Never replace text." + following + tail
		p := publication([]string{"earliest", "guest", "opaque-91", "latest"}[i], i+1, body, prev)
		out, prev = append(out, p), revision(p)
	}
	return out
}

func rowWith(t *testing.T, view history.View, kind history.Kind, label string) history.Row {
	t.Helper()
	for _, row := range view.Rows {
		if row.Kind == kind && row.Label == label {
			return row
		}
	}
	t.Fatalf("missing kind %v, label %q in %v", kind, label, describe(view))
	return history.Row{}
}

func describe(v history.View) []string {
	var summary []string
	for _, row := range v.Rows {
		summary = append(summary, fmt.Sprintf("%v:%s:%q", row.Kind, row.Label, row.Version.Markdown()))
	}
	return summary
}

func selected(t *testing.T, m *history.Mount, text string) history.SourceSpan {
	t.Helper()
	start := strings.Index(m.View().Text, text)
	if start < 0 {
		t.Fatalf("missing source %q", text)
	}
	return m.Source(content.ByteSpan{Start: start, End: start + len(text)})
}

func checkCoverage(t *testing.T, v history.View) {
	t.Helper()
	var got strings.Builder
	at := 0
	for _, row := range v.Rows {
		if span, ok := row.Current.Bytes(); ok {
			if span.Start != at || span.End <= span.Start {
				t.Fatalf("not ordered and lossless at %d: %+v (%v)", at, span, describe(v))
			}
			got.WriteString(v.Text[span.Start:span.End])
			at = span.End
		}
	}
	if got.String() != v.Text {
		t.Fatalf("coverage = %q, want exact current text %q", got.String(), v.Text)
	}
}

func TestMountedReviewFour(t *testing.T) {
	ps := reviews()
	model, evidence := fixtures(ps[3], ps[0], ps[2], ps[1]) // not chronological
	selectSource := history.Selector(ps[3].Row.Ref, evidence)
	var m history.Mount
	m.Update(selectSource(&model))
	v := m.View()
	checkCoverage(t, v)
	if !v.Compared || v.Review != 4 || v.Previous != 3 || v.Changes != 4 || v.FullText {
		t.Fatalf("review 4: %+v", v)
	}
	save := rowWith(t, v, history.Changed, "Saving a draft")
	if v.FirstChange != save.Target || strings.TrimSpace(save.Version.Markdown()) != "Save the draft two seconds after the last edit." || !save.CanEarlier || save.CanLater {
		t.Fatalf("save row: %+v", save)
	}
	if heading, ok := save.Heading.Bytes(); !ok || !strings.HasPrefix(v.Text[heading.Start:heading.End], "## Saving a draft") {
		t.Fatalf("saving controls lack current heading anchor: %+v", save)
	}
	if got := marked(save); !slices.Equal(got, []string{"two"}) {
		t.Fatalf("changed words: %q", got)
	}
	add := rowWith(t, v, history.Added, "After sending")
	if strings.TrimSpace(add.Version.Markdown()) != "## After sending\n\nClear the draft only after receipt." || add.CanEarlier {
		t.Fatalf("added section must be one row: %+v", add)
	}
	remove := rowWith(t, v, history.Removed, "Draft expiry")
	if _, ok := remove.Current.Bytes(); ok || remove.Version.Markdown() != "" || !remove.CanEarlier {
		t.Fatalf("deletion control is not current text: %+v", remove)
	}
	if !m.Step(save.Target, history.Earlier).Moved {
		t.Fatal("step back to review 3")
	}
	fold := rowWith(t, m.View(), history.Fold, "Storage and attachments")
	if !m.Open(fold.Target) {
		t.Fatal("open fold while previewing")
	}
	preview := rowWith(t, m.View(), history.Changed, "Saving a draft")
	if m.View().Preview != save.Target || !preview.Historical || preview.Version.Review != 3 || !strings.Contains(preview.Version.Markdown(), "ten seconds") {
		t.Fatalf("opening fold changed the preview: %+v", preview)
	}
	if _, ok := preview.Selectable.Bytes(); ok {
		t.Fatal("historical words acquired current coordinates")
	}
	if !m.Step(save.Target, history.Earlier).Moved {
		t.Fatal("step back to shared wording")
	}
	preview = rowWith(t, m.View(), history.Changed, "Saving a draft")
	if preview.Version.Review != 2 || !strings.Contains(preview.Version.Markdown(), "thirty seconds") || preview.CanEarlier || m.Step(save.Target, history.Earlier).Moved {
		t.Fatalf("expected identical reviews 1–2 to be one stop: %+v", preview)
	}
	if !m.Step(save.Target, history.Later).Moved || rowWith(t, m.View(), history.Changed, "Saving a draft").Version.Review != 3 {
		t.Fatal("right steps forward without wrapping")
	}
	if !m.Step(remove.Target, history.Earlier).Moved {
		t.Fatal("reveal deletion")
	}
	del := rowWith(t, m.View(), history.Removed, "Draft expiry")
	if !del.Historical || strings.TrimSpace(del.Version.Markdown()) != "## Draft expiry\n\nDrafts expire after seven days." || rowWith(t, m.View(), history.Changed, "Saving a draft").Historical {
		t.Fatalf("not a single, whole deletion preview: %v", describe(m.View()))
	}
	if _, ok := del.Selectable.Bytes(); ok || m.Return() != remove.Target || m.View().Preview != (history.Target{}) {
		t.Fatal("deletion preview is not selectable and return identifies its control")
	}
	m.ShowFullText(true)
	if full := m.View(); !full.FullText || full.Text != ps[3].Row.Text || len(full.Rows) != 0 {
		t.Fatalf("full text must be exact and have no comparison rows: %+v", full)
	}
	m.ShowFullText(false)
	for _, row := range m.View().Rows {
		if row.Kind == history.Fold && strings.Contains(row.Label, "Storage") {
			t.Fatal("full text discarded opened folds")
		}
	}
	checkCoverage(t, m.View())
	if !reflect.DeepEqual(model.Decisions, []client.Decision{ps[3].Row, ps[0].Row, ps[2].Row, ps[1].Row}) {
		t.Fatal("projection mutated the client snapshot")
	}
	v.Rows[0] = history.Row{}
	save.Marks[0] = content.ByteSpan{}
	if reflect.DeepEqual(m.View().Rows[0], history.Row{}) || !slices.Equal(marked(rowWith(t, m.View(), history.Changed, "Saving a draft")), []string{"two"}) {
		t.Fatal("caller could mutate the mounted projection")
	}
}

func marked(r history.Row) []string {
	var out []string
	for _, span := range r.Marks {
		out = append(out, r.Version.Source[span.Start:span.End])
	}
	return out
}

func TestProtectedStorageAndReveal(t *testing.T) {
	ps := reviews()
	model, evidence := fixtures(ps...)
	var m history.Mount
	m.Update(history.Selector(ps[3].Row.Ref, evidence)(&model))
	storage := selected(t, &m, "Drafts stay on this device.")
	m.Protect(storage)
	rowWith(t, m.View(), history.Fold, "Attachments")
	for _, text := range []string{"## Storage", "Drafts stay on this device."} {
		var found bool
		for _, r := range m.View().Rows {
			_, selectable := r.Selectable.Bytes()
			found = found || selectable && strings.Contains(r.Version.Markdown(), text)
		}
		if !found {
			t.Fatalf("protected Storage lost %q: %v", text, describe(m.View()))
		}
	}
	start, _ := storage.Bytes()
	end, _ := selected(t, &m, "Show their names.").Bytes()
	if !m.Reveal(m.Source(content.ByteSpan{Start: start.Start, End: end.End})) {
		t.Fatal("selection crossing a fold could not reveal current text")
	}
	for _, row := range m.View().Rows {
		if row.Kind == history.Fold && row.Label == "Attachments" {
			t.Fatal("range through Attachments left it folded")
		}
	}
	checkCoverage(t, m.View())
}

func TestLateReadsExtendButNeverMoveOrClose(t *testing.T) {
	ps := reviews()
	model, evidence := fixtures(ps...)
	all := model.Decisions
	model.Decisions = slices.Clone(all[3:])
	selectSource := history.Selector(ps[3].Row.Ref, evidence)
	var m history.Mount
	m.Update(selectSource(&model))
	if v := m.View(); v.Compared || v.Text != ps[3].Row.Text || v.ReadEarlier != ps[2].Row.Ref {
		t.Fatalf("missing immediate predecessor: %+v", v)
	}
	model.Decisions = slices.Clone(all[2:])
	m.Update(selectSource(&model))
	save := rowWith(t, m.View(), history.Changed, "Saving a draft")
	fold := rowWith(t, m.View(), history.Fold, "Storage and attachments")
	m.Open(fold.Target)
	m.Step(save.Target, history.Earlier)
	if step := m.Step(save.Target, history.Earlier); step.Moved || step.ReadEarlier != ps[1].Row.Ref {
		t.Fatalf("missing older predecessor: %+v", step)
	}
	model.Decisions = all
	m.Update(selectSource(&model))
	got := rowWith(t, m.View(), history.Changed, "Saving a draft")
	if m.View().Preview != save.Target || got.Version.Review != 3 || got.Target != save.Target {
		t.Fatalf("late read moved the preview: %+v", got)
	}
	for _, row := range m.View().Rows {
		if row.Kind == history.Fold && strings.Contains(row.Label, "Storage") {
			t.Fatal("late read reclosed Storage")
		}
	}
	if !m.Step(save.Target, history.Earlier).Moved || rowWith(t, m.View(), history.Changed, "Saving a draft").Version.Review != 2 {
		t.Fatal("explicit step did not reach late wording")
	}
}

func TestInvalidatedEarlierSourceRejectsPaintedControls(t *testing.T) {
	ps := reviews()
	model, evidence := fixtures(ps...)
	selectSource := history.Selector(ps[3].Row.Ref, evidence)
	var m history.Mount
	m.Update(selectSource(&model))
	save := rowWith(t, m.View(), history.Changed, "Saving a draft")
	m.Open(rowWith(t, m.View(), history.Fold, "Storage and attachments").Target)
	m.Step(save.Target, history.Earlier)
	m.Step(save.Target, history.Earlier)
	painted := rowWith(t, m.View(), history.Changed, "Saving a draft")
	if !painted.Historical || painted.Version.Review != 2 {
		t.Fatalf("expected a preview painted at depth 2, got %+v", painted)
	}
	model.Decisions = slices.Clone(model.Decisions)
	model.Decisions[1].Status = "superseded" // the old exact-row evidence no longer qualifies
	m.Update(selectSource(&model))
	if m.View().Preview != (history.Target{}) || m.Step(painted.Target, history.Earlier) != (history.StepResult{}) {
		t.Fatal("the invalidated painted target navigated the new current view")
	}
	fresh := rowWith(t, m.View(), history.Changed, "Saving a draft")
	if fresh.Target == painted.Target || !m.Step(fresh.Target, history.Earlier).Moved ||
		rowWith(t, m.View(), history.Changed, "Saving a draft").Version.Review != 3 {
		t.Fatal("the refreshed comparison should still reach the proven predecessor")
	}
	for _, row := range m.View().Rows {
		if row.Kind == history.Fold && strings.Contains(row.Label, "Storage") {
			t.Fatal("historical invalidation closed current text")
		}
	}
}

func TestOrdinaryUnlessExactCompletePublicPredecessor(t *testing.T) {
	ps := reviews()
	type change func(*history.Publication, *history.Publication, *client.Model, *history.Evidence)
	for _, tc := range []struct {
		name   string
		change change
	}{
		{"no evidence", func(_, _ *history.Publication, _ *client.Model, f *history.Evidence) { *f = nil }},
		{"first", func(p, _ *history.Publication, _ *client.Model, _ *history.Evidence) { p.Previous = history.Revision{} }},
		{"document mismatch", func(_, p *history.Publication, _ *client.Model, _ *history.Evidence) { p.Document = "another-document" }},
		{"basis mismatch", func(p, _ *history.Publication, _ *client.Model, _ *history.Evidence) { p.Previous.Basis++ }},
		{"unproven current", func(_, _ *history.Publication, m *client.Model, _ *history.Evidence) {
			m.Decisions[0].Text += " a fragment"
		}},
		{"unproven predecessor", func(_, _ *history.Publication, m *client.Model, _ *history.Evidence) {
			m.Decisions[1].Text += " a fragment"
		}},
		{"no body extent", func(p, _ *history.Publication, _ *client.Model, _ *history.Evidence) { p.Body = nil }},
		{"partial block", func(p, _ *history.Publication, _ *client.Model, _ *history.Evidence) { p.Body.Start += len("## What ") }},
		{"same review number", func(p, q *history.Publication, _ *client.Model, _ *history.Evidence) { q.Number = p.Number }},
		{"refused", func(_, _ *history.Publication, m *client.Model, _ *history.Evidence) {
			m.Decisions[1].Refusal.Code = "forbidden"
		}},
		{"clipped current", func(p, _ *history.Publication, m *client.Model, _ *history.Evidence) {
			p.Row.Text += strings.Repeat("\nx", 2000)
			m.Decisions[0] = p.Row
		}},
		{"clipped predecessor", func(_, q *history.Publication, m *client.Model, _ *history.Evidence) {
			q.Row.Text += strings.Repeat("\nx", 2000)
			m.Decisions[1] = q.Row
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, q := ps[3], ps[2]
			body := *p.Body
			p.Body = &body
			m, _ := fixtures(p, q)
			var evidence history.Evidence = func(d client.Decision) (history.Publication, bool) {
				if d.Ref == p.Row.Ref {
					return p, true
				}
				return q, d.Ref == q.Row.Ref
			}
			tc.change(&p, &q, &m, &evidence)
			var mount history.Mount
			mount.Update(history.Selector(p.Row.Ref, evidence)(&m))
			if v := mount.View(); v.Compared || len(v.Rows) != 0 || v.ReadEarlier != (client.DecisionRef{}) || v.Text != m.Decisions[0].Text {
				t.Fatalf("expected exact ordinary text, got %+v", v)
			}
		})
	}
}

func TestComparableSelectionAndStaleTargets(t *testing.T) {
	for _, field := range []string{"identity", "text", "status"} {
		t.Run(field, func(t *testing.T) {
			ps := reviews()
			model, evidence := fixtures(ps...)
			selectSource := history.Selector(ps[3].Row.Ref, evidence)
			source := selectSource(&model)
			other := publication("unrelated", 1, "Other document", history.Revision{})
			model.Decisions = append(slices.Clone(model.Decisions), other.Row)
			model.Notes = []client.Note{{Text: "not a part of the published source"}}
			if selectSource(&model) != source {
				t.Fatal("unrelated model changes woke the comparison")
			}
			var m, otherMount history.Mount
			m.Update(source)
			otherMount.Update(source)
			save := rowWith(t, m.View(), history.Changed, "Saving a draft")
			fold := rowWith(t, m.View(), history.Fold, "Storage and attachments")
			storage := selected(t, &m, "Drafts stay on this device.")
			if otherMount.Step(save.Target, history.Earlier).Moved || otherMount.Reveal(storage) || otherMount.Open(fold.Target) {
				t.Fatal("accepted another mount's targets")
			}
			m.Step(save.Target, history.Earlier)
			model.Decisions = slices.Clone(model.Decisions)
			d := &model.Decisions[3]
			switch field {
			case "identity":
				d.Basis++
			case "text":
				d.Text += " newer text"
			case "status":
				d.Status = "superseded"
			}
			next := selectSource(&model)
			if next == source {
				t.Fatal("selector missed stale source")
			}
			m.Update(next)
			m.Update(source) // a later identical row doesn't revive an old generation
			if m.View().Preview != (history.Target{}) || m.Step(save.Target, history.Earlier).Moved || m.Open(fold.Target) || m.Reveal(storage) {
				t.Fatal("accepted stale source or controls")
			}
		})
	}
}

func TestAmbiguousChangesAndPublicFigures(t *testing.T) {
	for _, tc := range []struct{ name, old, current string }{
		{"split", "A single paragraph with two clauses.", "A single paragraph.\n\nWith two clauses."},
		{"move", "First paragraph.\n\nSecond paragraph.", "Second paragraph.\n\nFirst paragraph."},
		{"duplicate", "Same wording.\n\nSame wording.", "Same wording.\n\nDifferent wording."},
		{"figure", "[![Old figure][thumb]][full]\n\n[thumb]: https://example.org/old-thumb.png\n[full]: https://example.org/old.png", "[![New figure][thumb]][full]\n\n[thumb]: https://example.org/new-thumb.png\n[full]: https://example.org/new.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := publication("old", 1, "## Section\n\n"+tc.old, history.Revision{})
			q := publication("new", 4, "## Section\n\n"+tc.current, revision(p))
			model, evidence := fixtures(p, q)
			var m history.Mount
			m.Update(history.Selector(q.Row.Ref, evidence)(&model))
			row := rowWith(t, m.View(), history.Changed, "Section")
			if v := m.View(); v.Changes != 1 || !strings.HasPrefix(row.Version.Markdown(), strings.Split(tc.current, "\n\n[")[0]) || len(row.Marks) != 0 {
				t.Fatalf("not one conservatively presented change: %v", describe(v))
			}
			checkCoverage(t, m.View())
			m.Step(row.Target, history.Earlier)
			row = rowWith(t, m.View(), history.Changed, "Section")
			if !row.Historical || !strings.HasPrefix(row.Version.Markdown(), strings.Split(tc.old, "\n\n[")[0]) || row.Version.Source != p.Row.Text || len(row.Marks) != 0 {
				t.Fatalf("not whole earlier wording with its original Markdown context: %+v", row)
			}
		})
	}
}

func TestUTF8Coordinates(t *testing.T) {
	p := publication("old", 1, "## Café\n\nUse grüner tea ☕ today.", history.Revision{})
	q := publication("new", 4, "## Café\n\nUse blå tea ☕ today.", revision(p))
	model, evidence := fixtures(p, q)
	var m history.Mount
	m.Update(history.Selector(q.Row.Ref, evidence)(&model))
	row := rowWith(t, m.View(), history.Changed, "Café")
	if !slices.Equal(marked(row), []string{"blå"}) {
		t.Fatalf("word marks are not original UTF-8 bytes: %q", marked(row))
	}
	at := strings.Index(q.Row.Text, "☕")
	if _, ok := m.Source(content.ByteSpan{Start: at + 1, End: at + len("☕")}).Bytes(); ok {
		t.Fatal("accepted an offset inside a rune")
	}
	if _, ok := m.Source(content.ByteSpan{Start: at, End: at + len("☕")}).Bytes(); !ok {
		t.Fatal("rejected an exact UTF-8 range")
	}
	checkCoverage(t, m.View())
}
