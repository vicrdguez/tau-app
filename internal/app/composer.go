package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/edit"
	"tau/internal/keys"
	"tau/internal/local"
)

// ConversationDraft is device-local. Attachment references point to immutable
// device captures, even when the stage is closed.
type ConversationDraft struct {
	Text        string               `json:"text"`
	Selection   edit.Selection       `json:"selection"`
	Attachments []client.SnapshotRef `json:"attachments,omitempty"`
	Submission  client.WriteID       `json:"attachmentSubmission,omitempty"`
}

// ConversationDrafts is shared by stage and attachment flows, per server.
// None of its operations alter the paired server Model.
type ConversationDrafts struct {
	file        local.ComposerDraftsFile
	loadErr     error
	stored      map[string]ConversationDraft
	cells       map[client.ConvRef]*ui.Signal[ConversationDraft]
	attachments *AttachmentUI
}

func LoadConversationDrafts(file local.ComposerDraftsFile) *ConversationDrafts {
	d := &ConversationDrafts{file: file, stored: make(map[string]ConversationDraft), cells: make(map[client.ConvRef]*ui.Signal[ConversationDraft])}
	raw, err := file.Read()
	if err == nil && len(raw) != 0 {
		var items map[string]json.RawMessage
		if err = json.Unmarshal(raw, &items); err == nil {
			for key, b := range items {
				var draft ConversationDraft
				if len(b) > 0 && b[0] == '"' {
					err = json.Unmarshal(b, &draft.Text)
					draft.Selection = edit.Selection{Anchor: len(draft.Text), Head: len(draft.Text)}
				} else {
					err = json.Unmarshal(b, &draft)
				}
				if err != nil {
					break
				}
				d.stored[key] = draft
			}
		}
	}
	d.loadErr = err
	return d
}

func draftKey(ref client.ConvRef) string { return fmt.Sprintf("%s/%d", ref.Project, ref.ID) }

func sameConversationDraft(a, b ConversationDraft) bool {
	return a.Text == b.Text && a.Selection == b.Selection && a.Submission == b.Submission && slices.Equal(a.Attachments, b.Attachments)
}

func (d *ConversationDrafts) forRef(ref client.ConvRef) *ui.Signal[ConversationDraft] {
	if c := d.cells[ref]; c != nil {
		return c
	}
	c := ui.NewSignalFunc(d.stored[draftKey(ref)], sameConversationDraft)
	d.cells[ref] = c
	return c
}

// SetAttachments updates the referencing input without disturbing native text,
// caret, history or IME. Returns a save error without replacing the old list.
func (d *ConversationDrafts) SetAttachments(ref client.ConvRef, refs []client.SnapshotRef) error {
	draft := d.forRef(ref).Peek()
	draft.Attachments = slices.Clone(refs)
	return d.replace(ref, draft)
}

// RestoreInput saves a refused write before the outbox discards its copy.
// Wire Recovery.RestoreInput to this method. It never submits or overwrites
// the user's newer draft, and retrying the same restore is safe.
func (d *ConversationDrafts) RestoreInput(in client.InputWrite) error {
	cur := d.forRef(in.Conv).Peek()
	refs := in.Attachments
	if len(in.Snapshots) != 0 {
		refs = captureRefs(in.Snapshots)
	}
	same := cur.Text == in.Text && slices.Equal(cur.Attachments, refs)
	if !same && (cur.Text != "" || len(cur.Attachments) != 0) {
		return fmt.Errorf("keep or clear the current draft before restoring this input")
	}
	if len(in.Snapshots) != 0 {
		if d.attachments == nil {
			return errAttachmentDraft
		}
		if err := d.attachments.Client.SaveCaptures(in.Conv.Project, conversationAttachmentSlot(in.Conv), in.Snapshots); err != nil {
			return err
		}
	}
	if same && cur.Submission == "" {
		return d.loadErr
	}
	return d.replace(in.Conv, ConversationDraft{
		Text: in.Text, Selection: edit.Selection{Anchor: len(in.Text), Head: len(in.Text)},
		Attachments: slices.Clone(refs),
	})
}

func (d *ConversationDrafts) replace(ref client.ConvRef, value ConversationDraft) error {
	if d.loadErr != nil {
		return fmt.Errorf("could not read composer drafts: %w", d.loadErr)
	}
	key := draftKey(ref)
	if !sameConversationDraft(d.stored[key], value) {
		next := maps.Clone(d.stored)
		if value.Text == "" && len(value.Attachments) == 0 {
			delete(next, key)
		} else {
			next[key] = value
		}
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if err = d.file.Write(b); err != nil {
			return err
		}
		d.stored = next
	}
	d.forRef(ref).Set(value)
	return nil
}

func (v *conversationView) newComposer(d ConversationDraft) *ModalField {
	opts := ModalFieldOptions{Context: keys.Composer, Variant: ui.Untrack(v.variant),
		Text: d.Text, Selection: d.Selection, Label: "Composer", Placeholder: "Write a message…"}
	if v.slot.assistant {
		opts.Label, opts.Placeholder = "Message tau", "Message tau…"
		t := Type("prose")
		t.Size, t.Line, t.Weight = 19, 28, 300
		opts.typeface = &t
		opts.surface = "surface.bar"
		opts.keepCaretOnBlur = true
	} else if v.slot.opts.Attachments != nil {
		opts.OnPaste = v.pasteAttachment
	}
	return NewModalField(opts)
}

func (v *conversationView) saveComposer(f *ModalField, value FieldSnapshot) {
	if v.composer.Peek() != f {
		return
	}
	d := v.draft.Peek()
	d.Text, d.Selection = value.Text, value.Selection
	if err := v.slot.opts.Drafts.replace(v.ref, d); err != nil {
		// Keep editing on disk failure; do not present the draft as saved or
		// overwrite an unreadable document. Retry on the next edit or blur.
		v.draft.Set(d)
		v.a.Say("Could not save composer draft · " + err.Error())
	}
}

func (v *conversationView) compose() {
	if v.draft.Peek().Submission != "" {
		v.a.Say("Input pending · advice and retries are in Outbox")
		return
	}
	if f := v.composer.Peek(); f != nil {
		v.leaveVisual()
		f.Focus()
		f.BeginInsert()
	}
}

func (v *conversationView) focusReader() {
	if f := v.composer.Peek(); f != nil {
		f.Cancel()
	}
	v.composing.Set(false)
	v.stage.preferFocus(v.stage.host)
	mode := keys.Normal
	if v.reader != nil && v.reader.VisualActive() {
		mode = keys.Visual
	}
	v.a.SetScope(StageRegion, keys.Conversation, mode)
	v.stage.host.Focus(ui.FocusOptions{PreventScroll: true})
}

func (v *conversationView) inputMode() client.InputMode {
	return ui.Untrack(v.inputModeReactive)
}

func (v *conversationView) inputModeReactive() client.InputMode {
	if v.facts.Get().run.State == client.Running {
		return client.Steer
	}
	return client.SendInput
}

func (v *conversationView) sendInput(mode client.InputMode) {
	f := v.composer.Peek()
	if v.slot.assistant && f.mount != nil && f.mount.composition != compositionNone {
		return
	}
	field := f.syncSnapshot()
	d := v.draft.Peek()
	d.Text = field.Text
	attachments := d.Attachments
	if v.slot.assistant {
		attachments = nil
	}
	if strings.TrimSpace(d.Text) == "" && len(attachments) == 0 {
		return
	}
	if v.slot.opts.Drafts.loadErr != nil {
		v.a.Say("Could not read composer drafts · nothing was sent")
		return
	}
	if d.Submission != "" {
		v.a.Say("Input pending · check Outbox")
		return
	}
	var snapshots []client.AttachmentSnapshot
	if v.slot.assistant {
		if why := v.assistantSendWhy(); why != "" {
			v.a.Say(why)
			return
		}
	} else {
		var err error
		snapshots, err = v.attachmentSlot().read(attachments)
		if err != nil {
			v.a.Say(err.Error())
			return
		}
	}
	id, err := v.slot.opts.Client.Send(client.InputWrite{Conv: v.ref, Text: d.Text, Mode: mode, Snapshots: snapshots})
	if err != nil {
		v.a.Say(err.Error())
		return
	}
	v.sent = id
	if v.slot.assistant {
		// An explicit send returns to the live edge. Peer replies never do.
		if v.reader != nil {
			v.reader.ScrollToEnd()
		}
		f.clearText()
		v.compose()
	} else {
		v.focusReader()
	}
	if len(snapshots) != 0 {
		d.Submission = id
		if err := v.slot.opts.Drafts.replace(v.ref, d); err != nil {
			v.draft.Set(d)
			v.a.Say("Input in Outbox · could not save the pending draft: " + err.Error())
		}
		return
	}
	// Send accepted the exact draft durably, not necessarily on the server.
	// Clear only now; the old editor's cleanup must never write it back.
	if !v.slot.assistant {
		v.composer.Set(v.newComposer(ConversationDraft{}))
	}
	if err := v.slot.opts.Drafts.replace(v.ref, ConversationDraft{}); err != nil {
		v.draft.Set(ConversationDraft{})
		v.a.Say("Input in outbox · could not clear saved draft: " + err.Error())
	}
}

func (v *conversationView) composerView() {
	a := v.a
	ui.Column().Style(style.MarginLeft(readerGutter), style.MarginBottom(16), style.Shrink(0), style.MinWidth(0), style.Radius(themeTokens.surfaceRadius), style.Background(a.paint("surface.raised")),
		style.BorderWidth(1), style.BorderColor(func() style.Color {
			if v.composing.Get() && a.CursorActive(StageRegion) {
				return a.Color("state.attn")
			}
			return a.Color("border.hairline")
		}), style.Padding(10, 15), style.Gap(5)).Children(func() {
		ui.Text(v.composerCaption).Style(Type("ui.small").Style(), style.TextColor(a.paint("state.stale")), style.SingleLine(true)).Unselectable()
		v.mountComposerField(nil)
		if v.slot.opts.Attachments != nil {
			v.composerAttachments()
		}
		ui.Show(func() bool { return v.composing.Get() && a.CursorActive(StageRegion) }, func() {
			ui.Row().Style(style.Justify(style.End), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.DynamicOn(func() bool { return v.composer.Get().Snapshot().Mode == edit.Insert }, func(insert bool) {
					if insert {
						a.text("Esc  jk  leave Insert", "ui.small", "fg.muted").Unselectable()
					} else {
						a.Chip("float.close", ChipOptions{Design: "<Esc>", Label: "back to the conversation"})
					}
				})
				ui.DynamicOn(func() bool { return v.facts.Get().run.State == client.Running }, func(running bool) {
					label := "send"
					if running {
						label = "steer"
					}
					a.Chip("composer.send", ChipOptions{Label: label})
					if running {
						a.Chip("composer.followup", ChipOptions{Design: "<M-CR>", Label: "follow-up"})
					}
				})
			})
		})
	})
}

// A nil placeholder selects the project styling and its reader-first focus.
func (v *conversationView) mountComposerField(placeholder func() string) {
	a := v.a
	viewport := ui.ScrollView().Style(style.MaxHeight(func() float32 { return max(50, a.ctx.Size().Get().Height*.27) }), style.MinWidth(0))
	initial := true
	viewport.Children(func() {
		ui.DynamicOn(v.composer.Get, func(f *ModalField) {
			el := a.FieldView(StageRegion, f, true).FocusRing(false).Style(style.Width(style.Percent(100)), style.MinHeight(34)).
				Disabled(func() bool { return v.draft.Get().Submission != "" }).DimDisabled(false)
			ui.Watch(el.Focused, func(focused, prev bool) {
				v.composing.Set(focused)
				if prev && !focused {
					if a.Focus() == StageRegion {
						v.stage.preferHostAfterBlur(el)
					}
					a.SetScope(StageRegion, keys.Conversation, keys.Normal)
				}
			})
			f.showCursorWhile(func() bool { return el.Focused() && a.CursorActive(StageRegion) })
			ui.Watch(f.Snapshot, func(s, _ FieldSnapshot) { v.saveComposer(f, s) })
			ui.OnCleanup(func() { v.saveComposer(f, ui.Untrack(f.Snapshot)) })
			if placeholder != nil {
				el.Style(style.Shrink(0))
				f.trackCaret(viewport)
				ui.Watch(placeholder, func(text, _ string) {
					f.state.Placeholder = text
					f.state.Refresh()
				})
				if initial && ui.Untrack(a.active) == v.stage {
					el.AutoFocus(ui.FocusOptions{PreventScroll: true})
				}
			}
			initial = false
		})
	})
	ui.Watch(func() string { return v.draft.Get().Text }, func(next, _ string) {
		f := v.composer.Peek()
		if ui.Untrack(f.Snapshot).Text != next {
			v.composer.Set(v.newComposer(v.draft.Peek()))
		}
	})
}

func (v *conversationView) composerCaption() string {
	f := v.facts.Get()
	switch f.run.State {
	case client.Running:
		return "steer · joins this run after the current tool round"
	case client.Failed:
		return "send · starts a new run · the last run failed"
	default:
		if model := shortConversationModel(f.agent.Model); model != "" {
			return "send · starts a run on " + model
		}
		return "send · starts a run"
	}
}

func (v *conversationView) inputRows() { v.mountInputRows(func() float32 { return readerGutter }) }

func (v *conversationView) mountInputRows(gutter func() float32) {
	queue := v.a.Model.SelectFunc(func(m *client.Model) []client.QueueItem { return conversationIn(m.Open, v.ref).Queue }, slices.Equal)
	pending := v.a.Model.SelectFunc(func(m *client.Model) []client.Pending {
		hasSnapshot := conversationIn(m.Open, v.ref).ReceivedAt.Present
		var rows []client.Pending
		for _, p := range m.Outbox {
			if p.Kind == "input" && p.Conv == v.ref && !p.Queued && (!hasSnapshot || p.State != client.WriteDone) {
				rows = append(rows, p)
			}
		}
		return rows
	}, slices.Equal)
	insets := style.Of(style.MarginLeft(gutter), style.PaddingX(16))
	if v.slot.assistant {
		insets = style.MarginX(gutter)
	}
	ui.Column().Style(insets, style.Shrink(1), style.MinHeight(0)).Children(func() {
		ui.ScrollView().Style(style.MaxHeight(func() float32 { return v.a.ctx.Size().Get().Height * .22 })).Children(func() {
			ui.For(queue, func(q client.QueueItem) client.SubmissionID { return q.ID }, func(q client.QueueItem) {
				v.inputRow(v.inputModeWord(client.InputMode(q.Mode))+" · queued", q.Text, false)
			})
			ui.Show(func() bool { return len(queue.Get()) > 0 }, func() {
				v.a.text("queued inputs can't be taken back", "ui.small", "fg.muted").Style(style.PaddingBottom(8)).Unselectable()
			})
			ui.For(pending, func(p client.Pending) client.WriteID { return p.ID }, func(p client.Pending) {
				if d, ok := p.InputDraft(); ok {
					v.pendingInput(p, d)
				}
			})
			ui.Show(func() bool {
				p := v.write.Get()
				return !v.slot.assistant && p.Kind == "input" && p.RetryMode == client.RetryManual
			}, func() {
				v.a.Chip("recover.retry", ChipOptions{Label: "retry input"})
			})
		})
	})
}

func inputModeWord(mode client.InputMode) string {
	switch mode {
	case client.Steer:
		return "steer"
	case client.FollowUp:
		return "follow-up"
	default:
		return "send"
	}
}

func (v *conversationView) inputRow(title, text string, animate bool) {
	motion := style.Attr{}
	if animate && ui.Untrack(v.a.motion) {
		motion = style.Of(ui.Animate(&ui.Transition{Pose: true, Opacity: true, Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 180 * time.Millisecond}}, ExitDuration: -1}), style.Enter(style.Opacity(0), style.Y(8)))
	}
	ui.Column().Style(style.PaddingBottom(7), motion).Children(func() {
		v.a.text(title, "ui.small", "state.stale").Unselectable()
		if text != "" {
			ui.Column().Style(style.Position(style.Relative)).Children(func() {
				ui.Box().Style(style.Position(style.Absolute), style.Left(-12), style.Top(0), style.Bottom(0), style.Width(2), style.Background(v.a.paint("state.stale")))
				ui.Text(content.Plain(strings.Join(strings.Fields(text), " "))).
					Style(Type("prose.small").Style(), style.TextColor(v.a.paint("fg.alt")), style.MaxLines(2)).Unselectable()
			})
		}
	})
}

func (v *conversationView) inputModeWord(mode client.InputMode) string {
	if v.slot.assistant {
		switch mode {
		case client.Steer:
			return "add now"
		case client.FollowUp:
			return "send after reply"
		}
	}
	return inputModeWord(mode)
}

func (v *conversationView) pendingInput(p client.Pending, d client.InputWrite) {
	word := v.inputModeWord(d.Mode)
	switch p.State {
	case client.WriteUnknown:
		next := "not sent automatically"
		if p.RetryMode == client.RetryAutomatic {
			next = "resends when connected"
		}
		v.inputRow("? "+word+" · no reply · "+next, d.Text, false)
		if v.slot.assistant && p.RetryMode == client.RetryManual {
			ui.Button("Retry input").Disabled(!p.CanRetry).OnClick(func() { v.retryWrite(p.ID) })
		}
	case client.WriteRefused:
		reason := content.Plain(p.Refusal.Code)
		if v.slot.assistant {
			reason = assistantRefusal(p.Refusal)
		}
		v.inputRow(word+" · refused · "+reason, d.Text, false)
		if p.CanOpenDraft {
			ui.Button("restore draft").OnClick(func() {
				v.composer.Peek().observeNative()
				if !slices.ContainsFunc(v.a.Model.Peek().Outbox, func(row client.Pending) bool { return row.ID == p.ID && row.CanOpenDraft }) {
					return
				}
				// The recheck authorizes the action; the drawn row supplies the draft.
				if _, err := v.slot.opts.Client.Restore(client.RefusedOnly(p), v.slot.opts.Drafts.RestoreInput); err != nil {
					v.a.Say(err.Error())
				}
			})
		}
	case client.WriteWaiting:
		v.inputRow(word+" · unsent", d.Text, p.ID == v.sent)
	case client.WriteDone:
		v.inputRow(word+" · accepted · awaiting placement", d.Text, false)
	default:
		v.inputRow(word+" · sending…", d.Text, p.ID == v.sent)
	}
}
