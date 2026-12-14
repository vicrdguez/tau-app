package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"tau/internal/content"
	"tau/internal/conversations"
	"tau/internal/workspace"
)

const messageLimit = 200

type messageHistory struct{ rows []string }

func (h *messageHistory) add(message string) {
	if len(h.rows) == messageLimit {
		copy(h.rows, h.rows[1:])
		h.rows = h.rows[:messageLimit-1]
	}
	h.rows = append(h.rows, content.Escape(message))
}

func (a *App) openMessages(r Run) {
	messages := slices.Clone(a.commands.messages.rows)
	a.openPicker(PickerOptions{Title: "Messages", Keep: r.Target, Label: "Filter messages", Noun: "message", Initial: strconv.Itoa(len(messages) - 1),
		Rows: func(q string) []PickerRow {
			var out []PickerRow
			for i, m := range messages {
				row := PickerRow{ID: strconv.Itoa(i), Label: m}
				if row.Matches(q) {
					out = append(out, row)
				}
			}
			return out
		},
	}, pickerControls{empty: "No messages yet."})
}

func (a *App) openJumps(r Run) {
	list := a.jumps.List()
	if len(list.Entries) == 0 {
		a.Say("no jumps yet")
		return
	}
	a.Pick(PickerOptions{Title: "Jumps", Subtitle: "the places jumps left, newest last", Keep: r.Target, Label: "Filter jumps", Noun: "jump", Initial: strconv.Itoa(list.Initial()),
		Rows: func(q string) []PickerRow {
			var out []PickerRow
			for i, at := range list.Entries {
				label, meta := a.jumpLabel(at)
				row := PickerRow{ID: strconv.Itoa(i), Label: label, Meta: meta}
				if a.pages.screen(at.Route.Kind).View == nil {
					row.Why = "not available here"
				} else if a.jumps.WouldEvict(a.here(), at) {
					row.Why = "outside the jumplist once this place is kept"
				}
				if row.Matches(q) {
					out = append(out, row)
				}
			}
			return out
		},
		Choose: func(row PickerRow) {
			i, _ := strconv.Atoi(row.ID)
			switch a.jumps.Visit(a.here(), list.Entries[i], a.landJump) {
			case workspace.JumpMissing:
				a.Say("that jump is no longer held")
			case workspace.JumpLanded:
				if a.workspace != nil {
					a.workspace.saveJumps(a.jumps)
				}
			}
		},
	})
}

func (a *App) jumpLabel(at spot) (string, string) {
	r := at.Route
	switch r.Kind {
	case RouteConversation, RouteDecision:
		title, meta := "conversation", fmt.Sprintf("%s #%d", r.Conversation.Project, r.Conversation.ID)
		if r.Kind == RouteDecision {
			title, meta = "decision", fmt.Sprintf("%s %s", r.Decision.Project, r.Decision.ID)
		}
		if a.Model != nil {
			m := a.Model.Peek()
			f := workspaceFace(&m, r)
			title = cmp.Or(f.text, title)
			if a.workspace != nil {
				title = cmp.Or(a.workspace.itemLabel(r, f), title)
			}
		}
		return conversations.ShortLabel(title), content.Escape(meta)
	case RouteProject:
		return content.Escape(string(r.Project)), "project"
	case RouteChart:
		return content.Escape(string(r.Metric)), content.Escape(string(r.Project))
	case RouteStart:
		return "New conversation", ""
	case RouteAssistant:
		return assistantTitle, ""
	case RouteConnect:
		return "Connect", ""
	}
	for _, place := range sidebarPlaces {
		if r.Kind == place.place {
			return place.label, ""
		}
	}
	if r.Kind == RouteFaults {
		return "Faults", ""
	}
	return "Place", ""
}
