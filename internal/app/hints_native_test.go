package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

func TestWorkspaceHintsOwnFocusedEditors(t *testing.T) {
	cases := []struct {
		name, field string
		ctx         keys.Context
	}{
		{"Composer", "Composer", keys.Composer},
		{"Project option", "base", keys.Field},
	}
	for i := range len(cases) * len(hintSizes) {
		tc, size := cases[i/len(hintSizes)], hintSizes[i%len(hintSizes)]
		t.Run(fmt.Sprintf("%s/%g", tc.name, size.width), func(t *testing.T) {
			tt, app, server := hintWorkspace(t, size.width, 800, size.theme, design.Fixture)
			a := *app
			tt.Key(0, ui.KeyEscape)
			if size.width < 1000 {
				tt.Key(ui.Ctrl, ui.KeyH)
			}
			typeEditor := func(text string, repeat bool) {
				for _, r := range text {
					editorTypeKey(tt, 0, ui.KeyA+ui.Key(r-'a'), string(r), repeat)
				}
			}
			if tc.ctx == keys.Composer {
				workspaceClick(t, tt, "Conversations")
				workspaceClick(t, tt, "Export the event log")
				tt.Advance(150 * time.Millisecond)
				workspacePress(tt, ui.KeyO)
				tt.Type("native draft")
			} else {
				workspaceClick(t, tt, "Projects")
				workspacePress(tt, ui.KeyEnter)
				tt.Advance(150 * time.Millisecond)
				// Land on the named option without opening an editor via a test hook.
				gs(tt)
				typeHint(tt, hintAt(t, tt, a, tc.field))
				workspacePress(tt, ui.KeyI)
			}
			workspacePress(tt, ui.KeyEscape)
			field, ok := tt.AccessByRole(ui.RoleTextField, tc.field)
			if !ok || !field.Focused || a.active().scope.Peek() != (keyScope{tc.ctx, keys.Normal}) {
				t.Fatalf("not in native focused %s Normal: %+v, %v", tc.name, field, a.active().scope.Peek())
			}
			caretBefore := tt.TextInputState().Client.Selection()
			from, jumps := a.here(), len(a.jumps.List().Entries)
			docs := []local.Document{local.ComposerDrafts, local.ProjectOptions, local.Outbox, local.Notes}
			read := func(doc local.Document) []byte {
				t.Helper()
				b, err := server.Read(doc)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			before := make([][]byte, len(docs))
			for i, doc := range docs {
				before[i] = read(doc)
			}
			unchanged := func(hint bool) {
				t.Helper()
				now, _ := tt.AccessByRole(ui.RoleTextField, tc.field)
				if !now.Focused || now.Value != field.Value || tt.TextInputState().Client.Selection() != caretBefore ||
					a.Route() != from.Route || a.Focus() != StageRegion || a.top.Peek() != nil || tt.HasExactText("INSERT") || tt.HasExactText("HINT") != hint {
					t.Fatalf("hint lost native editor, caret or modal authority: field=%+v scope=%v route=%v float=%v", now, a.active().scope.Peek(), a.Route(), a.top.Peek() != nil)
				}
				for i, doc := range docs {
					if !bytes.Equal(read(doc), before[i]) {
						t.Fatalf("hint wrote %s", doc)
					}
				}
			}
			typeEditor("gs", false)
			chips := paintedHints(tt, a)
			var label, other string
			if tc.ctx == keys.Composer {
				viewport, _ := tt.Find("Conversation transcript")
				for _, chip := range chips {
					if chip.box.Intersect(viewport) == chip.box {
						label = chip.label
						break
					}
				}
			} else {
				label = hintAt(t, tt, a, "Open decisions")
			}
			if len(label) < 2 || label[0] != 'a' {
				t.Fatalf("need a multi-key painted label starting with Vim's a, got %q (%d chips) on %v", label, len(chips), from.Route)
			}
			t.Logf("%d real painted stops, typing %q", len(chips), label)
			captureHints(t, tt, fmt.Sprintf("%s-%g-%s", tc.ctx, size.width, size.theme))
			// Test the real key path first, before any synthetic text input.
			typeEditor(label, false)
			after := a.here()
			if a.active().scope.Peek() != (keyScope{tc.ctx, keys.Normal}) || after.Target == from.Target || len(a.jumps.List().Entries) != jumps+1 || a.jumps.List().Entries[jumps] != from {
				t.Fatalf("physical gs %s did not land once in focused %s Normal: scope=%v stop=%+v jumps=%d", label, tc.name, a.active().scope.Peek(), after.Target, len(a.jumps.List().Entries)-jumps)
			}
			if tc.ctx == keys.Composer && (!after.Target.Stop.selectable() || after.Target.Conv != from.Route.Conversation) ||
				tc.ctx == keys.Field && (after.Target.Project != "render-core" || after.Target.Place != RouteHome) {
				t.Fatalf("wrong typed landing: %+v", after.Target)
			}
			unchanged(false)

			typeEditor("gs", false)
			for _, chip := range paintedHints(tt, a) {
				if chip.label[0] != label[0] {
					other = chip.label
					break
				}
			}
			if other == "" {
				t.Fatal("need a second prefix to test filtering")
			}
			typeEditor(label, true)
			unchanged(true)
			if !paintedLabel(tt, a, other) {
				t.Fatal("repeat changed the prefix")
			}
			typeEditor(label[:1]+"i", false)
			workspacePress(tt, ui.KeyEnter)
			tt.Key(ui.Cmd, ui.KeyEnter)
			tt.Type("unexpected text")
			unchanged(true)
			if paintedLabel(tt, a, other) || !paintedLabel(tt, a, label) {
				t.Fatal("invalid input did not retain the partial prefix")
			}
			workspacePress(tt, ui.KeyBackspace)
			if !paintedLabel(tt, a, other) {
				t.Fatal("Backspace did not restore the painted labels")
			}
			typeEditor(other[:1], false)
			workspacePress(tt, ui.KeyEscape)
			unchanged(false)
			if a.active().scope.Peek() != (keyScope{tc.ctx, keys.Normal}) || a.here() != after || len(a.jumps.List().Entries) != jumps+1 {
				t.Fatal("cancel did not restore the native region without moving")
			}
			tt.Key(ui.Ctrl, ui.KeyO)
			unchanged(false)
			if a.here() != from {
				t.Fatal("jump back did not restore the editor's departure cursor")
			}
			tt.Key(ui.Ctrl, ui.KeyI)
			unchanged(false)
			if a.here() != after {
				t.Fatal("jump forward did not restore the hint cursor")
			}
			typeEditor("h", false)
			caret, _ := tt.AccessByRole(ui.RoleTextField, tc.field)
			if !caret.Focused || tt.TextInputState().Client.Selection() == caretBefore || caret.Value != field.Value {
				t.Fatalf("native Normal h did not move the caret after cancel: before=%+v after=%+v", field, caret)
			}
			typeEditor("i", false)
			if !tt.HasExactText("INSERT") {
				t.Fatal("native i no longer enters Insert after cancel")
			}
			tt.Compose("仮", 1)
			tt.Type("語")
			insert, _ := tt.AccessByRole(ui.RoleTextField, tc.field)
			if !insert.Focused || insert.Value == field.Value {
				t.Fatal("native Insert did not accept IME text after cancel")
			}
			if tc.ctx == keys.Field {
				// Only a separate Enter commits, and it belongs to the still
				// focused option, not the Work row now under the pane cursor.
				workspacePress(tt, ui.KeyEnter)
				draft := read(local.ProjectOptions)
				if !bytes.Contains(draft, []byte(`"base"`)) || !bytes.Contains(draft, []byte("語")) ||
					a.here() != after || !bytes.Equal(read(local.Outbox), before[2]) {
					t.Fatalf("separate field commit did not keep a local draft on base: %s", draft)
				}
			}
		})
	}
}

func TestWorkspaceHintsMoveDecisionReaderWhileEditingNote(t *testing.T) {
	cases := []struct {
		name string
		open ui.Key
	}{
		{"whole", ui.KeyW},
		{"passage", ui.KeyN},
	}
	for i := range len(cases) * len(hintSizes) {
		tc, size := cases[i/len(hintSizes)], hintSizes[i%len(hintSizes)]
		t.Run(fmt.Sprintf("%s/%g", tc.name, size.width), func(t *testing.T) {
			tt, app, server := hintWorkspace(t, size.width, 800, size.theme, design.Fixture)
			a := *app
			if size.width < 1000 {
				workspacePress(tt, ui.KeyEscape)
				tt.Key(ui.Ctrl, ui.KeyH)
			}
			workspaceClick(t, tt, "Home")
			workspacePress(tt, ui.KeyEnter)
			tt.Advance(120 * time.Millisecond)
			workspacePress(tt, ui.KeyG, ui.KeyG)
			from := a.here()
			basis := selectDecisionFacts(a, from.Route.Decision)().row.Text
			const heading = "Why"
			at := strings.Index(basis, "## "+heading)
			if from.Route.Kind != RouteDecision || at <= 0 || from.Target.Basis.BlockStart == at {
				t.Fatalf("need a different painted Decision passage from gg: %+v", from)
			}
			read := func(doc local.Document) []byte {
				t.Helper()
				b, err := server.Read(doc)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			outbox, notes := read(local.Outbox), read(local.Notes)
			var seed map[string][]noteDraft
			if err := json.Unmarshal(notes, &seed); err != nil {
				t.Fatal(err)
			}
			key := decisionNotesKey(from.Route.Decision)
			workspacePress(tt, ui.KeySpace, ui.KeyM, tc.open)
			if active, noIME := tt.TextInputActive(); !active || noIME {
				t.Fatal("the note was not opened in native Insert")
			}
			tt.Type("unsent note")
			workspacePress(tt, ui.KeyEscape)
			field, ok := tt.AccessByRole(ui.RoleTextField, "Note")
			if !ok || !field.Focused || !strings.Contains(field.Value, "unsent note") {
				t.Fatalf("missing focused, nonempty Note: %+v", field)
			}
			// Capture the displayed count with the buffer already nonempty:
			// the reader can count a new live passage before it is persisted.
			texts := tt.Texts()
			i := slices.IndexFunc(texts, func(s string) bool { return strings.Contains(s, "Your notes ·") })
			if i < 0 {
				t.Fatal("no visible note count")
			}
			count := texts[i]
			input := tt.TextInputState()
			caret := input.Client.Selection()
			list := a.jumps.List()
			jumps, next := list.Entries, list.Next
			assertLocal := func() {
				t.Helper()
				if a.Route() != from.Route || a.Focus() != StageRegion || a.top.Peek() != nil || !bytes.Equal(read(local.Outbox), outbox) {
					t.Fatal("hint changed the route, opened a float, or wrote to the outbox")
				}
			}
			assertEditing := func(hint bool) {
				t.Helper()
				assertLocal()
				workspaceText(t, tt, count)
				now, _ := tt.AccessByRole(ui.RoleTextField, "Note")
				native := tt.TextInputState()
				scope := keyScope{keys.Note, keys.Normal}
				if hint {
					scope = hintScope
				}
				if !now.Focused || now.Value != field.Value || !native.Active || !native.NoInputMethod ||
					native.Client != input.Client || native.Client.Selection() != caret || a.active().scope.Peek() != scope || tt.HasExactText("HINT") != hint {
					t.Fatalf("Note lost focus, its buffer, caret, or mode: field=%+v scope=%+v", now, a.active().scope.Peek())
				}
				if !bytes.Equal(read(local.Notes), notes) {
					t.Fatal("a hint saved or changed local notes before an explicit edit commit")
				}
			}
			physical := func(seq string) {
				for _, k := range seq {
					editorTypeKey(tt, 0, ui.KeyA+ui.Key(k-'a'), string(k), false)
				}
			}
			assertEditing(false)
			physical("gs")
			assertEditing(true)
			label := hintAt(t, tt, a, heading)
			chips := paintedHints(tt, a)
			// A one-key label lands immediately; only longer labels have a prefix to cancel.
			prefix := ""
			if len(label) > 1 {
				prefix = label[:1]
				physical(prefix)
				assertEditing(true)
				filtered := paintedHints(tt, a)
				if len(filtered) == 0 || len(filtered) >= len(chips) || slices.ContainsFunc(filtered, func(chip hintChip) bool {
					return !strings.HasPrefix(chip.label, prefix)
				}) {
					t.Fatalf("physical prefix %q did not filter the painted hints", prefix)
				}
			}
			workspacePress(tt, ui.KeyEscape)
			assertEditing(false)
			if a.here() != from || a.jumps.List().Next != next || !slices.Equal(a.jumps.List().Entries, jumps) {
				t.Fatal("cancel moved the cursor or changed jump history")
			}
			t.Logf("physical gs painted %d stops; Escape after prefix %q canceled without moving (%q labels %q)", len(chips), prefix, label, heading)

			before := tt.Image()
			physical("gs")
			label = hintAt(t, tt, a, heading)
			captureHints(t, tt, fmt.Sprintf("note-%s-%g-%s", tc.name, size.width, size.theme))
			physical(label)
			assertEditing(false)
			want := from.Target
			want.Basis.BlockStart = at
			if a.Target(StageRegion) != want || a.jumps.List().Next != len(jumps)+1 || !slices.Equal(a.jumps.List().Entries, append(jumps, from)) {
				t.Fatalf("physical gs %s on %q: basis=%+v, want %+v; jumps added=%d, want 1", label, heading, a.Target(StageRegion).Basis, want.Basis, len(a.jumps.List().Entries)-len(jumps))
			}
			row, _ := tt.Find(heading)
			after := tt.Image()
			ink := a.Color("fg.muted")
			rail := 0
			for y := int(row.Y); y < int(row.Y+row.H); y++ {
				for x := int(row.X) - 2; x <= int(row.X)+2; x++ {
					p := after.RGBAAt(x, y)
					if p != before.RGBAAt(x, y) && p.R == ink.R && p.G == ink.G && p.B == ink.B {
						rail++
					}
				}
			}
			if rail < 8 {
				t.Fatalf("reader cursor did not visibly move to %q (%+v)", heading, row)
			}

			landed := a.here()
			tt.Key(ui.Ctrl, ui.KeyO)
			assertEditing(false)
			if a.here() != from {
				t.Fatal("jump back did not restore the note's departure cursor")
			}
			tt.Key(ui.Ctrl, ui.KeyI)
			assertEditing(false)
			wantJumps := append(jumps, from, landed) // the first C-o records the live end for C-i
			if a.here() != landed || !slices.Equal(a.jumps.List().Entries, wantJumps) {
				t.Fatal("jump forward did not restore the hint cursor")
			}

			// Resume in the same editor, accepting IME again. Only a separate
			// escape from Note Normal keeps the text locally on its original note.
			physical("a")
			if active, noIME := tt.TextInputActive(); !active || noIME || tt.TextInputState().Client != input.Client {
				t.Fatal("could not resume Insert/IME in the same native note")
			}
			tt.Compose("仮", 1)
			tt.Type("語")
			wantText := field.Value + "語"
			if edit, _ := tt.AccessByRole(ui.RoleTextField, "Note"); !edit.Focused || edit.Value != wantText {
				t.Fatalf("resumed note = %q, want %q", edit.Value, wantText)
			}
			workspacePress(tt, ui.KeyEscape, ui.KeyEscape)
			assertLocal()
			if a.Target(StageRegion) != want || !slices.Equal(a.jumps.List().Entries, wantJumps) {
				t.Fatal("keeping the note moved the reader back or changed the jump list")
			}
			var saved decisionNotesFile
			if err := json.Unmarshal(read(local.Notes), &saved); err != nil {
				t.Fatal(err)
			}
			wantNotes := slices.Clone(seed[key])
			if tc.name == "whole" {
				i := slices.IndexFunc(wantNotes, func(n noteDraft) bool { return n.Range == nil })
				wantNotes[i].Text = wantText
			} else {
				// The note started on the first heading (gg), not the later hint.
				span := MarkdownRange{0, strings.IndexByte(basis, '\n')}
				wantNotes = append([]noteDraft{{Text: wantText, Range: &span, Widened: true}}, wantNotes...)
			}
			if !slices.EqualFunc(saved.Drafts[key], wantNotes, equalNoteDraft) {
				t.Fatalf("note rebound or changed the count after editing resumed: got %s", read(local.Notes))
			}
		})
	}
}

func TestWorkspaceHintsStartHasNoSelectableStops(t *testing.T) {
	tt, app, _ := hintWorkspace(t, 1280, 800, Ember, design.Fixture)
	a := *app
	workspacePress(tt, ui.KeyEscape)
	editorTypeKey(tt, 0, ui.KeyG, "g", false)
	editorTypeKey(tt, 0, ui.KeyS, "s", false)
	if a.Route().Kind != RouteStart || tt.HasExactText("HINT") || a.echo.Peek() != "nothing to label here" {
		t.Fatal("Start must report no selectable stops, not invent a target")
	}
}

func TestPlacesHintsFollowPaintedEventColumn(t *testing.T) {
	for _, kind := range []RouteKind{RouteHome, RouteTimeline} {
		t.Run(placeName(kind), func(t *testing.T) {
			now := time.Date(2026, time.May, 1, 11, 0, 0, 0, time.UTC)
			m := placeModel()
			m.Conversations = nil
			for i := 1; i <= 13; i++ {
				id := client.EntryID(i)
				c := &m.Projects[0].Timeline
				c.Entries = append(c.Entries, client.Entry{ID: id, Kind: client.Record, RecordKind: "w1.event", At: client.Stamp{Millis: now.Add(-time.Hour).UnixMilli(), Present: true}})
				c.Blocks = append(c.Blocks, client.Block{Entry: id, Kind: client.TextBlock, Text: fmt.Sprintf("Recorded event %02d", id)})
			}
			p := newTestListPlaces(placeServer(t), PlaceOptions{Now: func() time.Time { return now }})
			tt, a := mountPlaces(t, ui.NewStore(m), p, kind, 720, false)
			t.Cleanup(tt.Close)
			const event = "Recorded event 12"
			const overflow = "1 older in the timeline"
			aligned := func(text string) hintChip {
				t.Helper()
				label, ok := tt.AccessByRole(ui.RoleText, text)
				if !ok || label.Offscreen {
					t.Fatalf("no visible text for %q", text)
				}
				row := label.Bounds
				for _, c := range paintedHints(tt, a) {
					if c.box.X >= row.X-.5 && c.box.X <= row.X+.5 && c.box.Center().Y >= row.Y && c.box.Center().Y <= row.Y+row.H {
						return c
					}
				}
				t.Fatalf("no painted hint at the text origin of %q (%+v)", text, row)
				return hintChip{}
			}
			before := a.here()
			gs(tt)
			old := aligned(event)
			var oldOverflow hintChip
			if kind == RouteHome {
				oldOverflow = aligned(overflow)
			}
			// A day change widens the shared timestamp column without rebinding
			// either the event or the overflow target. Resize from narrow to wide
			// too, exercising native list and Peek layout at both sizes.
			now = now.AddDate(0, 0, 1)
			tt.Resize(1280, 800)
			tt.Advance(time.Minute)
			row := convBounds(t, tt, event)
			if row.X <= old.box.X || paintedLabel(tt, a, old.label) {
				t.Fatalf("the old hint survived the text-column shift: label=%+v text=%+v", old.box, row)
			}
			typeHint(tt, old.label)
			if kind == RouteHome {
				if paintedLabel(tt, a, oldOverflow.label) {
					t.Fatal("stale Activity overflow label still painted")
				}
				typeHint(tt, oldOverflow.label)
			}
			if a.here() != before || len(a.jumps.List().Entries) != 0 || !tt.HasExactText("HINT") {
				t.Fatal("stale Places label moved, jumped or opened a route")
			}
			workspacePress(tt, ui.KeyEscape)
			gs(tt)
			fresh := aligned(event)
			if kind == RouteHome {
				fresh = aligned(overflow)
			}
			typeHint(tt, fresh.label)
			want := Target{Project: "orchard", Entry: 12}
			if kind == RouteHome {
				want = Target{Place: RouteTimeline}
			}
			if a.Target(StageRegion) != want || a.Route() != before.Route || a.top.Peek() != nil || len(a.jumps.List().Entries) != 1 {
				t.Fatalf("fresh Places hint did not move once to %+v: %+v", want, a.here())
			}
		})
	}
}
