package main

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

type composerView struct {
	ready    bool
	mode     client.InputMode
	row      client.Pending
	first    client.Pending
	blocking bool
	more     bool
	problem  string
}

func readComposer(m *client.Model, ref client.ConvRef, selected client.WriteID) composerView {
	v := composerView{ready: m.ConversationWriteReady(ref)}
	for _, c := range m.Open {
		if c.Ref == ref && c.StreamLive && c.Live.State == client.Running {
			v.mode = client.Steer
		}
	}
	var current client.Pending
	count := 0
	for _, p := range m.Outbox {
		if p.Kind != "input" || p.Conv != ref {
			continue
		}
		v.row = p
		if p.State != client.WriteDone {
			count++
			current = p
		}
		if p.State == client.WriteSending || p.State == client.WriteWaiting || p.State == client.WriteUnknown {
			v.blocking = true
		}
	}
	// A successful create normally publishes its separately owned input in
	// the same commit. A retained StartedDraft without an input row is the
	// partial-success case (also restored by the client on next launch).
	if v.row.ID == "" {
		v.first = startParent(m, ref)
		v.blocking = v.first.ID != ""
	}
	v.more = count > 1
	if current.ID != "" {
		v.row = current
	}
	if p := writeByID(*m, selected); p.Kind == "input" && p.Conv == ref {
		v.row = p
	}
	if f := m.WriteFailure; f.ID != "" && (f.ID == v.row.ID || f.ID == v.first.ID) && f.Persistence {
		v.problem = f.Message
	}
	return v
}

func startParent(m *client.Model, ref client.ConvRef) client.Pending {
	for _, p := range m.Outbox {
		if p.Kind == "create" && p.Started == ref && p.State == client.WriteDone {
			return p
		}
	}
	return client.Pending{}
}

func (a *app) composer(ref client.ConvRef, selected client.WriteID) {
	owner := a.page.Peek()
	view := a.model.Select(func(m *client.Model) composerView { return readComposer(m, ref, selected) })
	drafts, err := loadDrafts[composerDrafts](a.server, local.ComposerDrafts)
	_, initial := drafts.get(ref)
	text := ui.NewSignal(initial)
	failure := ui.NewSignal("")
	if err != nil {
		failure = ui.NewSignal("Couldn't read the saved message on this phone.")
	}
	save := func(s string) bool {
		if err := a.keepComposer(ref, s); err != nil {
			failure.Set("Couldn't save your message draft on this phone.")
			return false
		}
		initial = s
		return true
	}
	ui.Watch(text.Get, func(s, _ string) {
		if s != initial && save(s) {
			failure.Set("")
		}
	})
	current := func() bool { return a.page.Peek() == owner && a.client != nil }

	var field *ui.TextAreaElement
	ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(4, gutter, 8)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(0, 8, 4), style.Radius(8), style.BorderWidth(1),
			style.BorderColor(style.Palette.BorderStrong)).Children(func() {
			field = ui.TextAreaBase(text).Placeholder("Message Tau…")
			field.Label("Message").Style(style.Width(style.Fill), style.Height(48), style.Padding(6, 4), style.FontSize(16))
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(func() string {
					v := view.Get()
					if !v.ready || !a.active.Get() {
						return "Waiting for live conversation"
					}
					if v.mode == client.Steer {
						return "Steer the current run"
					}
					return ""
				}).Style(metaText, style.Grow(1), style.MinWidth(0))
				ui.DynamicOn(func() client.InputMode { return view.Get().mode }, func(drawn client.InputMode) {
					label := "Send"
					if drawn == client.Steer {
						label = "Steer"
					}
					workAccent(label, func() {
						m := a.model.Peek()
						v, s := readComposer(&m, ref, selected), text.Peek()
						if !current() || !a.active.Peek() || !v.ready || v.mode != drawn || field.Composing() || v.blocking || strings.TrimSpace(s) == "" {
							return
						}
						for _, p := range m.Outbox {
							if p.Conv == ref && p.CanOpenDraft {
								if in, ok := p.InputDraft(); ok && in.Text == s {
									failure.Set("Open the refused draft before sending it again.")
									return
								}
							}
						}
						if !save(s) {
							return
						}
						id, err := a.client.Send(client.InputWrite{Conv: ref, Text: s, Mode: drawn})
						if err != nil {
							failure.Set(err.Error())
							return
						}
						if id != "" && text.Peek() == s {
							// Send has saved the exact body. From now on the outbox,
							// not the field, owns it. A later receipt never edits text.
							failure.Set("")
							text.Set("")
						}
					}).Disabled(func() bool {
						v := view.Get()
						return !a.active.Get() || !v.ready || v.blocking || strings.TrimSpace(text.Get()) == ""
					}).Style(style.NoShrink(true)).Children(func() { ui.Text(label) })
				})
			})
		})
		ui.DynamicOn(view.Get, func(v composerView) {
			if v.first.ID != "" || v.row.ID != "" {
				a.inputReadback(owner, ref, selected, v, text, failure, save, field.Composing)
			}
		})
		ui.DynamicOn(failure.Get, func(s string) {
			if s != "" {
				errorLine(s)
			}
		})
	})
}
