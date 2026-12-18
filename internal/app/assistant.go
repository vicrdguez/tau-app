package app

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

// Match the reader's content inset: 8 DIP of InColumn padding, then
// the speaker gutter. This is inside the stage's 16 DIP outer margin.
const assistantColumnInset = 8 + assistantGutter

// AssistantScreen owns Stage for the server-wide, text-only conversation.
// Unlike an ordinary conversation, its address is resolved on entry rather
// than carried in a route. Keep one screen value per paired shell.
func AssistantScreen(o ConversationOptions) Screen {
	if o.Client == nil || o.Drafts == nil {
		panic("AssistantScreen requires the paired client and draft store")
	}
	o.Attachments = nil
	s := &conversationSlot{opts: o, assistant: true, historyOpen: ui.NewSignal(false)}
	return s.screen(s.mountAssistant, s.assistantHistoryHeader)
}

func (s *conversationSlot) mountAssistant(a *App, _ Route) {
	s.watchStage(a, s.opts.Client.ShowServerChat)
	ref := a.Model.Select(func(m *client.Model) client.ConvRef { return m.ServerChat.Ref })
	width := ui.NewMemo(func() float32 {
		measure := float32(assistantMeasure)
		if s.opts.Measure != nil {
			measure = min(measure, s.opts.Measure(a))
		}
		return min(max(0, a.StageWidth()-32), measure+2*assistantColumnInset)
	})
	gutter := func() float32 { return assistantColumnInset }
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Center), style.Background(a.paint("surface.read"))).Children(func() {
		ui.Column().Style(style.Width(width.Get), style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
			s.assistantNotice(a, gutter)
			ui.DynamicOn(ref.Get, func(ref client.ConvRef) {
				if !ref.IsServerChat() || ref.ID == 0 {
					return
				}
				v := s.mountView(a, ref)
				v.measure = func() float32 { return max(0, width.Get()-2*gutter()) }
				v.assistantBody(gutter)
			})
		})
	})
}

func assistantWelcome(m *client.Model, ref client.ConvRef) bool {
	if m.ServerChat.Phase != client.ServerChatAvailable || m.ServerChat.Ref != ref || m.Authorization.Code != "" || m.Link.State == client.Revoked {
		return false
	}
	c := conversationIn(m.Open, ref)
	if !c.StreamLive || !c.ReceivedAt.Present || !c.OlderDone || c.OlderPending || c.OlderError != "" || c.Gap != (client.Gap{}) ||
		len(c.Entries)+len(c.Blocks)+len(c.Tail)+len(c.Queue)+len(c.Tools) != 0 || c.Live.Writing ||
		c.Live.State == client.Running || c.Live.State == client.Failed || c.Live.State == client.Stopped {
		return false
	}
	return !slices.ContainsFunc(m.Outbox, func(p client.Pending) bool { return p.Conv == ref && p.Kind == "input" })
}

func (v *conversationView) assistantBody(gutter func() float32) {
	welcome := v.a.Model.Select(func(m *client.Model) bool { return assistantWelcome(m, v.ref) })
	ui.OnCleanup(func() { v.slot.historyOpen.Set(false) })
	ui.Column().Style(style.Grow(1), style.MinHeight(0)).Hidden(v.historyActive).Children(func() {
		v.assistantChat(gutter, welcome.Get)
	})
	ui.Show(v.historyActive, func() { v.mountAssistantHistory(gutter) })
	ui.Watch(welcome.Get, func(welcome, _ bool) {
		if welcome && v.historyActive() {
			v.closeAssistantHistory(0)
		}
	})
}

func (v *conversationView) assistantChat(gutter func() float32, welcome func() bool) {
	a := v.a
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.PaddingBottom(28)).Children(func() {
		ui.Show(welcome, func() {
			ui.Spacer()
			// Allow the hero to scroll in a short window before the composer
			// or its controls disappear. It takes its natural height otherwise.
			ui.ScrollView().Style(style.Shrink(1), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Align(style.Center), style.Gap(24), style.Padding(10, 4, 32)).Children(func() {
					assistantMark(a.theme.Get, 154, func() bool { return false })
					t := Type("prose")
					t.Size, t.Line, t.Weight = 39, 48, 300
					ui.Text("What’s on your mind?").Style(t.Style(), style.TextColor(a.paint("fg.default")), style.TextAlign(style.Center)).Role(ui.RoleHeading).Unselectable()
				})
			})
		})
		ui.Show(func() bool { return !welcome() }, func() {
			v.mountReader()
			ui.OnCleanup(func() {
				v.leaveVisual()
				v.reader = nil
			})
			v.mountInputRows(gutter)
		})
		v.assistantComposer(gutter, welcome)
		ui.Show(welcome, func() {
			ui.Column().Style(style.Align(style.Center), style.Gap(16), style.PaddingTop(18), style.PaddingX(gutter), style.Shrink(0)).Children(func() {
				ui.Text("All paired devices share this chat. Tau can edit files and run commands as the server account.").
					Style(Type("ui").Style(), style.FontSize(14), style.FontWeight(300), style.TextColor(a.paint("fg.muted")), style.TextAlign(style.Center)).Unselectable()
				ui.Row().Style(style.Wrap(true), style.Justify(style.Center), style.Align(style.Center), style.Gap(16)).Children(func() {
					v.assistantExample("What needs me across projects?")
					v.assistantExample("Why do walks help me think?")
				})
			})
			ui.Spacer()
		})
	})
}

// Remember a reading anchor, not just the keyboard cursor (which may still
// be at the latest reply after a wheel scroll). Following the end stores no
// anchor, so new replies received while away become the initial view.
func (v *conversationView) keepAssistantPosition(r *ConversationReader, restore ReaderStop) {
	if restore.selectable() && !r.HasStop(restore) {
		ui.Watch(func() bool {
			return r.nav.paused.Get() && r.position.cursor.Get() == restore && r.HasStop(restore)
		}, func(ok, _ bool) {
			if ok {
				r.Restore(restore)
			}
		})
	}
	ui.OnCleanup(func() {
		if r.AtEnd() && !r.nav.Paused() {
			r.position.cursor.Set(ReaderStop{})
			return
		}
		first, last := r.list.Visible()
		rows := r.visible.Peek()
		for i := max(0, first); i < min(last, len(rows)); i++ {
			if stop := rows[i].Key; stop.selectable() {
				r.nav.paused.Set(true)
				r.position.cursor.Set(stop)
				break
			}
		}
	})
}

func (s *conversationSlot) assistantNotice(a *App, gutter func() float32) {
	type notice struct {
		text  string
		retry bool
	}
	state := a.Model.Select(func(m *client.Model) notice {
		chat := m.ServerChat
		c := conversationIn(m.Open, chat.Ref)
		switch {
		case m.Link.State == client.Revoked:
			return notice{text: "Device access revoked · Tau Assistant is read-only"}
		case m.Authorization.Code != "":
			return notice{text: "Tau Assistant is read-only · " + assistantRefusal(m.Authorization)}
		case chat.Phase == client.ServerChatUpdateRequired:
			return notice{text: "Update the server to use Tau Assistant."}
		case m.Link.State == client.Offline || m.Link.State == client.Retrying:
			if m.CanSendServerChatInput() {
				return notice{text: "Offline · new messages will wait in Outbox"}
			}
			return notice{text: "Offline · sending is unavailable"}
		case chat.Phase == client.ServerChatError:
			reason := chat.Message
			if reason == "" {
				reason = assistantRefusal(chat.Refusal)
			}
			return notice{text: "Could not open Tau Assistant · " + content.Plain(reason), retry: true}
		case c.StreamRefusal.Code != "":
			return notice{text: "Tau Assistant stream unavailable · " + assistantRefusal(c.StreamRefusal), retry: true}
		case chat.Phase == client.ServerChatLoading && !chat.Ref.IsServerChat(), chat.Phase == client.ServerChatDormant:
			return notice{text: "Opening Tau Assistant…"}
		case !c.ReceivedAt.Present:
			return notice{text: "Waiting for the shared chat…"}
		case !c.StreamLive:
			return notice{text: "Tau Assistant stream is down · read-only", retry: true}
		case chat.Phase == client.ServerChatLoading || chat.ModelStatus == client.ServerChatModelReady && !m.ServerChatInputReady():
			return notice{text: "Checking the shared model…"}
		}
		return notice{}
	})
	ui.Show(func() bool { return state.Get().text != "" }, func() {
		ui.Row().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.PaddingX(gutter), style.PaddingY(10), style.Shrink(0)).Children(func() {
			ui.Text(func() string { return state.Get().text }).Role(ui.RoleStatus).Unselectable().
				Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")), style.Shrink(1), style.MinWidth(0))
			ui.Show(func() bool { return state.Get().retry }, func() {
				ui.Button("Retry chat").OnClick(s.opts.Client.ShowServerChat)
			})
		})
	})
}

func assistantRefusal(r client.Refusal) string {
	if r.Message != "" {
		return content.Plain(r.Message)
	}
	return content.Plain(r.Code)
}
