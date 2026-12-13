package app

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

func metricStamp(ms int64) client.Stamp { return client.Stamp{Millis: ms, Present: true} }

func metricSample(ms int64, n uint64, sum, lo, hi string) client.Sample {
	v := func(s string) client.SampleValue { return client.SampleValue{V: s, Missing: s == ""} }
	return client.Sample{At: metricStamp(ms), Count: n, Sum: v(sum), Min: v(lo), Max: v(hi)}
}

func TestFT1FT4FT5MetricsBucketFacts(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rows       []client.Sample
		want, note string
	}{
		{"weighted mean and extrema", []client.Sample{metricSample(0, 3, "60", "10", "30"), metricSample(10000, 1, "100", "100", "100")}, "4 measurements · mean 40 · max 100", ""},
		{"null sum keeps the count", []client.Sample{metricSample(0, 3, "60", "10", "30"), metricSample(10000, 1, "", "100", "100")}, "4 measurements · mean unknown · max 100", "a measurement was not a finite number"},
		{"null min does not poison mean", []client.Sample{metricSample(0, 1, "25", "", "25")}, "1 measurement · mean 25 · max 25", "a measurement was not a finite number"},
		{"measured zero", []client.Sample{metricSample(0, 1, "0", "0", "0")}, "1 measurement · mean 0 · max 0", ""},
		{"no measurements", nil, "no measurements", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := client.Query{Project: "proj", Metric: "work.wait", Range: client.Hour1, OffsetMinutes: 330}
			c := metricChart{Project: q.Project, Metric: q.Metric, Range: q.Range}
			s := client.Series{Query: q, Kind: "histogram", Samples: tc.rows, ReceivedAt: metricStamp(63000)}
			cut := rollupMetrics(s).cut(c, s.Kind, s.Unit)
			if got := cut.readout(58, client.Scalar{}); !strings.Contains(got, tc.want) || strings.Contains(got, "so far") {
				t.Errorf("previous bucket: %q, want %q", got, tc.want)
			}
			if got := cut.readout(59, client.Scalar{}); !strings.Contains(got, "05:31 to now · so far no measurements") {
				t.Errorf("newest bucket at offset +05:30: %q", got)
			}
			if got := strings.Join(cut.unknownNotes(), " "); strings.Contains(got, "unknown:") != (tc.note != "") || !strings.Contains(got, tc.note) {
				t.Errorf("unknown note = %q, want %q", got, tc.note)
			}
		})
	}
}

func TestMetricsKnownBucketsUseTheirOwnWeightsAndExactTotals(t *testing.T) {
	q := client.Query{Project: "proj", Metric: "t", Range: client.Hour1}
	c := metricChart{Project: q.Project, Metric: q.Metric, Range: q.Range}
	histogram := client.Series{Query: q, ReceivedAt: metricStamp(123000), Kind: "histogram", Samples: []client.Sample{
		metricSample(0, 3, "60", "10", "30"), metricSample(10000, 1, "100", "100", "100"),
		metricSample(60000, 20, "", "1", "400"), metricSample(120000, 1, "20", "20", "20"),
	}}
	cut := rollupMetrics(histogram).cut(c, histogram.Kind, histogram.Unit)
	if got := cut.summary([]string{"outcome", "task"}); got != "25 measurements in the last hour, merged over every outcome and task · mean 36 · max 400 · min 1" {
		t.Fatalf("summary = %q", got)
	}
	counter := client.Series{Query: q, ReceivedAt: metricStamp(3000), Kind: "upDownCounter", Samples: []client.Sample{
		metricSample(0, 1, "9007199254740993.01", "1", "1"), metricSample(0, 1, "-9007199254740993", "-1", "-1"),
	}}
	signed := rollupMetrics(counter).cut(c, counter.Kind, counter.Unit)
	if got := signed.summary(nil); got != "net change +0.01 in the last hour" {
		t.Fatal(got)
	}
}

func TestFT6FT7FT8FT9MetricsPlotsAndCopy(t *testing.T) {
	for _, tc := range []struct {
		kind    string
		def     metricPlot
		options int
		limits  string
	}{
		{"counter", metricPlot{"total", "bars"}, 3, "one measurement"},
		{"histogram", metricPlot{"mean", "band"}, 6, "percentiles"},
		{"upDownCounter", metricPlot{"total", "bars"}, 2, "level"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			p := metricPlots(tc.kind)
			if len(p) != tc.options || p[0] != tc.def {
				t.Fatalf("plots: %v", p)
			}
			for _, v := range p {
				if v.Mark == "bars" && v.Stat != "total" && v.Stat != "count" {
					t.Errorf("non-additive bar: %v", v)
				}
			}
			if got := metricLimits(tc.kind); !strings.Contains(got, tc.limits) {
				t.Fatal(got)
			}
		})
	}
	model := metricsFixtureModel()
	c := metricChart{Project: "render-core", Metric: "pi.durable.phase.duration", Range: client.Hour1,
		Filters: map[string]client.Scalar{"phase": {Kind: client.StringScalar, Text: "implement"}}, By: "task"}
	d := (&metricsPage{}).drawn(model, c, 0)
	for _, want := range []string{"last hour", "where phase is implement", "merged over every outcome", "measurements", "mean", "max", "min"} {
		if !strings.Contains(d.summary, want) {
			t.Errorf("missing %q in %q", want, d.summary)
		}
	}
	if !strings.Contains(d.figure, " · max ") {
		t.Errorf("pin figure: %q", d.figure)
	}
	if got := metricPlotWords(metricPlot{"total", "bars"}, "upDownCounter", client.Hour1); !strings.Contains(got, "net change") || strings.Contains(got, "level") {
		t.Fatal(got)
	}
}

func TestFT2FT3FT12MetricsDisplayUsesExactSlotAndHonestReadStates(t *testing.T) {
	c := metricChart{Project: "scratch", Metric: "a.metric", Range: client.Hour1}
	q := client.Query{Project: c.Project, Metric: c.Metric, Range: c.Range}
	for _, tc := range []struct {
		name string
		row  client.Series
		want string
	}{
		{"other range", client.Series{Query: client.Query{Project: q.Project, Metric: q.Metric, Range: client.Hours24}, ReceivedAt: metricStamp(60000000)}, "Nothing received"},
		{"other offset", client.Series{Query: client.Query{Project: q.Project, Metric: q.Metric, Range: q.Range, OffsetMinutes: 60}, ReceivedAt: metricStamp(60000000)}, "Nothing received"},
		{"not yet", client.Series{Query: q}, "Nothing received"},
		{"no reply", client.Series{Query: q, NoReplyAt: metricStamp(60000000)}, "No reply from the server"},
		{"no rows", client.Series{Query: q, ReceivedAt: metricStamp(60000000)}, "No measurements of a.metric in scratch in the last hour"},
		{"refusal", client.Series{Query: q, Refusal: client.Refusal{Code: "telemetry_unavailable"}}, "tau: telemetry scratch"},
		{"removed project", client.Series{Query: q, Refusal: client.Refusal{Code: "unknown_project"}}, "scratch is gone from the server"},
		{"failed refresh", client.Series{Query: q, Kind: "counter", Samples: []client.Sample{metricSample(60000000, 1, "0", "0", "0")}, ReceivedAt: metricStamp(60000000), NoReplyAt: metricStamp(60100000)}, "0 in the last hour · not in the server's schemas now · as of 16:40"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := (&metricsPage{}).drawn(client.Model{Metrics: []client.Series{tc.row}}, c, 0)
			if !strings.Contains(d.summary, tc.want) {
				t.Fatalf("got %q, want %q", d.summary, tc.want)
			}
			if tc.name == "failed refresh" && !strings.Contains(d.figure, "as of 16:40") {
				t.Fatal(d.figure)
			}
		})
	}
}

func TestFT16MetricsStripOrderFrozenAcrossRefresh(t *testing.T) {
	a, b, c := client.Scalar{Kind: client.StringScalar, Text: "a"}, client.Scalar{Kind: client.StringScalar, Text: "b"}, client.Scalar{Kind: client.StringScalar, Text: "c"}
	before := metricStripOrder(nil, []client.Scalar{a, b})
	if got := metricStripOrder(before, []client.Scalar{b, c, a}); !slices.Equal(got, []client.Scalar{a, b, c}) {
		t.Fatal(got)
	}
	if got := metricStripOrder(nil, []client.Scalar{b, c, a}); !slices.Equal(got, []client.Scalar{b, c, a}) {
		t.Fatal(got)
	}
}

func TestFT17MetricsBandContrast(t *testing.T) {
	luminance := func(c style.Color) float64 {
		linear := func(b uint8) float64 {
			v := float64(b) / 255
			if v <= .04045 {
				return v / 12.92
			}
			return math.Pow((v+.055)/1.055, 2.4)
		}
		return .2126*linear(c.R) + .7152*linear(c.G) + .0722*linear(c.B)
	}
	for _, v := range []Variant{Ember, EmberSoft, EmberLight, "tau-ink", "tau-paper"} {
		for _, surface := range []string{"surface.read", "surface.cursor.read"} {
			a, b := luminance(metricBandInk(v, false)), luminance(v.Color(surface))
			if ratio := (max(a, b) + .05) / (min(a, b) + .05); ratio < 1.15 {
				t.Errorf("%s on %s: %f", v, surface, ratio)
			}
		}
	}
}

func metricsServer(t *testing.T, p local.Profile, url string) local.Server {
	t.Helper()
	s, err := p.Remember(url, "device", "token")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFT13FT18FT19MetricsPinsPersistenceAndOneUndo(t *testing.T) {
	p := local.Memory()
	s := metricsServer(t, p, "https://a.example")
	other := metricsServer(t, p, "https://b.example")
	model := ui.NewStore(metricsFixtureModel())
	opts := metricsOptions{Model: model}
	m := newMetricsPage(s, opts)
	a := metricChart{Project: "render-core", Metric: "pi.ai.tokens", Range: client.Days7}
	b := metricChart{Project: "forecasts", Metric: "pi.durable.tasks.active", Range: client.Hour1}
	m.open(a, "")
	m.Run("chart.pin", 0, 1, "")
	m.remember(b)
	m = newMetricsPage(s, opts)
	picker := m.metricPicker(b.Project, false)
	if len(picker.Rows) == 0 || picker.Rows[0].Group != "Not pinned" || !strings.Contains(picker.Rows[0].Title, string(b.Metric)) {
		t.Fatalf("last unpinned did not lead: %+v", picker.Rows)
	}
	picker.Rows[0].Choose()
	m.Run("chart.pin", 0, 1, "")
	m.current.Set(nil)
	if newMetricsPage(s, opts).saved.Peek().Unpinned != nil {
		t.Fatal("pin left a Not pinned entry")
	}
	if got := newMetricsPage(other, opts).saved.Peek().Pins; len(got) != 0 {
		t.Fatal(got)
	}
	m.Run("metrics.unpin", 0, 1, a.key())
	m.Run("metrics.restore", 0, 1, "")
	m.Run("metrics.restore", 0, 1, "")
	pins := newMetricsPage(s, opts).saved.Peek().Pins
	if len(pins) != 2 || pins[0].key() != a.key() || pins[1].key() != b.key() {
		t.Fatalf("restore did not return to original position once: %+v", pins)
	}
	if err := s.Forget(); err != nil {
		t.Fatal(err)
	}
	if raw, err := s.Read(local.Metrics); raw != nil || err != nil {
		t.Fatalf("forget left %q, %v", raw, err)
	}
}

func TestFT13MetricsDoesNotOverwriteUnreadablePins(t *testing.T) {
	root := filepath.Join(t.TempDir(), "profile")
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
	p, err := local.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := metricsServer(t, p, "https://a.example")
	if err := s.Write(local.Metrics, []byte(`{"pins":[],"unpinned":null}`)); err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(root, "servers", "*", string(local.Metrics)))
	if err != nil || len(paths) != 1 {
		t.Fatalf("pin path: %v %v", paths, err)
	}
	const damaged = `{"pins":[null]}`
	if err := os.WriteFile(paths[0], []byte(damaged), 0600); err != nil {
		t.Fatal(err)
	}
	m := newMetricsPage(s, metricsOptions{Model: ui.NewStore(client.Model{})})
	tt := ui.NewTester(m.Mount, 580, 300)
	defer tt.Close()
	if !tt.HasText("Pinned charts on this device couldn't be read.") {
		t.Fatal(tt.Texts())
	}
	c := metricChart{Project: "a", Metric: "b", Range: client.Days7}
	m.open(c, "")
	m.Run("chart.pin", 0, 1, "")
	m.remember(c)
	if got, err := os.ReadFile(paths[0]); err != nil || string(got) != damaged {
		t.Fatalf("overwrote invalid pins: %s; %v", got, err)
	}
}

func TestFT1FT8FT12FT14MetricsNativeBoardPlotGapsAndCursor(t *testing.T) {
	for _, tc := range []struct {
		v    Variant
		w, h float32
	}{{Ember, 920, 660}, {EmberLight, 480, 640}} {
		t.Run(string(tc.v), func(t *testing.T) {
			s := metricsServer(t, local.Memory(), "https://a.example")
			model := ui.NewStore(metricsFixtureModel())
			keys := ui.NewSignal(true)
			m := newMetricsPage(s, metricsOptions{Model: model, Offset: func() int { return 0 }, Variant: func() Variant { return tc.v }, StageKeys: keys.Get})
			m.open(metricChart{Project: "forecasts", Metric: "pi.durable.tasks.active", Range: client.Hour1}, "")
			m.Run("chart.pin", 0, 1, "")
			m.current.Set(nil)
			tt := ui.NewTester(m.Mount, tc.w, tc.h)
			defer tt.Close()
			tt.UseScreenReader()
			assertMetricText(t, tt, "Metrics", "forecasts", "net -1", "as of 16:39")
			var pinLabel string
			for _, node := range tt.Access().Nodes {
				if node.Role == ui.RoleButton && strings.HasPrefix(node.Label, "pi.durable.tasks.active,") {
					pinLabel = node.Label
				}
			}
			if !strings.Contains(pinLabel, "last hour, as of 16:39 · net -1") {
				t.Fatalf("pin accessibility label missing the range or figure: %q", pinLabel)
			}
			coral := tc.v.Color("state.attn")
			ink := func(box image.Rectangle, c style.Color) int {
				return matchingPixels(tt.Image(), box, color.RGBA{R: c.R, G: c.G, B: c.B, A: 255})
			}
			pinBox, ok := tt.Find(pinLabel)
			if !ok {
				t.Fatal("selected pin is not painted")
			}
			boardCursor := image.Rect(int(pinBox.X), int(pinBox.Y), int(pinBox.X)+2, int(pinBox.Y+pinBox.H))
			if ink(boardCursor, coral) == 0 {
				t.Fatal("selected board pin has no coral cursor")
			}
			if err := tt.Click("pi.durable.tasks.active"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			assertMetricText(t, tt, "net change", "16:39 to now · so far", "as of 16:39")
			b, ok := tt.Find("Metric plot")
			if !ok {
				t.Fatalf("no native plot: %v", tt.Texts())
			}
			box := image.Rect(int(b.X), int(b.Y), int(b.X+b.W), int(b.Y+b.H))
			// Fixture at 16:20 is +1 and 16:35 is -1; 16:21 has no sample.
			col := func(i int) int { return int(b.X + (float32(i)+.5)*b.W/60) }
			mid := int(b.Y + b.H/2)
			muted := tc.v.Color("fg.muted")
			if ink(image.Rect(col(55), mid+20, col(55)+1, mid+90), muted) < 40 || ink(image.Rect(col(40), mid-90, col(40)+1, mid-20), muted) < 40 {
				t.Fatalf("signed marks not on opposite sides of zero: plot %+v, image %+v at %d, %d", b, tt.Image().Bounds(), col(40), col(55))
			}
			if ink(image.Rect(col(41), mid+20, col(41)+1, mid+90), muted) != 0 {
				t.Fatal("a gap drew data ink")
			}
			outline := image.Rect(int(b.X+59*b.W/60), mid+20, box.Max.X, mid+90)
			if ink(outline, muted) < 40 || ink(image.Rect(col(59), mid+20, col(59)+1, mid+90), muted) != 0 {
				t.Fatal("the in-progress mark is not a hollow outline")
			}
			if n := ink(box, coral); n == 0 || n > 2*int(b.W/60+2) {
				t.Fatalf("want one 2 px time cursor, got %d coral pixels", n)
			}
			keys.Set(false)
			tt.Frame()
			if n := ink(box, coral); n != 0 {
				t.Fatalf("%d coral pixels after stage lost keys", n)
			}
			m.Run("chart.time", -1, 1, "")
			tt.Frame()
			assertMetricText(t, tt, "no measurements")
			if got := strings.Join(tt.Announcements(), " "); !strings.Contains(got, "no measurements") {
				t.Fatal(got)
			}
		})
	}
}

func TestFT10FT11MetricsDeclaresOnlyVisibleExactQueriesAndCutsLocally(t *testing.T) {
	s := metricsServer(t, local.Memory(), "https://a.example")
	model := ui.NewStore(metricsFixtureModel())
	var watches [][]client.Query
	var picker metricsPicker
	var echo string
	m := newMetricsPage(s, metricsOptions{Model: model, Offset: func() int { return 0 }, Watch: func(q []client.Query) { watches = append(watches, slices.Clone(q)) }, Picker: func(p metricsPicker) { picker = p }, Echo: func(s string) { echo = s }})
	for _, c := range []metricChart{{Project: "forecasts", Metric: "pi.durable.tasks.active", Range: client.Hour1}, {Project: "render-core", Metric: "pi.durable.phase.duration", Range: client.Hour1}, {Project: "render-core", Metric: "pi.durable.phase.duration", Range: client.Hour1, By: "task"}} {
		m.open(c, "")
		m.Run("chart.pin", 0, 1, "")
		m.current.Set(nil)
	}
	visible := ui.NewSignal(true)
	tt := ui.NewTester(func() { ui.Show(visible, m.Mount) }, 920, 760)
	defer tt.Close()
	if len(watches) != 1 || len(watches[0]) != 2 {
		t.Fatalf("board watches: %+v", watches)
	}
	m.Run("list.filter_project", 0, 1, "")
	chooseMetric(t, picker, "render-core")
	tt.Frame()
	if q := watches[len(watches)-1]; len(q) != 1 || q[0].Project != "render-core" {
		t.Fatalf("filtered watches: %+v", watches)
	}
	m.Run("list.open", 0, 1, m.SelectedPin())
	tt.Frame()
	assertMetricText(t, tt, "range last hour", "split none", "keep every value", "mean")
	clickMetric(t, tt, "split none")
	chooseMetric(t, picker, "task")
	tt.Frame()
	assertMetricText(t, tt, "one strip per task", "w1.design_answer")
	// Match the explicit row label, not its clipped text child.
	var label string
	for _, node := range tt.Access().Nodes {
		if node.Role == ui.RoleListItem && strings.HasPrefix(node.Label, "w1.design_answer,") {
			label = node.Label
		}
	}
	if label != "w1.design_answer, 2 m" {
		t.Fatalf("strip accessibility label: %q", label)
	}
	clickMetric(t, tt, "keep every value")
	chooseMetric(t, picker, "implement")
	tt.Frame()
	assertMetricText(t, tt, "where phase is implement")
	clickMetric(t, tt, "plot default: mean per 1 min over min to max")
	chooseMetric(t, picker, "count per 1 min as bars")
	tt.Frame()
	if len(watches) != 2 {
		t.Fatalf("edits changed watch set: %+v", watches)
	}
	m.Run("chart.limits", 0, 1, "")
	if !strings.Contains(echo, "percentiles") {
		t.Fatal(echo)
	}
	clickMetric(t, tt, "range last hour")
	chooseMetric(t, picker, "last 24 hours")
	tt.Frame()
	assertMetricText(t, tt, "Nothing received from the server yet")
	if q := watches[len(watches)-1]; len(q) != 1 || q[0].Range != client.Hours24 {
		t.Fatal(watches)
	}
	m.Run("chart.metric", 0, 1, "")
	chooseMetric(t, picker, "pi.ai.tokens")
	tt.Frame()
	if q := watches[len(watches)-1]; len(q) != 1 || q[0].Metric != "pi.ai.tokens" {
		t.Fatal(watches)
	}
	m.Run("chart.project", 0, 1, "")
	chooseMetric(t, picker, "forecasts")
	tt.Frame()
	if q := watches[len(watches)-1]; len(q) != 1 || q[0].Project != "forecasts" {
		t.Fatal(watches)
	}
	visible.Set(false)
	tt.Frame()
	if q := watches[len(watches)-1]; len(q) != 0 {
		t.Fatalf("unmount kept watching: %+v", watches)
	}
}

func assertMetricText(t *testing.T, tt *ui.Tester, ss ...string) {
	t.Helper()
	for _, s := range ss {
		if !tt.HasText(s) {
			t.Errorf("missing %q: %q", s, tt.Texts())
		}
	}
}

func clickMetric(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
}

func chooseMetric(t *testing.T, p metricsPicker, label string) {
	t.Helper()
	for _, r := range p.Rows {
		if strings.Contains(r.Title, label) {
			r.Choose()
			return
		}
	}
	t.Fatalf("no %q in %s: %+v", label, p.Title, p.Rows)
}

// Selected 1h rows and catalogue entries from design/fixture.json. This is the
// client.Model seam, not a second fixture decoder. Each sampled series here has
// just one attribute set, represented by its sole identity (the zero value).
func metricsFixtureModel() client.Model {
	const now = 1794674400000
	str := func(s string) client.Scalar { return client.Scalar{Kind: client.StringScalar, Text: s} }
	return client.Model{
		Projects: []client.Project{{ID: "forecasts"}, {ID: "render-core", Extensions: []client.ProjectExtension{{ID: "w1"}}}, {ID: "scratch"}},
		MetricDefs: []client.MetricDef{
			{Source: "pi-ai", Name: "pi.ai.tokens", Kind: "counter", Unit: "token"},
			{Source: "pi-durable", Name: "pi.durable.phase.duration", Kind: "histogram", Unit: "ms"},
			{Source: "pi-durable", Name: "pi.durable.tasks.active", Kind: "upDownCounter"},
			{Source: "w1", Name: "w1.designs", Kind: "counter"},
		},
		MetricAttributes: []client.MetricAttribute{
			{Source: "pi-durable", Metric: "pi.durable.phase.duration", Name: "phase"}, {Source: "pi-durable", Metric: "pi.durable.phase.duration", Name: "outcome"}, {Source: "pi-durable", Metric: "pi.durable.phase.duration", Name: "task"},
		},
		Metrics: []client.Series{
			{Query: client.Query{Project: "forecasts", Metric: "pi.durable.tasks.active", Range: client.Hour1}, Kind: "upDownCounter",
				ReceivedAt: metricStamp(now - 57000), NoReplyAt: metricStamp(now + 60000), Attributes: []client.Attribute{{Name: "task", Value: str("w2.due")}},
				Samples: []client.Sample{metricSample(1794673200000, 1, "1", "1", "1"), metricSample(1794674100000, 1, "-1", "-1", "-1"), metricSample(1794674340000, 1, "-1", "-1", "-1")}},
			{Query: client.Query{Project: "render-core", Metric: "pi.durable.phase.duration", Range: client.Hour1}, Kind: "histogram", Unit: "ms", ReceivedAt: metricStamp(now - 57000),
				Attributes: []client.Attribute{{Name: "phase", Value: str("implement")}, {Name: "outcome", Value: str("done")}, {Name: "task", Value: str("w1.design_answer")}},
				Samples:    []client.Sample{metricSample(1794671400000, 6, "1038123", "101641", "245229"), metricSample(1794673200000, 7, "1165015", "131510", "226193"), metricSample(1794674100000, 6, "1080085", "132186", "249687"), metricSample(1794674340000, 3, "419925", "113021", "167954")}},
		},
	}
}
