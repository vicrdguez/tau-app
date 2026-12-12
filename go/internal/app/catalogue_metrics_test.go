package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

func TestFT16MountedMetricRefreshKeepsStripAndOrderUntilReopen(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	if err := server.Write(local.Metrics, []byte(`{"pins":[{"project":"render-core","metric":"pi.ai.cost","range":"7d","by":"model"}]}`)); err != nil {
		t.Fatal(err)
	}
	r := mountMetricDemo(t, server, epoch, 1280, Ember, "")
	open := func() {
		t.Helper()
		r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
		r.Advance(60 * time.Millisecond)
		r.press(ui.KeyEnter)
		r.Advance(80 * time.Millisecond)
		workspaceText(t, r.Tester, "one strip per model")
	}
	open()
	strips := func() (names []string, selected string) {
		t.Helper()
		// The chart's group may be remounted when a data-only change
		// changes the figure widths. The stage is the stable viewport.
		stage := catalogueRect(convBounds(t, r.Tester, "Stage"))
		var rows []ui.AccessInfo
		for _, row := range r.AccessAll() {
			b := catalogueRect(row.Bounds)
			if row.Role == ui.RoleListItem && !b.Empty() && b.In(stage) {
				rows = append(rows, row)
			}
		}
		slices.SortFunc(rows, func(a, b ui.AccessInfo) int {
			switch {
			case a.Bounds.Y < b.Bounds.Y:
				return -1
			case a.Bounds.Y > b.Bounds.Y:
				return 1
			default:
				return 0
			}
		})
		for _, row := range rows {
			name, _, _ := strings.Cut(row.Name, ",")
			names = append(names, name)
			if row.Selected {
				if selected != "" {
					t.Fatalf("two strips selected: %q and %q", selected, row.Name)
				}
				selected = name
			}
		}
		return names, selected
	}
	before, first := strips()
	if len(before) < 2 || first != before[0] {
		t.Fatalf("fixture needs ranked strips and a selected first strip: %q / %q", before, first)
	}
	r.press(ui.KeyJ)
	_, target := strips()
	if target == first || target == "" {
		t.Fatalf("did not select a different strip: %q", target)
	}

	// This is a chart unit test at the store seam. Replace values of an
	// already-held metric, with the same names/id and a new receipt time.
	// Give the last visible model the unmistakably largest total.
	bumped := before[len(before)-1]
	replaced := false
	r.model.Update(func(m *client.Model) {
		m.Metrics = slices.Clone(m.Metrics)
		for i, se := range m.Metrics {
			if se.Query.Project != "render-core" || se.Query.Metric != "pi.ai.cost" {
				continue
			}
			se.Samples = slices.Clone(se.Samples)
			for j, s := range se.Samples {
				for _, a := range se.Attributes {
					if a.Set == s.Attrs && a.Name == "model" && a.Value.Text == bumped {
						se.Samples[j].Sum = client.SampleValue{V: "100"}
						replaced = true
						break
					}
				}
			}
			se.ReceivedAt.Millis++
			m.Metrics[i] = se
		}
	})
	if !replaced {
		t.Fatalf("no recorded sample for rendered model %q", bumped)
	}
	// Advance through the native layout of the replacement plot nodes;
	// the very first frame after invalidating figure widths has no boxes.
	r.Advance(80 * time.Millisecond)
	if now, selected := strips(); !slices.Equal(now, before) || selected != target {
		t.Fatalf("refresh moved strips or selection: %q/%q -> %q/%q", before, target, now, selected)
	}
	// Reopen the pin through the real board; the same reply now ranks
	// the higher sum first instead of taking the old chart's held order.
	open()
	if now, _ := strips(); len(now) < 2 || now[0] != bumped {
		t.Fatalf("reopened model cut didn't rank the updated total first: %q, want %q first", now, bumped)
	}
}
