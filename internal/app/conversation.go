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
	"tau/internal/conversations"
	"tau/internal/keys"
)

// ConversationOptions binds the screen to the client that owns App.Model.
// Keep one ConversationScreen value per paired shell. Details may be shared
// with the other reading screens; SaveDetails persists their shared choice.
// Now is optional; a fixture can use the same virtual clock as its client.
type ConversationOptions struct {
	Client       *client.Client
	Drafts       *ConversationDrafts
	Attachments  *AttachmentUI
	Details      *ui.Signal[bool]
	SaveDetails  func(bool)
	Measure      func(*App) float32                     // pass (*App).ReadingWidth to use the shared settings
	RegisterHint func(*App, Region, Target, ui.Element) // pass (*App).hintTarget when assembling hints
	Now          func() time.Time
}

type conversationSlot struct {
	opts        ConversationOptions
	assistant   bool
	historyOpen *ui.Signal[bool] // shared with the Assistant's Screen.Header
	nav         ReaderNavigation
	current     *conversationView
}

type conversationView struct {
	a       *App
	slot    *conversationSlot
	stage   *regionState
	ref     client.ConvRef
	reader  *ConversationReader
	history *assistantHistory
	facts   *ui.Memo[conversationFacts]
	measure func() float32
	variant func() Variant

	composer   *ui.Signal[*ModalField]
	draft      *ui.Signal[ConversationDraft]
	composing  *ui.Signal[bool]
	write      *ui.Memo[client.Pending]
	search     string
	searchBack bool
	stopped    *ui.Signal[client.TaskID]
	drawnMode  client.InputMode
	sent       client.WriteID
}

type conversationFacts struct {
	live       bool
	seen       client.Stamp
	refusal    client.Refusal
	run        client.Live
	agent      client.AgentSettings
	owner      client.Owner
	authorized bool
	writeReady bool
	inputReady bool
	canSend    bool
}

// ConversationScreen is the stage view for RouteConversation. The view owns
// the Stage stream while mounted; it never takes ownership of the client or of
// the Peek slot. Use the same Drafts object for attachments and this screen.
func ConversationScreen(o ConversationOptions) Screen {
	if o.Client == nil || o.Drafts == nil {
		panic("ConversationScreen requires the paired client and draft store")
	}
	if o.Details == nil {
		o.Details = ui.NewSignal(false)
	}
	s := &conversationSlot{opts: o}
	return s.screen(s.mount, s.header)
}

func (s *conversationSlot) screen(mount, header func(*App, Route)) Screen {
	return Screen{
		Ctx: keys.Conversation, View: mount, Header: header,
		Run: s.commands(), Why: s.why,
		Builtin: func(a *App, r Run) bool {
			if v := s.view(a, r.Route); v != nil {
				return v.builtin(r)
			}
			return false
		},
		Reveal: func(a *App, t Target, _ float32) {
			if v := s.view(a, a.Route()); v != nil && v.reader != nil && !v.historyActive() && v.ref == t.Conv {
				v.reader.Reveal(t.Stop)
			}
		},
	}
}

func conversationIn(rows []client.Conv, ref client.ConvRef) client.Conv {
	for _, c := range rows {
		if c.Ref == ref {
			return c
		}
	}
	return client.Conv{}
}

func (s *conversationSlot) view(a *App, route Route) *conversationView {
	if v := s.current; v != nil && v.a == a && v.stage.route == route && a.page.Peek() == v.stage {
		if s.assistant && v.ref == a.Model.Peek().ServerChat.Ref || !s.assistant && v.ref == route.Conversation {
			return v
		}
	}
	return nil
}

func (s *conversationSlot) mountView(a *App, ref client.ConvRef) *conversationView {
	v := &conversationView{a: a, slot: s, stage: a.page.Peek(), ref: ref,
		variant: a.theme.Get, composing: ui.NewSignal(false), stopped: ui.NewSignal(client.TaskID(0)),
	}
	s.current = v
	// The stage opens in the reader, not its registered native input.
	v.stage.preferFocus(v.stage.host)
	v.facts = a.Model.Select(func(m *client.Model) conversationFacts {
		c := conversationIn(m.Open, v.ref)
		run := c.Live
		// Tail shape and tool output are not title/composer dependencies.
		run.Writing, run.Generation, run.TailAt = false, 0, client.Stamp{}
		f := conversationFacts{live: c.StreamLive, seen: c.ReceivedAt, refusal: c.StreamRefusal, run: run, agent: c.Agent, authorized: m.Authorization.Code == "" && m.Link.State != client.Revoked}
		if s.assistant {
			if v.ref == m.ServerChat.Ref {
				f.writeReady = m.ConversationWriteReady(v.ref)
				f.inputReady = m.ServerChatInputReady()
				f.canSend = m.CanSendServerChatInput()
			}
		} else if i := slices.IndexFunc(m.Conversations, func(c client.ConvRow) bool { return c.Ref == v.ref }); i >= 0 {
			f.owner = m.Conversations[i].Owner
		}
		return f
	})
	ui.OnCleanup(func() {
		if s.current == v {
			s.current = nil
		}
	})
	modeFrame := ui.OnFrame(func(ui.Frame) bool { v.drawnMode = v.inputMode(); return false })
	ui.Watch(v.inputModeReactive, func(_, _ client.InputMode) { modeFrame.Start() })
	v.write = a.Model.Select(func(m *client.Model) client.Pending {
		for i := len(m.Outbox) - 1; i >= 0; i-- {
			p := m.Outbox[i]
			if p.Conv == v.ref && p.State == client.WriteUnknown && p.Kind != "answer" && p.Kind != "stop" {
				return p
			}
		}
		return client.Pending{}
	})
	v.draft = s.opts.Drafts.forRef(v.ref)
	v.composer = ui.NewSignal(v.newComposer(v.draft.Peek()))
	return v
}

// Client calls may publish to the store; defer entry until the view is
// mounted. Cancel a not-yet-opened entry and release only the watch on exit.
func (s *conversationSlot) watchStage(a *App, open func()) {
	cancel := a.ctx.After(0, open)
	ui.OnCleanup(func() {
		cancel()
		s.opts.Client.Show(client.Stage, client.ConvRef{})
	})
}

func (s *conversationSlot) mount(a *App, route Route) {
	v := s.mountView(a, route.Conversation)
	s.watchStage(a, func() { s.opts.Client.Show(client.Stage, v.ref) })
	name := a.Model.Select(func(m *client.Model) conversations.Label {
		text, known := m.FirstInput(v.ref)
		f := conversations.LabelFacts{StreamLive: conversationIn(m.Open, v.ref).StreamLive, FirstInput: text, FirstInputKnown: known}
		return conversations.LabelOf(m, v.ref, f)
	})
	var want func()
	ui.Watch(func() bool {
		f := v.facts.Get()
		return (f.seen.Present || f.refusal.Code != "") && name.Get().NeedsFirstInput
	}, func(need, _ bool) {
		if need && want == nil {
			want = a.ctx.After(0, func() {
				if name.Peek().NeedsFirstInput {
					s.opts.Client.WantLabel(v.ref)
				}
			})
		}
	})
	ui.OnCleanup(func() {
		if want != nil {
			want()
		}
	})

	panel := ui.NewAnimated(float32(0), ui.Animation{Spring: floatPanelSpring})
	ui.Watch(s.opts.Details.Get, func(on, _ bool) {
		var width float32
		if on {
			width = 240
		}
		if a.motion() {
			panel.Set(width)
		} else {
			panel.Jump(width)
		}
	})
	if s.opts.Details.Peek() {
		panel.Jump(240)
	}
	panelWidth := func() float32 { return min(240, max(0, panel.Get())) }
	layout := ui.NewMemo(func() [2]float32 {
		stage, right := a.StageWidth(), panelWidth()
		measure := float32(readerMeasure)
		if s.opts.Measure != nil {
			measure = s.opts.Measure(a)
		}
		full := min(measure+56, max(0, stage-32))
		available := max(0, stage-right-32)
		if right > 0 {
			available = max(0, available-8)
		}
		width := min(full, available)
		left := max(16, min((stage-full)/2, stage-right-24-width))
		return [2]float32{left, width}
	})
	v.measure = func() float32 { return max(0, layout.Get()[1]-56) }
	ui.Box().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
		ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0),
			style.Left(func() float32 { return layout.Get()[0] }), style.Width(func() float32 { return layout.Get()[1] })).Children(func() {
			v.title(name.Get)
			v.mountReader()
			v.inputRows()
			v.composerView()
		})
		ui.Show(func() bool { return s.opts.Details.Get() || panelWidth() > 0 }, func() { v.details(panelWidth) })
	})
}

// mountReader binds the mounted reader and the stage target. Ignore our own
// publications: refreshing the cursor or its task/write facts must not reveal
// a stop the user has scrolled away from.
func (v *conversationView) mountReader() {
	a, s := v.a, v.slot
	restore := ui.Untrack(func() ReaderStop { return a.Target(StageRegion).Stop })
	if s.assistant {
		// Assistant has a separate reader position, not a workspace item.
		restore = ReaderStop{}
		if p := s.nav.byRef[v.ref]; p != nil && s.nav.Paused() {
			restore = p.cursor.Peek()
		}
	}
	var published Target
	publish := func(t Target) {
		published = t
		a.SetTarget(StageRegion, t)
	}
	var anchor func(ReaderPin, ui.Element)
	if s.opts.RegisterHint != nil {
		anchor = v.readerAnchor
	}
	markdown := func(row ReaderMarkdown) { v.markdown(row) }
	r := MountConversationReader(a.Model, v.ref, &s.nav, ReaderOptions{
		Variant: v.variant, Measure: v.measure, MotionEnabled: a.motion, Now: s.opts.Now, InColumn: true,
		Markdown: markdown, StreamMarkdown: markdown,
		CursorActive: v.transcriptCursorActive,
		OnPress:      v.focusReader, OnAnchor: anchor,
		OnSelect: func(p ReaderPin) {
			publish(ui.Untrack(func() Target { return v.targetFor(p.Stop) }))
		},
		ContinueWhy: func(task client.TaskID) string { return v.whyRun("conv.continue", task) },
		OnAction:    v.readerAction,
	})
	v.reader = r
	r.Restore(restore)
	if s.assistant {
		v.keepAssistantPosition(r, restore)
	}
	// OnSelect publishes during the input action for jump capture. The cursor
	// watch also publishes implicit follow and task/write changes without input.
	ui.Watch(func() Target { return a.Target(StageRegion) }, func(t, _ Target) {
		if !v.historyActive() && t != published && t.Conv == v.ref && r.Land(t.Stop) {
			publish(ui.Untrack(func() Target { return v.targetFor(t.Stop) }))
		}
	})
	ui.Watch(func() Target {
		if v.historyActive() {
			return Target{}
		}
		return v.targetFor(r.Cursor().Stop)
	}, func(t, _ Target) { publish(t) })
}

func (s *conversationSlot) header(a *App, route Route) {
	type action struct {
		state client.RunState
		task  client.TaskID
	}
	state := a.Model.Select(func(m *client.Model) action {
		run := conversationIn(m.Open, route.Conversation).Live
		return action{run.State, run.Task}
	})
	ui.DynamicOn(state.Get, func(state action) {
		switch state.state {
		case client.Running:
			el := a.Chip("conv.stop", ChipOptions{Label: "stop"})
			s.headerAnchor(a, route, state.task, el)
		case client.Failed, client.Stopped:
			el := a.Chip("conv.continue", ChipOptions{Label: "continue"})
			s.headerAnchor(a, route, state.task, el)
		}
	})
}

func (s *conversationSlot) headerAnchor(a *App, route Route, task client.TaskID, el ui.Element) {
	if register := s.opts.RegisterHint; register != nil {
		t := Target{Project: route.Conversation.Project, Conv: route.Conversation, Task: task}
		hintCursor(a, t, el)
		register(a, StageRegion, t, el)
	}
}

func (v *conversationView) readerAnchor(pin ReaderPin, el ui.Element) {
	t := Target{Conv: pin.Ref, Entry: pin.Stop.Entry, Call: pin.Stop.Call, Stop: pin.Stop}
	if !v.slot.assistant {
		t.Project = pin.Ref.Project
	}
	v.registerHint(t, el)
}

func (v *conversationView) registerHint(t Target, el ui.Element) {
	if register := v.slot.opts.RegisterHint; register != nil {
		if !t.Stop.selectable() {
			hintCursor(v.a, t, el)
		}
		register(v.a, StageRegion, t, el)
	}
}

func (v *conversationView) title(name func() conversations.Label) {
	a := v.a
	ui.Column().Style(style.PaddingLeft(40), style.PaddingRight(16), style.PaddingTop(28), style.PaddingBottom(24), style.Gap(4), style.Shrink(0)).Children(func() {
		ui.Text(func() string {
			l := name()
			return readerConversationTitle(l.Text, l.Muted)
		}).Style(Type("title.page").Style(), style.SingleLine(true), style.TextColor(func() style.Color {
			if name().Muted {
				return a.Color("fg.muted")
			}
			return a.Color("state.attn")
		})).Unselectable()
		ui.Row().Style(style.Align(style.Center), style.Gap(7)).Children(func() {
			ui.Show(func() bool { return v.facts.Get().run.State == client.Running }, func() { a.text("▶", "ui.small", "state.stale").Unselectable() })
			ui.Show(func() bool { return v.facts.Get().run.State == client.Failed }, func() { a.text("×", "ui.small", "state.blocked").Unselectable() })
			ui.Text(v.stateCopy).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")), style.SingleLine(true), style.MinWidth(0), style.Shrink(1)).Unselectable()
			ui.Show(func() bool { return v.facts.Get().owner.Present }, func() {
				ui.DynamicOn(func() client.Owner { return v.facts.Get().owner }, func(o client.Owner) {
					el := ui.Button(fmt.Sprintf("· owned by #%d", o.Conv)).
						Style(Type("ui.small").Style(), style.TextColor(a.paint("kind.literal")), style.Background(style.Color{}), style.Padding(0)).
						OnClick(func() { v.goOwner() })
					v.registerHint(Target{Project: v.ref.Project, Conv: client.ConvRef{Project: v.ref.Project, ID: o.Conv}}, el)
				})
			})
			ui.Spacer()
			ui.Button(func() string {
				if v.slot.opts.Details.Get() {
					return "details ‹"
				}
				return "details ›"
			}).
				Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")), style.Background(style.Color{}), style.Padding(0), style.Shrink(0)).
				Disabled(func() bool { return !v.readerActive() }).DimDisabled(false).OnClick(v.toggleDetails)
		})
	})
}

func (v *conversationView) stateCopy() string {
	f := v.facts.Get()
	if f.refusal.Code != "" {
		return "conversation unavailable · " + content.Plain(f.refusal.Code)
	}
	if !f.seen.Present {
		return "Nothing received from this conversation yet"
	}
	state := string(f.run.State)
	if state == "" {
		state = "Run state unknown"
	}
	if f.run.State == client.Failed {
		state = "run failed"
		if f.run.Reason != "" {
			state += " · " + content.Plain(f.run.Reason)
		}
	}
	if model := shortConversationModel(f.agent.Model); model != "" {
		state += " · " + model
	}
	if f.run.State == client.Running {
		state += fmt.Sprintf(" · turn %d", f.run.Turns)
	}
	if !f.live {
		state += " · as of " + time.UnixMilli(f.seen.Millis).Format("15:04")
	}
	return state
}

func shortConversationModel(id client.ModelID) string {
	x := string(id)
	if _, short, ok := strings.Cut(x, "/"); ok {
		x = short
	}
	return content.Plain(x)
}

func (v *conversationView) targetFor(stop ReaderStop) Target {
	t := Target{Conv: v.ref, Entry: stop.Entry, Call: stop.Call, Stop: stop, Task: v.facts.Get().run.Task, Write: v.write.Get().ID}
	if !v.slot.assistant {
		t.Project = v.ref.Project
	}
	return t
}

func (v *conversationView) transcriptCursorActive() bool {
	return v.readerActive() && v.a.Target(StageRegion).Stop.selectable()
}

func (v *conversationView) readerActive() bool {
	return v.a.CursorActive(StageRegion) && !v.composing.Get() && !v.historyActive()
}

func (v *conversationView) readerAction(action ReaderAction) {
	if v.slot.current != v || v.historyActive() || action.Pin.Ref != v.ref {
		return
	}
	switch action.Kind {
	case ReaderOlder:
		v.slot.opts.Client.Older(v.ref)
	case ReaderLoadEntry:
		m := v.a.Model.Peek()
		switch {
		case m.Authorization.Code != "" || m.Link.State == client.Revoked:
			v.a.Say("Not authorized to load this entry")
		case m.Link.State == client.Offline:
			v.a.Say("Reconnect to load this entry")
		default:
			// The pin names the viewed conversation, including for forked entries.
			v.slot.opts.Client.LoadEntry(action.Pin.Ref, action.Pin.Stop.Entry)
		}
	case ReaderContinue:
		if !v.readerActive() {
			return
		}
		if why := v.whyRun("conv.continue", action.Task); why != "" {
			v.a.Say(why)
			return
		}
		v.sendWrite(client.Continue{Conv: v.ref})
	}
}

func (v *conversationView) sendWrite(w client.Write) bool {
	if _, err := v.slot.opts.Client.Send(w); err != nil {
		v.a.Say(err.Error())
		return false
	}
	return true
}
