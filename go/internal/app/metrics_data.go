package app

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"tau/go/internal/client"
	"tau/go/internal/content"
)

type metricChart struct {
	Project client.ProjectID
	Metric  client.MetricName
	Range   client.MetricRange
	By      string
	Filters map[string]client.Scalar // immutable once part of a chart
	Plot    metricPlot               // zero: follow the kind's default
}

type metricPlot struct {
	Stat string `json:"stat"`
	Mark string `json:"mark"`
}

func (c metricChart) query(offset int) client.Query {
	return client.Query{Project: c.Project, Metric: c.Metric, Range: c.Range, OffsetMinutes: offset}
}

type metricRangeSpec struct {
	id, words, bucket, refresh string
	minutes, n                 int
}

var metricRanges = [...]metricRangeSpec{
	client.Hour1:   {"1h", "last hour", "1 min", "10 s", 1, 60},
	client.Hours24: {"24h", "last 24 hours", "15 min", "1 min", 15, 96},
	client.Days7:   {"7d", "last 7 days", "2 h", "5 min", 120, 84},
}

func metricPlots(kind string) []metricPlot {
	switch kind {
	case "counter":
		return []metricPlot{{"total", "bars"}, {"total", "line"}, {"count", "bars"}}
	case "histogram":
		return []metricPlot{{"mean", "band"}, {"mean", "line"}, {"min", "line"}, {"max", "line"}, {"count", "bars"}, {"total", "bars"}}
	case "upDownCounter":
		return []metricPlot{{"total", "bars"}, {"total", "line"}}
	default:
		return nil
	}
}

func (p metricPlot) inUse(kind string) metricPlot {
	ps := metricPlots(kind)
	if len(ps) != 0 && !slices.Contains(ps, p) {
		return ps[0]
	}
	return p
}

func metricPlotWords(p metricPlot, kind string, r client.MetricRange) string {
	used := p.inUse(kind)
	if used == (metricPlot{}) {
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
	return lead + stat + " per " + metricRanges[r].bucket + mark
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

// A nil count is a gap. In a populated bucket a nil field is unknown, not 0.
// Numbers are immutable: they retain the server's decimals through merging and
// division. Only coordinates and rounded display amounts use floats.
type metricBucket struct {
	count         *big.Int
	sum, min, max *big.Rat
}

func metricNumber(n client.SampleValue) *big.Rat {
	if n.Missing {
		return nil
	}
	// A chart cannot render a number outside the finite plotting range.
	if v, err := strconv.ParseFloat(n.V, 64); err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	r, _ := new(big.Rat).SetString(n.V)
	return r
}

func (b metricBucket) stat(name string) *big.Rat {
	if b.count == nil {
		return nil
	}
	switch name {
	case "count":
		return new(big.Rat).SetInt(b.count)
	case "mean":
		if b.sum != nil {
			return new(big.Rat).Quo(b.sum, new(big.Rat).SetInt(b.count))
		}
	case "total":
		return b.sum
	case "min":
		return b.min
	case "max":
		return b.max
	}
	return nil
}

func metricSum(a, b *big.Rat) *big.Rat {
	if a == nil || b == nil {
		return nil
	}
	return new(big.Rat).Add(a, b)
}

func metricExtreme(a, b *big.Rat, sign int) *big.Rat {
	if a == nil || b == nil {
		return nil
	}
	if a.Cmp(b) == sign {
		return a
	}
	return b
}

func (b metricBucket) merge(n metricBucket) metricBucket {
	if b.count == nil {
		return n
	}
	if n.count == nil {
		return b
	}
	return metricBucket{new(big.Int).Add(b.count, n.count), metricSum(b.sum, n.sum),
		metricExtreme(b.min, n.min, -1), metricExtreme(b.max, n.max, 1)}
}

func (b metricBucket) unknown() bool {
	return b.count != nil && (b.sum == nil || b.min == nil || b.max == nil)
}

type metricWindow struct {
	first, step int64
	n           int
	zone        *time.Location
}

func newMetricWindow(q client.Query, at client.Stamp) metricWindow {
	r := metricRanges[q.Range]
	step := int64(r.minutes) * 60_000
	local := at.Millis + int64(q.OffsetMinutes)*60_000
	rem := (local%step + step) % step
	return metricWindow{at.Millis - rem - int64(r.n-1)*step, step, r.n, time.FixedZone("", q.OffsetMinutes*60)}
}

func (w metricWindow) at(i int) time.Time {
	return time.UnixMilli(w.first + int64(i)*w.step).In(w.zone)
}

func (w metricWindow) span(i int) string {
	start, end := w.at(i), w.at(i+1)
	if i == w.n-1 {
		return start.Format("15:04") + " to now"
	}
	finish := end.Format("15:04")
	if start.Day() != end.Day() {
		finish = end.Format("Jan 2 15:04")
	}
	return start.Format("Jan 2 15:04") + " to " + finish
}

// Roll up each attribute set before deriving any on-device cut. Every pin of
// a query can use this same cube; neither filters nor plots change the query.
type metricCube struct {
	window metricWindow
	sets   map[client.AttributeSet]map[int]metricBucket
	attrs  map[client.AttributeSet]map[string]client.Scalar
}

func rollupMetrics(s client.Series) metricCube {
	w := newMetricWindow(s.Query, s.ReceivedAt)
	cube := metricCube{w, make(map[client.AttributeSet]map[int]metricBucket), make(map[client.AttributeSet]map[string]client.Scalar)}
	for _, a := range s.Attributes {
		if cube.attrs[a.Set] == nil {
			cube.attrs[a.Set] = make(map[string]client.Scalar)
		}
		cube.attrs[a.Set][a.Name] = metricAttr(a.Value)
	}
	for _, row := range s.Samples {
		if !row.At.Present || row.Count == 0 || row.At.Millis < w.first || row.At.Millis >= w.first+int64(w.n)*w.step {
			continue
		}
		if cube.sets[row.Attrs] == nil {
			cube.sets[row.Attrs] = make(map[int]metricBucket)
		}
		i := int((row.At.Millis - w.first) / w.step)
		cells := cube.sets[row.Attrs]
		cells[i] = cells[i].merge(metricBucket{new(big.Int).SetUint64(row.Count), metricNumber(row.Sum), metricNumber(row.Min), metricNumber(row.Max)})
	}
	return cube
}

// Number-valued attributes compare by decimal value, not spelling. The other
// scalar kinds stay distinct (e.g. a label "false" is not the boolean false).
func metricAttr(v client.Scalar) client.Scalar {
	if v.Kind == client.NumberScalar {
		if n := metricNumber(client.SampleValue{V: v.Number}); n != nil {
			v.Number = n.FloatString(max(0, decimalPlaces(v.Number)))
			if strings.Contains(v.Number, ".") {
				v.Number = strings.TrimRight(strings.TrimRight(v.Number, "0"), ".")
			}
		}
	}
	return v
}

func decimalPlaces(s string) int {
	base, exponent, _ := strings.Cut(strings.ToLower(s), "e")
	_, fraction, _ := strings.Cut(base, ".")
	e, _ := strconv.Atoi(exponent)
	return len(fraction) - e
}

type metricTrack struct {
	key   client.Scalar
	cells []metricBucket
	total metricTotals
}

type metricCut struct {
	chart      metricChart
	window     metricWindow
	kind, unit string
	plot       metricPlot
	all        metricTrack
	strips     []metricTrack
}

func cutMetrics(s client.Series, c metricChart) metricCut {
	return rollupMetrics(s).cut(c, s.Kind, s.Unit)
}

func (cube metricCube) cut(c metricChart, kind, unit string) metricCut {
	d := metricCut{chart: c, window: cube.window, kind: kind, unit: unit, plot: c.Plot.inUse(kind)}
	d.all.cells = make([]metricBucket, cube.window.n)
	strips := map[client.Scalar][]metricBucket{}
	for set, cells := range cube.sets {
		attrs := cube.attrs[set]
		if !metricKeeps(c.Filters, attrs) {
			continue
		}
		var strip []metricBucket
		if c.By != "" {
			key := attrs[c.By]
			strip = strips[key]
			if strip == nil {
				strip = make([]metricBucket, cube.window.n)
				strips[key] = strip
			}
		}
		for i, b := range cells {
			d.all.cells[i] = d.all.cells[i].merge(b)
			if strip != nil {
				strip[i] = strip[i].merge(b)
			}
		}
	}
	d.all.total = totalMetrics(d.all.cells)
	for key, cells := range strips {
		d.strips = append(d.strips, metricTrack{key, cells, totalMetrics(cells)})
	}
	slices.SortFunc(d.strips, func(a, b metricTrack) int {
		x, y := a.total.stat(d.plot.Stat), b.total.stat(d.plot.Stat)
		switch {
		case x == nil && y != nil:
			return 1
		case x != nil && y == nil:
			return -1
		case x != nil && y != nil:
			if n := y.Cmp(x); n != 0 {
				return n
			}
		}
		return compareMetricValues(a.key, b.key)
	})
	return d
}

func compareMetricValues(a, b client.Scalar) int {
	return cmp.Or(cmp.Compare(metricValue(a), metricValue(b)), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Text, b.Text))
}

func metricKeeps(filters, attrs map[string]client.Scalar) bool {
	for name, want := range filters {
		if attrs[name] != metricAttr(want) {
			return false
		}
	}
	return true
}

func metricStripOrder(previous, ranked []client.Scalar) []client.Scalar {
	shown := make(map[client.Scalar]bool, len(ranked))
	for _, key := range ranked {
		shown[key] = true
	}
	order := make([]client.Scalar, 0, len(ranked))
	for _, key := range previous {
		if shown[key] {
			order = append(order, key)
			delete(shown, key)
		}
	}
	for _, key := range ranked {
		if shown[key] {
			order = append(order, key)
		}
	}
	return order
}

// The displayed count includes all measurements; the mean's denominator
// includes only measurements in buckets with a known sum.
type metricTotals struct {
	metricBucket
	weights *big.Int
	partial bool
}

func totalMetrics(cells []metricBucket) (t metricTotals) {
	var sum metricBucket
	for _, b := range cells {
		if b.count == nil {
			continue
		}
		if t.count == nil {
			t.count = new(big.Int)
		}
		t.count.Add(t.count, b.count)
		t.partial = t.partial || b.unknown()
		if b.sum != nil {
			sum = sum.merge(metricBucket{count: b.count, sum: b.sum})
		}
		if b.min != nil && (t.min == nil || b.min.Cmp(t.min) < 0) {
			t.min = b.min
		}
		if b.max != nil && (t.max == nil || b.max.Cmp(t.max) > 0) {
			t.max = b.max
		}
	}
	t.sum, t.weights = sum.sum, sum.count
	return t
}

func (t metricTotals) stat(name string) *big.Rat {
	if name == "mean" {
		b := t.metricBucket
		b.count = t.weights
		return b.stat(name)
	}
	return t.metricBucket.stat(name)
}

func metricValue(v client.Scalar) string {
	switch v.Kind {
	case client.StringScalar:
		if v.Text == "" {
			return `""`
		}
		return metricPlain(v.Text)
	case client.NumberScalar:
		return v.Number
	case client.BoolScalar:
		return strconv.FormatBool(v.Bool)
	default:
		return "not set"
	}
}

func metricPlain(s string) string { return content.Plain(s) }

func metricKept(c metricChart, sep string) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(c.Filters)) {
		parts = append(parts, metricPlain(k)+sep+metricValue(c.Filters[k]))
	}
	return strings.Join(parts, " · ")
}

func metricList(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func (d metricCut) summaryLead() string {
	t := d.all.total
	switch d.kind {
	case "histogram":
		return metricMeasurements(t.count)
	case "upDownCounter":
		return "net change " + metricNet(t.sum, d.unit)
	default:
		return metricAmount(t.sum, d.unit)
	}
}

func (d metricCut) summary(attrs []string) string {
	t := d.all.total
	s := d.summaryLead() + " in the " + metricRanges[d.chart.Range].words
	if len(d.chart.Filters) != 0 {
		var kept []string
		for _, k := range slices.Sorted(maps.Keys(d.chart.Filters)) {
			kept = append(kept, metricPlain(k)+" is "+metricValue(d.chart.Filters[k]))
		}
		s += " where " + metricList(kept)
	}
	var merged []string
	for _, name := range attrs {
		if _, kept := d.chart.Filters[name]; !kept && name != d.chart.By {
			merged = append(merged, metricPlain(name))
		}
	}
	if len(merged) > 0 {
		verb := "summed"
		if d.kind == "histogram" {
			verb = "merged"
		}
		s += ", " + verb + " over every " + metricList(merged)
	}
	if d.kind == "histogram" {
		s += " · " + metricHistogram(t.stat, d.unit) + " · min " + metricAmount(t.min, d.unit)
	}
	return s
}

func (d metricCut) figure() string {
	t := d.all.total
	var s string
	switch d.kind {
	case "histogram":
		s = metricHistogram(t.stat, d.unit)
	case "upDownCounter":
		s = "net " + metricNet(t.sum, d.unit)
	default:
		s = metricAmount(t.sum, d.unit)
	}
	if t.partial {
		s += " · unknown buckets"
	}
	return s
}

func (d metricCut) plotUnit() string {
	if d.plot.Stat == "count" {
		return ""
	}
	return d.unit
}

func (d metricCut) trackFigure(t metricTrack) string {
	v := t.total.stat(d.plot.Stat)
	s := metricAmount(v, d.plotUnit())
	if d.kind == "upDownCounter" {
		s = metricNet(v, d.plotUnit())
	}
	if t.total.partial && v != nil && d.plot.Stat != "count" {
		s += " · partial"
	}
	return s
}

func metricHistogram(stat func(string) *big.Rat, unit string) string {
	return "mean " + metricAmount(stat("mean"), unit) + " · max " + metricAmount(stat("max"), unit)
}

func metricMeasurements(n *big.Int) string {
	if n == nil {
		return "no measurements"
	}
	if n.Cmp(big.NewInt(1)) == 0 {
		return "1 measurement"
	}
	return metricAmount(new(big.Rat).SetInt(n), "") + " measurements"
}

func (d metricCut) readout(i int, key client.Scalar) string {
	describe := func(b metricBucket) string {
		if b.count == nil {
			return "no measurements"
		}
		if d.plot.Stat == "count" {
			return metricMeasurements(b.count)
		}
		if d.kind == "histogram" {
			fig := metricHistogram(b.stat, d.unit)
			if d.plot.Stat != "mean" {
				fig = d.plot.Stat + " " + metricAmount(b.stat(d.plot.Stat), d.unit)
			}
			return metricMeasurements(b.count) + " · " + fig
		}
		if d.kind == "upDownCounter" {
			return "net change " + metricNet(b.sum, d.unit)
		}
		return metricAmount(b.stat(d.plot.Stat), d.unit)
	}
	value := describe(d.all.cells[i])
	if row := slices.IndexFunc(d.strips, func(row metricTrack) bool { return row.key == key }); row >= 0 {
		value = metricValue(key) + " " + describe(d.strips[row].cells[i]) + " · every " + metricPlain(d.chart.By) + " " + value
	}
	if i == d.window.n-1 {
		value = "so far " + value
	}
	return d.window.span(i) + " · " + value
}

func (d metricCut) unknownNotes() []string {
	var notes []string
	for i, b := range d.all.cells {
		if b.unknown() {
			at, until := d.window.at(i), d.window.at(i+1)
			when := d.window.span(i)
			if d.chart.Range != client.Days7 && i != d.window.n-1 && at.Day() == until.Day() {
				when = at.Format("15:04") + " to " + until.Format("15:04")
			}
			notes = append(notes, when+" · unknown: a measurement was not a finite number")
		}
	}
	return notes
}

func metricNet(n *big.Rat, unit string) string {
	s := metricAmount(n, unit)
	if n != nil && n.Sign() > 0 {
		return "+" + s
	}
	return s
}

func metricAmount(n *big.Rat, unit string) string {
	if n == nil {
		return "unknown"
	}
	f, _ := n.Float64()
	if math.IsInf(f, 0) || (f == 0 && n.Sign() != 0) {
		// Do not print a nonzero value as 0 on float conversion.
		s := new(big.Float).SetRat(n).Text('e', 2)
		if unit != "" {
			s += " " + metricPlain(unit)
		}
		return s
	}
	return metricFormat(f, unit, false)
}

func metricFormat(f float64, unit string, tick bool) string {
	a := math.Abs(f)
	if tick && f == 0 {
		return "0"
	}
	if unit == "ms" {
		sign := ""
		if f < 0 {
			sign = "-"
		}
		switch {
		case tick && a >= 60_000:
			v := a / 60_000
			if v >= 1e6 {
				return sign + metricScientific(v) + " m"
			}
			return sign + metricDigits(v) + " m"
		case tick && a >= 1000:
			return sign + metricDigits(a/1000) + " s"
		case a > 0 && a < 1e-12:
			return sign + metricScientific(a) + " ms"
		case tick || a < 1:
			return sign + metricDigits(a) + " ms"
		case a < 1000:
			return sign + fmt.Sprintf("%.0f ms", a)
		case a < 10_000:
			return sign + fmt.Sprintf("%.1f s", math.Floor(a/100)/10)
		case a < 60_000:
			return sign + fmt.Sprintf("%d s", int(a/1000))
		case a < 3_600_000:
			return sign + fmt.Sprintf("%d m", int(a/60_000))
		case a < 86_400_000:
			return sign + fmt.Sprintf("%d h %d m", int(a/3_600_000), int(a/60_000)%60)
		case a < 604_800_000:
			return sign + fmt.Sprintf("%d d %d h", int(a/86_400_000), int(a/3_600_000)%24)
		case a < 86_400_000*1e6:
			return sign + fmt.Sprintf("%d d", int(a/86_400_000))
		default:
			return sign + metricScientific(a/86_400_000) + " d"
		}
	}
	if unit == "token" {
		unit = "tokens"
	} else if unit == "By" {
		unit = "B"
	}
	prefix := ""
	if unit == "USD" {
		prefix, unit = "$", ""
		if !tick && (a >= .01 && a < 1e6 || f == 0) {
			return fmt.Sprintf("$%.2f", f)
		}
	}
	n, suffix := f, ""
	if a >= 1e33 || (a > 0 && a < 1e-12) {
		return prefix + metricScientific(f) + metricSpace(unit)
	}
	if a >= 1e6 || a >= 1000 && (tick || unit != "" || prefix != "") {
		labels := [...]string{"", "k", "M", "G", "T", "P", "E", "Z", "Y", "R", "Q"}
		i := min(10, int(math.Log10(a))/3)
		n, suffix = f/math.Pow10(3*i), labels[i]
	}
	if unit == "B" {
		return prefix + metricDigits(n) + " " + suffix + unit
	}
	s := metricDigits(n)
	if suffix == "" && !tick && math.Abs(n) >= 1 {
		s = metricGroup(s)
	}
	return prefix + s + metricSpace(suffix) + metricSpace(unit)
}

func metricScientific(f float64) string {
	n, e, _ := strings.Cut(strconv.FormatFloat(f, 'e', 2, 64), "e")
	exp, _ := strconv.Atoi(e)
	return strings.TrimRight(strings.TrimRight(n, "0"), ".") + "e" + strconv.Itoa(exp)
}

func metricSpace(s string) string {
	if s == "" {
		return ""
	}
	return " " + metricPlain(s)
}

func metricDigits(v float64) string {
	if v == 0 {
		return "0"
	}
	decimals := max(0, 2-int(math.Floor(math.Log10(math.Abs(v)))))
	s := strconv.FormatFloat(v, 'f', decimals, 64)
	if decimals != 0 {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

func metricGroup(s string) string {
	intPart, frac, hasFrac := strings.Cut(s, ".")
	start := 0
	if strings.HasPrefix(intPart, "-") {
		start = 1
	}
	for i := len(intPart) - 3; i > start; i -= 3 {
		intPart = intPart[:i] + "," + intPart[i:]
	}
	if hasFrac {
		intPart += "." + frac
	}
	return intPart
}
