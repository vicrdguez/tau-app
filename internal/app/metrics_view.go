package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
	"tau/internal/metrics"
)

func (m *metricsPage) variant() Variant {
	if m.Variant != nil {
		return m.Variant()
	}
	return defaultVariant
}

func (m *metricsPage) stageKeys() bool { return m.StageKeys == nil || m.StageKeys() }

func (m *metricsPage) Mount() {
	ctx := ui.Current()
	m.announce = ctx.Announce
	keepWatch := m.KeepWatch // an incoming Metrics screen can mount before this one disposes
	if m.cache == nil {
		m.cache = new(metrics.Cache)
	}
	var watched []client.Query
	// Publishing watches can synchronously commit client state. Only the
	// apply side may publish it; deriving the visible query set is read-only.
	ui.WatchFunc(m.latestQueries, func(qs, _ []client.Query) {
		watched = qs
		m.cache.Retain(qs)
		if m.Watch != nil {
			m.Watch(slices.Clone(qs))
		}
	}, slices.Equal[[]client.Query])
	ui.OnCleanup(func() {
		if keepWatch == nil || !keepWatch() {
			m.announce, m.cache = nil, nil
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

func (m *metricsPage) click(id keys.CommandID, pin metrics.Key) {
	if m.Action != nil {
		m.Action(id, pin)
		return
	}
	m.Run(id, 0, 1, pin)
}

func (m *metricsPage) chartAction(name, value string, id keys.CommandID, fact chartFact) ui.Element {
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

func (m *metricsPage) directoryHeading(title string, attrs ...style.Attr) {
	status := m.Model.Select(directoryStatus)
	ui.Row().Style(style.Align(style.Center), style.Gap(10)).Style(attrs...).Children(func() {
		m.text(title, "title.page", "state.attn", style.MinWidth(0)).Role(ui.RoleHeading)
		ui.Text(status.Get).Role(ui.RoleStatus).Style(Type("ui.small").Style(), style.TextColor(func() style.Color {
			return m.variant().Color("state.stale")
		}), style.SingleLine(true))
	})
}

func (m *metricsPage) board() {
	ctx := ui.Current()
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(28, 28), style.Gap(12)).Children(func() {
		m.directoryHeading("Metrics", style.PaddingX(12))
		m.storageCopy()
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Align(style.Stretch), style.Gap(20)).Children(func() {
			ui.ScrollView().Style(style.Grow(1), style.MinWidth(0)).Role(ui.RoleList).Label("Pinned charts").Children(func() {
				ui.Dynamic(func() {
					pins := m.visiblePins()
					if m.noTelemetry() {
						m.text(metrics.NoTelemetry, "ui", "fg.alt")
					}
					if len(pins) == 0 && m.readErr == nil {
						label := "No pinned charts yet"
						if m.saved.Get().Len() != 0 {
							label = "No pinned charts for " + content.Plain(string(m.Filter()))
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
						m.text(fmt.Sprintf("%s %d %s", content.Plain(string(project)), end-i, noun), "group", "kind.project", style.PaddingY(8), style.PaddingX(12))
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

func (m *metricsPage) pinRow(c metrics.Chart) {
	id := c.Key()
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
			Label(func() string {
				return c.Caption() + ", " + metrics.Range(c.Range).Words + ", " + drawing.Get().Figure()
			}).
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
			chosen()
			m.stageKeys()
			m.variant()
			row.Repaint()
		})
		// Selection and focus can reveal a pin; a palette change only repaints it.
		ui.Effect(func() {
			selected := chosen()
			m.stageKeys()
			if selected {
				outer.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		})
		row.Children(func() {
			ui.Dynamic(func() {
				d := drawing.Get()
				ui.Row().Style(style.MinHeight(28), style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
					el := m.text(content.Plain(string(c.Metric)), "mono.small", "kind.literal")
					if m.Hint != nil {
						m.Hint(el, metricPinTarget(id))
					}
					if cut := c.CutLabel(); cut != "" {
						m.text(cut, "ui.small", "fg.alt", style.MaxLines(1))
					}
					m.text(metrics.Range(c.Range).Words, "ui.small", "fg.muted", style.Grow(1))
					m.text(d.Figure(), "mono.small", "fg.alt", style.Dynamic(func() style.Attr {
						if chosen() {
							return style.TextColor(m.variant().Color("fg.default"))
						}
						return style.TextColor(m.variant().Color("fg.alt"))
					}))
				})
				if d.Available() {
					plot := d.Sparkline()
					m.plotTrack(plot, plot.Tracks[0], 48, false, false, nil)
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
	ui.DynamicOn(m.SelectedPin, func(id metrics.Key) {
		pins := ui.Untrack(m.visiblePins)
		if at := m.targetIndex(pins, id); id != "" && at >= 0 {
			m.peekChart(pins[at])
		}
	})
}

func (m *metricsPage) peekChart(c metrics.Chart) {
	drawing := m.drawing(c)
	ui.ScrollView().Style(style.MinHeight(0)).Children(func() {
		m.text(content.Plain(string(c.Metric)), "mono", "kind.literal")
		facts := []string{content.Plain(string(c.Project))}
		if cut := c.CutLabel(); cut != "" {
			facts = append(facts, cut)
		}
		facts = append(facts, metrics.Range(c.Range).Words)
		m.text(strings.Join(facts, " · "), "ui.small", "fg.muted")
		ui.Dynamic(func() {
			d := drawing.Get()
			m.text(d.Summary(), "ui", "fg.alt")
			if d.Available() {
				m.plotRows(d, nil, true)
			}
		})
	})
}

func (m *metricsPage) chart(v *metricView) {
	drawing := m.drawing(v.chart)
	var order metrics.StripOrder
	shown := ui.NewMemoFunc(func() metrics.Drawing { return order.Apply(drawing.Get()) }, nil)
	v.shown = shown.Get
	ui.OnCleanup(func() { v.shown = nil })
	ui.Row().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
		scroll := ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0))
		scroll.Children(func() {
			ui.Column().Style(style.Padding(28, 40), style.MinWidth(0)).Children(func() {
				m.chartHeader(v, shown)
				m.storageCopy()
				ui.Dynamic(func() {
					d := shown.Get()
					m.chartSummary(d)
					if d.Available() {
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
				details.Children(func() {
					ui.Column().Style(style.Padding(20, 24), style.Gap(8)).Children(func() { ui.Dynamic(func() { m.chartDetails(shown.Get()) }) })
				})
			})
		}
	})
}

func (m *metricsPage) chartHeader(v *metricView, shown *ui.Memo[metrics.Drawing]) {
	c := v.chart
	m.directoryHeading(content.Plain(string(c.Metric)))
	kind := ui.NewMemo(func() string { return shown.Get().Kind() })
	ui.Dynamic(func() {
		original := c
		pins := m.saved.Get()
		if saved, ok := pins.Find(v.from.Get()); ok {
			original = saved
		}
		keep := c.Kept()
		if keep == "" {
			keep = "every value"
		}
		by := content.Plain(c.By)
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
						m.chartAction(label, value, stop.command(), stop)
					})
				}
				fact("range", metrics.Range(c.Range).Words, factRange, c.Range != original.Range)
				fact("split", by, factSplit, c.By != original.By)
				fact("keep", keep, factKeep, !c.SameFilters(original))
				fact("plot", c.Plot.Words(kind.Get(), c.Range), factPlot, c.Plot != original.Plot)
			})
			if m.Details != nil {
				m.chartAction("details ›", "", "toggle.details", 0).Style(style.Shrink(0))
			}
		})
	})
}

func (m *metricsPage) chartSummary(d metrics.Drawing) {
	if !d.Available() {
		m.text(d.Summary(), "ui", "fg.alt", style.MinWidth(0), style.MarginTop(24))
		return
	}
	lead := d.SummaryLead()
	ui.Spans(func() []ui.Span {
		variant := m.variant()
		return []ui.Span{
			{Text: lead, Style: style.TextColor(variant.Color("fg.default"))},
			{Text: d.Summary()[len(lead):], Style: style.TextColor(variant.Color("fg.alt"))},
		}
	}).Style(Type("ui").Style(), style.MinWidth(0), style.MarginTop(24))
}

func (m *metricsPage) chartDetails(d metrics.Drawing) {
	for _, part := range d.Details() {
		if part.Body != "" {
			m.text(part.Label, "group", "fg.muted", style.MinWidth(0))
			lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(part.Body), "\n")
			for j := range lines {
				lines[j] = content.Plain(lines[j])
			}
			m.text(strings.Join(lines, "\n"), "ui", "fg.alt", style.MinWidth(0))
		}
	}
}

func (v *metricView) selectedStrip(d metrics.Drawing) client.Scalar {
	cursor := v.strip.Get()
	if d.StripCount() > 0 && (!cursor.set || d.StripIndex(cursor.value) < 0) {
		return d.StripKey(0)
	}
	return cursor.value
}

func (m *metricsPage) moveChart(v *metricView, timeCursor bool, direction, count int) {
	if v.shown == nil {
		return
	}
	d := ui.Untrack(v.shown)
	if !d.Available() {
		return
	}
	i := v.bucket.Peek()
	key := ui.Untrack(func() client.Scalar { return v.selectedStrip(d) })
	if timeCursor {
		i = metricMove(i, metrics.Range(v.chart.Range).Buckets, direction, count)
		v.bucket.Set(i)
	} else if d.StripCount() > 0 {
		at := d.StripIndex(key)
		key = d.StripKey(metricMove(max(0, at), d.StripCount(), direction, count))
		v.strip.Set(metricStripCursor{key, true})
		if row, ok := v.rows[key]; ok {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	}
	if m.announce != nil {
		m.announce(d.Readout(i, key))
	}
}
