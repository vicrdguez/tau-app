package app

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/local"
)

// Capture copies a screenshot to local immutable storage. It does not
// upload: the confirmed answer's write path owns that. The reference names
// those bytes and survives closing the editor. Complete on the UI thread
// without moving focus, route, or float. Known is a project-scoped cache-only
// lookup. Ordinary Markdown never calls these hooks.
type DecisionNoteImages struct {
	HasPaste func(*App) bool // clipboard contains an image, independently of plain text
	Capture  func(*App, client.DecisionRef, func(client.SnapshotRef, error))
	Inspect  func(*App, client.ProjectID, client.SnapshotRef)
	Known    func(client.ProjectID, client.SnapshotRef) *ui.Bitmap
}

type noteDraft struct {
	Text    string               `json:"text"`
	Range   *MarkdownRange       `json:"range,omitempty"`
	Widened bool                 `json:"widened,omitempty"`
	Images  []client.SnapshotRef `json:"images,omitempty"`
}

func (n noteDraft) nonempty() bool { return strings.TrimSpace(n.Text) != "" || len(n.Images) != 0 }

func (n noteDraft) note(ref client.DecisionRef, index int) client.Note {
	row := client.Note{Decision: ref, Index: index, Text: n.Text, Scope: client.WholeNote}
	if n.Range != nil {
		row.Scope, row.Start, row.End = client.PassageNote, n.Range.Start, n.Range.End
	}
	return row
}

// A note's scope and byte range identify it. This key is also stable when the
// user edits the text or opens the field in its place.
type decisionNoteKey struct {
	range_ MarkdownRange
	scope  client.NoteScope
	index  int // recorded notes may share a range
	local  bool
}

func draftNoteKey(d noteDraft) decisionNoteKey {
	if d.Range == nil {
		return decisionNoteKey{scope: client.WholeNote, local: true}
	}
	return decisionNoteKey{range_: *d.Range, scope: client.PassageNote, local: true}
}

func equalNoteDraft(a, b noteDraft) bool {
	return draftNoteKey(a) == draftNoteKey(b) && a.Text == b.Text && a.Widened == b.Widened && slices.Equal(a.Images, b.Images)
}

type decisionNotesFile struct {
	Drafts  map[string][]noteDraft `json:"drafts"`
	Written int                    `json:"written,omitempty"`
}

type decisionDrafts struct {
	file        local.NotesFile
	attachments *AttachmentUI
	state       *ui.Signal[decisionNotesFile]
	// Undo stacks belong to this session, not the persisted drafts.
	undo map[string][][]noteDraft
	redo map[string][][]noteDraft
	err  *ui.Signal[string]
	bad  bool
}

func newDecisionDrafts(file local.NotesFile) *decisionDrafts {
	d := &decisionDrafts{file: file, undo: make(map[string][][]noteDraft), redo: make(map[string][][]noteDraft), err: ui.NewSignal("")}
	var saved decisionNotesFile
	if file.Bound() {
		b, err := file.Read()
		if err == nil && len(b) > 0 {
			err = json.Unmarshal(b, &saved)
			if err == nil && saved.Drafts == nil {
				// The demo profile seeds a bare decision-keyed map.
				err = json.Unmarshal(b, &saved.Drafts)
			}
		}
		if err != nil {
			d.bad = true
			d.err.Set("Notes on this device couldn’t be read. New notes are kept in this session only.")
		}
	}
	d.state = ui.NewSignalFunc(saved, nil)
	return d
}

func decisionNotesKey(ref client.DecisionRef) string {
	return string(ref.Project) + "/" + string(ref.ID)
}

func (d *decisionDrafts) notes(ref client.DecisionRef) []noteDraft {
	return d.state.Get().Drafts[decisionNotesKey(ref)]
}

func (d *decisionDrafts) replace(ref client.DecisionRef, n []noteDraft, wrote bool) {
	k := decisionNotesKey(ref)
	before := d.state.Peek().Drafts[k]
	if slices.EqualFunc(before, n, equalNoteDraft) {
		return
	}
	d.undo[k] = append(d.undo[k], before)
	delete(d.redo, k)
	d.save(k, n, wrote)
}

func (d *decisionDrafts) save(key string, notes []noteDraft, wrote bool) {
	s := d.state.Peek()
	all := make(map[string][]noteDraft, len(s.Drafts)+1)
	for k, v := range s.Drafts {
		all[k] = v
	}
	if len(notes) > 0 {
		all[key] = notes
	} else {
		delete(all, key)
	}
	s.Drafts = all
	if wrote {
		s.Written++
	}
	d.state.Set(s)
	if !d.bad && d.file.Bound() {
		raw, err := json.Marshal(s)
		if err == nil {
			err = d.file.Write(raw)
		}
		if err != nil {
			d.err.Set("Notes couldn’t be saved to this device. They’re still here in this session.")
		} else {
			d.err.Set("")
		}
	}
}

func (d *decisionDrafts) step(ref client.DecisionRef, back bool) bool {
	from, to := d.undo, d.redo
	if !back {
		from, to = to, from
	}
	k := decisionNotesKey(ref)
	stack := from[k]
	if len(stack) == 0 {
		return false
	}
	to[k] = append(to[k], d.state.Peek().Drafts[k])
	from[k] = stack[:len(stack)-1]
	d.save(k, stack[len(stack)-1], false)
	return true
}

// freezeReview binds cleanup to the drafts supplied at review open, not to
// the mounted reader or to the notes present when a reply finally arrives.
func (d *decisionDrafts) freezeReview(ref client.DecisionRef) ([]client.Note, [][]client.SnapshotRef, func(client.Review)) {
	frozen := orderedDecisionNotes(d.notes(ref))
	notes, images := decisionReadbackNotes(ref, frozen)
	return notes, images, func(review client.Review) {
		d.clearSent(ref, sentDecisionDrafts(review, frozen))
	}
}

func decisionReadbackNotes(ref client.DecisionRef, drafts []noteDraft) ([]client.Note, [][]client.SnapshotRef) {
	var notes []client.Note
	var attachments [][]client.SnapshotRef
	for i, draft := range drafts {
		notes = append(notes, draft.note(ref, i))
		attachments = append(attachments, slices.Clone(draft.Images))
	}
	return notes, attachments
}

// A tracked recovery must match the review as sent, including its pick.
// An untracked recovery instead checks the current persisted draft below.
func reviewMatchesRecoveredReceipt(m *client.Model, p client.Pending, rv client.Review) bool {
	if p.AnswerPick != rv.Pick() {
		return false
	}
	notes, refs := reviewDrafts(rv)
	return m.AnswerReceiptMatches(p.ID, p.Decision, notes, refs)
}

func (d *decisionDrafts) clearRecovered(m client.Model, ref client.DecisionRef, id client.WriteID) {
	drafts := orderedDecisionNotes(d.notes(ref))
	notes, images := decisionReadbackNotes(ref, drafts)
	if len(drafts) > 0 && m.AnswerReceiptMatches(id, ref, notes, images) {
		d.clearSent(ref, drafts)
	}
}

func sentDecisionDrafts(r client.Review, frozen []noteDraft) []noteDraft {
	var sent []noteDraft
	for i, n := range r.Notes() {
		for _, d := range frozen {
			if d.note(n.Decision, n.Index) == n && slices.Equal(d.Images, r.NoteAttachments(i)) {
				sent = append(sent, d)
				break
			}
		}
	}
	return sent
}

func (d *decisionDrafts) clearSent(ref client.DecisionRef, sent []noteDraft) {
	if len(sent) == 0 {
		return
	}
	k := decisionNotesKey(ref)
	before := d.state.Peek().Drafts[k]
	after := slices.DeleteFunc(slices.Clone(before), func(n noteDraft) bool {
		return slices.ContainsFunc(sent, func(s noteDraft) bool { return equalNoteDraft(n, s) })
	})
	if len(after) != len(before) {
		delete(d.undo, k)
		delete(d.redo, k)
		d.save(k, after, false)
		if d.attachments != nil && !d.bad && d.err.Peek() == "" {
			d.attachments.releaseNoteCaptures(ref, after)
		}
	}
}

func orderedDecisionNotes(notes []noteDraft) []noteDraft {
	notes = slices.Clone(notes)
	slices.SortStableFunc(notes, func(a, b noteDraft) int {
		if a.Range == nil {
			if b.Range == nil {
				return 0
			}
			return 1
		}
		if b.Range == nil {
			return -1
		}
		if v := cmp.Compare(a.Range.Start, b.Range.Start); v != 0 {
			return v
		}
		return cmp.Compare(a.Range.End, b.Range.End)
	})
	return notes
}

func (p *decisionPage) localNotes() []noteDraft { return orderedDecisionNotes(p.drafts.notes(p.ref)) }

type decisionCard struct {
	key             decisionNoteKey
	text            string
	images          []client.SnapshotRef
	editor          *decisionNoteEditor
	attachmentKnown bool
}

func (p *decisionPage) cards() []decisionCard {
	var out []decisionCard
	if p.facts().row.Status == "answered" {
		for _, n := range p.recorded() {
			c := decisionCard{key: decisionNoteKey{scope: n.Scope, range_: MarkdownRange{n.Start, n.End}, index: n.Index}, text: n.Text}
			c.images, c.attachmentKnown = p.facts().row.NoteSnapshots(n.Index)
			out = append(out, c)
		}
		if e := p.editing.Get(); e != nil {
			out = append(out, decisionCard{key: draftNoteKey(e.note), editor: e, attachmentKnown: true})
		}
		return out
	}
	e := p.editing.Get()
	inserted := false
	for _, draft := range p.localNotes() {
		c := decisionCard{key: draftNoteKey(draft), text: draft.Text, images: draft.Images}
		if e != nil && c.key == draftNoteKey(e.note) {
			c.editor, inserted = e, true
		}
		out = append(out, c)
	}
	if e != nil && !inserted {
		out = append(out, decisionCard{key: draftNoteKey(e.note), editor: e})
	}
	return out
}

func (p *decisionPage) unsentNoteCount() int {
	keys := make(map[decisionNoteKey]struct{})
	for _, n := range p.drafts.notes(p.ref) {
		if n.nonempty() {
			keys[draftNoteKey(n)] = struct{}{}
		}
	}
	if e := p.editing.Get(); e != nil {
		n := e.draft()
		k := draftNoteKey(n)
		if n.nonempty() {
			keys[k] = struct{}{}
		} else {
			delete(keys, k)
		}
	}
	return len(keys)
}

func (p *decisionPage) notesHead() {
	a := p.a
	ui.Column().Style(style.Gap(10), style.MarginTop(func() float32 {
		if p.wide() {
			return 3
		}
		return 20
	})).Children(func() {
		decisionLabel(a, "ui.small", "fg.alt", func() string {
			d := p.facts().row
			if d.Status == "answered" {
				n := len(p.recorded())
				if n == 0 {
					return "Notes · none · answered" + strings.Replace(decisionBy(d), " · by", " by", 1)
				}
				return fmt.Sprintf("Notes · %d · sent%s", n, strings.Replace(decisionBy(d), " · by", " by", 1))
			}
			if n := p.unsentNoteCount(); n > 0 {
				return fmt.Sprintf("✎  Your notes · %d · not sent", n)
			}
			return "✎  Your notes · none"
		})
		ui.Show(func() bool { return p.drafts.err.Get() != "" }, func() {
			decisionLabel(a, "ui.small", "fg.muted", p.drafts.err.Get)
		})
		p.noteCards(func(c decisionCard) bool { return c.key.scope != client.PassageNote })
		p.earlierNotes()
		ui.Show(func() bool { return p.facts().row.Status == "answered" && len(p.localNotes()) > 0 }, func() {
			ui.Column().Style(style.Gap(6)).Children(func() {
				decisionLabel(a, "ui.small", "fg.muted", "Drafts kept on this device · not sent")
				ui.Dynamic(func() {
					for _, n := range p.localNotes() {
						decisionLabel(a, "ui", "fg.default", decisionProse(n.Text))
						p.noteImages(n.Images)
					}
				})
			})
		})
	})
}

func (p *decisionPage) noteCards(include func(decisionCard) bool) {
	items := func() []decisionNoteKey {
		var found []decisionNoteKey
		for _, c := range p.cards() {
			if include(c) {
				found = append(found, c.key)
			}
		}
		return found
	}
	ui.For(items, func(k decisionNoteKey) decisionNoteKey { return k }, func(k decisionNoteKey) {
		p.noteCard(k)
	})
}

func (p *decisionPage) card(k decisionNoteKey) func() decisionCard {
	return ui.NewMemoFunc(func() decisionCard {
		for _, c := range p.cards() {
			if c.key == k {
				return c
			}
		}
		return decisionCard{key: k}
	}, func(a, b decisionCard) bool {
		return a.key == b.key && a.text == b.text && a.editor == b.editor && a.attachmentKnown == b.attachmentKnown && slices.Equal(a.images, b.images)
	}).Get
}

func (p *decisionPage) noteCard(key decisionNoteKey) {
	read := p.card(key)
	ui.DynamicOn(func() *decisionNoteEditor { return read().editor }, func(e *decisionNoteEditor) {
		if e != nil {
			p.mountNoteSlot(e)
			return
		}
		card := ui.Column().Style(style.Gap(3), style.MinWidth(0))
		switch key.scope {
		case client.PassageNote:
			p.registerHint(DecisionHintStop{Kind: DecisionPassageNoteHint, Passage: key.range_, Element: card},
				func() { p.landPassage(key.range_.Start) })
		case client.WholeNote:
			p.registerHint(DecisionHintStop{Kind: DecisionWholeNoteHint, Element: card}, func() {
				r := p.reader.Peek()
				r.choice, r.link, r.whole = "", Target{}, true
				p.setCursor(r)
				card.ScrollIntoView(ui.ScrollIntoViewOptions{})
			})
			card.Style(style.BorderWidth(0, 0, 0, 2), style.BorderColor(func() style.Color {
				return p.cursorColor(p.reader.Get().whole)
			}))
		}
		card.Children(func() {
			decisionLabel(p.a, "ui.small", "fg.muted", func() string {
				switch key.scope {
				case client.WholeNote:
					return "on the whole"
				case client.UnmappedNote:
					return "passage unavailable"
				}
				var current string
				v := p.historyView()
				if span, ok := findHistoryRow(v, v.Preview).Current.Bytes(); ok && key.range_.touches(MarkdownRange(span)) {
					current = fmt.Sprintf(" · on current review %d", v.Review)
				}
				if key.local {
					return "✎  not sent" + current
				}
				return "sent" + strings.Replace(decisionBy(p.facts().row), " · by", " by", 1) + current
			})
			decisionLabel(p.a, "ui", "fg.default", func() string { return decisionProse(read().text) })
			ui.Dynamic(func() {
				note := read()
				if !note.key.local && p.opts.Attachments != nil {
					p.recordedImages(p.ref.Project, note.images)
				} else {
					p.noteImages(note.images)
				}
				if !note.key.local && !note.attachmentKnown && p.facts().row.AnnotationImages {
					decisionLabel(p.a, "ui.small", "fg.muted", "Screenshot references unavailable")
				}
			})
		})
	})
}

func decisionProse(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = content.Escape(lines[i])
	}
	return strings.Join(lines, "\n")
}

func (p *decisionPage) noteImages(refs []client.SnapshotRef) {
	for i, ref := range refs {
		label := fmt.Sprintf("Screenshot %d", i+1)
		if ref.Name != "" {
			label += " · " + content.Plain(ref.Name)
		}
		ui.Column().Style(style.Gap(3)).Children(func() {
			if known := p.opts.NoteImages.Known; known != nil {
				if bitmap := known(p.ref.Project, ref); bitmap != nil {
					ui.Image(bitmap).Label(label).Style(style.Height(110), style.MaxWidth(style.Percent(100)))
				}
			}
			el := decisionLabel(p.a, "ui.small", "fg.alt", label)
			if u := p.opts.Attachments; u != nil {
				el.Role(ui.RoleButton).Focusable().OnClick(func() { u.open(p.ref.Project, ref, false) })
			} else if p.opts.NoteImages.Inspect != nil {
				el.Role(ui.RoleButton).Focusable().OnClick(func() { p.opts.NoteImages.Inspect(p.a, p.ref.Project, ref) })
			}
		})
	}
}

func (p *decisionPage) earlierNotes() {
	for _, ref := range decisionEarlierRefs(p.ref) {
		prior := selectDecisionFacts(p.a, ref)
		notes := p.a.Model.SelectFunc(func(m *client.Model) []client.Note { return decisionNotesFor(m.Notes, ref) }, slices.Equal).Get
		open := func() bool { return p.earlier.Get()[ref] }
		ui.Column().Style(style.Gap(6)).Children(func() {
			decisionLabel(p.a, "ui.small", "fg.alt", func() string {
				chevron := "›"
				if open() {
					chevron = "⌄"
				}
				s := chevron + " Earlier: " + decisionRequestNumber(ref.ID)
				if d := prior().row; d.Choice != "" {
					s += " " + content.Plain(string(d.Choice)) + fmt.Sprintf(" · %d notes", len(notes()))
				}
				return s
			}).Role(ui.RoleButton).OnClick(func() {
				p.setEarlier(ref, !open())
				if p.opts.ReadEarlier != nil && !prior().known {
					p.opts.ReadEarlier(ref)
				}
			})
			ui.Show(open, func() {
				link := decisionLabel(p.a, "ui.small", "kind.literal", "Open "+decisionRequestNumber(ref.ID)).Role(ui.RoleLink).OnClick(func() {
					p.a.Navigate(Route{Kind: RouteDecision, Decision: ref})
				})
				p.registerLink(link, Target{Decision: ref})
				ui.Dynamic(func() {
					d := prior().row
					for _, n := range notes() {
						if r := (MarkdownRange{n.Start, n.End}); n.Scope == client.PassageNote && r.valid(d.Text) {
							decisionLabel(p.a, "prose.small", "fg.muted", content.Escape(d.Text[r.Start:r.End]))
						}
						decisionLabel(p.a, "ui", "fg.default", decisionProse(n.Text))
						refs, ok := d.NoteSnapshots(n.Index)
						if p.opts.Attachments != nil {
							p.recordedImages(ref.Project, refs)
						} else {
							p.noteImages(refs)
						}
						if !ok && d.AnnotationImages {
							decisionLabel(p.a, "ui.small", "fg.muted", "Screenshot references unavailable")
						}
					}
				})
			})
		})
	}
}

func (p *decisionPage) setEarlier(ref client.DecisionRef, value bool) {
	all := make(map[client.DecisionRef]bool)
	for k, v := range p.earlier.Peek() {
		all[k] = v
	}
	all[ref] = value
	p.earlier.Set(all)
}

func (p *decisionPage) foldEarlier(r Run) {
	refs := decisionEarlierRefs(p.ref)
	if len(refs) == 0 {
		return
	}
	open := !p.earlier.Peek()[refs[0]]
	switch decisionKey(r) {
	case "zo", "zR":
		open = true
	case "zc", "zM":
		open = false
	}
	all := make(map[client.DecisionRef]bool, len(refs))
	for _, ref := range refs {
		all[ref] = open
		if open && p.opts.ReadEarlier != nil {
			p.opts.ReadEarlier(ref)
		}
	}
	p.earlier.Set(all)
}

func (p *decisionPage) stepDraft(back bool) {
	if p.drafts.step(p.ref, back) {
		return
	}
	if back {
		p.a.Say("Already at oldest change")
	} else {
		p.a.Say("Already at newest change")
	}
}
