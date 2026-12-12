package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
)

func (m *metricsPage) variant() Variant {
	if m.Variant != nil {
		return m.Variant()
	}
	return Ember
}

func (m *metricsPage) stageKeys() bool { return m.StageKeys == nil || m.StageKeys() }

func (m *metricsPage) Mount() {
	ctx := ui.Current()
	m.announce = ctx.Announce
	keepWatch := m.KeepWatch // an incoming Metrics screen can mount before this one disposes
	if m.cubes == nil {
		m.cubes = make(map[client.Query]metricCachedCube)
	}
	var watched []client.Query
	// Publishing watches can synchronously commit client state. Only the
	// apply side may publish it; deriving the visible query set is read-only.
	ui.WatchFunc(m.latestQueries, func(qs, _ []client.Query) {
		watched = qs
		for q := range m.cubes {
			if !slices.Contains(qs, q) {
				delete(m.cubes, q)
			}
		}
		if m.Watch != nil {
			m.Watch(slices.Clone(qs))
		}
	}, slices.Equal[[]client.Query])
	ui.OnCleanup(func() {
		if keepWatch == nil || !keepWatch() {
			m.announce, m.cubes = nil, nil
			if m.Watch != nil && len(watched) > 0 {
				m.Watch(nil)
			}
		}
	})
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Dynamic(func() style.Attr {
		return style.Background(m.variant().Color("surface.read"))
	})).Children(func() {
		ui.DynamicOn(m.view, func(v *metricView) {
			if v == nil {
				m.board()
			} else {
				m.chart(v)
			}
		})
	})
}

func (m *metricsPage) text(s, role, token string, extra ...style.Attr) ui.Element {
	return ui.Text(s).Style(Type(role).Style(), style.Dynamic(func() style.Attr {
		return style.TextColor(m.variant().Color(token))
	}), style.Of(extra...))
}

func (m *metricsPage) click(id keys.CommandID, pin string) {
	if m.Action != nil {
		m.Action(id, pin)
		return
	}
	m.Run(id, 0, 1, pin)
}

func (m *metricsPage) chartAction(v *metricView, name, value string, id keys.CommandID, fact chartFact) ui.Element {
	label := name
	if value != "" {
		label += " " + value
	}
	face := Type("ui.small").Style()
	el := ui.Spans(func() []ui.Span {
		if fact == 0 {
			return []ui.Span{{Text: label, Style: style.TextColor(m.variant().Color("fg.alt"))}}
		}
		return []ui.Span{{Text: name + " ", Style: style.TextColor(m.variant().Color("kind.you"))}, {Text: value, Style: style.TextColor(m.variant().Color("fg.default"))}}
	}).Style(face, style.MinWidth(0)).
		Role(ui.RoleButton).Label(label).Focusable().IgnoreInput(func() bool { return !m.stageKeys() }).
		AccessDisabled(func() bool { return !m.stageKeys() }).OnClick(func() { m.click(id, "") })
	if fact != 0 {
		v.reader.register(chartTextID{kind: chartControl, n: int(fact)}, el, func() string { return label }, face)
		selected := func() bool { return m.Fact != nil && m.Fact() == fact }
		el.AccessSelected(selected).Style(style.Dynamic(func() style.Attr {
			if selected() {
				return style.Background(m.variant().Color("surface.cursor.read"))
			}
			return style.Attr{}
		}))
		if m.Hint != nil {
			m.Hint(el, Target{Fact: fact})
		}
	}
	return el
}

func (m *metricsPage) storageCopy() {
	if m.readErr != nil {
		m.text(metricsReadError, "ui", "fg.alt")
	}
	ui.DynamicOn(m.writeErr.Get, func(s string) {
		if s != "" {
			m.text(s, "ui", "fg.alt")
		}
	})
}

func (m *metricsPage) width(ctx *ui.Context) float32 {
	if m.Width != nil {
		return m.Width()
	}
	return ctx.Size().Get().Width
}

func (m *metricsPage) board() {
	ctx := ui.Current()
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(28, 28), style.Gap(12)).Children(func() {
		m.text("Metrics", "title.page", "state.attn", style.PaddingX(12)).Role(ui.RoleHeading)
		m.storageCopy()
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Align(style.Stretch), style.Gap(20)).Children(func() {
			ui.ScrollView().Style(style.Grow(1), style.MinWidth(0)).Role(ui.RoleList).Label("Pinned charts").Children(func() {
				ui.Dynamic(func() {
					pins := m.visiblePins()
					if m.noTelemetry() {
						m.text(metricsNoTelemetry, "ui", "fg.alt")
					}
					if len(pins) == 0 && m.readErr == nil {
						label := "No pinned charts yet"
						if len(m.saved.Get().Pins) != 0 {
							label = "No pinned charts for " + metricPlain(string(m.Filter()))
						}
						display, spoken := label, label
						if m.Binding != nil {
							if key := m.Binding("chart.new"); len(key.Sequence) > 0 {
								display += " · " + keys.Display(key.Sequence) + " makes one"
								spoken += " · " + keys.Spoken(key.Sequence) + " makes one"
							}
						}
						m.text(display, "ui", "fg.alt").Role(ui.RoleButton).Label(spoken).Focusable().
							IgnoreInput(func() bool { return !m.stageKeys() }).OnClick(func() { m.click("chart.new", "") })
					}
					for i := 0; i < len(pins); {
						project := pins[i].Project
						end := i + 1
						for end < len(pins) && pins[end].Project == project {
							end++
						}
						noun := "charts"
						if end-i == 1 {
							noun = "chart"
						}
						m.text(fmt.Sprintf("%s %d %s", metricPlain(string(project)), end-i, noun), "group", "kind.project", style.PaddingY(8), style.PaddingX(12))
						for _, c := range pins[i:end] {
							m.pinRow(c)
						}
						i = end
					}
				})
			})
			wide := ui.NewMemo(func() bool { return m.width(ctx) >= 1000 })
			ui.Show(wide, func() {
				ui.Column().Style(style.Width(392), style.Shrink(0)).Children(func() { m.Peek() })
			})
		})
	})
}

func (m *metricsPage) pinRow(c metricChart) {
	id := c.key()
	drawing := m.drawing(c)
	chosen := func() bool { return m.SelectedPin() == id }
	// Keep the trailing clearance inside the scroll target sent to the float.
	outer := ui.Column().Style(style.PaddingBottom(12))
	outer.Children(func() {
		row := ui.Column().Style(style.PaddingX(12), style.Dynamic(func() style.Attr {
			if chosen() {
				return style.Background(m.variant().Color("surface.cursor.read"))
			}
			return style.Attr{}
		})).Role(ui.RoleButton).Focusable().IgnoreInput(func() bool { return !m.stageKeys() }).
			Label(func() string { return c.caption() + ", " + metricRanges[c.Range].words + ", " + drawing.Get().figure }).
			AccessSelected(chosen).OnClick(func() { m.click("list.open", id) })
		if m.Reveal != nil {
			m.Reveal(id, outer)
		}
		row.DrawOver(func(p *ui.Painter, b ui.Rect) {
			if ui.Untrack(chosen) && ui.Untrack(m.stageKeys) {
				p.Fill(ui.Rect{X: b.X, Y: b.Y, W: 2, H: b.H}, m.variant().Color("state.attn"), 0)
			}
		})
		ui.Effect(func() {
			selected := chosen()
			m.stageKeys()
			m.variant()
			row.Repaint()
			if selected {
				outer.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		})
		row.Children(func() {
			ui.Dynamic(func() {
				d := drawing.Get()
				ui.Row().Style(style.MinHeight(28), style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
					el := m.text(metricPlain(string(c.Metric)), "mono.small", "kind.literal")
					if m.Hint != nil {
						m.Hint(el, metricPinTarget(id))
					}
					if cut := c.cutLabel(); cut != "" {
						m.text(cut, "ui.small", "fg.alt", style.MaxLines(1))
					}
					m.text(metricRanges[c.Range].words, "ui.small", "fg.muted", style.Grow(1))
					m.text(d.figure, "mono.small", "fg.alt", style.Dynamic(func() style.Attr {
						if chosen() {
							return style.TextColor(m.variant().Color("fg.default"))
						}
						return style.TextColor(m.variant().Color("fg.alt"))
					}))
				})
				if d.available {
					m.plotTrack(d.cut, d.cut.all, metricPlotScale(d.cut, []metricTrack{d.cut.all}), 48, false, false, nil)
				} else {
					ui.Box().Style(style.Height(48))
				}
			})
		})
	})
}

// Peek is mounted only alongside the board (or in its float). Its query is
// already in the board's watch set, and its display never acquires a cursor.
func (m *metricsPage) Peek() {
	ui.DynamicOn(m.SelectedPin, func(id string) {
		pins := ui.Untrack(m.visiblePins)
		if at := m.targetIndex(pins, id); id != "" && at >= 0 {
			m.peekChart(pins[at])
		}
	})
}

func (m *metricsPage) peekChart(c metricChart) {
	drawing := m.drawing(c)
	ui.ScrollView().Style(style.MinHeight(0)).Children(func() {
		m.text(metricPlain(string(c.Metric)), "mono", "kind.literal")
		facts := []string{metricPlain(string(c.Project))}
		if cut := c.cutLabel(); cut != "" {
			facts = append(facts, cut)
		}
		facts = append(facts, metricRanges[c.Range].words)
		m.text(strings.Join(facts, " · "), "ui.small", "fg.muted")
		ui.Dynamic(func() {
			d := drawing.Get()
			m.text(d.summary, "ui", "fg.alt")
			if d.available {
				m.plotRows(d, nil, true)
			}
		})
	})
}

func (m *metricsPage) chart(v *metricView) {
	drawing := m.drawing(v.chart)
	var order []client.Scalar
	shown := ui.NewMemoFunc(func() metricDrawing {
		d := drawing.Get()
		if !d.available || len(d.cut.strips) == 0 {
			return d
		}
		ranked := make([]client.Scalar, len(d.cut.strips))
		rows := make(map[client.Scalar]metricTrack, len(ranked))
		for i, row := range d.cut.strips {
			ranked[i] = row.key
			rows[row.key] = row
		}
		order = metricStripOrder(order, ranked)
		strips := make([]metricTrack, 0, len(order))
		for _, key := range order {
			strips = append(strips, rows[key])
		}
		d.cut.strips = strips
		return d
	}, nil)
	v.shown = shown.Get
	ui.OnCleanup(func() { v.shown = nil })
	ui.Row().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
		scroll := ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0))
		v.reader.viewport(scroll, false)
		scroll.Children(func() {
			ui.Column().Style(style.Padding(28, 40), style.MinWidth(0)).Children(func() {
				m.chartHeader(v, shown)
				m.storageCopy()
				ui.Dynamic(func() {
					d := shown.Get()
					m.chartSummary(v, d)
					if d.available {
						m.plotRows(d, v, false)
					}
				})
			})
		})
		if m.Details != nil {
			ui.Show(m.Details, func() {
				ctx := ui.Current()
				details := ui.ScrollView().Style(style.Width(func() float32 { return min(340, m.width(ctx)*.38) }), style.Shrink(0), style.MinHeight(0),
					style.BorderWidth(0, 0, 0, 1), style.Dynamic(func() style.Attr { return style.BorderColor(m.variant().Color("border.hairline")) })).
					Role(ui.RoleGroup).Label("Chart details")
				v.reader.viewport(details, true)
				details.Children(func() {
					ui.Column().Style(style.Padding(20, 24), style.Gap(8)).Children(func() { ui.Dynamic(func() { m.chartDetails(v, shown.Get()) }) })
				})
			})
		}
	})
}

func (m *metricsPage) chartHeader(v *metricView, shown *ui.Memo[metricDrawing]) {
	c := v.chart
	m.chartText(v, chartTextID{kind: chartTitle}, func() string { return metricPlain(string(c.Metric)) }, "title.page", "state.attn").Role(ui.RoleHeading)
	kind := ui.NewMemo(func() string { return shown.Get().cut.kind })
	ui.Dynamic(func() {
		original := c
		pins := m.saved.Get()
		if i := pins.index(v.from.Get()); i >= 0 {
			original = pins.Pins[i]
		}
		keep := metricKept(c, " ")
		if keep == "" {
			keep = "every value"
		}
		by := metricPlain(c.By)
		if by == "" {
			by = "none"
		}
		ui.Row().Style(style.Align(style.Start), style.Gap(12), style.MinWidth(0)).Children(func() {
			ui.Row().Style(style.Grow(1), style.Wrap(true), style.Align(style.Center), style.Gap(6), style.MinWidth(0)).Children(func() {
				fact := func(label, value string, stop chartFact, changed bool) {
					ui.Row().Style(style.Align(style.Center), style.Gap(4), style.MinWidth(0)).Children(func() {
						if stop != factRange {
							m.text("·", "ui.small", "fg.muted").AccessHidden(true)
						}
						if changed {
							m.text("edit", "ui.small", "kind.project")
						}
						m.chartAction(v, label, value, stop.command(), stop)
					})
				}
				fact("range", metricRanges[c.Range].words, factRange, c.Range != original.Range)
				fact("split", by, factSplit, c.By != original.By)
				fact("keep", keep, factKeep, !maps.Equal(c.Filters, original.Filters))
				fact("plot", metricPlotWords(c.Plot, kind.Get(), c.Range), factPlot, c.Plot != original.Plot)
			})
			if m.Details != nil {
				m.chartAction(v, "details ›", "", "toggle.details", 0).Style(style.Shrink(0))
			}
		})
	})
}

func (m *metricsPage) chartSummary(v *metricView, d metricDrawing) {
	id := chartTextID{kind: chartSummary}
	value := func() string { return d.summary }
	if !d.available {
		m.chartText(v, id, value, "ui", "fg.alt", style.MarginTop(24))
		return
	}
	lead := d.cut.summaryLead()
	face := Type("ui").Style()
	el := ui.Spans(func() []ui.Span {
		variant := m.variant()
		return []ui.Span{
			{Text: lead, Style: style.TextColor(variant.Color("fg.default"))},
			{Text: d.summary[len(lead):], Style: style.TextColor(variant.Color("fg.alt"))},
		}
	}).Style(face, style.MinWidth(0), style.MarginTop(24))
	v.reader.register(id, el, value, face)
}

func (m *metricsPage) chartText(v *metricView, id chartTextID, text func() string, role, token string, extra ...style.Attr) ui.Element {
	face := style.Of(Type(role).Style(), style.Of(extra...))
	el := ui.Text(text).Style(style.MinWidth(0), style.Dynamic(func() style.Attr { return style.TextColor(m.variant().Color(token)) }), face)
	if v != nil {
		v.reader.register(id, el, text, face)
	}
	return el
}

func (m *metricsPage) chartDetails(v *metricView, d metricDrawing) {
	c, r := d.cut.chart, metricRanges[d.cut.chart.Range]
	for i, part := range []struct{ label, body string }{
		{"About", fmt.Sprintf("%s · from %s · %s · unit %s · bucket %s · refresh every %s", c.Metric, d.def.Source, d.cut.kind, d.cut.unit, r.bucket, r.refresh)},
		{"Description", d.def.Description},
		{"Attributes", strings.Join(d.attrs, ", ")},
		{"It can't show", d.limits()},
	} {
		if part.body != "" {
			m.chartText(v, chartTextID{kind: chartDetail, n: 2 * i}, func() string { return part.label }, "group", "fg.muted")
			lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(part.body), "\n")
			for j := range lines {
				lines[j] = metricPlain(lines[j])
			}
			body := strings.Join(lines, "\n")
			m.chartText(v, chartTextID{kind: chartDetail, n: 2*i + 1}, func() string { return body }, "ui", "fg.alt")
		}
	}
}

func (v *metricView) selectedStrip(d metricCut) client.Scalar {
	cursor := v.strip.Get()
	if len(d.strips) > 0 && (!cursor.set || !slices.ContainsFunc(d.strips, func(t metricTrack) bool { return t.key == cursor.value })) {
		return d.strips[0].key
	}
	return cursor.value
}

func (m *metricsPage) moveChart(v *metricView, timeCursor bool, direction, count int) {
	if v.shown == nil {
		return
	}
	d := ui.Untrack(v.shown)
	if !d.available {
		return
	}
	i := v.bucket.Peek()
	key := ui.Untrack(func() client.Scalar { return v.selectedStrip(d.cut) })
	if timeCursor {
		i = metricMove(i, metricRanges[v.chart.Range].n, direction, count)
		v.bucket.Set(i)
	} else if len(d.cut.strips) > 0 {
		at := slices.IndexFunc(d.cut.strips, func(t metricTrack) bool { return t.key == key })
		key = d.cut.strips[metricMove(max(0, at), len(d.cut.strips), direction, count)].key
		v.strip.Set(metricStripCursor{key, true})
		if row, ok := v.rows[key]; ok {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	}
	if m.announce != nil {
		m.announce(d.cut.readout(i, key))
	}
}
