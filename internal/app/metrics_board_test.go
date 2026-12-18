package app

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
	"tau/internal/metrics"
)

func TestMetricsBoardLayout(t *testing.T) {
	for _, size := range []struct{ w, h float32 }{{1200, 900}, {920, 760}, {480, 640}} {
		t.Run(fmt.Sprintf("%.0fx%.0f", size.w, size.h), func(t *testing.T) {
			pins := []metrics.Chart{
				{Project: "render-core", Metric: "pi.durable.phase.duration", Range: client.Hour1},
				{Project: "render-core", Metric: "pi.durable.phase.duration", Range: client.Hour1, By: "phase"},
				{Project: "render-core", Metric: "pi.durable.phase.duration", Range: client.Hour1, By: "task"},
			}
			overflow := size.w == 480
			if overflow {
				pins = append(pins,
					metrics.Chart{Project: "forecasts", Metric: "pi.durable.tasks.active", Range: client.Hour1},
					metrics.Chart{Project: "forecasts", Metric: "pi.durable.tasks.active", Range: client.Hours24},
					metrics.Chart{Project: "forecasts", Metric: "pi.durable.tasks.active", Range: client.Days7},
					metrics.Chart{Project: "scratch", Metric: "pi.ai.tokens", Range: client.Hour1},
				)
			}
			s := metricsServer(t, local.Memory(), "https://a.example")
			doc, err := json.Marshal(struct {
				Pins     []metrics.Chart `json:"pins"`
				Unpinned *metrics.Chart  `json:"unpinned"`
			}{Pins: pins})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Write(local.Metrics, doc); err != nil {
				t.Fatal(err)
			}
			m := newMetricsPage(s.MetricsFile(), metricsOptions{Model: ui.NewStore(metricsFixtureModel())})
			tt := ui.NewTester(m.Mount, size.w, size.h)
			defer tt.Close()
			bounds := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return r
			}
			title := bounds("Metrics")
			group := bounds("render-core 3 charts")
			list := bounds("Pinned charts")
			titleBottom := title.Y + title.H
			// The group and Peek start within one title line of the title's bottom,
			// not halfway down the stage. Allow for padding and different fonts.
			const maxGap = 24
			if gap := group.Y - titleBottom; gap < 0 || gap > maxGap {
				t.Errorf("first group starts %.1f DIP below the title (want 0–%d)", gap, maxGap)
			}
			if size.w == 1200 {
				found := false
				for _, n := range tt.Access().Nodes {
					if n.Label == "pi.durable.phase.duration" && n.Bounds.X >= float64(list.X+list.W) && n.Bounds.H > 0 {
						found = true
						if gap := n.Bounds.Y - float64(titleBottom); gap < 0 || gap > maxGap {
							t.Errorf("Peek starts %.1f DIP below the title (want 0–%d)", gap, maxGap)
						}
					}
				}
				if !found {
					t.Error("no visible Peek heading to the right of the pinned list")
				}
			}
			if overflow {
				const tail = "scratch 1 chart"
				bottom := list.Y + list.H
				if bottom > size.h || bounds(tail).Y < bottom {
					t.Fatalf("last group must start below a bounded viewport: list %+v, last group %+v", list, bounds(tail))
				}
				tt.Scroll(list.Center(), 0, 1000)
				last := bounds(tail)
				if last.Y < list.Y || last.Y+last.H > bottom || bounds("Metrics") != title {
					t.Fatalf("wheel did not reveal the last group under a stationary title: list %+v, last group %+v", list, last)
				}
			}
		})
	}
}
