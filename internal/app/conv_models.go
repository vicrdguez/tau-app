package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

func (v *conversationView) modelWhy() string {
	f := v.facts.Get()
	if !f.live {
		return "conversation stream is down"
	}
	if !f.authorized {
		return "not authorized to write"
	}
	if v.slot.assistant && !f.writeReady {
		return "shared chat is read-only"
	}
	return ""
}

func (v *conversationView) modelWrite(w client.SetModel) {
	if v.slot.view(v.a, v.stage.route) != v {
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
	m := a.Model.Peek()
	current := func() client.ModelID { return v.facts.Get().agent.Model }
	unavailable := func() client.ModelID { return "" }
	title, subtitle, meta := "Model", fmt.Sprintf("for #%d", v.ref.ID), ""
	if v.slot.assistant {
		title, subtitle, meta = "Choose a shared model", "Tau Assistant", "Changes the model for every paired device."
		model := a.Model.Select(func(m *client.Model) assistantModel { return sharedModel(m, v.ref) })
		current = func() client.ModelID { return model.Get().id }
		unavailable = func() client.ModelID {
			if m := model.Get(); m.unavailable {
				return m.id
			}
			return ""
		}
	} else {
		meta = conversationWorkflowWarning(&m, v.ref)
	}
	models := a.Model.SelectFunc(func(m *client.Model) []client.ModelInfo { return m.Models }, slices.Equal)
	opts := PickerOptions{
		Title: title, Subtitle: subtitle, Noun: "model", Keep: keep, Initial: string(ui.Untrack(current)),
		Meta: meta, Refresh: v.slot.opts.Client.RefreshCatalogue,
		Rows: func(q string) []PickerRow {
			var rows []PickerRow
			listed, missing := models.Get(), unavailable()
			if missing != "" && !slices.ContainsFunc(listed, func(item client.ModelInfo) bool { return item.ID == missing }) {
				listed = append(slices.Clone(listed), client.ModelInfo{ID: missing})
			}
			for _, item := range listed {
				r := PickerRow{ID: string(item.ID), Label: content.Plain(item.Name), Detail: content.Plain(string(item.ID))}
				if r.Label == "" {
					r.Label, r.Detail = r.Detail, ""
				}
				if item.ID == current() {
					r.Meta = "current"
				}
				if v.slot.assistant {
					r.Why = v.modelWhy()
					if item.ID == missing {
						r.Why = "current model is unavailable"
					}
				}
				if r.Matches(q) {
					rows = append(rows, r)
				}
			}
			return rows
		},
		Choose: func(r PickerRow) {
			id := client.ModelID(r.ID)
			if v.slot.assistant && id == ui.Untrack(unavailable) {
				a.Say("the shared model is unavailable")
				return
			}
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
