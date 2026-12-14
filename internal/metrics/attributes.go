package metrics

import (
	"fmt"
	"maps"
	"slices"

	"tau/internal/client"
)

// AttributeChoice is a snapshot: the chart describes the edit even if the
// catalogue or measurements change before the user picks it.
type AttributeChoice struct {
	Group, Title, Figure string
	Current              bool
	Chart                Chart
}

func (cache *Cache) AttributeChoices(model client.Model, c Chart, offset int, split bool) []AttributeChoice {
	in := Inputs(model, c, offset)
	var cube *metricCube
	if in.series.ReceivedAt.Present && in.series.Refusal.Code == "" {
		v := cache.rollup(in.series)
		cube = &v
	}
	kind, unit := in.kindUnit()
	var choices []AttributeChoice
	if split {
		n := c
		n.By = ""
		choices = append(choices, AttributeChoice{Title: "no split", Current: c.By == "", Chart: n})
	}
	for _, name := range in.attrs {
		if !split && name == c.By {
			continue
		}
		values := map[client.Scalar]string{}
		n := c.WithFilter(name, client.Scalar{})
		n.By = name
		if cube != nil {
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
			choices = append(choices, AttributeChoice{Title: name, Figure: fmt.Sprintf("%d values", len(values)), Current: c.By == name, Chart: n})
			continue
		}
		current := c.Filter(name)
		if current.Kind != client.MissingScalar {
			if _, ok := values[current]; !ok {
				values[current] = "no measurements"
			}
		}
		choices = append(choices, AttributeChoice{Group: name, Title: "any " + name,
			Current: current.Kind == client.MissingScalar, Chart: c.WithFilter(name, client.Scalar{})})
		keys := slices.Collect(maps.Keys(values))
		slices.SortFunc(keys, compareMetricValues)
		for _, v := range keys {
			if v.Kind == client.MissingScalar { // not set is a strip, not a scalar equality filter
				continue
			}
			choices = append(choices, AttributeChoice{Group: name, Title: metricValue(v), Figure: values[v], Current: current == v, Chart: c.WithFilter(name, v)})
		}
	}
	return choices
}
