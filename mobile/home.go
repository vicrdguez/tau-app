package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

func (a *app) home() {
	phoneScreen(func() {
		phoneBar(func() {
			ui.Image(a.homeWordmark).Label("Tau").Style(style.Width(62), style.Height(22), style.NoShrink(true), style.TextColor(style.Palette.Text))
			spacer()
			status := func() {
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.NoShrink(true),
					style.Background(func() style.Color {
						if a.active.Get() && a.model.Get().Link.State == client.LiveLink {
							return style.Palette.Success
						}
						return style.Palette.TextMuted
					}))
				ui.Text(a.linkLabel).Style(metaText, style.SingleLine(true))
			}
			if a.rePair != nil {
				phoneButton("Connection settings", a.rePair).Children(status)
			} else {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(status)
			}
			phoneButton("Theme", func() { a.showPicker(themePicker) }).Children(func() {
				ui.Icon(func() *ui.SVG {
					if phoneThemes[a.theme.Get()].Dark {
						return sun
					}
					return moon
				}).Style(style.Width(20), style.Height(20)).AccessHidden(true)
			})
		})
	}, func() {
		if a.updates != nil {
			a.updates.homeEntry(func() { a.open(updatesRoute{}) })
		}
		ui.DynamicOn(a.settingsError.Get, func(msg string) {
			if msg != "" {
				errorLine(msg)
			}
		})
		ui.DynamicOn(a.connectionProblem, func(msg string) {
			if msg != "" {
				errorLine(msg)
				if a.rePair != nil {
					phoneButton("Re-pair", a.rePair).Style(style.Justify(style.Start)).Children(func() { ui.Text("Re-pair ›") })
				}
			}
		})
		a.needsYou()
		a.pendingAnswers()
		a.conversations()
	}, func() {
		phoneButton("New conversation", func() {
			if a.active.Peek() && a.project.Peek() != "" {
				a.open(startRoute{project: a.project.Peek()})
			}
		}).Disabled(func() bool { return !a.active.Get() || a.project.Get() == "" }).
			Style(style.Width(style.Fill), style.MinHeight(52), style.Background(style.Palette.Accent),
				style.TextColor(style.Palette.AccentText), style.FontWeight(style.Semibold),
				style.Hover(style.Background(style.Palette.AccentHover)), style.Pressed(style.Background(style.Palette.AccentPressed))).
			Children(func() {
				ui.Text("+").Style(style.FontSize(22), style.FontWeight(style.Light)).AccessHidden(true)
				ui.Text("New conversation").Style(style.SingleLine(true))
			})
	})
}

func (a *app) homeWordmark() ui.ImageSource {
	switch a.theme.Get() {
	case "ember", "ember-soft":
		return wordmarkCoralDark
	case "ember-light":
		return wordmarkCoralLight
	default:
		return wordmark
	}
}

func (a *app) linkLabel() string {
	if a.demo {
		return "Demo"
	}
	if !a.foreground.Get() {
		return "Paused"
	}
	m := a.model.Get()
	if m.Authorization.Code != "" && m.Link.State != client.Revoked {
		return "Refused"
	}
	switch m.Link.State {
	case client.LiveLink:
		if !a.active.Get() {
			return "Refreshing"
		}
		return "Connected"
	case client.Retrying:
		return "Reconnecting"
	case client.Offline:
		return "Offline"
	case client.Revoked:
		return "Access revoked"
	default:
		return "Connecting"
	}
}

func (a *app) connectionProblem() string {
	m := a.model.Get()
	if m.Link.State == client.Revoked {
		return "The server revoked this phone's access. Get a device code with a new name to pair again."
	}
	if m.Authorization.Code != "" {
		return "The server refused this phone's connection. Check its address and device access, or re-pair with a new code."
	}
	if m.Link.State == client.Offline {
		return "Tau is offline. Check the server and this phone's connection to your tailnet."
	}
	for _, n := range m.Notices {
		if n.Project != "" {
			continue
		}
		switch n.Code {
		case "handshake":
			return "Couldn't connect to Tau. Check the address, server and your connection."
		case "stream-refused", "stream-cut", "stream-failed", "stream-keeps-failing", "stopping":
			if !m.InboxLive() {
				return "Requests aren't up to date."
			}
		}
	}
	return ""
}

func (a *app) needsYou() {
	requests := ui.NewMemoFunc(func() []client.Decision { return a.model.Get().Inbox }, slices.Equal)
	live := ui.NewMemo(func() bool {
		m := a.model.Get()
		return m.InboxLive()
	})
	ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
		ui.Row().Style(style.Gap(9), style.Align(style.Center), style.Padding(0, 0, 4)).Children(func() {
			titleText("Needs you")
			ui.Dynamic(func() {
				if count := len(requests.Get()); live.Get() || count != 0 {
					ui.Textf("%d", count).Style(metaText, style.Background(style.Palette.Surface), style.Padding(3, 7), style.Radius(6))
				}
			})
		})
		ui.Dynamic(func() {
			items := requests.Get()
			if len(items) == 0 {
				if live.Get() {
					noticeText("No requests need you right now.")
				} else {
					noticeText("Waiting for requests…")
				}
				return
			}
			ordered := slices.Clone(items)
			slices.SortStableFunc(ordered, func(a, b client.Decision) int {
				return cmp.Compare(b.RequestedAt.Millis, a.RequestedAt.Millis)
			})
			for i, d := range ordered {
				if i != 0 {
					ui.Box().Style(line)
				}
				title := d.Title
				if title == "" {
					title = "Open request"
				}
				meta := conversationRef(d.Conv)
				// Some workflows use one title for several requests in the same conversation.
				if slices.ContainsFunc(items, func(other client.Decision) bool {
					return other.Ref != d.Ref && other.Conv == d.Conv && other.Title == d.Title
				}) {
					meta += " · " + string(d.Subject)
				}
				label := title + ", " + strings.Replace(meta, " · ", " ", 1)
				summaryRow(label, title, meta, "◇", "", func() { a.open(decisionRoute{ref: d.Ref}) })
			}
		})
	})
}

func (a *app) conversations() {
	ui.Column().Style(style.Width(style.Fill), style.Padding(12, 0, 0)).Children(func() {
		ui.DynamicOn(a.project.Get, func(project client.ProjectID) {
			if project == "" {
				titleText("Projects")
			} else {
				phoneButton("Switch project", func() { a.showPicker(projectPicker) }).
					Description("Current project: "+string(project)).
					Style(style.Width(style.Fill), style.Justify(style.Start)).Children(func() {
					ui.Text(string(project)).Style(style.FontSize(24), style.FontWeight(style.Light), style.SingleLine(true), style.MinWidth(0))
					ui.Text("⌄").Style(metaText, style.NoShrink(true)).AccessHidden(true)
				})
			}
			a.projectsReadStatus()
			if project != "" {
				a.projectRows(project)
			}
		})
	})
}

func showListFailure(m *client.Model) bool {
	return m.Authorization.Code == "" && m.Link.State != client.Offline && m.Link.State != client.Revoked
}

func (a *app) projectsReadStatus() {
	ui.DynamicOn(func() bool {
		m := a.model.Get()
		return m.ProjectsFailed && showListFailure(&m)
	}, func(failed bool) {
		if !failed {
			return
		}
		errorLine("Couldn't load projects.")
		ready := ui.NewMemo(func() bool {
			m := a.model.Get()
			return a.active.Get() && m.Link.State == client.LiveLink && m.Authorization.Code == ""
		})
		ui.DynamicOn(ready.Get, func(enabled bool) {
			if enabled {
				phoneButton("Retry projects", func() {
					if a.client != nil && ready.Peek() {
						a.client.RefreshCatalogue()
					}
				}).Style(style.Width(style.Fill), style.Justify(style.Start)).Children(func() { ui.Text("Retry projects") })
			}
		})
	})
	ui.Dynamic(func() {
		m := a.model.Get()
		if m.ProjectsFailed && len(m.Projects) == 0 {
			return // The load error above replaces the empty state.
		}
		if status := projectListStatus(&m, "No projects on this server yet."); status != "" {
			noticeText(status)
		}
	})
}

func projectListStatus(m *client.Model, empty string) string {
	if m.ProjectsCurrent() {
		if len(m.Projects) == 0 {
			return empty
		}
		return ""
	}
	if m.ProjectsAt.Present || len(m.Projects) != 0 {
		return "Showing last received projects."
	}
	return "Waiting for projects…"
}

type conversationSummary struct {
	ref   client.ConvRef
	title string
	state client.RunState
}

func (a *app) projectRows(project client.ProjectID) {
	rows := ui.NewMemoFunc(func() []conversationSummary {
		m := a.model.Get()
		var result []conversationSummary
		for _, row := range m.Conversations {
			if row.Ref.Project != project {
				continue
			}
			name := row.Name
			if name == "" {
				name, _ = m.FirstInput(row.Ref)
			}
			if name == "" {
				name = fmt.Sprintf("Conversation #%d", row.Ref.ID)
			}
			result = append(result, conversationSummary{row.Ref, name, row.State})
		}
		slices.SortFunc(result, func(a, b conversationSummary) int { return cmp.Compare(b.ref.ID, a.ref.ID) })
		return result
	}, slices.Equal)
	ui.Dynamic(func() {
		m := a.model.Get()
		p := startProject(&m, project)
		if p.ConversationsFailed && showListFailure(&m) {
			errorLine("Couldn't load conversations. Asking again soon.")
		}
		switch {
		case m.ConversationsCurrent(project):
			if len(rows.Get()) == 0 {
				noticeText("No conversations in this project yet.")
			}
		case p.ConversationsAt.Present || len(rows.Get()) != 0:
			noticeText("Conversations aren't up to date.")
		case !p.ConversationsFailed:
			noticeText("Waiting for conversations…")
		}
	})
	ui.Dynamic(func() {
		for i, row := range rows.Get() {
			if i != 0 {
				ui.Box().Style(line)
			}
			label := fmt.Sprintf("Conversation %s #%d", row.ref.Project, row.ref.ID)
			summaryRow(label, row.title, fmt.Sprintf("#%d", row.ref.ID), "", row.state, func() { a.open(conversationRoute{ref: row.ref}) })
		}
	})
}

func conversationRef(ref client.ConvRef) string { return fmt.Sprintf("%s · #%d", ref.Project, ref.ID) }

func summaryRow(label, title, detail, mark string, run client.RunState, action func()) {
	phoneButton(label, action).Description(title+". "+detail).
		Style(style.Width(style.Fill), style.Padding(8, 0), style.Justify(style.Start), style.Gap(10)).Children(func() {
		if mark != "" {
			ui.Text(mark).Style(style.TextColor(style.Palette.Accent), style.NoShrink(true)).AccessHidden(true)
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(16), style.MaxLines(2))
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(detail).Style(metaText, style.SingleLine(true), style.MinWidth(0))
				switch run {
				case client.Running:
					ui.Text("· Running").Style(metaText, style.TextColor(style.Palette.Success))
				case client.Failed:
					ui.Text("· Failed").Style(metaText, style.TextColor(style.Palette.Danger))
				case client.Stopped:
					ui.Text("· Stopped").Style(metaText)
				}
			})
		})
		ui.Text("›").Style(metaText, style.FontSize(20), style.NoShrink(true)).AccessHidden(true)
	})
}
