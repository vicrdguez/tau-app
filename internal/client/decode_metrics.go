package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// decodeMetrics reads one query's original intervals. No chart buckets or
// statistics are derived here, and an empty result is not a refusal.
func decodeMetrics(q Query, data []byte) (Series, error) {
	items, _, err := readItems(data)
	if err != nil {
		return Series{}, err
	}
	s := Series{Query: q, Samples: make([]Sample, 0, len(items))}
	seen := map[AttributeSet]bool{}
	for i, raw := range items {
		o := obj(raw)
		at, name := stamp(o["intervalMs"]), MetricName(str(o["name"]))
		count, hasCount := readUint(o["count"])
		if !at.Present || !hasCount || name == "" || name != q.Metric {
			return Series{}, fmt.Errorf("metric item %d: expected query's metric name, interval and count", i)
		}
		kind, unit := str(o["kind"]), str(o["unit"])
		if (kind != "" && s.Kind != "" && s.Kind != kind) || (unit != "" && s.Unit != "" && s.Unit != unit) {
			return Series{}, fmt.Errorf("metric item %d: kind or unit changed within one series", i)
		}
		if kind != "" {
			s.Kind = kind
		}
		if unit != "" {
			s.Unit = unit
		}
		attrs, err := readAttributes(o["attributes"])
		if err != nil {
			return Series{}, fmt.Errorf("metric item %d: %w", i, err)
		}
		if !seen[attrs] {
			a := obj(o["attributes"])
			for _, key := range slices.Sorted(maps.Keys(a)) {
				s.Attributes = append(s.Attributes, Attribute{Set: attrs, Name: key, Value: scalarField(a, key)})
			}
			seen[attrs] = true
		}
		s.Samples = append(s.Samples, Sample{
			At: at, Attrs: attrs, Count: count,
			Sum: sampleValue(o["sum"]), Min: sampleValue(o["min"]), Max: sampleValue(o["max"]),
		})
	}
	return s, nil
}

func readAttributes(raw any) (AttributeSet, error) {
	if raw == nil {
		return AttributeSet{}, nil
	}
	a := obj(raw)
	if a == nil {
		return AttributeSet{}, errors.New("attributes must be an object")
	}
	if len(a) == 0 {
		return AttributeSet{}, nil
	}
	for key, value := range a {
		switch value.(type) {
		case string, bool, json.Number:
		default:
			return AttributeSet{}, fmt.Errorf("metric attribute %q is not a scalar", key)
		}
	}
	// JSON sorts the map's keys, retaining types and exact number text. Only
	// the comparable identity leaves this function, not the wire object.
	key, err := json.Marshal(a)
	return AttributeSet{key: string(key)}, err
}

func sampleValue(raw any) SampleValue {
	if n, ok := raw.(json.Number); ok {
		return SampleValue{V: string(n)}
	}
	return SampleValue{Missing: true}
}

type telemetryRead struct {
	Metrics    []MetricDef
	Attributes []MetricAttribute
	Values     []MetricAttributeValue
}

func decodeTelemetry(data []byte) (telemetryRead, error) {
	items, _, err := readItems(data)
	if err != nil {
		return telemetryRead{}, err
	}
	var out telemetryRead
	for i, raw := range items {
		o := obj(raw)
		source := MetricSource(str(o["source"]))
		if source == "" {
			return telemetryRead{}, fmt.Errorf("telemetry item %d: expected source", i)
		}
		metrics := obj(obj(o["schema"])["metrics"])
		for _, key := range slices.Sorted(maps.Keys(metrics)) {
			m := obj(metrics[key])
			name := MetricName(key)
			out.Metrics = append(out.Metrics, MetricDef{
				Source: source, Name: name, Kind: str(m["kind"]), Unit: str(m["unit"]), Description: str(m["description"]),
			})
			attrs := obj(m["attributes"])
			for _, key := range slices.Sorted(maps.Keys(attrs)) {
				a := obj(attrs[key])
				out.Attributes = append(out.Attributes, MetricAttribute{
					Source: source, Metric: name, Name: key, Type: str(a["type"]), Description: str(a["description"]),
					Cardinality: str(a["cardinality"]), Required: yes(a["required"]),
				})
				for i, raw := range array(a["values"]) {
					if v := scalar(raw, true); v.Kind != MissingScalar {
						out.Values = append(out.Values, MetricAttributeValue{Source: source, Metric: name, Name: key, Index: i, Value: v})
					}
				}
			}
		}
	}
	return out, nil
}
