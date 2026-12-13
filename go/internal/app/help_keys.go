package app

import (
	"slices"
	"strings"

	"tau/go/internal/keys"
)

func (a *App) openKeyHelp(r Run) {
	a.Pick(PickerOptions{Title: "Keys", Subtitle: "every key in keymap.toml", Noun: "key", Label: "Filter keys", Keep: r.Target,
		Rows: func(q string) []PickerRow {
			km := a.Keymap()
			var out []PickerRow
			for _, e := range km.Entries() {
				// A shortcut can do different things in different modes.
				// Show all its binding scopes, not only the opener's active keys.
				var commandRows []PickerRow
				for _, b := range e.Bindings {
					meta := string(b.Context) + " · " + modeLabel(b.Mode)
					id := string(e.ID) + "/" + meta
					i := slices.IndexFunc(commandRows, func(r PickerRow) bool { return r.ID == id })
					if i < 0 {
						i = len(commandRows)
						row := PickerRow{ID: id, Label: e.Desc, Meta: meta}
						if !strings.HasPrefix(e.Ex, "-") {
							row.Detail = ":" + e.Ex
						}
						commandRows = append(commandRows, row)
					}
					commandRows[i].Keys = append(commandRows[i].Keys, b)
				}
				for _, r := range commandRows {
					if r.Matches(q) {
						out = append(out, r)
					}
				}
			}
			return out
		},
	})
}

func (a *App) openTextObjectHelp(r Run) {
	rows := []PickerRow{
		{ID: "motion", Label: "c{motion} · note on blocks"},
		{ID: "visual", Label: "Vc · note on the selected blocks"},
	}
	a.Pick(PickerOptions{Title: "Text objects", Noun: "object", Label: "Filter text objects", Keep: r.Target,
		Rows: func(q string) []PickerRow {
			return slices.DeleteFunc(slices.Clone(rows), func(row PickerRow) bool { return !row.Matches(q) })
		},
	})
}

func commandContextReason(cs []keys.Context) string {
	// A long context list crowds out the command label in the palette.
	if len(cs) > 4 {
		return "not in this view"
	}
	var views, places []string
	for _, c := range cs {
		switch c {
		case keys.Conversation:
			views = append(views, "a conversation")
		case keys.Decision:
			views = append(views, "a decision")
		case keys.Reader:
			views = append(views, "a conversation", "a decision")
		case keys.Project:
			views = append(views, "a project")
		case keys.Chart:
			views = append(views, "a chart")
		case keys.Metrics:
			views = append(views, "Metrics")
		case keys.List:
			places = append(places, "a list")
		case keys.Sidebar:
			places = append(places, "the sidebar")
		case keys.Start:
			places = append(places, "the start page")
		default:
			places = append(places, string(c))
		}
	}
	views = slices.Compact(views)
	if len(places) == 0 && len(views) > 0 {
		return "open " + either(views) + " first"
	}
	if len(cs) > 0 {
		return "only in " + either(append(views, places...))
	}
	return "not in this view"
}

func either(choices []string) string {
	if len(choices) == 1 {
		return choices[0]
	}
	return strings.Join(choices[:len(choices)-1], ", ") + " or " + choices[len(choices)-1]
}

func modeLabel(m keys.Mode) string {
	switch m {
	case keys.Normal:
		return "Normal"
	case keys.Visual:
		return "Visual"
	case keys.Insert:
		return "Insert"
	case keys.CommandMode:
		return "Command"
	case keys.ReadbackMode:
		return "Readback"
	case keys.HintMode:
		return "Hint"
	case keys.PeekMode:
		return "Peek"
	case keys.OutboxMode:
		return "Outbox"
	case keys.ServerMode:
		return "Server"
	default:
		return string(m)
	}
}
