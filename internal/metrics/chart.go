// Package metrics owns chart identities, the pins document and the derivation
// of drawings from exact client query slots. It does not watch or write data.
package metrics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"tau/internal/client"
	"tau/internal/content"
)

// Key is the comparable serialized cut. It has no samples or absolute times,
// so a jump asks the same question anew. The zero key addresses no chart.
type Key string

// Decode accepts the legacy chart defaults used by saved routes. The device
// store separately validates the pins document before passing its bytes in.
func (k Key) Decode() (Chart, error) {
	var c Chart
	if err := json.Unmarshal([]byte(k), &c); err != nil {
		return Chart{}, err
	}
	if c.Project == "" || c.Metric == "" {
		return Chart{}, fmt.Errorf("missing Metrics project or metric")
	}
	return c, nil
}

// Chart is a cut of one metric query. Edits copy the cut; WithFilter is the
// only way to change a cut's set of filters without decoding a new chart.
type Chart struct {
	Project client.ProjectID
	Metric  client.MetricName
	Range   client.MetricRange
	By      string
	filters map[string]client.Scalar // immutable once part of a chart
	Plot    Plot                     // zero: follow the kind's default
}

type Plot struct {
	Stat string `json:"stat"`
	Mark string `json:"mark"`
}

func (c Chart) Query(offset int) client.Query {
	return client.Query{Project: c.Project, Metric: c.Metric, Range: c.Range, OffsetMinutes: offset}
}

type RangeInfo struct {
	id                     string
	Words, Bucket, Refresh string
	minutes, Buckets       int
}

// Range describes the bucket and refresh cadence for a supported range.
func Range(r client.MetricRange) RangeInfo { return metricRanges[r] }

var metricRanges = [...]RangeInfo{
	client.Hour1:   {"1h", "last hour", "1 min", "10 s", 1, 60},
	client.Hours24: {"24h", "last 24 hours", "15 min", "1 min", 15, 96},
	client.Days7:   {"7d", "last 7 days", "2 h", "5 min", 120, 84},
}

func Plots(kind string) []Plot {
	switch kind {
	case "counter":
		return []Plot{{"total", "bars"}, {"total", "line"}, {"count", "bars"}}
	case "histogram":
		return []Plot{{"mean", "band"}, {"mean", "line"}, {"min", "line"}, {"max", "line"}, {"count", "bars"}, {"total", "bars"}}
	case "upDownCounter":
		return []Plot{{"total", "bars"}, {"total", "line"}}
	default:
		return nil
	}
}

func (p Plot) inUse(kind string) Plot {
	ps := Plots(kind)
	if len(ps) != 0 && !slices.Contains(ps, p) {
		return ps[0]
	}
	return p
}

func (p Plot) Words(kind string, r client.MetricRange) string {
	used := p.inUse(kind)
	if used == (Plot{}) {
		return "default"
	}
	stat := used.Stat
	if kind == "upDownCounter" {
		stat = "net change"
	}
	mark := " as " + used.Mark
	if used.Mark == "line" {
		mark = " as a line"
	} else if used.Mark == "band" {
		mark = " over min to max"
	}
	lead := ""
	if p != used {
		lead = "default: "
	}
	return lead + stat + " per " + metricRanges[r].Bucket + mark
}

func metricLimits(kind string) string {
	switch kind {
	case "counter":
		return "A counter keeps totals per bucket. It can't show the value of one measurement or a rate finer than a bucket."
	case "histogram":
		return "A histogram keeps count, sum, min and max. It can't show percentiles, a median or the distribution's shape."
	case "upDownCounter":
		return "An upDownCounter keeps net change. It can't show the level (for example, tasks active now)."
	default:
		return "The server hasn't described how this metric was measured."
	}
}

// This is the private metrics.json document shape, not a server response.
// Marshal scalars as their original JSON types instead of the client structs.
type metricDiskChart struct {
	Project client.ProjectID  `json:"project"`
	Metric  client.MetricName `json:"metric"`
	Range   string            `json:"range,omitempty"`
	By      string            `json:"by,omitempty"`
	Filters map[string]any    `json:"filters,omitempty"`
	Plot    *Plot             `json:"plot,omitempty"`
}

func (c Chart) MarshalJSON() ([]byte, error) {
	var d metricDiskChart
	d.Project, d.Metric, d.Range, d.By = c.Project, c.Metric, metricRanges[c.Range].id, c.By
	if c.Plot != (Plot{}) {
		d.Plot = &c.Plot
	}
	if len(c.filters) != 0 {
		d.Filters = make(map[string]any, len(c.filters))
	}
	for key, v := range c.filters {
		v = metricAttr(v)
		switch v.Kind {
		case client.StringScalar:
			d.Filters[key] = v.Text
		case client.BoolScalar:
			d.Filters[key] = v.Bool
		case client.NumberScalar:
			d.Filters[key] = json.Number(v.Number)
		default:
			return nil, fmt.Errorf("invalid Metrics filter %q", key)
		}
	}
	return json.Marshal(d)
}

func (c *Chart) UnmarshalJSON(b []byte) error {
	var d metricDiskChart
	r := json.NewDecoder(bytes.NewReader(b))
	r.UseNumber()
	if err := r.Decode(&d); err != nil {
		return err
	}
	*c = Chart{Project: d.Project, Metric: d.Metric, Range: client.Days7, By: d.By}
	for i, s := range metricRanges {
		if d.Range != "" && d.Range == s.id {
			c.Range = client.MetricRange(i)
			break
		}
	}
	if d.Plot != nil {
		c.Plot = *d.Plot
	}
	if len(d.Filters) > 0 {
		c.filters = make(map[string]client.Scalar, len(d.Filters))
	}
	for key, value := range d.Filters {
		var v client.Scalar
		switch value := value.(type) {
		case string:
			v = client.Scalar{Kind: client.StringScalar, Text: value}
		case bool:
			v = client.Scalar{Kind: client.BoolScalar, Bool: value}
		case json.Number:
			v = client.Scalar{Kind: client.NumberScalar, Number: string(value)}
		default:
			return fmt.Errorf("unsupported Metrics filter %q", key)
		}
		c.filters[key] = metricAttr(v)
	}
	return nil
}

// A chart is its own identity; canonical local bytes keep the key comparable
// and detached from mutable map storage. There is no separate pin ID on disk.
func (c Chart) Key() Key {
	b, _ := c.MarshalJSON() // constructed or read charts have only valid scalars
	return Key(b)
}

func (c Chart) CutLabel() string {
	var parts []string
	if c.By != "" {
		parts = append(parts, "by "+content.Plain(c.By))
	}
	if keep := c.Kept(); keep != "" {
		parts = append(parts, keep)
	}
	return strings.Join(parts, " · ")
}

func (c Chart) Caption() string {
	if cut := c.CutLabel(); cut != "" {
		return content.Plain(string(c.Metric)) + " · " + cut
	}
	return content.Plain(string(c.Metric))
}

func (c Chart) Filter(name string) client.Scalar { return c.filters[name] }

func (c Chart) SameFilters(other Chart) bool { return maps.Equal(c.filters, other.filters) }

func (c Chart) WithFilter(name string, value client.Scalar) Chart {
	c.filters = maps.Clone(c.filters)
	if value.Kind == client.MissingScalar {
		delete(c.filters, name)
	} else {
		if c.filters == nil {
			c.filters = make(map[string]client.Scalar)
		}
		c.filters[name] = metricAttr(value)
	}
	return c
}
