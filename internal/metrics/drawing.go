package metrics

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"tau/internal/client"
	"tau/internal/content"
)

const NoTelemetry = "This server has no telemetry. It may be older than this client."

// Drawing holds an immutable, exact cut. Text and plot projections do not
// expose the bucket rows or their arithmetic.
type Drawing struct {
	cut             metricCut
	def             client.MetricDef
	attrs           []string
	summary, figure string
	available       bool
}

// Input binds a cut to its exact series and relevant catalogue data. A model
// subscription for one chart can compare snapshots without comparing the poll.
type Input struct {
	chart  Chart
	series client.Series
	def    client.MetricDef
	attrs  []string
}

func Inputs(model client.Model, c Chart, offset int) Input {
	q := c.Query(offset)
	in := Input{chart: c, series: client.Series{Query: q}}
	if i := slices.IndexFunc(model.Metrics, func(s client.Series) bool { return s.Query == q }); i >= 0 {
		in.series = model.Metrics[i]
	}
	for _, def := range Catalogue(model, c.Project) {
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

// Equal compares snapshots selected for the same chart.
func (in Input) Equal(other Input) bool {
	a, b := in.series, other.series
	return in.def == other.def && slices.Equal(in.attrs, other.attrs) &&
		a.Query == b.Query && a.Kind == b.Kind && a.Unit == b.Unit && a.ReceivedAt == b.ReceivedAt &&
		a.NoReplyAt == b.NoReplyAt && a.Refusal == b.Refusal && slices.Equal(a.Samples, b.Samples) && slices.Equal(a.Attributes, b.Attributes)
}

func (in Input) Kind() string {
	kind, _ := in.kindUnit()
	return kind
}

func (in Input) kindUnit() (kind, unit string) {
	if in.series.Kind != "" {
		return in.series.Kind, in.series.Unit
	}
	return in.def.Kind, in.def.Unit
}

func (cache *Cache) Draw(in Input, noTelemetry bool) (d Drawing) {
	c := in.chart
	d.def, d.attrs = in.def, in.attrs
	d.cut.chart = c
	d.cut.kind, d.cut.unit = in.kindUnit()
	s := in.series
	switch {
	case noTelemetry || s.Refusal.Code == "unknown_call":
		d.summary = NoTelemetry
	case s.Refusal.Code == "telemetry_unavailable":
		p := content.Plain(string(c.Project))
		d.figure = p + " opened without telemetry"
		d.summary = "The server opened " + p + " without telemetry, so it keeps no metrics for it. Its log names the cause in a line that starts with tau: telemetry " + p + "."
	case s.Refusal.Code == "unknown_project":
		d.summary = content.Plain(string(c.Project)) + " is gone from the server"
	case s.Refusal.Code != "":
		d.summary = "The server refused this measurement read: " + content.Plain(s.Refusal.Message)
		if s.Refusal.Message == "" {
			d.summary += content.Plain(s.Refusal.Code)
		}
	case !s.ReceivedAt.Present && s.NoReplyAt.Present:
		d.summary = "No reply from the server. Asking again."
	case !s.ReceivedAt.Present:
		d.summary = "Nothing received from the server yet"
	default:
		d.cut = cache.rollup(s).cut(c, d.cut.kind, d.cut.unit)
		if d.cut.all.total.count == nil {
			d.figure = "No measurements in the " + metricRanges[c.Range].Words
			d.summary = fmt.Sprintf("No measurements of %s in %s in the %s.", content.Plain(string(c.Metric)), content.Plain(string(c.Project)), metricRanges[c.Range].Words)
		} else if len(Plots(d.cut.kind)) == 0 {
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

func (d Drawing) Limits() string {
	if d.def.Name == "" {
		return "This metric is not in the server's schemas now. " + metricLimits(d.cut.kind)
	}
	return metricLimits(d.cut.kind)
}

func (d Drawing) Available() bool { return d.available }
func (d Drawing) Summary() string { return d.summary }
func (d Drawing) Figure() string  { return d.figure }
func (d Drawing) Kind() string    { return d.cut.kind }

func (d Drawing) SummaryLead() string    { return d.cut.summaryLead() }
func (d Drawing) UnknownNotes() []string { return d.cut.unknownNotes() }

// Readout names the selected strip and the aggregate at the same bucket.
func (d Drawing) Readout(i int, key client.Scalar) string { return d.cut.readout(i, key) }

// LatestReadout is the peek readout across all strips, even if one is unset.
func (d Drawing) LatestReadout() string {
	d.cut.strips = nil
	return d.cut.readout(d.cut.window.n-1, client.Scalar{})
}

func (d Drawing) StripCount() int              { return len(d.cut.strips) }
func (d Drawing) StripKey(i int) client.Scalar { return d.cut.strips[i].key }

func (d Drawing) StripIndex(key client.Scalar) int {
	return slices.IndexFunc(d.cut.strips, func(row metricTrack) bool { return row.key == key })
}

func (d Drawing) Details() []struct{ Label, Body string } {
	c, r := d.cut.chart, Range(d.cut.chart.Range)
	return []struct{ Label, Body string }{
		{"About", fmt.Sprintf("%s · from %s · %s · unit %s · bucket %s · refresh every %s", c.Metric, d.def.Source, d.cut.kind, d.cut.unit, r.Bucket, r.Refresh)},
		{"Description", d.def.Description},
		{"Attributes", strings.Join(d.attrs, ", ")},
		{"It can't show", d.Limits()},
	}
}

// StripOrder belongs to one mounted chart. It keeps surviving strips in the
// order first shown and appends new strips in rank order. A reopen starts fresh.
type StripOrder struct{ keys []client.Scalar }

func (o *StripOrder) Apply(d Drawing) Drawing {
	if !d.available || len(d.cut.strips) == 0 {
		return d
	}
	ranked := make([]client.Scalar, len(d.cut.strips))
	rows := make(map[client.Scalar]metricTrack, len(ranked))
	for i, row := range d.cut.strips {
		ranked[i] = row.key
		rows[row.key] = row
	}
	o.keys = metricStripOrder(o.keys, ranked)
	strips := make([]metricTrack, 0, len(o.keys))
	for _, key := range o.keys {
		strips = append(strips, rows[key])
	}
	d.cut.strips = strips
	return d
}

// Group in picker order: bound extensions first, then core sources in the
// reverse of the server's core catalogue order. No workflow names are special.
func Catalogue(model client.Model, project client.ProjectID) []client.MetricDef {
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
