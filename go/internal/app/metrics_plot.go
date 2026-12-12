package app

import (
	"math"
	"math/big"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"tau/go/internal/client"
)

func metricBandInk(v Variant, selected bool) style.Color {
	if selected {
		return v.Color("fg.muted")
	}
	return v.Color("border.strong")
}

func metricFloat(n *big.Rat) float64 {
	if n == nil {
		return math.NaN()
	}
	f, _ := n.Float64()
	return min(math.MaxFloat64, max(-math.MaxFloat64, f))
}

func metricPlotScale(d metricCut, tracks []metricTrack) chart.Linear {
	var lo, hi float64
	for _, row := range tracks {
		for _, b := range row.cells {
			v := metricFloat(b.stat(d.plot.Stat))
			if math.IsNaN(v) {
				continue
			}
			if d.plot.Mark == "band" {
				if b.min == nil || b.max == nil {
					continue
				}
				lo, hi = min(lo, metricFloat(b.min)), max(hi, metricFloat(b.max))
			}
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	top := max(-lo, hi)
	if top == 0 {
		top = 1
	}
	factor, limit := 1.0, math.Inf(1)
	if d.plotUnit() == "ms" {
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
	bottom := 0.0
	if d.kind == "upDownCounter" || lo < 0 {
		bottom = -top
	}
	return chart.NewLinear(bottom, top)
}

// Normalize before taking the difference: subtracting symmetric bounds can
// overflow even when each bound is finite. chart.Linear works in fractions.
func metricY(scale chart.Linear, v float64) float32 {
	return chart.NewLinear(scale.Lo/scale.Hi, 1).At(v / scale.Hi)
}

const metricPlotName = "Metric plot"

func (m *metricsPage) plotRows(d metricDrawing, view *metricView, peek bool) {
	interactive := view != nil
	cut := d.cut
	readout := cut
	tracks := cut.strips
	split := len(tracks) > 0
	if !split {
		tracks = []metricTrack{cut.all}
	}
	scale := metricPlotScale(cut, tracks)
	if split {
		unit := cut.plotUnit()
		m.chartText(view, chartTextID{kind: chartScale}, func() string {
			return "one strip per " + metricPlain(cut.chart.By) + ", on one scale from " + metricFormat(scale.Lo, unit, true) + " to " +
				metricFormat(scale.Hi, unit, true) + " per " + metricRanges[cut.chart.Range].bucket
		}, "ui.small", "fg.muted")
	}
	ctx := ui.Current()
	outer := ui.Column().Style(style.MinWidth(0), style.MarginTop(18))
	size := outer.Size()
	outer.Children(func() {
		ui.Dynamic(func() {
			width := size.Get().Width
			if width == 0 {
				width = ctx.Size().Get().Width - 48
			}
			labels, figures := float32(0), float32(56)
			if split {
				labels, figures = 180, 64
				if peek {
					labels, figures = 140, 44
				}
				for _, row := range tracks {
					figures = max(figures, ctx.ShapeText(cut.trackFigure(row), Type("mono.small").Style(), 0).Width+8)
				}
				if width-labels-figures < 400 {
					labels = min(labels, 120)
				}
				labels = min(labels, max(72, width*.75-figures))
				// Once the label cannot shrink further, measure figures with
				// mean and max on separate lines, never clipped at the edge.
				if figures > width*.75-labels {
					figures = 64
					if peek {
						figures = 44
					}
					for _, row := range tracks {
						for _, part := range strings.Split(cut.trackFigure(row), " · ") {
							figures = max(figures, ctx.ShapeText(part, Type("mono.small").Style(), 0).Width+8)
						}
					}
				}
			} else if !peek {
				for _, f := range metricTicks(scale) {
					figures = max(figures, ctx.ShapeText(metricFormat(f, cut.plotUnit(), true), Type("mono.small").Style(), 0).Width+8)
				}
			} else {
				figures = 0
			}
			// The image description is the chart's summary; split row labels
			// remain accessible separately rather than inside a single image.
			ui.Column().Role(ui.RoleGroup).Label("Chart").Description(d.summary).Children(func() {
				if interactive {
					view.rows = make(map[client.Scalar]ui.Element, len(tracks))
				}
				for index, row := range tracks {
					h := float32(280)
					if split || peek {
						h = 48
					}
					selected := func() bool { return interactive && (!split || view.selectedStrip(cut) == row.key) }
					token := style.Dynamic(func() style.Attr {
						if selected() {
							return style.TextColor(m.variant().Color("fg.default"))
						}
						return style.TextColor(m.variant().Color("fg.alt"))
					})
					item := ui.Row().Style(style.MinWidth(0), style.MinHeight(h), style.Align(style.Center), style.Dynamic(func() style.Attr {
						if split && selected() {
							return style.Background(m.variant().Color("surface.cursor.read"))
						}
						return style.Attr{}
					}))
					if split {
						label := metricValue(row.key) + ", " + cut.trackFigure(row)
						item.Role(ui.RoleListItem).Label(label).AccessSelected(selected)
					}
					item.Children(func() {
						if split {
							m.chartText(view, chartTextID{kind: chartStripText, n: 2 * index, strip: row.key}, func() string { return metricValue(row.key) },
								"ui", "fg.alt", style.Width(labels), style.Shrink(0), style.SingleLine(true), style.Ellipsis("…")).Style(token).AccessHidden(true)
						}
						plot := m.plotTrack(cut, row, scale, h, !peek, split, func() (int, bool) {
							if !interactive {
								return -1, false
							}
							return view.bucket.Get(), selected() && m.stageKeys()
						})
						if !split {
							plot.Description(d.summary)
						}
						if split {
							figure := cut.trackFigure(row)
							if ctx.ShapeText(figure, Type("mono.small").Style(), 0).Width > figures-8 {
								figure = strings.ReplaceAll(figure, " · ", "\n")
							}
							m.chartText(view, chartTextID{kind: chartStripText, n: 2*index + 1, strip: row.key}, func() string { return figure },
								"mono.small", "fg.alt", style.Width(figures), style.Shrink(0), style.TextAlign(style.End)).Style(token).AccessHidden(true)
						} else if !peek {
							m.yTicks(cut, scale, figures, h)
						}
					})
					if split && interactive {
						view.rows[row.key] = item
					}
				}
				if !peek {
					ui.Row().Children(func() {
						ui.Box().Style(style.Width(labels), style.Shrink(0))
						m.xTicks(cut)
						ui.Box().Style(style.Width(figures), style.Shrink(0))
					})
				}
			})
		})
	})
	key := func() client.Scalar { return client.Scalar{} }
	if interactive {
		key = func() client.Scalar { return view.selectedStrip(cut) }
	} else {
		readout.strips = nil
	} // peek reads the newest bucket across all strips
	m.chartText(view, chartTextID{kind: chartReadout}, func() string {
		i := cut.window.n - 1
		if interactive {
			i = view.bucket.Get()
		}
		return readout.readout(i, key())
	}, "mono.small", "fg.default", style.MarginTop(12))
	for i, note := range cut.unknownNotes() {
		face := Type("mono.small").Style()
		el := ui.Spans(func() []ui.Span {
			return []ui.Span{
				{Text: "?  ", Style: style.TextColor(m.variant().Color("state.unknown"))},
				{Text: note, Style: style.TextColor(m.variant().Color("fg.muted"))},
			}
		}).Style(face, style.MinWidth(0), style.MarginTop(4))
		if interactive {
			view.reader.register(chartTextID{kind: chartUnknown, n: i}, el, func() string { return "?  " + note }, face)
		}
	}
}

func metricTicks(scale chart.Linear) []float64 {
	return []float64{scale.Lo, (scale.Lo + scale.Hi) / 2, scale.Hi}
}

func (m *metricsPage) yTicks(cut metricCut, scale chart.Linear, w, h float32) {
	ctx := ui.Current()
	el := ui.Box().Style(style.Width(w), style.Shrink(0), style.Height(h)).AccessHidden(true)
	el.Draw(func(p *ui.Painter, b ui.Rect) {
		r := metricInkRect(b, false)
		for _, v := range metricTicks(scale) {
			l := ctx.ShapeText(metricFormat(v, cut.plotUnit(), true), Type("mono.small").Style(), 0)
			p.Text(l, b.X+b.W-l.Width, chart.Y(r, metricY(scale, v))-l.Height/2, m.variant().Color("fg.muted"))
		}
	})
	ui.Effect(func() { m.variant(); el.Repaint() })
}

func (m *metricsPage) xTicks(cut metricCut) {
	ctx := ui.Current()
	el := ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Height(18)).AccessHidden(true)
	el.Draw(func(p *ui.Painter, b ui.Rect) {
		end := b.X - 6
		for i := range cut.window.n {
			at := cut.window.at(i)
			layout := "15:04"
			switch cut.chart.Range {
			case client.Hour1:
				if at.Minute()%10 != 0 {
					continue
				}
			case client.Hours24:
				if at.Minute() != 0 || at.Hour()%4 != 0 {
					continue
				}
			case client.Days7:
				if at.Hour() != 0 {
					continue
				}
			}
			if at.Hour() == 0 && at.Minute() == 0 {
				layout = "Jan 2"
			}
			l := ctx.ShapeText(at.Format(layout), Type("mono.small").Style(), 0)
			x := chart.X(b, float32(i)/float32(cut.window.n))
			if x >= end+6 && x+l.Width <= b.X+b.W {
				p.Text(l, x, b.Y, m.variant().Color("fg.muted"))
				end = x + l.Width
			}
		}
	})
	ui.Effect(func() { m.variant(); el.Repaint() })
}

func metricInkRect(b ui.Rect, small bool) ui.Rect {
	if small {
		return ui.Rect{X: b.X, Y: b.Y + 6, W: b.W, H: b.H - 14}
	}
	return ui.Rect{X: b.X, Y: b.Y + 8, W: b.W, H: b.H - 26}
}

func (m *metricsPage) plotTrack(d metricCut, track metricTrack, scale chart.Linear, h float32, axes, split bool, cursor func() (int, bool)) ui.Element {
	ctx := ui.Current()
	el := ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Height(h), style.Shrink(0), style.Overflow(style.Clip)).
		Role(ui.RoleImage).Label(metricPlotName).AccessHidden(h == 48)
	xs, ys := make([]float32, len(track.cells)), make([]float32, len(track.cells))
	for i, b := range track.cells {
		xs[i] = (float32(i) + .5) / float32(len(xs))
		y := metricFloat(b.stat(d.plot.Stat))
		if d.plot.Mark == "band" && (b.min == nil || b.max == nil) {
			y = math.NaN()
		}
		ys[i] = metricY(scale, y)
		if math.IsNaN(y) {
			ys[i] = float32(y)
		}
	}
	el.Draw(func(p *ui.Painter, b ui.Rect) {
		if b.W <= 0 {
			return
		}
		v := m.variant()
		i, coral := -1, false
		if cursor != nil {
			i, coral = cursor()
		}
		r := metricInkRect(b, h == 48)
		cw := r.W / float32(len(xs))
		base := chart.Y(r, metricY(scale, 0))
		fill := func(x, y, w, h float32, c style.Color) { p.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, c, 0) }
		if i >= 0 {
			fill(r.X+float32(i)*cw, b.Y, cw, b.H, v.Color("surface.cursor.read"))
		}
		if axes && !split {
			for _, f := range []float32{1, .5} {
				fill(r.X, chart.Y(r, f), r.W, 1, v.Color("border.hairline"))
			}
		}
		if axes || d.kind == "upDownCounter" {
			fill(r.X, base, r.W, 1, v.Color("border.strong"))
		}
		muted, fg := v.Color("fg.muted"), v.Color("fg.default")
		last := len(xs) - 1
		for j, cell := range track.cells {
			x := r.X + float32(j)*cw
			if math.IsNaN(float64(ys[j])) {
				if cell.unknown() {
					l := ctx.ShapeText("?", Type("mono.small").Style(), 0)
					// Tiny columns still show the silhouette without letting
					// adjacent unknown marks overlap the next bucket.
					if l.Width <= cw+1 {
						ink := v.Color("state.unknown")
						y := b.Y + b.H - l.Height
						if cw >= 9 {
							p.Border(ui.Rect{X: x + (cw-9)/2, Y: y + (l.Height-9)/2, W: 9, H: 9}, ink, 1, 4.5)
						}
						p.Text(l, x+(cw-l.Width)/2, y, ink)
					} else {
						fill(x+cw*.25, b.Y+b.H-5, max(1, cw*.5), 2, v.Color("state.unknown"))
					}
				}
				continue
			}
			y := chart.Y(r, ys[j])
			if d.plot.Mark == "band" {
				lo, hi := chart.Y(r, metricY(scale, metricFloat(cell.min))), chart.Y(r, metricY(scale, metricFloat(cell.max)))
				if j == last {
					metricOutline(p, ui.Rect{X: x, Y: hi, W: cw, H: max(1, lo-hi)}, muted)
				} else {
					fill(x, hi, cw, max(1, lo-hi), metricBandInk(v, j == i))
				}
			}
			if d.plot.Mark == "bars" {
				bar := ui.Rect{X: x + min(.5, cw/4), Y: min(y, base), W: max(.5, cw-1), H: max(1, float32(math.Abs(float64(y-base))))}
				if j == last {
					metricOutline(p, bar, muted)
				} else if j == i {
					p.Fill(bar, fg, 0)
				} else {
					p.Fill(bar, muted, 0)
				}
			} else {
				isolated := (j == 0 || math.IsNaN(float64(ys[j-1]))) && (j == last || math.IsNaN(float64(ys[j+1])))
				if isolated {
					point := ui.Rect{X: x + cw*.25, Y: y - .75, W: max(1, cw*.5), H: 1.5}
					if j == last {
						metricOutline(p, point, muted)
					} else {
						p.Fill(point, fg, 0)
					}
				}
			}
		}
		if d.plot.Mark != "bars" && last >= 1 {
			p.StrokePath(chart.Line(r, xs[:last], ys[:last], chart.CurveLinear), 1.5, fg)
			p.StrokePath(chart.Line(r, xs[last-1:], ys[last-1:], chart.CurveLinear).Dash(0, 3, 2), 1.5, muted)
		}
		if coral {
			fill(r.X+float32(i)*cw, r.Y+r.H+2, cw, 2, v.Color("state.attn"))
		}
	})
	ui.Effect(func() {
		m.variant()
		if cursor != nil {
			cursor()
		}
		el.Repaint()
	})
	return el
}

func metricOutline(p *ui.Painter, r ui.Rect, c style.Color) {
	w, h := min(1, r.W/2), min(1, r.H/2)
	p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: h}, c, 0)
	p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - h, W: r.W, H: h}, c, 0)
	p.Fill(ui.Rect{X: r.X, Y: r.Y + h, W: w, H: r.H - 2*h}, c, 0)
	p.Fill(ui.Rect{X: r.X + r.W - w, Y: r.Y + h, W: w, H: r.H - 2*h}, c, 0)
}
