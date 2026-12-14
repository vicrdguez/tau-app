package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
	"tau/internal/metrics"
)

func TestMetricsFailedPinWritesDoNotPublishOrConsumeUndo(t *testing.T) {
	root := filepath.Join(t.TempDir(), "profile")
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
	p, err := local.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := metricsServer(t, p, "https://a.example")
	const a = `{"project":"alpha","metric":"a","range":"7d"}`
	const b = `{"project":"alpha","metric":"b","range":"7d"}`
	const both = `{"pins":[` + a + `,` + b + `],"unpinned":null}`
	const onlyB = `{"pins":[` + b + `],"unpinned":null}`
	writeIdentityDoc(t, s, local.Metrics, both)
	paths, err := filepath.Glob(filepath.Join(root, "servers", "*", string(local.Metrics)))
	if err != nil || len(paths) != 1 {
		t.Fatalf("pin path: %v %v", paths, err)
	}
	m := newMetricsPage(s.MetricsFile(), metricsOptions{})
	m.SelectPin(b)
	m.Run("metrics.unpin", 0, 1, a)
	requireIdentityDoc(t, s, local.Metrics, onlyB)

	// A different process damages the document after this board loaded it.
	// local.Write must refuse replacement; no in-memory edit may leak through.
	const damaged = `{"pins":[null]}`
	if err := os.WriteFile(paths[0], []byte(damaged), 0600); err != nil {
		t.Fatal(err)
	}
	next := metrics.Chart{Project: "alpha", Metric: "b", Range: client.Hour1}
	m.open(next, b)
	m.Run("chart.pin", 0, 1, "")
	if m.view().from.Peek() != b || m.writeErr.Peek() == "" {
		t.Fatal("failed update changed the opener or lost the save error")
	}
	m.current.Set(nil)
	m.Run("metrics.unpin", 0, 1, b)
	m.Run("metrics.restore", 0, 1, "")
	if pins := m.visiblePins(); len(pins) != 1 || pins[0].Key() != b || m.SelectedPin() != b {
		t.Fatalf("failed edits changed the visible board or cursor: %+v, %q", pins, m.SelectedPin())
	}
	if got, err := os.ReadFile(paths[0]); err != nil || string(got) != damaged {
		t.Fatalf("failed edits wrote %q, %v", got, err)
	}
	if err := os.WriteFile(paths[0], []byte(onlyB), 0600); err != nil {
		t.Fatal(err)
	}
	m.Run("metrics.restore", 0, 1, "")
	requireIdentityDoc(t, s, local.Metrics, both)
	if m.SelectedPin() != a || m.writeErr.Peek() != "" {
		t.Fatal("retry did not restore the original undo, select it and clear the save error")
	}
}

func TestMetricsSameReceiptReplacementKeepsEarlierDrawing(t *testing.T) {
	c := metrics.Chart{Project: "alpha", Metric: "a", Range: client.Hour1, By: "kind"}
	a := client.Scalar{Kind: client.StringScalar, Text: "a"}
	b := client.Scalar{Kind: client.StringScalar, Text: "b"}
	s := client.Series{Query: c.Query(0), Kind: "counter", ReceivedAt: metricStamp(1000),
		Samples:    []client.Sample{metricSample(0, 1, "10", "10", "10")},
		Attributes: []client.Attribute{{Name: "kind", Value: a}}}
	model := client.Model{Metrics: []client.Series{s}}
	server := metricsServer(t, local.Memory(), "https://a.example")
	m := newMetricsPage(server.MetricsFile(), metricsOptions{Model: ui.NewStore(model), Offset: func() int { return 0 }})
	m.open(c, "")
	tt := ui.NewTester(m.Mount, 580, 300)
	defer tt.Close()

	before := m.drawn(model, c, 0)
	s.Samples = []client.Sample{metricSample(0, 1, "20", "20", "20")}
	model.Metrics = []client.Series{s}
	changedSample := m.drawn(model, c, 0)
	s.Attributes = slices.Clone(s.Attributes)
	s.Attributes[0].Value = b
	model.Metrics = []client.Series{s}
	changedAttribute := m.drawn(model, c, 0)
	for _, tc := range []struct {
		drawing metrics.Drawing
		key     client.Scalar
		want    string
	}{
		{before, a, "a 10 · every kind 10"},
		{changedSample, a, "a 20 · every kind 20"},
		{changedAttribute, b, "b 20 · every kind 20"},
	} {
		if got := tc.drawing.Readout(59, tc.key); !strings.Contains(got, tc.want) {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
