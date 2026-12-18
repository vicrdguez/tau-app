package app

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

func (v *conversationView) toggleDetails() {
	d := v.slot.opts.Details
	on := !d.Peek()
	d.Set(on)
	if save := v.slot.opts.SaveDetails; save != nil {
		save(on)
	}
}

func (v *conversationView) goOwner() bool {
	if own := v.facts.Peek().owner; own.Present && own.Conv != v.ref.ID {
		return v.a.Navigate(Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: v.ref.Project, ID: own.Conv}})
	}
	return false
}

func (v *conversationView) details(width func() float32) {
	a := v.a
	mountEventDemand(a.ctx, v.slot.opts.Client, func() eventDemand {
		return eventDemand{project: v.ref.Project, active: v.slot.opts.Details.Get()}
	})
	ui.ScrollView().Role(ui.RoleRegion).Label("Conversation details").Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(0), style.Width(width),
		style.Overflow(style.Clip), style.BorderWidth(0, 0, 0, 1), style.BorderColor(a.paint("border.hairline"))).Children(func() {
		ui.Column().Style(style.Width(239), style.Padding(28, 24), style.Gap(12)).Children(func() {
			a.text("Settings", "group", "fg.alt")
			model := a.Model.Select(func(m *client.Model) string {
				id := conversationIn(m.Open, v.ref).Agent.Model
				for _, model := range m.Models {
					if model.ID == id && model.Name != "" {
						return content.Plain(string(id)) + " · " + content.Plain(model.Name)
					}
				}
				return content.Plain(string(id))
			})
			v.detailFact("model", model.Get)
			v.detailFact("thinking", func() string {
				if level := v.facts.Get().agent.Thinking; level != "" {
					return content.Plain(level)
				}
				return "model default"
			})
			tools := a.Model.Select(func(m *client.Model) string { return conversationTools(conversationIn(m.Open, v.ref)) })
			v.detailFact("tools", tools.Get)
			v.detailFact("cwd", func() string {
				if cwd := v.facts.Get().agent.Workdir; cwd != "" {
					return "…/" + content.Plain(path.Base(cwd))
				}
				return ""
			})
			warning := a.Model.Select(func(m *client.Model) string { return conversationWorkflowWarning(m, v.ref) })
			ui.Show(func() bool { return warning.Get() != "" }, func() {
				ui.Text(warning.Get).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.muted")))
			})
			decisions := a.Model.SelectFunc(func(m *client.Model) []client.Decision {
				var ds []client.Decision
				for _, d := range m.Inbox {
					if d.Conv == v.ref {
						ds = append(ds, d)
					}
				}
				return ds
			}, slices.Equal)
			ui.Show(func() bool { return len(decisions.Get()) != 0 }, func() {
				a.text("Decisions", "group", "fg.alt")
				ui.For(decisions, func(d client.Decision) client.DecisionRef { return d.Ref }, func(d client.Decision) {
					v.detailLink("◆ "+content.Plain(d.Title)+" "+content.Plain(string(d.Ref.ID)), Target{Conv: v.ref, Decision: d.Ref}, func() {
						a.Navigate(Route{Kind: RouteDecision, Decision: d.Ref})
					})
				})
			})
			events := a.Model.SelectFunc(func(m *client.Model) []conversationEvent { return conversationEvents(m, v.ref) }, slices.Equal)
			current := a.Model.Select(func(m *client.Model) bool { return m.EventsCurrent(v.ref.Project) })
			ui.Show(func() bool { return len(events.Get()) != 0 || !current.Get() }, func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
					a.text("Events", "group", "fg.alt")
					ui.Text(func() string {
						if current.Get() {
							return ""
						}
						if len(events.Get()) > 0 {
							return activityStale
						}
						return "Waiting for events"
					}).Role(ui.RoleStatus).Style(Type("ui.small").Style(), style.TextColor(a.paint("state.stale")))
				})
				ui.For(events, func(e conversationEvent) client.EntryID { return e.id }, func(e conversationEvent) {
					stamp := ""
					if e.at.Present {
						stamp = time.UnixMilli(e.at.Millis).Format("15:04") + "  "
					}
					v.detailLink(stamp+content.Plain(e.text), Target{Conv: v.ref, Entry: e.id}, func() { v.inspectText("Event", e.text, a.Target(StageRegion)) })
				})
			})
		})
	})
}

func (v *conversationView) detailFact(label string, value func() string) {
	ui.Show(func() bool { return value() != "" }, func() {
		ui.Column().Children(func() {
			v.a.text(label, "ui.small", "state.stale")
			ui.Text(value).Style(Type("ui.small").Style(), style.SingleLine(true), style.TextColor(v.a.paint("fg.default")))
		})
	})
}

func (v *conversationView) detailLink(label string, target Target, run func()) {
	el := ui.Button(label).Style(Type("ui.small").Style(), style.SingleLine(true), style.Padding(0), style.Background(style.Color{}), style.TextColor(v.a.paint("kind.link"))).OnClick(run)
	v.registerHint(target, el)
}

func conversationTools(c client.Conv) string {
	var only, add, remove []string
	for _, r := range c.Settings {
		if r.IsTool {
			continue
		}
		switch r.Kind {
		case client.Selected:
			only = append(only, content.Plain(r.Name))
		case client.Added:
			add = append(add, content.Plain(r.Name))
		case client.Removed:
			remove = append(remove, content.Plain(r.Name))
		}
	}
	if c.Agent.Extensions == client.SelectionOnly {
		if len(only) == 0 {
			return "none"
		}
		return "only " + strings.Join(only, ", ")
	}
	out := "project default"
	if len(add) > 0 {
		out += " + " + strings.Join(add, ", ")
	}
	if len(remove) > 0 {
		out += " − " + strings.Join(remove, ", ")
	}
	return out
}

func conversationWorkflowWarning(m *client.Model, ref client.ConvRef) string {
	c := conversationIn(m.Open, ref)
	for _, ext := range c.Settings {
		if ext.IsTool || ext.Kind == client.Removed {
			continue
		}
		if slices.ContainsFunc(m.Extensions, func(row client.Extension) bool { return row.ID == client.ExtensionID(ext.Name) && row.Workflow }) {
			return fmt.Sprintf("%s may set the model again when it next sends work here", content.Plain(ext.Name))
		}
	}
	return ""
}

type conversationEvent struct {
	id   client.EntryID
	at   client.Stamp
	text string
}

func conversationEvents(m *client.Model, ref client.ConvRef) []conversationEvent {
	var events []conversationEvent
	for _, p := range m.Projects {
		if p.ID != ref.Project {
			continue
		}
		for i := len(p.Timeline.Entries) - 1; i >= 0 && len(events) < 5; i-- {
			e := p.Timeline.Entries[i]
			if e.Kind != client.Record || e.Related != ref {
				continue
			}
			for _, b := range p.Timeline.Blocks {
				if b.Entry == e.ID && b.Kind == client.TextBlock {
					events = append(events, conversationEvent{e.ID, e.At, b.Text})
					break
				}
			}
		}
		break
	}
	return events
}
