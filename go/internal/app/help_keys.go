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
	ctx := a.active().scope.Peek().ctx
	id, verb := keys.CommandID("yank"), "yank"
	switch ctx {
	case keys.Project:
		id = "yank.clipboard"
	case keys.Decision:
		id, verb = "note.annotate", "note"
	}
	var operator string
	for _, b := range a.Keymap().ActiveBindings(ctx, keys.Normal) {
		if b.Command == id {
			operator = keys.Display(b.Sequence)
			break
		}
	}
	rows := make([]PickerRow, 0, 4)
	add := func(suffix, object string) {
		row := PickerRow{ID: object, Label: operator + "i" + suffix + " · " + verb + " a " + object}
		if suffix == "w" {
			row.Detail = operator + "aw includes surrounding space"
		}
		rows = append(rows, row)
	}
	if ctx == keys.Conversation {
		add("m", "message")
	}
	add("p", "paragraph")
	if ctx != keys.Decision {
		add("s", "sentence")
	}
	add("w", "word")
	a.Pick(PickerOptions{Title: "Text objects", Noun: "object", Label: "Filter text objects", Keep: r.Target,
		Rows: func(q string) []PickerRow {
			return slices.DeleteFunc(slices.Clone(rows), func(row PickerRow) bool { return !row.Matches(q) })
		},
	})
}

func commandContextReason(cs []keys.Context) string {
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
