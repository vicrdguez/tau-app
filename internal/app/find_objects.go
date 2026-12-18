package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"tau/internal/client"
	"tau/internal/content"
)

type foundObject struct {
	id, label, project string
	kind               byte // the Find prefix, not shortcut grammar
	to                 Route
	at                 client.Stamp
}

func findObjects(m *client.Model) []foundObject {
	var found, events []foundObject
	for _, p := range m.Projects {
		name := content.Escape(string(p.ID))
		found = append(found, foundObject{id: "p:" + string(p.ID), kind: 'p', label: name,
			to: Route{Kind: RouteProject, Project: p.ID}})
		text := make(map[client.EntryID]string)
		for _, b := range p.Timeline.Blocks {
			if b.Kind == client.TextBlock {
				if _, ok := text[b.Entry]; !ok {
					text[b.Entry] = content.Plain(b.Text)
				}
			}
		}
		for _, e := range p.Timeline.Entries {
			if e.Kind != client.Record || text[e.ID] == "" {
				continue
			}
			events = append(events, foundObject{id: fmt.Sprintf("e:%s/%d", p.ID, e.ID), kind: 'e',
				label: text[e.ID], project: name, at: e.At, to: Route{Kind: RouteConversation, Conversation: e.Related}})
		}
	}
	for _, c := range m.Conversations {
		found = append(found, foundObject{id: fmt.Sprintf("c:%s/%d", c.Ref.Project, c.Ref.ID), kind: 'c',
			label: workspaceConvFace(m, c.Ref).text, project: content.Escape(string(c.Ref.Project)), to: Route{Kind: RouteConversation, Conversation: c.Ref}})
	}
	for _, d := range m.Inbox {
		if d.Status != "open" && d.Status != "" {
			continue
		}
		found = append(found, foundObject{id: fmt.Sprintf("d:%s/%s", d.Ref.Project, d.Ref.ID), kind: 'd',
			label: content.Plain(d.Title), project: content.Escape(string(d.Ref.Project)), to: Route{Kind: RouteDecision, Decision: d.Ref}})
	}
	slices.SortStableFunc(events, func(a, b foundObject) int {
		if a.at.Present != b.at.Present {
			if a.at.Present {
				return -1
			}
			return 1
		}
		if n := cmp.Compare(b.at.Millis, a.at.Millis); n != 0 {
			return n
		}
		return cmp.Compare(a.project, b.project)
	})
	return append(found, events...)
}

func findQuery(query string) (byte, string) {
	q := strings.TrimSpace(query)
	if len(q) >= 2 && q[1] == ':' && strings.ContainsRune("pcde", rune(q[0])) {
		return q[0], q[2:]
	}
	return 0, q
}

func findResultsCurrent(m *client.Model, prefix byte) bool {
	switch prefix {
	case 'p':
		return m.ProjectsCurrent()
	case 'c':
		return placeData(m, RouteConversations, "").current
	case 'd':
		return m.InboxLive()
	case 'e':
		return placeData(m, RouteTimeline, "").current
	default:
		return findResultsCurrent(m, 'p') && findResultsCurrent(m, 'c') && findResultsCurrent(m, 'd') && findResultsCurrent(m, 'e')
	}
}

func (a *App) openFind(r Run) {
	if a.Model == nil {
		a.Say("no held data")
		return
	}
	held := a.Model.SelectFunc(findObjects, slices.Equal)
	var c *client.Client
	if a.workspace != nil {
		c = a.workspace.opts.Client
	}
	a.openPicker(PickerOptions{
		Title: "Find", Subtitle: "projects, conversations, decisions, events",
		Label: "Search projects, conversations, decisions and events", Placeholder: "type to search", Noun: "result", Keep: r.Target,
		Rows: func(query string) []PickerRow {
			prefix, q := findQuery(query)
			var rows []PickerRow
			for _, f := range held.Get() {
				if prefix != 0 && f.kind != prefix {
					continue
				}
				row := PickerRow{ID: f.id, Label: f.label, Meta: f.project}
				switch f.kind {
				case 'p':
					row.Icon, row.Color = "folder", "kind.worker"
				case 'c':
					row.Icon = "chat"
				case 'd':
					row.Icon = "decision"
				case 'e':
					row.Icon = "time"
				}
				if !row.Matches(q) {
					continue
				}
				if f.kind == 'e' && f.to.Conversation.ID == 0 {
					row.Why = "no conversation on this event"
				} else if a.pages.screen(f.to.Kind).View == nil {
					row.Why = "not available here"
				}
				rows = append(rows, row)
			}
			return rows
		},
		Choose: func(row PickerRow) {
			for _, f := range held.Get() {
				if f.id == row.ID {
					if f.kind != 'e' || f.to.Conversation.ID != 0 {
						a.Navigate(f.to)
					}
					return
				}
			}
			a.Say("no longer available")
		},
		resultStatus: func(query string) string {
			prefix, _ := findQuery(query)
			current := a.Model.Select(func(m *client.Model) bool { return findResultsCurrent(m, prefix) }).Get()
			if !current {
				return "Results may be out of date"
			}
			return ""
		},
	}, pickerControls{
		empty: "No results.", liveResults: true, icon: func(name string) { sidebarIcon(a, name, 14) },
		mount: func(p *picker) {
			// Float content survives the exit animation. Only the top, open
			// Find owns demand, and project/decision/chat-only queries don't.
			owner := a.panel.Peek().modal
			mountEventDemand(a.ctx, c, func() eventDemand {
				prefix, _ := findQuery(p.query.Get())
				return eventDemand{active: owner != nil && a.top.Get() == owner && (prefix == 0 || prefix == 'e')}
			})
		},
	})
}
