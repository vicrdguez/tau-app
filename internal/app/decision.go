package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
	"tau/internal/local"
	"tau/internal/passagehistory"
)

// DecisionOptions is session-local. The readback owner mounts and confirms;
// this page supplies only the basis and drafts the reader was looking at.
// ReadEarlier requests a cached read without replacing Client.Watch's slot.
// Details can be shared with other reader pages by the paired shell.
type DecisionOptions struct {
	Client       *client.Client
	Model        *ui.Store[client.Model] // read-only; needed for restored receipts off this page
	Notes        local.NotesFile
	Device       string
	Now          func() time.Time // optional deterministic wall clock, e.g. Demo
	Details      *ui.Signal[bool]
	SaveDetails  func(bool)
	ReadEarlier  func(client.DecisionRef)
	Evidence     passagehistory.Evidence // optional in-process evidence; no publication inference on the ordinary path
	ReadbackWhy  func(*App, Run, client.Decision) string
	Recovery     *Recovery
	openReadback func(*App, Run, ReadbackOptions) // command handoff seam
	ConfirmLink  func(*App, string)
	NoteImages   DecisionNoteImages
	Attachments  *AttachmentUI
	RegisterHint func(*App, DecisionHintStop)
}

// DecisionHintStop is registered in the live element's mount scope. Target
// is the stage cursor's route/choice; Kind and Passage disambiguate basis and
// note stops in original UTF-8 bytes. Link is a destination, not a command.
// A hint controller exits hint mode before calling Land. Land never follows
// a link, edits a draft, or opens/confirms an answer.
type DecisionHintStop struct {
	Kind    DecisionHintKind
	Target  Target
	Passage MarkdownRange
	Link    Target
	Element ui.Element
	Land    func() bool
	inset   float32
}

type DecisionHintKind uint8

const (
	DecisionBasisHint DecisionHintKind = iota + 1
	DecisionChoiceHint
	DecisionPassageNoteHint
	DecisionWholeNoteHint
	DecisionLinkHint
)

func (p *decisionPage) registerHint(h DecisionHintStop, land func()) {
	if p.opts.RegisterHint == nil || !h.Element.Valid() {
		return
	}
	h.Target.Decision, h.Target.Project = p.ref, p.ref.Project
	h.Land = func() bool {
		if p.dead || !h.Element.Valid() || p.a.Focus() != StageRegion {
			return false
		}
		// The reader cursor can move while the native editor keeps its bound note.
		p.clearVisual()
		land()
		return true
	}
	p.opts.RegisterHint(p.a, h)
}

func (p *decisionPage) registerLink(el ui.Element, target Target) {
	el.Style(style.BorderWidth(0, 0, 0, 2), style.BorderColor(func() style.Color { return p.cursorColor(p.reader.Get().link == target) }))
	p.registerHint(DecisionHintStop{Kind: DecisionLinkHint, Link: target, Element: el}, func() {
		reader := p.reader.Peek()
		reader.choice, reader.whole, reader.link = "", false, target
		p.setCursor(reader)
		el.ScrollIntoView(ui.ScrollIntoViewOptions{})
	})
}

type decisionScreenState struct {
	opts    DecisionOptions
	drafts  *decisionDrafts
	details *ui.Signal[bool]
	pages   map[client.DecisionRef]decisionReader
	current *ui.Signal[*decisionPage]
}

type decisionPage struct {
	*decisionScreenState
	a         *App
	ref       client.DecisionRef
	facts     func() decisionFacts
	choices   func() []client.Choice
	recorded  func() []client.Note
	reader    *ui.Signal[decisionReader]
	editing   *ui.Signal[*decisionNoteEditor]
	earlier   *ui.Signal[map[client.DecisionRef]bool]
	wide      func() bool
	textWidth func() float32
	scroll    *ui.ScrollState
	viewport  ui.Element
	basis     *decisionBasis
	drawn     *ui.Signal[client.Decision] // the header can subscribe before the basis mounts
	history   *decisionHistory
	choiceEls map[client.ChoiceID]ui.Element
	seen      float32
	sawOpen   *ui.Signal[bool]
	dead      bool
}

// DecisionScreen constructs the actual reader for Pages.Decision. Keep one
// instance per paired shell: drafts and reader positions survive a route close.
func DecisionScreen(o DecisionOptions) Screen {
	if o.ReadEarlier == nil && o.Client != nil {
		o.ReadEarlier = o.Client.ReadDecision
	}
	if o.Recovery != nil {
		if o.openReadback == nil {
			o.openReadback = o.Recovery.OpenReadback
		}
		if o.ReadbackWhy == nil {
			o.ReadbackWhy = o.Recovery.ReadbackWhy
		}
	}
	s := &decisionScreenState{opts: o, drafts: newDecisionDrafts(o.Notes), details: o.Details, pages: make(map[client.DecisionRef]decisionReader), current: ui.NewSignal[*decisionPage](nil).OwnedWrite()}
	s.drafts.attachments = o.Attachments
	if s.details == nil {
		s.details = ui.NewSignal(false)
	}
	if o.Recovery != nil {
		previous := o.Recovery.RecoveredDraft
		o.Recovery.RecoveredDraft = func(ref client.DecisionRef, id client.WriteID) {
			model := o.Model
			if p := s.current.Peek(); model == nil && p != nil {
				model = p.a.Model
			}
			if model != nil {
				s.drafts.clearRecovered(model.Peek(), ref, id)
			}
			if previous != nil {
				previous(ref, id)
			}
		}
	}
	bind := func(h func(*decisionPage, Run)) Handler {
		return func(a *App, r Run) {
			if p := s.page(a, r.Route); p != nil {
				h(p, r)
			}
		}
	}
	return Screen{
		Ctx:  keys.Decision,
		View: s.mount,
		Header: func(a *App, r Route) {
			f := selectDecisionFacts(a, r.Decision)
			// The header and reader share the page lifetime. Only the page's
			// Mount decides whether historical wording is on screen.
			preview := func() bool { p := s.page(a, r); return p != nil && p.readOnly() }
			ui.Show(preview, func() { s.page(a, r).historyHeader() })
			ui.Show(func() bool {
				v := f()
				return !preview() && (v.row.Status == "open" || v.pending.State == client.WriteUnknown)
			}, func() {
				a.Chip("auth.answer", ChipOptions{Label: "Answer"})
			})
			ui.Show(func() bool { return !preview() && f().canShowAgain() }, func() {
				a.Chip("auth.again", ChipOptions{Label: "send again"})
			})
		},
		readerFoot: func(a *App, r Route) {
			if o.Evidence == nil {
				return
			}
			ui.Show(func() bool {
				p := s.page(a, r)
				if p == nil || !p.historyNormal() {
					return false
				}
				v := p.historyView()
				return v.Compared && !v.FullText && v.Changes > 0
			}, func() { s.page(a, r).historyKeys() })
		},
		Why: func(a *App, r Run) string {
			if p := s.page(a, r.Route); p != nil {
				switch r.Command {
				case "auth.answer", "auth.again", "note.here", "note.whole", "note.annotate", "draft.edit", "draft.discard", "draft.undo", "draft.redo":
					if p.readOnly() {
						return "Read-only preview · return to the current review first"
					}
				}
				switch r.Command {
				case "note.here", "note.whole", "note.annotate", "draft.edit", "draft.discard", "yank", "yank.clipboard":
					if p.withoutSource() {
						return "move to a current passage first"
					}
				}
			}
			switch r.Command {
			case "auth.answer", "auth.again":
				f := selectDecisionFacts(a, r.Route.Decision)()
				if why := f.authorityOff(r.Command); why != "" {
					return why
				}
				if o.openReadback == nil {
					return "readback is not available"
				}
				if o.ReadbackWhy != nil {
					basis := client.Decision{}
					if p := s.page(a, r.Route); p != nil {
						basis = p.drawn.Get()
					}
					return o.ReadbackWhy(a, r, basis)
				}
			case "note.here", "note.whole", "note.annotate":
				if selectDecisionFacts(a, r.Route.Decision)().row.Status != "open" {
					return "not open · notes go with an answer"
				}
			}
			return ""
		},
		Run: map[keys.CommandID]Handler{
			"auth.answer": bind((*decisionPage).openReadback), "auth.again": bind((*decisionPage).openReadback),
			"note.annotate": bind((*decisionPage).annotate), "note.here": bind(func(p *decisionPage, _ Run) { p.noteHere() }),
			"note.whole": bind(func(p *decisionPage, _ Run) { p.startNote(MarkdownSelection{}) }),
			"note.next":  bind((*decisionPage).nextNote), "draft.edit": bind(func(p *decisionPage, _ Run) { p.editNote(false) }),
			"draft.discard":  bind(func(p *decisionPage, _ Run) { p.editNote(true) }),
			"draft.undo":     bind(func(p *decisionPage, _ Run) { p.stepDraft(true) }),
			"draft.redo":     bind(func(p *decisionPage, _ Run) { p.stepDraft(false) }),
			"toggle.details": bind(func(p *decisionPage, _ Run) { p.toggleDetails() }),
			"goto.linked":    bind((*decisionPage).gotoLinked), "link.external": bind(func(p *decisionPage, _ Run) { p.confirmAt() }),
			"fold.toggle": bind((*decisionPage).foldEarlier), "float.close": bind(func(p *decisionPage, r Run) {
				if p.editing.Peek() != nil {
					p.finishNote()
				} else if decisionKey(r) != "<Esc>" || !p.backFromHistory() {
					p.clearVisual()
				}
			}),
			"list.open": bind((*decisionPage).openHere), "peek": bind((*decisionPage).peekHere),
			"yank":           bind(func(p *decisionPage, _ Run) { p.yank(false) }),
			"yank.clipboard": bind(func(p *decisionPage, _ Run) { p.yank(true) }),
		},
		Builtin: func(a *App, r Run) bool {
			if p := s.page(a, r.Route); p != nil {
				return p.motion(r)
			}
			return false
		},
		Reveal: func(a *App, target Target, reserved float32) {
			if p := s.page(a, a.Route()); p != nil && target.Decision == p.ref && reserved > 0 && p.editing.Peek() == nil {
				p.revealAbovePanel()
			}
		},
	}
}

func (s *decisionScreenState) page(a *App, r Route) *decisionPage {
	if p := s.current.Get(); p != nil && p.a == a && r.Kind == RouteDecision && r.Decision == p.ref {
		return p
	}
	return nil
}

func (s *decisionScreenState) mount(a *App, r Route) {
	p := &decisionPage{
		decisionScreenState: s, a: a, ref: r.Decision, facts: selectDecisionFacts(a, r.Decision),
		reader: ui.NewSignal(s.pages[r.Decision]), editing: ui.NewSignal[*decisionNoteEditor](nil), drawn: ui.NewSignal(client.Decision{}),
		earlier: ui.NewSignalFunc(map[client.DecisionRef]bool{}, nil), scroll: ui.NewScrollState(), choiceEls: make(map[client.ChoiceID]ui.Element), sawOpen: ui.NewSignal(false),
	}
	a.page.Peek().readerLinewise = func() bool { return p.reader.Get().visual == 'V' }
	ui.Watch(func() bool { return p.facts().inbox.Ref == p.ref }, func(open, _ bool) {
		if open {
			p.sawOpen.Set(true)
		}
	})
	_, placed := s.pages[r.Decision]
	if t := a.Target(StageRegion); t.Choice != "" || t.Basis != (decisionAnchor{}) {
		p.reader.Set(t.Basis.restore(p.reader.Peek(), t.Choice))
		placed = true
	}
	p.choices = a.Model.SelectFunc(func(m *client.Model) []client.Choice {
		return m.DecisionChoices(p.ref)
	}, slices.Equal).Get
	p.recorded = a.Model.SelectFunc(func(m *client.Model) []client.Note {
		return decisionNotesFor(m.Notes, p.ref)
	}, slices.Equal).Get
	if s.opts.Client != nil {
		a.ctx.Post(func() {
			if !p.dead {
				s.opts.Client.Watch(p.ref)
				if s.opts.ReadEarlier != nil {
					for _, ref := range decisionEarlierRefs(p.ref) {
						s.opts.ReadEarlier(ref)
					}
				}
			}
		})
	}
	ui.OnCleanup(func() {
		p.dead = true
		reader := p.reader.Peek()
		reader.visual, reader.annotating = 0, false
		s.pages[p.ref] = reader
		p.keepEditor()
		if s.current.Peek() == p {
			s.current.Set(nil)
			if s.opts.Client != nil {
				a.ctx.Post(func() {
					if s.current.Peek() == nil {
						s.opts.Client.Watch(client.DecisionRef{})
					}
				})
			}
		}
	})
	// Preload saved media before the cards subscribe to its thumbnails.
	if u := s.opts.Attachments; u != nil && len(s.drafts.state.Peek().Drafts[decisionNotesKey(p.ref)]) != 0 {
		u.loadNoteMedia(p.ref)
	}
	p.mountHistory(placed)
	s.current.Set(p)
	p.view()
	p.setCursor(p.reader.Peek())
	ui.Watch(func() Target { return a.Target(StageRegion) }, func(t, _ Target) {
		r := p.reader.Peek()
		if t.Decision == p.ref && t != p.cursorTarget(r) {
			p.restoreReader(t.Basis.restore(r, t.Choice))
		}
	})
}

func (p *decisionPage) openReadback(r Run) {
	f := p.facts()
	drawn := p.drawn.Peek()
	if p.opts.openReadback == nil || p.a.Focus() != StageRegion || p.a.region(StageRegion).scope.Peek() != (keyScope{keys.Decision, keys.Normal}) ||
		r.Target.Decision != p.ref || f.authorityOff(r.Command) != "" || p.basis == nil || !drawn.HasText {
		return
	}
	if p.readOnly() {
		return
	}
	v := ReadbackOptions{Basis: drawn, ShownPercent: p.basis.percentShown(), FoldedBasis: p.basis.foldedBasis(), ChangesView: p.basis.changesView()}
	v.Notes, v.Attachments, v.ClearDrafts = p.drafts.freezeReview(p.ref)
	if known := p.opts.NoteImages.Known; known != nil {
		v.KnownImage = func(ref client.SnapshotRef) *ui.Bitmap { return known(p.ref.Project, ref) }
	}
	if u := p.opts.Attachments; u != nil && r.Command != "auth.again" && f.pending.State != client.WriteNotRecorded {
		var err error
		v.Captures, err = u.noteCaptures(p.ref, v.Attachments)
		if err != nil {
			p.a.Say(err.Error())
			return
		}
	}
	if r.Command == "auth.again" && f.pending.State == client.WriteUnknown {
		r.Target.Write = f.pending.ID
	}
	p.opts.openReadback(p.a, r, v)
}

func decisionNotesFor(notes []client.Note, ref client.DecisionRef) []client.Note {
	var out []client.Note
	for _, n := range notes {
		if n.Decision == ref {
			out = append(out, n)
		}
	}
	return out
}

func (p *decisionPage) view() {
	a := p.a
	available := func() float32 {
		if p.details.Get() {
			return max(0, a.StageWidth()-decisionDetailsWidth)
		}
		return a.StageWidth()
	}
	p.wide = func() bool { return available() >= MarkdownMarginMinStage }
	p.textWidth = func() float32 { return max(0, min(840, available()-32)) }
	combined := func() float32 {
		if p.wide() {
			return p.textWidth() + MarkdownMarginGap + MarkdownMarginWidth
		}
		return p.textWidth()
	}
	left := func() float32 {
		closed := min(float32(840), a.StageWidth()-32)
		if a.StageWidth() >= MarkdownMarginMinStage {
			closed = 840 + MarkdownMarginWidth + MarkdownMarginGap
		}
		return max(16, min((a.StageWidth()-closed)/2, available()-combined()-24))
	}
	ui.Row().Style(style.Size(style.Percent(100)), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
		p.viewport = ui.ScrollView().TrackScroll(p.scroll).Style(style.Grow(1), style.Height(style.Percent(100)), style.MinWidth(0), style.MinHeight(0))
		p.viewport.Children(func() {
			ui.Column().Style(style.Width(combined), style.MarginLeft(left), style.PaddingTop(24), style.PaddingBottom(32), style.Shrink(0)).Children(func() {
				ui.Show(func() bool { return p.facts().row.Title == "" }, func() {
					decisionLabel(a, "ui", "fg.muted", func() string { return p.facts().emptyCopy() })
				})
				ui.Show(func() bool { return p.facts().row.Title != "" }, func() { p.content() })
			})
		})
		ui.Show(p.details.Get, func() { p.detailsView() })
	})
}

func (p *decisionPage) content() {
	a := p.a
	marginHeight := ui.NewSignal[float32](0)
	// Margin cards are positioned at passage anchors. Reserve their scroll
	// extent even when a recorded screenshot reaches past the prose.
	page := ui.Box().Style(style.MinHeight(marginHeight.Get))
	page.Children(func() {
		text := ui.Column().Style(style.Width(p.textWidth), style.Shrink(0))
		text.Children(func() {
			decisionLabel(a, "title.page", "state.attn", func() string { return content.Plain(p.facts().row.Title) }).Role(ui.RoleHeading).Level(1)
			ui.Row().Style(style.MarginTop(4), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Row().Style(style.Wrap(true), style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
					decisionLabel(a, "ui.small", "fg.muted", func() string { return p.facts().words(p.now()) })
					ui.Show(func() bool { d := p.facts().row; return d.Status == "answered" && d.Then.Status != "" }, func() {
						decisionLabel(a, "ui.small", "fg.muted", func() string { return "· then " + content.Plain(p.facts().row.Then.Kind) + " ·" })
						ui.Text(func() string {
							t := describeDecisionThen(p.facts().row.Then)
							return strings.TrimSpace(t.mark + " " + t.word)
						}).Style(Type("ui.small").Style(), style.TextColor(func() style.Color {
							t := describeDecisionThen(p.facts().row.Then)
							if t.color == "" {
								return a.Color("fg.muted")
							}
							return a.Color(t.color)
						}))
					})
				})
				decisionLabel(a, "ui.small", "fg.muted", "details ›").Style(style.Shrink(0)).
					Role(ui.RoleButton).Label("details").Focusable().DimDisabled(false).
					Disabled(func() bool {
						return a.Focus() != StageRegion || a.active().scope.Get() != (keyScope{keys.Decision, keys.Normal})
					}).
					OnClick(p.toggleDetails)
			})
			ui.Show(func() bool { return !p.wide() }, func() { p.notesHead() })
			ui.Show(func() bool { return p.notice() != "" }, func() {
				decisionLabel(a, "ui", "fg.alt", p.notice).Style(style.MarginTop(16), style.Padding(8), style.Background(a.paint("surface.bar")))
			})
			ui.Show(func() bool { return describeDecisionThen(p.facts().row.Then).faulted }, func() {
				decisionLabel(a, "ui", "text.failed", "×  The work after this answer failed").Style(style.MarginTop(16), style.Padding(8), style.Background(a.paint("tint.row_fail")))
				decisionLabel(a, "mono.small", "fg.default", func() string {
					t := p.facts().row.Then
					return content.Plain(t.Kind) + "\n" + content.Escape(t.Error)
				}).Style(style.MarginTop(6))
			})
			ui.Show(func() bool { return p.facts().row.HasText }, p.mountBasis)
			p.renderChoices()
		})
		ui.Show(p.wide, func() { p.wideNotes(marginHeight) })
		ui.DynamicOn(p.editing.Get, func(e *decisionNoteEditor) {
			if e != nil {
				p.mountNoteEditor(page, e)
			}
		})
	})
}

func (p *decisionPage) renderChoices() {
	ui.Show(func() bool { return len(p.choices()) != 0 }, func() {
		decisionLabel(p.a, "group", "kind.you", "Choices").Style(style.MarginTop(20), style.MarginBottom(4))
		ui.Dynamic(func() {
			choices := p.choices()
			for i, c := range choices {
				selected := func() bool { return p.reader.Get().choice == c.ID }
				row := ui.Row().Role(ui.RoleButton).Label(string(c.ID)).OnClick(func() { p.landChoice(c.ID) }).Style(
					style.MinHeight(28), style.Align(style.Center), style.Gap(8), style.PaddingX(8), style.PaddingY(4),
					style.BorderWidth(0, 0, 0, 2), style.BorderColor(func() style.Color { return p.cursorColor(selected()) }),
					style.Background(func() style.Color {
						if selected() {
							return p.a.Color("surface.cursor.read")
						}
						return style.Transparent
					}))
				p.choiceEls[c.ID] = row
				inset := float32(10)
				if len(choices) <= 9 {
					inset += 15 // choice number and gap
				}
				p.registerHint(DecisionHintStop{Kind: DecisionChoiceHint, Target: Target{Choice: c.ID}, Element: row, inset: inset},
					func() { p.landChoice(c.ID) })
				ui.OnCleanup(func() { delete(p.choiceEls, c.ID) })
				row.Children(func() {
					if len(choices) <= 9 {
						decisionLabel(p.a, "mono.small", "fg.alt", fmt.Sprint(i+1))
					}
					decisionLabel(p.a, "ui", "fg.default", content.Plain(string(c.ID))).Style(style.Grow(1), style.MinWidth(0))
					ui.Show(func() bool { d := p.facts().row; return d.Status == "answered" && d.Choice == c.ID }, func() {
						decisionLabel(p.a, "ui.small", "fg.muted", func() string { return "●  chosen" + decisionBy(p.facts().row) })
					})
				})
			}
		})
	})
}

func decisionLabel[T ~string | func() string](a *App, role, token string, words T) ui.Element {
	// Keep the line break policy of the text role; neither extension words nor
	// server messages become markup just because they look like it.
	return ui.Text(words).Style(Type(role).Style(), style.TextColor(a.paint(token)))
}

func (p *decisionPage) cursorColor(selected bool) style.Color {
	if !selected {
		return style.Transparent
	}
	if p.a.CursorActive(StageRegion) && p.editing.Get() == nil {
		return p.a.Color("state.attn")
	}
	return p.a.Color("fg.muted")
}

func (p *decisionPage) toggleDetails() {
	p.holdCursor()
	on := !p.details.Get()
	p.details.Set(on)
	if p.opts.SaveDetails != nil {
		p.opts.SaveDetails(on)
	}
}

func (p *decisionPage) notice() string {
	f := p.facts()
	if s := f.notice(); s != "" {
		return s
	}
	if p.sawOpen.Get() && f.row.Status == "answered" && f.row.By != "" && string(f.row.By) != p.opts.Device {
		s := "Answered " + content.Plain(string(f.row.Choice)) + " by " + content.Plain(string(f.row.By))
		if at := decisionClock(f.row.AnsweredAt); at != "" {
			s += " at " + at
		}
		return s
	}
	return ""
}

func (p *decisionPage) now() time.Time {
	if p.opts.Now != nil {
		return p.opts.Now()
	}
	return p.a.ctx.Now()
}

func (p *decisionPage) gotoLinked(_ Run) {
	link := p.reader.Peek().link
	if link.Decision.ID != "" {
		p.a.Show(Route{Kind: RouteDecision, Decision: link.Decision})
		return
	}
	conv := link.Conv
	if conv.ID == 0 {
		conv = p.facts().row.Conv
	}
	if conv.ID != 0 {
		p.a.Show(Route{Kind: RouteConversation, Conversation: conv})
	}
}

func decisionKey(r Run) string {
	var b strings.Builder
	for _, k := range r.Keys {
		b.WriteString(string(k))
	}
	return b.String()
}
