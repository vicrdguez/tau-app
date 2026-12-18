package main

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

func writeByID(m client.Model, id client.WriteID) client.Pending {
	if id != "" {
		for _, p := range m.Outbox {
			if p.ID == id {
				return p
			}
		}
	}
	return client.Pending{}
}

func workRows(outbox []client.Pending, ref client.ConvRef) []client.Pending {
	var rows []client.Pending
	for _, p := range outbox {
		switch p.Kind {
		case "input":
			if p.State != client.WriteDone && (ref.ID == 0 || p.Conv == ref) {
				rows = append(rows, p)
			}
		case "create":
			if ref.ID == 0 && (p.State != client.WriteDone || p.Started.ID != 0) {
				rows = append(rows, p)
			}
		}
	}
	slices.Reverse(rows)
	return rows
}

func startRefusal(p client.Pending) string {
	if p.Refusal.Code == "options_invalid" {
		return "Start refused. " + workflowProblem(p.OptionProblem)
	}
	return "Start refused: " + refusalText(p)
}

func refusalText(p client.Pending) string {
	return content.Plain(cmp.Or(p.Refusal.Message, p.Refusal.Code, "The server declined this write."))
}

func inputStatus(p client.Pending) string {
	switch p.State {
	case client.WriteWaiting:
		return "Message waiting for a connection"
	case client.WriteSending:
		return "Sending message…"
	case client.WriteUnknown:
		return "No reply to message. Check the conversation before retrying."
	case client.WriteRefused:
		return "Message refused: " + refusalText(p)
	case client.WriteDone:
		if p.Queued {
			return "Queued"
		}
		return "Message accepted"
	}
	return ""
}

type writeActivityRoute struct{ ref client.ConvRef }

func (r writeActivityRoute) view(a *app) {
	rows := a.model.SelectFunc(func(m *client.Model) []client.Pending { return workRows(m.Outbox, r.ref) }, slices.Equal)
	owner := a.page.Peek()
	phoneScreen(func() { workBar(a, "Recent writes") }, func() {
		ui.For(rows.Get, func(p client.Pending) client.WriteID { return p.ID }, func(p client.Pending) {
			if p.Kind == "input" || p.Started.ID != 0 {
				ref := p.Conv
				if p.Started.ID != 0 {
					ref = p.Started
				}
				ui.Text(conversationRef(ref)).Style(metaText)
				if p.Kind == "input" {
					noticeText(inputStatus(p))
					if in, ok := p.InputDraft(); ok && in.Text != "" {
						ui.Text(in.Text).Style(style.Width(style.Fill), style.Padding(4, 8), style.Background(style.Palette.Surface))
					}
				} else {
					noticeText("Conversation created")
				}
				workLink("Check conversation", func() {
					if a.page.Peek() == owner && writeByID(a.model.Peek(), p.ID).ID == p.ID {
						a.open(conversationRoute{ref: ref, input: p.ID})
					}
				})
			} else {
				ui.Text("Project: " + string(p.Conv.Project)).Style(metaText)
				switch p.State {
				case client.WriteUnknown:
					noticeText("No reply to start. Check this project for an empty conversation.")
					workLink("Check project", func() {
						if a.page.Peek() == owner && writeByID(a.model.Peek(), p.ID).State == client.WriteUnknown {
							a.open(startCheckRoute{p.Conv.Project, p.ID})
						}
					})
				case client.WriteRefused:
					errorLine(startRefusal(p))
				default:
					noticeText("Creating conversation…")
				}
			}
			ui.Box().Style(line)
		})
		ui.Show(func() bool { return len(rows.Get()) == 0 }, func() { noticeText("No recent writes to check.") })
	}, nil)
}

type startCheckRoute struct {
	project client.ProjectID
	id      client.WriteID
}

func (r startCheckRoute) view(a *app) {
	owner := a.page.Peek()
	rows := a.model.SelectFunc(func(m *client.Model) []client.ConvRow {
		var list []client.ConvRow
		for _, c := range m.Conversations {
			if c.Ref.Project == r.project {
				list = append(list, c)
			}
		}
		return list
	}, slices.Equal)
	baseline := ui.NewSignal[*int64](nil)
	cancel := ui.Current().After(0, func() {
		if a.page.Peek() == owner && a.client != nil {
			// Sample at dispatch, not mount: an earlier read may have landed
			// while this callback was queued. The refresh cancels any still in flight.
			m := a.model.Peek()
			after := max(startProject(&m, r.project).ConversationsAt.Millis, writeByID(m, r.id).At.Millis)
			a.client.RefreshConversations(r.project)
			baseline.Set(&after)
		}
	})
	ui.OnCleanup(cancel)
	fresh := ui.NewMemo(func() bool {
		after := baseline.Get()
		m := a.model.Get()
		at := startProject(&m, r.project).ConversationsAt
		return after != nil && at.Present && at.Millis > *after
	})
	current := a.model.Select(func(m *client.Model) bool { return m.ConversationsCurrent(r.project) })
	ready := a.model.Select((*client.Model).WriteReady)
	failure := ui.NewSignal("")
	phoneScreen(func() { workBar(a, "Check project") }, func() {
		ui.Text("Project: " + string(r.project)).Style(metaText)
		noticeText("Look for a new or empty conversation. If one was created, open it and continue there instead of starting again.")
		ui.Show(func() bool { return !fresh.Get() }, func() {
			noticeText("Waiting for a refreshed conversation list. The list below may be too old to show this start.")
		})
		ui.Dynamic(func() {
			if !ready.Get() {
				noticeText("Not live. This list shows last received conversations.")
			} else if fresh.Get() && !current.Get() {
				noticeText("Conversations aren't up to date.")
			}
		})
		ui.For(rows.Get, func(c client.ConvRow) client.ConvRef { return c.Ref }, func(c client.ConvRow) {
			label := fmt.Sprintf("Conversation %s #%d", c.Ref.Project, c.Ref.ID)
			summaryRow(label, cmp.Or(content.Plain(c.Name), fmt.Sprintf("Conversation #%d", c.Ref.ID)), fmt.Sprintf("#%d", c.Ref.ID), "", c.State,
				func() { a.open(conversationRoute{ref: c.Ref}) })
		})
		ui.DynamicOn(failure.Get, func(s string) {
			if s != "" {
				errorLine(s)
			}
		})
	}, func() {
		workAccent("I checked · allow another start", func() {
			m := a.model.Peek()
			p := writeByID(m, r.id)
			if a.page.Peek() != owner || a.client == nil || !a.active.Peek() || !m.WriteReady() || !fresh.Peek() ||
				p.Kind != "create" || p.Conv.Project != r.project || p.State != client.WriteUnknown {
				return
			}
			if err := a.client.Forget(r.id); err != nil {
				failure.Set(err.Error())
				return
			}
			a.back()
		}).Disabled(func() bool { return !a.active.Get() || !ready.Get() || !fresh.Get() }).Children(func() {
			ui.Text("I checked · allow another start")
		})
	})
}

func workBar(a *app, title string) {
	phoneBar(func() {
		phoneButton("Back", a.back).Children(func() { ui.Text("‹").Style(style.FontSize(24)) })
		ui.Text(title).Role(ui.RoleHeading).Style(style.FontSize(19), style.FontWeight(style.Semibold), style.MinWidth(0))
	})
}

func workAccent(label string, action func()) ui.Element {
	return phoneButton(label, action).Style(style.Padding(0, 12), style.Background(style.Palette.Accent),
		style.TextColor(style.Palette.AccentText), style.FontWeight(style.Semibold),
		style.Hover(style.Background(style.Palette.AccentHover)), style.Pressed(style.Background(style.Palette.AccentPressed)))
}

func workLink(label string, action func()) ui.Element {
	return phoneButton(label, action).Style(style.Padding(0, 6), style.Justify(style.Start)).Children(func() {
		ui.Text(label).Style(metaText, style.TextColor(style.Palette.Accent))
	})
}

func workChoiceRow(label string, detail func() string, action func()) {
	phoneButton(label, action).Style(style.Width(style.Fill), style.MinHeight(54), style.Padding(0, 4), style.Justify(style.Start)).Children(func() {
		if label == "Start with" {
			ui.Text(label).Style(metaText, style.NoShrink(true))
		}
		text := ui.Text(detail).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		if label == "Start with" {
			text.Style(style.TextAlign(style.End))
		}
		ui.Text("⌄").Style(metaText).AccessHidden(true)
	})
	ui.Box().Style(line)
}
