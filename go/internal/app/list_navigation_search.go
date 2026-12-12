package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/keys"
)

type rowSearch struct {
	query    string
	backward bool
}

type rowSearchStop struct {
	target Target
	title  string
}

func (s *rowSearch) key(a *App, r Run, name string, drawn func() []rowSearchStop, land func(Target) bool) bool {
	switch r.Keys[0] {
	case "/", "?":
		s.prompt(a, r, name, drawn(), r.Keys[0] == "?", land)
	case "n", "N":
		if s.query != "" {
			searchRows(a, r, drawn(), s.query, s.backward != (r.Keys[0] == "N"), land)
		}
	default:
		return false
	}
	return true
}

// Unlike Find, search moves the cursor without changing the view or filtering
// its rows. Hold the drawn labels and order until the query is submitted.
func (s *rowSearch) prompt(a *App, run Run, name string, rows []rowSearchStop, backward bool, land func(Target) bool) {
	query := ui.NewSignal("")
	title := "Search " + name + " rows"
	if backward {
		title += " backward"
	}
	var field *ui.TextInputElement
	a.Float(Float{Ctx: keys.Picker, Title: title, Keep: run.Target, Body: func() {
		field = ui.TextInput(query).Placeholder("type to search")
		field.Label(title).Style(Type("float.input").Style(), style.TextColor(a.paint("fg.default")))
		a.FocusInput(FloatRegion, field.Element)
	}, Run: map[keys.CommandID]Handler{"picker.keys": func(a *App, r Run) {
		if len(r.Keys) != 1 || field != nil && field.Composing() {
			return
		}
		switch r.Keys[0] {
		case "<Esc>", "<C-c>":
			a.CloseFloat()
		case "<CR>":
			if r.Repeat {
				return
			}
			a.CloseFloat()
			q := strings.ToLower(strings.TrimSpace(query.Peek()))
			if q != "" && searchRows(a, run, rows, q, backward, land) {
				s.query, s.backward = q, backward
			}
		}
	}}})
}

// Start after (or before) the pinned stop and wrap. Count advances among
// matches only. Never substitute a newly arrived row for a vanished hit.
func searchRows(a *App, r Run, rows []rowSearchStop, query string, backward bool, land func(Target) bool) bool {
	at := slices.IndexFunc(rows, func(row rowSearchStop) bool { return row.target == r.Target })
	var hits []int
	for i, row := range rows {
		if strings.Contains(strings.ToLower(row.title), query) {
			hits = append(hits, i)
		}
	}
	if len(hits) == 0 {
		a.Say("No matching rows.")
		return false
	}
	if backward {
		slices.Reverse(hits)
	}
	start := slices.IndexFunc(hits, func(i int) bool {
		return (!backward && i > at) || (backward && i < at)
	})
	if start < 0 {
		start = 0
	}
	target := rows[hits[(start+int(max(1, r.Count))-1)%len(hits)]].target
	if !land(target) {
		a.Say("row is gone")
		return false
	}
	return true
}
