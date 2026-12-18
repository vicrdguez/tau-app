package app

import (
	"slices"
	"strings"

	"tau/internal/client"
)

type startPickerRow struct {
	pick                       startSelection
	label, detail, meta, color string
}

func (s *startPage) projectPicker(a *App) {
	rows := s.Model.SelectFunc(func(m *client.Model) []startPickerRow {
		rows := make([]startPickerRow, 0, len(m.Projects))
		for _, p := range m.Projects {
			var names []string
			for _, e := range p.Extensions {
				if !e.Missing {
					names = append(names, string(e.ID))
				}
			}
			detail := strings.Join(names, " · ")
			if detail == "" {
				detail = "bare agent only"
			}
			if p.Workdir != "" {
				detail += "   " + p.Workdir
			}
			row := startPickerRow{pick: startSelection{Project: p.ID}, label: string(p.ID), detail: detail, color: "kind.project"}
			if p.ID == s.doc.LastProject {
				row.meta = "last used"
			}
			rows = append(rows, row)
		}
		return rows
	}, slices.Equal)
	s.pick(a, PickerOptions{Title: "Choose a project", Subtitle: "for the new conversation", Noun: "project", Initial: string(s.shown().Project), resultStatus: directoryPickerStatus(s.Model)}, rows.Get, s.choose)
}

func (s *startPage) workflowPicker(a *App) {
	current := s.shown().startSelection
	project := current.Project
	if project == "" {
		return
	}
	rows := s.Model.SelectFunc(func(m *client.Model) []startPickerRow {
		var rows []startPickerRow
		for _, p := range m.Projects {
			if p.ID != project {
				continue
			}
			for _, id := range m.EligibleWorkflows(p) {
				detail, _ := startOptionErrors(p, id)
				if detail != "" {
					detail = " · " + detail
				}
				pick := startSelection{Project: project, startWith: startWith{Workflow: id}}
				rows = append(rows, startPickerRow{pick: pick, label: string(id), detail: "workflow" + detail})
			}
			for _, model := range m.Models {
				pick := startSelection{Project: project, startWith: startWith{Model: model.ID}}
				rows = append(rows, startPickerRow{pick: pick, label: string(model.ID), detail: "bare agent"})
			}
			break
		}
		return rows
	}, slices.Equal)
	initial := string(current.Workflow)
	if current.Model != "" {
		initial = string(current.Model)
	}
	s.pick(a, PickerOptions{Title: "Workflow or model", Noun: "choice", Initial: initial, Refresh: s.Client.RefreshCatalogue, resultStatus: directoryPickerStatus(s.Model)}, rows.Get,
		func(p startSelection) {
			if p.Model != "" {
				p.Thinking = current.Thinking
				if p.Thinking == "" {
					p.Thinking = "off"
				}
			}
			s.choose(p)
			if p.Model != "" {
				s.thinkingPicker(a, p)
			}
		})
}

func (s *startPage) thinkingPicker(a *App, pick startSelection) {
	var rows []startPickerRow
	for _, level := range []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"} {
		next := pick
		next.Thinking = level
		rows = append(rows, startPickerRow{pick: next, label: level})
	}
	s.pick(a, PickerOptions{Title: "Thinking", Noun: "level", Initial: pick.Thinking}, func() []startPickerRow { return rows }, s.choose)
}

func (s *startPage) pick(a *App, o PickerOptions, source func() []startPickerRow, choose func(startSelection)) {
	if s.field == nil {
		return
	}
	if s.pickerCaret == nil {
		before := s.field.Snapshot()
		s.pickerCaret = &before
	}
	o.Keep = a.Target(StageRegion)
	o.Rows = func(query string) []PickerRow {
		var out []PickerRow
		for _, raw := range source() {
			row := PickerRow{ID: raw.label, Label: raw.label, Detail: raw.detail, Meta: raw.meta, Color: raw.color}
			if row.Matches(query) {
				out = append(out, row)
			}
		}
		return out
	}
	o.Choose = func(row PickerRow) {
		for _, raw := range source() {
			if raw.label == row.ID {
				choose(raw.pick)
				return
			}
		}
	}
	a.Pick(o)
}
