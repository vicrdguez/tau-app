package metrics

import (
	"math"
	"math/big"

	"tau/internal/client"
	"tau/internal/content"
)

// Point is a bucket projected into the finite plotting range. A NaN Value
// breaks the plot line; Unknown distinguishes unmeasurable data from a gap.
// Min and Max are used for bands.
type Point struct {
	Value, Min, Max float64
	Unknown         bool
}

type Track struct {
	Key           client.Scalar
	Label, Figure string
	Points        []Point
}

// PlotData carries detached floating-point coordinates and one shared scale.
// The renderer may retain or change these slices without changing a drawing.
type PlotData struct {
	Tracks     []Track
	Min, Max   float64
	Mark       string
	NetChange  bool
	ScaleLabel string // nonempty when split
	unit       string
}

func (p PlotData) TickLabel(v float64) string { return metricFormat(v, p.unit, true) }

func (d Drawing) Plot() PlotData      { return d.plot(false) }
func (d Drawing) Sparkline() PlotData { return d.plot(true) }

func (d Drawing) plot(aggregate bool) PlotData {
	cut := d.cut
	rows := cut.strips
	split := !aggregate && len(rows) > 0
	if !split {
		rows = []metricTrack{cut.all}
	}
	p := PlotData{Tracks: make([]Track, 0, len(rows)), Mark: cut.plot.Mark, NetChange: cut.kind == "upDownCounter", unit: cut.plotUnit()}
	var lo, hi float64
	for _, row := range rows {
		track := Track{Key: row.key, Points: make([]Point, len(row.cells))}
		if split {
			track.Label, track.Figure = metricValue(row.key), cut.trackFigure(row)
		}
		for i, b := range row.cells {
			v := plotFloat(b.stat(cut.plot.Stat))
			point := Point{Value: v, Unknown: b.unknown()}
			if p.Mark == "band" {
				point.Min, point.Max = plotFloat(b.min), plotFloat(b.max)
				if b.min == nil || b.max == nil {
					point.Value = math.NaN()
				}
			}
			track.Points[i] = point
			if math.IsNaN(point.Value) {
				continue
			}
			if p.Mark == "band" {
				lo, hi = min(lo, point.Min), max(hi, point.Max)
			}
			lo, hi = min(lo, v), max(hi, v)
		}
		p.Tracks = append(p.Tracks, track)
	}
	p.Min, p.Max = plotBounds(lo, hi, p.unit, p.NetChange)
	if split {
		p.ScaleLabel = "one strip per " + content.Plain(cut.chart.By) + ", on one scale from " + p.TickLabel(p.Min) + " to " +
			p.TickLabel(p.Max) + " per " + Range(cut.chart.Range).Bucket
	}
	return p
}

func plotFloat(n *big.Rat) float64 {
	if n == nil {
		return math.NaN()
	}
	f, _ := n.Float64()
	return min(math.MaxFloat64, max(-math.MaxFloat64, f))
}

func plotBounds(lo, hi float64, unit string, netChange bool) (bottom, top float64) {
	top = max(-lo, hi)
	if top == 0 {
		top = 1
	}
	factor, limit := 1.0, math.Inf(1)
	if unit == "ms" {
		if top >= 60_000 {
			factor = 60_000
		} else {
			limit = 60_000
		}
	}
	step := math.Pow10(int(math.Floor(math.Log10(top/factor)))) * factor
	if step > 0 {
		for _, k := range []float64{1, 2, 2.5, 5, 10} {
			if tick := step * k; tick >= top && !math.IsInf(tick, 0) {
				top = min(tick, limit)
				break
			}
		}
	}
	if netChange || lo < 0 {
		bottom = -top
	}
	return bottom, top
}

// TimeLabel gives an axis label at one bucket, or no label at this cadence.
// The renderer still skips any labels that do not fit the viewport.
func (d Drawing) TimeLabel(i int) string {
	at := d.cut.window.at(i)
	switch d.cut.chart.Range {
	case client.Hour1:
		if at.Minute()%10 != 0 {
			return ""
		}
	case client.Hours24:
		if at.Minute() != 0 || at.Hour()%4 != 0 {
			return ""
		}
	case client.Days7:
		if at.Hour() != 0 {
			return ""
		}
	}
	if at.Hour() == 0 && at.Minute() == 0 {
		return at.Format("Jan 2")
	}
	return at.Format("15:04")
}
