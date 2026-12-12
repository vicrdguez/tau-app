package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
)

const metricsNoTelemetry = "This server has no telemetry. It may be older than this client."

type metricDrawing struct {
	cut             metricCut
	def             client.MetricDef
	attrs           []string
	summary, figure string
	available       bool
}

type metricInput struct {
	series client.Series
	def    client.MetricDef
	attrs  []string
}

func metricInputs(model client.Model, c metricChart, offset int) metricInput {
	q := c.query(offset)
	in := metricInput{series: client.Series{Query: q}}
	if i := slices.IndexFunc(model.Metrics, func(s client.Series) bool { return s.Query == q }); i >= 0 {
		in.series = model.Metrics[i]
	}
	for _, def := range metricCatalogue(model, c.Project) {
		if def.Name == c.Metric {
			in.def = def
			break
		}
	}
	attrs := map[string]bool{}
	for _, a := range model.MetricAttributes {
		if a.Source == in.def.Source && a.Metric == c.Metric {
			attrs[a.Name] = true
		}
	}
	for _, a := range in.series.Attributes {
		attrs[a.Name] = true
	}
	in.attrs = slices.Sorted(maps.Keys(attrs))
	return in
}

func (in metricInput) kindUnit() (kind, unit string) {
	if in.series.Kind != "" {
		return in.series.Kind, in.series.Unit
	}
	return in.def.Kind, in.def.Unit
}

func metricDisplay(model client.Model, c metricChart, offset int) metricDrawing {
	in := metricInputs(model, c, offset)
	return in.draw(c, false, func() metricCube { return rollupMetrics(in.series) })
}

func (in metricInput) draw(c metricChart, noTelemetry bool, cube func() metricCube) (d metricDrawing) {
	d.def, d.attrs = in.def, in.attrs
	d.cut.chart = c
	d.cut.kind, d.cut.unit = in.kindUnit()
	s := in.series
	switch {
	case noTelemetry || s.Refusal.Code == "unknown_call":
		d.summary = metricsNoTelemetry
	case s.Refusal.Code == "telemetry_unavailable":
		p := metricPlain(string(c.Project))
		d.figure = p + " opened without telemetry"
		d.summary = "The server opened " + p + " without telemetry, so it keeps no metrics for it. Its log names the cause in a line that starts with tau: telemetry " + p + "."
	case s.Refusal.Code == "unknown_project":
		d.summary = metricPlain(string(c.Project)) + " is gone from the server"
	case s.Refusal.Code != "":
		d.summary = "The server refused this measurement read: " + metricPlain(s.Refusal.Message)
		if s.Refusal.Message == "" {
			d.summary += metricPlain(s.Refusal.Code)
		}
	case !s.ReceivedAt.Present && s.NoReplyAt.Present:
		d.summary = "No reply from the server. Asking again."
	case !s.ReceivedAt.Present:
		d.summary = "Nothing received from the server yet"
	default:
		d.cut = cube().cut(c, d.cut.kind, d.cut.unit)
		if d.cut.all.total.count == nil {
			d.figure = "No measurements in the " + metricRanges[c.Range].words
			d.summary = fmt.Sprintf("No measurements of %s in %s in the %s.", metricPlain(string(c.Metric)), metricPlain(string(c.Project)), metricRanges[c.Range].words)
		} else if len(metricPlots(d.cut.kind)) == 0 {
			d.summary = "The server hasn't described how this metric was measured."
		} else {
			d.available = true
			d.figure, d.summary = d.cut.figure(), d.cut.summary(d.attrs)
		}
		var notes []string
		if d.def.Name == "" {
			notes = append(notes, "not in the server's schemas now")
		}
		if s.NoReplyAt.Present {
			at := time.UnixMilli(s.ReceivedAt.Millis).In(d.cut.window.zone)
			notes = append(notes, "as of "+at.Format("15:04"))
		}
		if len(notes) != 0 {
			label := strings.Join(notes, " · ")
			d.figure = label + " · " + d.figure
			d.summary += " · " + label
		}
	}
	if d.figure == "" {
		d.figure = d.summary
	}
	return d
}

func (d metricDrawing) limits() string {
	if d.def.Name == "" {
		return "This metric is not in the server's schemas now. " + metricLimits(d.cut.kind)
	}
	return metricLimits(d.cut.kind)
}

type metricCachedCube struct {
	series client.Series
	cube   metricCube
}

func sameMetricSeries(a, b client.Series) bool {
	return a.Query == b.Query && a.Kind == b.Kind && a.Unit == b.Unit && a.ReceivedAt == b.ReceivedAt &&
		a.NoReplyAt == b.NoReplyAt && a.Refusal == b.Refusal && slices.Equal(a.Samples, b.Samples) && slices.Equal(a.Attributes, b.Attributes)
}

func (m *metricsPage) metricCube(s client.Series) metricCube {
	if cache, ok := m.cubes[s.Query]; ok && cache.series.ReceivedAt == s.ReceivedAt &&
		slices.Equal(cache.series.Samples, s.Samples) && slices.Equal(cache.series.Attributes, s.Attributes) {
		return cache.cube
	}
	cube := rollupMetrics(s)
	if m.cubes != nil {
		m.cubes[s.Query] = metricCachedCube{s, cube}
	}
	return cube
}

func (m *metricsPage) noTelemetry() bool { return m.NoTelemetry != nil && m.NoTelemetry() }

func (m *metricsPage) drawn(model client.Model, c metricChart, offset int) metricDrawing {
	in := metricInputs(model, c, offset)
	return in.draw(c, m.noTelemetry(), func() metricCube { return m.metricCube(in.series) })
}

// Each visible chart subscribes only to its query and relevant catalogue data.
func (m *metricsPage) drawing(c metricChart) *ui.Memo[metricDrawing] {
	input := m.Model.SelectFunc(func(model *client.Model) metricInput { return metricInputs(*model, c, m.offset()) },
		func(a, b metricInput) bool {
			return a.def == b.def && slices.Equal(a.attrs, b.attrs) && sameMetricSeries(a.series, b.series)
		})
	return ui.NewMemoFunc(func() metricDrawing {
		in := input.Get()
		return in.draw(c, m.noTelemetry(), func() metricCube { return m.metricCube(in.series) })
	}, nil)
}

// Group in picker order: bound extensions first, then core sources in the
// reverse of the server's core catalogue order. No workflow names are special.
func metricCatalogue(model client.Model, project client.ProjectID) []client.MetricDef {
	var sources []client.MetricSource
	if i := slices.IndexFunc(model.Projects, func(p client.Project) bool { return p.ID == project }); i >= 0 {
		for _, ext := range model.Projects[i].Extensions {
			if !ext.Missing {
				sources = append(sources, client.MetricSource(ext.ID))
			}
		}
	}
	sources = append(sources, "tau", "pi-ai", "pi-durable")
	var out []client.MetricDef
	for _, source := range sources {
		for _, def := range model.MetricDefs {
			if def.Source == source {
				out = append(out, def)
			}
		}
	}
	return out
}

// The shared float shell filters these rows, renders each Group once, marks
// Current and calls Choose after closing. Rows are snapshot values so a late
// catalogue refresh can't change the meaning of a highlighted choice.
type metricsPicker struct {
	Title, Meta string
	Rows        []metricChoice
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
		m.say(metricsNoTelemetry)
		return metricsPicker{}
	}
	p := metricsPicker{Title: "Metric", Meta: string(project)}
	if c := m.saved.Peek().Unpinned; c != nil {
		p.add("Not pinned", c.caption()+" · "+metricRanges[c.Range].words, false, func() {
			if v := m.view(); fresh && v != nil && v.chart.key() != c.key() {
				m.remember(v.chart)
			}
			m.open(*c, "")
		})
	}
	current := m.view()
	for _, def := range metricCatalogue(m.Model.Peek(), project) {
		c := metricChart{Project: project, Metric: def.Name, Range: client.Days7}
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
		row.Description, row.Figure = metricPlain(def.Description), def.Kind
		if def.Unit != "" {
			row.Figure += " · " + def.Unit
		}
	}
	return p
}

func (m *metricsPage) projectsPicker(c *metricChart, fresh bool) metricsPicker {
	p := metricsPicker{Title: "Project"}
	if c == nil && !fresh {
		p.Title = "Filter by project"
		p.add("", "all projects", ui.Untrack(m.Filter) == "", func() { m.SetFilter("") })
	}
	for _, project := range m.Model.Peek().Projects {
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

func (m *metricsPage) chartPicker(id keys.CommandID, c metricChart) metricsPicker {
	model := m.Model.Peek()
	p := metricsPicker{Meta: c.caption()}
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
			p.add("", metricRanges[r].words, r == c.Range, func() { m.edit(n) })
		}
	case "chart.plot":
		p.Title = "Plot"
		kind, _ := metricInputs(model, c, m.offset()).kindUnit()
		if plots := metricPlots(kind); len(plots) > 0 {
			for _, plot := range append([]metricPlot{{}}, plots...) {
				n := c
				n.Plot = plot
				isCurrent := c.Plot == plot || plot == (metricPlot{}) && !slices.Contains(plots, c.Plot)
				p.add("", metricPlotWords(plot, kind, c.Range), isCurrent, func() { m.edit(n) })
			}
		}
	case "chart.split", "chart.keep":
		return m.attributePicker(model, c, id == "chart.split")
	}
	return p
}

func (m *metricsPage) attributePicker(model client.Model, c metricChart, split bool) metricsPicker {
	p := metricsPicker{Title: "Keep only", Meta: c.caption()}
	in := metricInputs(model, c, m.offset())
	var cube *metricCube
	if in.series.ReceivedAt.Present && in.series.Refusal.Code == "" {
		v := m.metricCube(in.series)
		cube = &v
	}
	kind, unit := in.kindUnit()
	if split {
		p.Title = "Split"
		p.add("", "no split", c.By == "", func() { n := c; n.By = ""; m.edit(n) })
	}
	for _, name := range in.attrs {
		if !split && name == c.By {
			continue
		}
		values := map[client.Scalar]string{}
		if cube != nil {
			n := c.withFilter(name, client.Scalar{})
			n.By = name
			d := cube.cut(n, kind, unit)
			for _, row := range d.strips {
				values[row.key] = d.trackFigure(row)
			}
		}
		for _, value := range model.MetricValues {
			if value.Source == in.def.Source && value.Metric == c.Metric && value.Name == name && value.Value.Kind >= client.StringScalar {
				v := metricAttr(value.Value)
				if _, ok := values[v]; !ok {
					values[v] = "no measurements"
				}
			}
		}
		if split {
			n := c.withFilter(name, client.Scalar{})
			n.By = name
			p.add("", name, c.By == name, func() { m.edit(n) })
			p.Rows[len(p.Rows)-1].Figure = fmt.Sprintf("%d values", len(values))
			continue
		}
		current := c.Filters[name]
		if current.Kind != client.MissingScalar {
			if _, ok := values[current]; !ok {
				values[current] = "no measurements"
			}
		}
		p.add(name, "any "+name, current.Kind == client.MissingScalar, func() { m.edit(c.withFilter(name, client.Scalar{})) })
		keys := slices.Collect(maps.Keys(values))
		slices.SortFunc(keys, compareMetricValues)
		for _, v := range keys {
			if v.Kind == client.MissingScalar { // not set is a strip, not a scalar equality filter
				continue
			}
			p.add(name, metricValue(v), current == v, func() { m.edit(c.withFilter(name, v)) })
			p.Rows[len(p.Rows)-1].Figure = values[v]
		}
	}
	return p
}
