package app

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
)

type projectReadRow struct {
	element ui.Element
	label   func() string
}

// Project keeps one cursor over mounted, safely labeled rows. Target
// identifies a row across refreshes, independent of its index in the view.
type projectReader struct {
	a        *App
	page     *ProjectDetail
	rows     map[Target]projectReadRow
	order    *ui.Memo[[]Target]
	viewport ui.Element
	search   rowSearch
}

func newProjectReader(a *App, page *ProjectDetail, id client.ProjectID) *projectReader {
	return &projectReader{a: a, page: page, rows: make(map[Target]projectReadRow),
		order: a.Model.SelectFunc(func(m *client.Model) []Target { return projectReadOrder(m, id) }, slices.Equal)}
}

// The Place tag distinguishes the extension summary from every option key,
// including an unusual schema that has a property with an empty name.
func projectExtensionTarget(id client.ProjectID, ext client.ExtensionID) Target {
	return Target{Project: id, Place: RouteProject, Option: client.OptionKey{Extension: ext}}
}

func projectReadOrder(m *client.Model, id client.ProjectID) []Target {
	p, ok := projectByID(*m, id)
	if !ok {
		return nil
	}
	var stops []Target
	if p.Workdir != "" {
		stops = append(stops, Target{Project: id})
	}
	for _, w := range projectWork {
		stops = append(stops, Target{Project: id, Place: w.kind})
	}
	for _, e := range p.Extensions {
		stops = append(stops, projectExtensionTarget(id, e.ID))
	}
	keys := orderedProjectOptions(p, m.Extensions)
	seen := make(map[client.ExtensionID]bool)
	for _, key := range keys {
		if seen[key.Extension] {
			continue
		}
		seen[key.Extension] = true
		for _, field := range keys {
			if field.Extension == key.Extension {
				stops = append(stops, Target{Project: id, Option: field})
			}
		}
	}
	return stops
}

func (r *projectReader) stops() []Target {
	return slices.DeleteFunc(slices.Clone(r.order.Get()), func(t Target) bool { return !r.rows[t].element.Valid() })
}

func (p *ProjectDetail) readerWhy(a *App, run Run) string {
	r := p.reader
	field := run.Target.Place == 0 && run.Target.Option != (client.OptionKey{})
	if run.Command == "goto.linked" || run.Command == "list.open" && !field {
		work := slices.ContainsFunc(projectWork[:], func(w projectWorkLink) bool { return w.kind == run.Target.Place })
		if !work || a.pages.screen(run.Target.Place).View == nil {
			return "no linked destination on this row"
		}
		if r == nil || !slices.Contains(r.stops(), run.Target) {
			return "that Work row is no longer shown"
		}
		return ""
	}
	switch run.Command {
	case "field.edit", "field.reset", "peek", "list.open":
		if !field {
			return "select an option field"
		}
		// Don't preload a stale secret draft into the new plain editor
		// after a catalogue/schema replacement.
		if (run.Command == "field.edit" || run.Command == "list.open") &&
			p.drafts.Get()[projectField{run.Target.Project, run.Target.Option}].secret {
			if _, op, ok := heldOption(a.Model.Peek(), run.Target); ok && op.Format != "secret" {
				return "the option schema changed · reset the hidden draft first"
			}
		}
	}
	return p.why(a, run)
}

func (r *projectReader) row(t Target, label func() string) ui.Element {
	row := projectRow(r.a, t)
	land := func() bool { return r.rows[t].element == row && r.land(t) }
	row.OnClick(func() {
		if r.page.editing.Peek() == nil && land() {
			r.a.FocusStage()
		}
	})
	r.rows[t] = projectReadRow{row, label}
	r.a.registerHint(StageRegion, row, 12, land)
	ui.OnCleanup(func() {
		if r.rows[t].element == row {
			delete(r.rows, t)
		}
	})
	ui.Watch(func() bool { return r.a.Target(StageRegion) == t }, func(selected, _ bool) {
		if selected {
			r.reveal(t)
		}
	})
	return row
}

func (r *projectReader) reveal(t Target) {
	if row := r.rows[t].element; row.Valid() {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}
}

func (r *projectReader) land(t Target) bool {
	if !r.rows[t].element.Valid() || !slices.Contains(r.order.Peek(), t) {
		return false
	}
	r.page.first = projectLanding{}
	r.a.SetTarget(StageRegion, t)
	r.reveal(t)
	return true
}

func (r *projectReader) searchStops() []rowSearchStop {
	targets := r.stops()
	rows := make([]rowSearchStop, 0, len(targets))
	for _, t := range targets {
		rows = append(rows, rowSearchStop{t, r.rows[t].label()})
	}
	return rows
}

func (r *projectReader) builtin(run Run) bool {
	if len(run.Keys) == 1 && r.search.key(r.a, run, "Project", r.searchStops, r.land) {
		return true
	}
	key := keys.Written(run.Keys)
	switch key {
	case "j", "k", "gg", "G", "<C-d>", "<C-u>":
	default:
		return false
	}
	stops := r.stops()
	if len(stops) == 0 {
		return true
	}
	i := slices.Index(stops, run.Target)
	if i < 0 {
		// Only deliberate row navigation may replace a vanished target.
		if key == "<C-d>" || key == "<C-u>" {
			r.a.Say("no Project row selected")
			return true
		}
		i = 0
	}
	n := int(min(9999, max(1, run.Count)))
	switch key {
	case "j":
		i += n
	case "k":
		i -= n
	case "gg", "G":
		i = n - 1
		if key == "G" && run.Count == 0 {
			i = len(stops) - 1
		}
	case "<C-d>":
		i = r.viewportStop(stops, i, n)
	case "<C-u>":
		i = r.viewportStop(stops, i, -n)
	}
	return r.land(stops[min(len(stops)-1, max(0, i))])
}

func (r *projectReader) viewportStop(stops []Target, i, pages int) int {
	center := func(t Target) float32 { b := r.rows[t].element.Bounds(); return b.Y + b.H/2 }
	goal, at := center(stops[i])+r.viewport.Bounds().H*float32(pages)/2, i
	abs := func(x float32) float32 { return max(x, -x) }
	for j, t := range stops {
		if abs(center(t)-goal) < abs(center(stops[at])-goal) {
			at = j
		}
	}
	return at
}
