package app

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
	"tau/internal/metrics"
)

func (m *metricsPage) noTelemetry() bool { return m.NoTelemetry != nil && m.NoTelemetry() }

func (m *metricsPage) drawn(model client.Model, c metrics.Chart, offset int) metrics.Drawing {
	return m.cache.Draw(metrics.Inputs(model, c, offset), m.noTelemetry())
}

// Each visible chart subscribes only to its query and relevant catalogue data.
func (m *metricsPage) drawing(c metrics.Chart) *ui.Memo[metrics.Drawing] {
	input := m.Model.SelectFunc(func(model *client.Model) metrics.Input { return metrics.Inputs(*model, c, m.offset()) }, metrics.Input.Equal)
	return ui.NewMemoFunc(func() metrics.Drawing { return m.cache.Draw(input.Get(), m.noTelemetry()) }, nil)
}

// The shared float shell filters these rows, renders each Group once, marks
// Current and calls Choose after closing. Rows are snapshot values so a late
// catalogue refresh can't change the meaning of a highlighted choice.
type metricsPicker struct {
	Title, Meta, status string
	Rows                []metricChoice
}

type metricChoice struct {
	Group, Title, Description, Figure string
	Current                           bool
	Choose                            func()
}

func (p *metricsPicker) add(group, title string, current bool, choose func()) {
	p.Rows = append(p.Rows, metricChoice{Group: group, Title: title, Current: current, Choose: choose})
}

func (m *metricsPage) showPicker(p metricsPicker) {
	if p.Title != "" && m.Picker != nil {
		m.Picker(p)
	}
}

func (m *metricsPage) metricPicker(project client.ProjectID, fresh bool) metricsPicker {
	if m.noTelemetry() {
		m.say(metrics.NoTelemetry)
		return metricsPicker{}
	}
	model := m.Model.Peek()
	p := metricsPicker{Title: "Metric", Meta: string(project), status: directoryStatus(&model)}
	if c, ok := m.saved.Peek().Unpinned(); ok {
		p.add("Not pinned", c.Caption()+" · "+metrics.Range(c.Range).Words, false, func() {
			if v := m.view(); fresh && v != nil && v.chart.Key() != c.Key() {
				m.remember(v.chart)
			}
			m.open(c, "")
		})
	}
	current := m.view()
	for _, def := range metrics.Catalogue(model, project) {
		c := metrics.Chart{Project: project, Metric: def.Name, Range: client.Days7}
		if !fresh && current != nil {
			c.Range = current.chart.Range
			if c.Metric == current.chart.Metric {
				c = current.chart
			}
		}
		p.add(string(def.Source), string(def.Name), !fresh && current != nil && current.chart.Metric == def.Name, func() {
			if fresh || current == nil {
				if current != nil {
					m.remember(current.chart)
				}
				m.open(c, "")
			} else {
				m.edit(c)
			}
		})
		row := &p.Rows[len(p.Rows)-1]
		row.Description, row.Figure = content.Plain(def.Description), def.Kind
		if def.Unit != "" {
			row.Figure += " · " + def.Unit
		}
	}
	return p
}

func (m *metricsPage) projectsPicker(c *metrics.Chart, fresh bool) metricsPicker {
	model := m.Model.Peek()
	p := metricsPicker{Title: "Project", status: directoryStatus(&model)}
	if c == nil && !fresh {
		p.Title = "Filter by project"
		p.add("", "all projects", ui.Untrack(m.Filter) == "", func() { m.SetFilter("") })
	}
	for _, project := range model.Projects {
		p.add("", string(project.ID), c != nil && c.Project == project.ID || c == nil && !fresh && ui.Untrack(m.Filter) == project.ID, func() {
			if fresh {
				m.showPicker(m.metricPicker(project.ID, true))
			} else if c != nil {
				next := *c
				next.Project = project.ID
				m.edit(next)
			} else {
				m.SetFilter(project.ID)
			}
		})
	}
	return p
}

func (m *metricsPage) chartPicker(id keys.CommandID, c metrics.Chart) metricsPicker {
	model := m.Model.Peek()
	p := metricsPicker{Meta: c.Caption()}
	switch id {
	case "chart.project":
		return m.projectsPicker(&c, false)
	case "chart.new", "chart.metric":
		return m.metricPicker(c.Project, id == "chart.new")
	case "chart.range":
		p.Title = "Range"
		for r := client.Hour1; r <= client.Days7; r++ {
			n := c
			n.Range = r
			p.add("", metrics.Range(r).Words, r == c.Range, func() { m.edit(n) })
		}
	case "chart.plot":
		p.Title = "Plot"
		kind := metrics.Inputs(model, c, m.offset()).Kind()
		if plots := metrics.Plots(kind); len(plots) > 0 {
			for _, plot := range append([]metrics.Plot{{}}, plots...) {
				n := c
				n.Plot = plot
				isCurrent := c.Plot == plot || plot == (metrics.Plot{}) && !slices.Contains(plots, c.Plot)
				p.add("", plot.Words(kind, c.Range), isCurrent, func() { m.edit(n) })
			}
		}
	case "chart.split", "chart.keep":
		return m.attributePicker(model, c, id == "chart.split")
	}
	return p
}

func (m *metricsPage) attributePicker(model client.Model, c metrics.Chart, split bool) metricsPicker {
	p := metricsPicker{Title: "Keep only", Meta: c.Caption()}
	if split {
		p.Title = "Split"
	}
	for _, choice := range m.cache.AttributeChoices(model, c, m.offset(), split) {
		p.Rows = append(p.Rows, metricChoice{Group: choice.Group, Title: choice.Title,
			Figure: choice.Figure, Current: choice.Current, Choose: func() { m.edit(choice.Chart) }})
	}
	return p
}
