package app

import (
	"fmt"
	"slices"

	"tau/go/internal/client"
	"tau/go/internal/content"
)

func (v *conversationView) modelWhy() string {
	f := v.facts.Get()
	if !f.live {
		return "conversation stream is down"
	}
	if !f.authorized {
		return "not authorized to write"
	}
	return ""
}

func (v *conversationView) modelWrite(w client.SetModel) {
	if v.slot.current != v || v.a.page.Peek() != v.stage {
		return
	}
	if why := v.modelWhy(); why != "" {
		v.a.Say(why)
		return
	}
	v.sendWrite(w)
}

func (v *conversationView) pickModel(keep Target) {
	a := v.a
	model := v.facts.Peek().agent.Model
	m := a.Model.Peek()
	models := a.Model.SelectFunc(func(m *client.Model) []client.ModelInfo { return m.Models }, slices.Equal)
	opts := PickerOptions{
		Title: "Model", Subtitle: fmt.Sprintf("for #%d", v.ref.ID), Noun: "model", Keep: keep, Initial: string(model),
		Meta: conversationWorkflowWarning(&m, v.ref), Refresh: v.slot.opts.Client.RefreshCatalogue,
		Rows: func(q string) []PickerRow {
			var rows []PickerRow
			for _, item := range models.Get() {
				r := PickerRow{ID: string(item.ID), Label: content.Plain(item.Name), Detail: content.Plain(string(item.ID))}
				if r.Label == "" {
					r.Label, r.Detail = r.Detail, ""
				}
				if item.ID == v.facts.Get().agent.Model {
					r.Meta = "current"
				}
				if r.Matches(q) {
					rows = append(rows, r)
				}
			}
			return rows
		},
		Choose: func(r PickerRow) {
			id := client.ModelID(r.ID)
			if !slices.ContainsFunc(a.Model.Peek().Models, func(m client.ModelInfo) bool { return m.ID == id }) {
				a.Say("that model is no longer listed")
				return
			}
			v.modelWrite(client.SetModel{Conv: v.ref, Model: id})
		},
	}
	a.Pick(opts)
}

func (v *conversationView) pickThinking(keep Target) {
	a := v.a
	f := v.facts.Peek().agent
	if f.Model == "" {
		a.Say("The model isn't known yet")
		return
	}
	initial := f.Thinking
	if initial == "" {
		initial = "off"
	}
	m := a.Model.Peek()
	a.Pick(PickerOptions{
		Title: "Thinking", Subtitle: fmt.Sprintf("for #%d", v.ref.ID), Noun: "level", Keep: keep, Initial: initial,
		Meta: conversationWorkflowWarning(&m, v.ref),
		Rows: func(q string) []PickerRow {
			var rows []PickerRow
			for _, level := range []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"} {
				r := PickerRow{ID: level, Label: level}
				if level == initial {
					r.Meta = "current"
				}
				if r.Matches(q) {
					rows = append(rows, r)
				}
			}
			return rows
		},
		Choose: func(r PickerRow) {
			if v.facts.Peek().agent.Model != f.Model {
				a.Say("the conversation model changed; open Thinking again")
				return
			}
			v.modelWrite(client.SetModel{Conv: v.ref, Model: f.Model, Thinking: r.ID})
		},
	})
}
