package metrics

import (
	"slices"
	"strings"
	"testing"

	"tau/internal/client"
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
			c := Chart{Project: q.Project, Metric: q.Metric, Range: q.Range}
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
	c := Chart{Project: q.Project, Metric: q.Metric, Range: q.Range}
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
