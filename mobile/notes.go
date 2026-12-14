package main

import (
	"cmp"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

const phoneNotesField = "phoneDrafts"

// The server's inbox identifies revisions by project and subject. Also
// require the same conversation before offering any read-only earlier draft.
// This family is never used to bind notes to the currently drawn text.
type decisionDraftFamily struct {
	Conversation client.ConversationID
	Subject      client.SubjectID
}

type decisionDraft struct {
	Key    decisionDraftKey
	Family decisionDraftFamily
	Target noteTarget
	Text   string
	SentBy client.WriteID `json:",omitempty"` // receipt marker, not a queued answer
}

// This is the phone's only owner of local.Notes. The server handle scopes
// I/O; the file records structured refs (never joined path strings). Keep
// unrelated keys intact, e.g. Demo's unbound examples, without adopting them.
type decisionDrafts struct {
	file           local.NotesFile
	fields         map[string]json.RawMessage
	rows           *ui.Signal[[]decisionDraft]
	readProblem    bool
	receiptProblem *ui.Signal[bool]
}

func newDecisionDrafts(file local.NotesFile) *decisionDrafts {
	s := &decisionDrafts{file: file, fields: make(map[string]json.RawMessage), receiptProblem: ui.NewSignal(false)}
	var rows []decisionDraft
	data, err := file.Read()
	if err == nil && len(data) != 0 {
		err = json.Unmarshal(data, &s.fields)
		if raw, ok := s.fields[phoneNotesField]; ok && err == nil {
			err = json.Unmarshal(raw, &rows)
			if err == nil && (rows == nil || !validDecisionDrafts(rows)) {
				err = errors.New("invalid phone drafts")
			}
		}
	}
	s.readProblem = err != nil
	if s.readProblem {
		rows = nil
	}
	s.rows = ui.NewSignalFunc(rows, slices.Equal)
	return s
}

func validDecisionDrafts(rows []decisionDraft) bool {
	type slot struct {
		Key    decisionDraftKey
		Target noteTarget
	}
	seen := make(map[slot]bool, len(rows))
	for _, d := range rows {
		x := slot{d.Key, d.Target}
		_, badHash := hex.DecodeString(d.Key.Hash)
		if d.Key.Ref.Project == "" || d.Key.Ref.ID == "" || d.Key.Entry == 0 || len(d.Key.Hash) != 64 || badHash != nil ||
			(d.Target != (noteTarget{}) && (d.Target.Start < 0 || d.Target.End <= d.Target.Start)) ||
			strings.TrimSpace(d.Text) == "" || seen[x] {
			return false
		}
		seen[x] = true
	}
	return true
}

func (s *decisionDrafts) save(b *decisionBasis, target noteTarget, text string) error {
	if s.readProblem || !b.has(target) || !utf8.ValidString(text) {
		return errors.New("cannot save this note")
	}
	// Write before publishing success. A failing Save or Delete leaves the
	// last saved note and the user's editor buffer intact for a retry.
	rows := make([]decisionDraft, 0, len(s.rows.Peek())+1)
	for _, d := range s.rows.Peek() {
		if d.Key != b.key || d.Target != target {
			rows = append(rows, d)
		}
	}
	if strings.TrimSpace(text) != "" {
		rows = append(rows, decisionDraft{Key: b.key, Family: b.family, Target: target, Text: text})
	}
	return s.write(rows)
}

func (s *decisionDrafts) write(rows []decisionDraft) error {
	fields := maps.Clone(s.fields)
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	fields[phoneNotesField] = raw
	data, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if err := s.file.Write(data); err != nil {
		return err
	}
	s.fields = fields
	s.rows.Set(rows)
	return nil
}

// A marker belongs to the specific draft saved on this server and is removed
// by editing that draft. The outbox alone holds the pick, body and write state.
func (s *decisionDrafts) markSubmitted(id client.WriteID, key decisionDraftKey, notes []client.Note) {
	rows := slices.Clone(s.rows.Peek())
	changed := false
	for i := range rows {
		draft := &rows[i]
		if draft.Key == key && slices.ContainsFunc(notes, func(n client.Note) bool {
			return n.Text == draft.Text && noteTarget{n.Start, n.End} == draft.Target
		}) {
			draft.SentBy = id
			changed = true
		}
	}
	if changed && s.write(rows) != nil {
		s.receiptProblem.Set(true)
	}
}

// Observe receipts at the session, not the reader: the user may have left,
// or the client may have recovered a lost reply after reopening the phone.
func (s *decisionDrafts) observeAnswerReceipts(model *ui.Store[client.Model]) {
	ui.WatchFunc(func() []decisionDraft {
		m, drafts := model.Get(), s.rows.Get()
		var cleared []decisionDraft
		for _, p := range m.Outbox {
			if p.Kind != "answer" || p.State != client.WriteDone || !p.AnswerCleared {
				continue
			}
			var marked []decisionDraft
			for _, d := range drafts {
				if d.SentBy == p.ID && d.Key.Ref == p.Decision {
					marked = append(marked, d)
				}
			}
			if len(marked) == 0 {
				continue
			}
			if p.AnswerRecovered {
				basis := newDecisionBasis(decisionRowFrom(m.Decisions, p.Decision))
				if basis == nil {
					continue
				}
				marked = slices.DeleteFunc(marked, func(d decisionDraft) bool { return d.Key != basis.key || !basis.has(d.Target) })
				texts := make(map[noteTarget]string, len(marked))
				for _, d := range marked {
					texts[d.Target] = d.Text
				}
				if len(marked) == 0 || !m.AnswerReceiptMatches(p.ID, p.Decision, notesByPassage(basis, texts), nil) {
					continue
				}
			}
			cleared = append(cleared, marked...)
		}
		return cleared
	}, func(cleared, _ []decisionDraft) {
		if len(cleared) == 0 {
			return
		}
		rows := slices.DeleteFunc(slices.Clone(s.rows.Peek()), func(d decisionDraft) bool { return slices.Contains(cleared, d) })
		if s.write(rows) != nil {
			s.receiptProblem.Set(true)
		}
	}, slices.Equal)
}

// orderedNotes returns a detached set of saved notes for the basis supplied
// by the drawn reader, never the newest decision looked up by ref. A later
// review must check that its own basis still matches. This is not authority
// to answer, and does not include the open editor or drafts from older bases.
func (s *decisionDrafts) orderedNotes(b *decisionBasis) []client.Note {
	if b == nil {
		return nil
	}
	return notesByPassage(b, s.byTarget(b))
}

func notesByPassage(b *decisionBasis, texts map[noteTarget]string) []client.Note {
	var notes []client.Note
	for _, p := range b.passages {
		if text := texts[p.target]; text != "" {
			notes = append(notes, client.Note{Decision: b.key.Ref, Index: len(notes), Text: text,
				Scope: client.PassageNote, Start: p.target.Start, End: p.target.End})
		}
	}
	if text := texts[noteTarget{}]; text != "" {
		notes = append(notes, client.Note{Decision: b.key.Ref, Index: len(notes), Text: text, Scope: client.WholeNote})
	}
	return notes
}

func (s *decisionDrafts) byTarget(b *decisionBasis) map[noteTarget]string {
	texts := make(map[noteTarget]string)
	for _, d := range s.rows.Get() {
		if d.Key == b.key {
			texts[d.Target] = d.Text
		}
	}
	return texts
}

func (s *decisionDrafts) earlier(row client.Decision, b *decisionBasis) []decisionDraft {
	var earlier []decisionDraft
	family := decisionDraftFamily{row.Conv.ID, row.Subject}
	for _, d := range s.rows.Get() {
		sameFamily := row.Ref.Project == d.Key.Ref.Project && family.Conversation != 0 && family.Subject != "" && d.Family == family
		if (d.Key.Ref == row.Ref || sameFamily) && (b == nil || d.Key != b.key || !b.has(d.Target)) {
			earlier = append(earlier, d)
		}
	}
	slices.SortStableFunc(earlier, func(a, b decisionDraft) int {
		if n := cmp.Or(cmp.Compare(a.Key.Ref.ID, b.Key.Ref.ID), cmp.Compare(a.Key.Entry, b.Key.Entry), cmp.Compare(a.Key.Hash, b.Key.Hash)); n != 0 {
			return n
		}
		// Whole is the only target whose End is zero; put it after all blocks.
		if a.Target.End == 0 || b.Target.End == 0 {
			return cmp.Compare(b.Target.End, a.Target.End)
		}
		return cmp.Compare(a.Target.Start, b.Target.Start)
	})
	return earlier
}
