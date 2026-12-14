package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"

	"tau/internal/content"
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
	j := &a.jumps
	if len(j.spots) == 0 {
		a.Say("no jumps yet")
		return
	}
	spots := slices.Clone(j.spots)
	at := min(j.next, len(spots)-1)
	a.Pick(PickerOptions{Title: "Jumps", Subtitle: "the places jumps left, newest last", Keep: r.Target, Label: "Filter jumps", Noun: "jump", Initial: strconv.Itoa(at),
		Rows: func(q string) []PickerRow {
			var out []PickerRow
			for i, at := range spots {
				label, meta := a.jumpLabel(at)
				row := PickerRow{ID: strconv.Itoa(i), Label: label, Meta: meta}
				if a.pages.screen(at.route.Kind).View == nil {
					row.Why = "not available here"
				} else if j.next == len(j.spots) && len(j.spots) == jumpLimit &&
					at == j.spots[0] && !slices.Contains(j.spots, a.here()) {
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
			to := spots[i]
			if !slices.Contains(j.spots, to) {
				a.Say("that jump is no longer held")
				return
			}
			here := a.here()
			if a.land(to, true) {
				// Same live-end capture as C-o, so C-i returns to the opener.
				if j.next == len(j.spots) && here != to {
					j.append(here)
				}
				j.next = slices.Index(j.spots, to)
				if a.workspace != nil {
					a.workspace.saveJumps(*j)
				}
			}
		},
	})
}

func (a *App) jumpLabel(at spot) (string, string) {
	r := at.route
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
		return shortLabel(title), content.Escape(meta)
	case RouteProject:
		return content.Escape(string(r.Project)), "project"
	case RouteChart:
		return content.Escape(string(r.Metric)), content.Escape(string(r.Project))
	case RouteStart:
		return "New conversation", ""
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
