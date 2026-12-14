package metrics

import (
	"slices"

	"tau/internal/client"
)

// Cache reuses rollups across cuts of an exact query. The view owns its
// lifetime and decides which watched queries to keep. As elsewhere in the
// client model, held sample and attribute slices are immutable snapshots.
// A nil cache draws without retaining rollups.
type Cache struct {
	queries map[client.Query]cachedRollup
}

type cachedRollup struct {
	series client.Series
	cube   metricCube
}

func (c *Cache) Retain(qs []client.Query) {
	for q := range c.queries {
		if !slices.Contains(qs, q) {
			delete(c.queries, q)
		}
	}
}

func (c *Cache) rollup(s client.Series) metricCube {
	if c == nil {
		return rollupMetrics(s)
	}
	if cached, ok := c.queries[s.Query]; ok && cached.series.ReceivedAt == s.ReceivedAt &&
		slices.Equal(cached.series.Samples, s.Samples) && slices.Equal(cached.series.Attributes, s.Attributes) {
		return cached.cube
	}
	cube := rollupMetrics(s)
	if c.queries == nil {
		c.queries = make(map[client.Query]cachedRollup)
	}
	c.queries[s.Query] = cachedRollup{s, cube}
	return cube
}
