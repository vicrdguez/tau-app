package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/edit"
	"tau/internal/keys"
)

type assistantModel struct {
	id          client.ModelID
	name        string
	unavailable bool
}

func sharedModel(m *client.Model, ref client.ConvRef) assistantModel {
	chat := m.ServerChat
	c := conversationIn(m.Open, ref)
	id := chat.Model
	if c.ReceivedAt.Present && c.Agent.Model != "" {
		id = c.Agent.Model
	}
	name := shortConversationModel(id)
	if i := slices.IndexFunc(m.Models, func(row client.ModelInfo) bool { return row.ID == id }); i >= 0 && m.Models[i].Name != "" {
		name = content.Plain(m.Models[i].Name)
	}
	return assistantModel{id, name, id == chat.Model && chat.ModelStatus == client.ServerChatModelUnavailable}
}

func (v *conversationView) assistantCurrent() bool {
	return v.a.active() == v.stage && v.slot.view(v.a, v.stage.route) == v
}

func (v *conversationView) assistantSendWhy() string {
	if v.facts.Get().canSend {
		return ""
	}
	if !v.facts.Get().authorized {
		return "Tau Assistant is read-only"
	}
	return "Sending needs a ready shared model and chat"
}

func (v *conversationView) assistantComposer(gutter func() float32, welcome func() bool) {
	a := v.a
	ui.Column().Style(style.MarginX(gutter), style.MinWidth(0), style.Shrink(0)).Children(func() {
		v.assistantWork()
		ui.Column().Style(style.Radius(20), style.BorderWidth(1), style.Padding(16, 17, 10, 21), style.Gap(8),
			style.Background(a.paint("surface.bar")), style.BorderColor(func() style.Color {
				if v.composing.Get() && a.CursorActive(StageRegion) {
					return a.Color("fg.alt")
				}
				return a.Color("border.hairline")
			})).Children(func() {
			v.mountComposerField(func() string {
				if welcome() {
					return "Ask anything…"
				}
				return "Message tau…"
			})
			ui.Row().Style(style.Align(style.Center), style.Gap(8), style.MinWidth(0), style.Height(34)).Children(func() {
				v.sharedModelControl()
				ui.Spacer()
				v.assistantSendButton()
			})
		})
	})
}

func (v *conversationView) assistantExample(text string) {
	a := v.a
	assistantButton(text, func() bool { return false }, func() {
		if !v.assistantCurrent() {
			return
		}
		f := v.composer.Peek()
		if f.mount != nil && f.mount.composition != compositionNone {
			return
		}
		f.Focus()
		before := f.syncSnapshot()
		f.leave()
		f.apply(edit.Plan{Edit: &edit.Edit{Start: 0, End: len(before.Text), Text: text},
			Selection: edit.Selection{Anchor: len(text), Head: len(text)}, Group: edit.OneGroup})
		f.BeginInsert()
	}).Style(style.Align(style.Center), style.Padding(6, 2), style.Gap(8)).Children(func() {
		a.text("↗", "ui.small", "fg.muted").AccessHidden(true)
		a.text(text, "ui", "fg.alt").Style(style.FontSize(15), style.FontWeight(300)).AccessHidden(true)
	})
}

func (v *conversationView) sharedModelControl() {
	a := v.a
	m := a.Model.Select(func(m *client.Model) assistantModel { return sharedModel(m, v.ref) })
	label := func() string {
		model := m.Get()
		if model.name == "" || model.unavailable {
			return "Choose a shared model"
		}
		return model.name
	}
	button := assistantButton(label, func() bool { return false }, func() {
		if v.assistantCurrent() {
			v.pickModel(v.stage.drawn)
		}
	}).Style(style.Align(style.Center), style.Gap(6), style.Shrink(1), style.MinWidth(0), style.Height(30))
	button.Description("The model is shared across all paired devices.").Children(func() {
		ui.Text(label).Style(Type("ui").Style(), style.FontSize(14), style.FontWeight(300), style.TextColor(a.paint("fg.muted")), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0)).AccessHidden(true)
		a.text("⌄", "ui.small", "fg.muted").AccessHidden(true)
	})
}

func (v *conversationView) assistantSendButton() {
	a := v.a
	disabled := func() bool {
		return v.assistantSendWhy() != "" || v.slot.opts.Drafts.loadErr != nil || v.draft.Get().Submission != "" ||
			strings.TrimSpace(v.composer.Get().Snapshot().Text) == ""
	}
	send := func(mode client.InputMode) {
		if v.assistantCurrent() {
			v.sendInput(mode)
		}
	}
	label := func() string {
		if v.inputModeReactive() == client.Steer {
			return "Add now"
		}
		return "Send message"
	}
	ui.Show(func() bool { return v.inputModeReactive() == client.Steer }, func() {
		assistantButton("Send after reply", disabled, func() { send(client.FollowUp) }).
			Description("Option Return · Queue this text after the current reply").
			Style(style.Align(style.Center), style.Shrink(0), style.PaddingX(4)).Children(func() {
			a.text("Send after reply", "ui.small", "fg.alt").AccessHidden(true)
		})
		a.text("Add now", "ui.small", "fg.alt").Style(style.Shrink(0)).AccessHidden(true)
	})
	ui.Show(func() bool { return v.composing.Get() && a.CursorActive(StageRegion) }, func() {
		a.text("⌘↵", "ui.small", "fg.muted").Style(style.Shrink(0)).AccessHidden(true)
	})
	assistantButton(label, disabled, func() { send(v.drawnMode) }).Description(func() string {
		if why := v.assistantSendWhy(); why != "" {
			return why
		}
		return "Command Return"
	}).Style(style.Size(33), style.Shrink(0), style.Radius(17), style.Align(style.Center), style.Justify(style.Center), style.Background(func() style.Color {
		if disabled() {
			return a.Color("surface.cursor.read")
		}
		return a.Color("fg.default")
	})).Children(func() {
		ui.Text("↑").Style(Type("ui").Style(), style.FontSize(20), style.TextColor(func() style.Color {
			if disabled() {
				return a.Color("fg.alt")
			}
			return a.Color("surface.read")
		})).AccessHidden(true)
	})
}

func (v *conversationView) assistantWork() {
	a := v.a
	model := a.Model.Select(func(m *client.Model) assistantModel { return sharedModel(m, v.ref) })
	ui.Show(func() bool { return model.Get().unavailable }, func() {
		ui.Text(func() string { return model.Get().name + " is unavailable · history and drafts are still here" }).
			Role(ui.RoleStatus).Style(Type("ui.small").Style(), style.TextColor(a.paint("state.stale")), style.PaddingBottom(7)).Unselectable()
	})
	ui.DynamicOn(func() client.RunState { return v.facts.Get().run.State }, func(state client.RunState) {
		var cmd keys.CommandID
		var label string
		switch state {
		case client.Running:
			cmd, label = "conv.stop", "Stop"
		case client.Failed, client.Stopped:
			cmd, label = "conv.continue", "Continue"
		default:
			return
		}
		why := func() string { return v.whyRun(cmd, v.facts.Get().run.Task) }
		ui.Row().Style(style.Align(style.Center), style.Justify(style.End), style.Gap(8), style.PaddingBottom(8)).Children(func() {
			ui.Show(func() bool { return why() != "" }, func() {
				ui.Text(why).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.muted")), style.Shrink(1)).Unselectable()
			})
			assistantButton(label, func() bool { return why() != "" }, func() {
				if v.assistantCurrent() {
					v.runControl(cmd, v.stage.drawn)
				}
			}).Description(why).Style(style.Shrink(0), style.Padding(4, 10), style.Radius(13),
				style.Background(a.paint("surface.raised")), style.BorderWidth(1), style.BorderColor(a.paint("border.hairline"))).Children(func() {
				a.text(label, "ui", "fg.alt").AccessHidden(true)
			})
		})
	})
	writes := a.Model.SelectFunc(func(m *client.Model) []client.Pending {
		var rows []client.Pending
		for _, p := range m.Outbox {
			if p.Conv == v.ref && p.Kind != "input" && p.State != client.WriteDone {
				rows = append(rows, p)
			}
		}
		return rows
	}, slices.Equal)
	ui.Show(func() bool { return len(writes.Get()) > 0 }, func() {
		ui.ScrollView().Style(style.MaxHeight(64)).Children(func() {
			ui.For(writes, func(p client.Pending) client.WriteID { return p.ID }, func(p client.Pending) {
				label := "Change shared model"
				if p.Kind == "continue" {
					label = "Continue"
				} else if p.Kind == "stop" {
					label = "Stop"
				}
				switch p.State {
				case client.WriteRefused:
					label += " · refused · " + assistantRefusal(p.Refusal)
				case client.WriteUnknown:
					label += " · no reply"
				case client.WriteWaiting:
					label += " · unsent"
				default:
					label += " · sending…"
				}
				a.text(label, "ui.small", "state.stale").Role(ui.RoleStatus).Unselectable()
				if p.RetryMode == client.RetryManual {
					ui.Button("Retry").Disabled(!p.CanRetry).OnClick(func() { v.retryWrite(p.ID) })
				}
			})
		})
	})
}

// Pointer clicks leave the caret where it was. Tabbed controls still take
// Enter/Space themselves instead of starting a conversation key sequence.
func assistantButton[L ui.StringValue](label L, disabled func() bool, run func()) ui.Element {
	press := func() {
		if !disabled() {
			run()
		}
	}
	return ui.ButtonBase().Label(label).KeepFocus().Disabled(disabled).DimDisabled(false).OnClick(press).
		OnKey(func(ev ui.KeyEvent) bool {
			if ev.Mods == 0 && (ev.Key == ui.KeyEnter || ev.Key == ui.KeySpace) {
				if !ev.Repeat {
					press()
				}
				return true
			}
			return false
		})
}
