package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
	"tau/internal/local"
	"tau/internal/metrics"
)

type chartFact uint8

const (
	factRange chartFact = iota + 1
	factSplit
	factKeep
	factPlot
)

func (f chartFact) command() keys.CommandID {
	switch f {
	case factRange:
		return "chart.range"
	case factSplit:
		return "chart.split"
	case factKeep:
		return "chart.keep"
	case factPlot:
		return "chart.plot"
	}
	return ""
}

// MetricsOptions borrows Places and Details from this same paired workspace.
// RegisterHint only registers a painted stop. The shared hint handler moves
// StageRegion's Target and records a jump; it must not dispatch a command.
type MetricsOptions struct {
	Places         *ListPlaces
	DetailsVisible func() bool
	LastProject    func() client.ProjectID
	Offset         func() int
	RegisterHint   func(*App, Region, Target, ui.Element)
}

type MetricsScreen struct {
	page            *metricsPage
	opt             MetricsOptions
	rows            map[metrics.Key]ui.Element // currently painted pins for float placement, not cursor state
	searchText      string
	searchDirection int
}

// InstallMetrics assigns the two named Pages before Mount. The paired root
// still owns client focus/reconnect and session shutdown.
func InstallMetrics(o *ShellOptions, file local.MetricsFile, c *client.Client, opt MetricsOptions) *MetricsScreen {
	if opt.Places == nil || o.Model == nil {
		panic("app.InstallMetrics requires the paired Model and shared Places")
	}
	tel := o.Model.Select(func(m *client.Model) bool { return m.TelemetryRefusal.Code == "unknown_call" })
	m := newMetricsPage(file, metricsOptions{Model: o.Model, Offset: opt.Offset, LastProject: opt.LastProject,
		NoTelemetry: tel.Get, Details: opt.DetailsVisible, BoardFilter: func() client.ProjectID { return opt.Places.Filter(RouteMetrics).Project }})
	if c != nil {
		m.Watch = c.WatchMetrics
	}
	s := &MetricsScreen{page: m, opt: opt, rows: make(map[metrics.Key]ui.Element)}
	boardRun := s.handlers("list.open", "list.filter_project", "group.next", "metrics.unpin", "metrics.restore", "chart.new", "peek")
	boardRun["toggle.hidden"] = func(a *App, _ Run) { opt.Places.togglePlaceHidden(a, RouteMetrics) }
	o.Pages.Metrics = Screen{Ctx: keys.Metrics, View: s.mount, Breadcrumb: s.breadcrumb, Builtin: s.boardBuiltin, Reveal: s.reveal, Run: boardRun, Why: s.why}
	o.Pages.Chart = Screen{Ctx: keys.Chart, View: s.mount, Breadcrumb: s.breadcrumb, Header: s.header, Builtin: (*App).activateChartFact,
		Run: s.handlers("chart.time", "chart.strip", "chart.new", "chart.project", "chart.metric", "chart.range", "chart.split", "chart.keep", "chart.plot", "chart.pin", "chart.limits", "jump.back"), Why: s.why}
	return s
}

func metricsRoute(k RouteKind) bool { return k == RouteMetrics || k == RouteChart }

func metricPinTarget(id metrics.Key) Target { return Target{Place: RouteMetrics, Pin: id} }

func (s *MetricsScreen) pref() *ui.Signal[placePreference] { return s.opt.Places.places[RouteMetrics] }

func (s *MetricsScreen) selectPin(a *App, id metrics.Key) {
	t := metricPinTarget(id)
	if a.page.Peek().route.Kind == RouteMetrics {
		a.SetTarget(StageRegion, t)
	}
	p := s.pref().Peek()
	p.Cursor = t
	s.opt.Places.update(a, RouteMetrics, p)
}

func (s *MetricsScreen) mount(a *App, route Route) {
	m := s.page
	owner := a.page.Peek()
	m.Variant = a.theme.Get
	m.StageKeys = func() bool { return a.CursorActive(StageRegion) }
	m.Width = a.StageWidth
	m.Echo = a.Say
	m.Binding = func(id keys.CommandID) keys.Binding {
		for _, b := range a.Keymap().ActiveBindings(owner.screen.Ctx, keys.Normal) {
			if b.Command == id {
				return b
			}
		}
		return keys.Binding{}
	}
	m.Action = a.metricClick(owner, func(pin metrics.Key) bool {
		if m.targetIndex(ui.Untrack(m.visiblePins), pin) < 0 {
			return false
		}
		s.selectPin(a, pin)
		return true
	})
	m.Reveal = func(id metrics.Key, el ui.Element) {
		s.rows[id] = el
		ui.OnCleanup(func() {
			if s.rows[id] == el {
				delete(s.rows, id)
			}
		})
	}
	m.ReadPin = func() metrics.Key { return owner.target.Get().Pin }
	m.WritePin = func(id metrics.Key) { s.selectPin(a, id) }
	m.WriteFilter = func(id client.ProjectID) { s.opt.Places.SetPlaceFilter(a, RouteMetrics, PlaceFilter{Project: id}) }
	m.OpenChart = func(c metrics.Chart, from metrics.Key) {
		prev := a.here()
		r := Route{Kind: RouteChart, Project: c.Project, Metric: c.Metric, Chart: c.Key()}
		if prev.Route == r && prev.Target.Pin == from {
			return
		}
		a.land(spot{Route: r, Target: Target{Pin: from, Fact: prev.Target.Fact}}, true)
		// Board pin activation is a jump-marked command. A picker chooses later,
		// after the command returned, so record its board departure here instead.
		if prev.Route.Kind == RouteMetrics && from == "" {
			a.left(prev)
		}
	}
	m.Pinned = func(id metrics.Key) { s.pinned(a, id) }
	m.Fact = func() chartFact { return owner.target.Get().Fact }
	m.Hint = func(el ui.Element, t Target) {
		if s.opt.RegisterHint != nil {
			if t.Fact != 0 {
				t.Pin = owner.target.Peek().Pin
			}
			s.opt.RegisterHint(a, StageRegion, t, el)
		}
	}
	m.KeepWatch = func() bool { next := a.page.Peek(); return next != owner && metricsRoute(next.route.Kind) }

	var view *metricView
	m.RouteView = func() *metricView { return view }
	if route.Kind == RouteChart {
		c, err := route.Chart.Decode()
		if err != nil || c.Project != route.Project || c.Metric != route.Metric {
			a.text("This chart could not be restored.", "ui", "fg.alt")
			// The previous Metrics route may have handed off a nonempty watch set.
			if m.Watch != nil {
				ui.Watch(func() bool { return true }, func(_, _ bool) { m.Watch(nil) })
			}
			return
		}
		view = newMetricView(c, owner.target.Peek().Pin)
		ui.Watch(owner.target.Get, func(t, _ Target) { view.from.Set(t.Pin) })
		ui.OnCleanup(func() {
			if next := a.page.Peek(); next != owner && next.route.Kind != RouteChart {
				m.remember(view.chart)
			}
		})
	} else {
		m.ReadPin = func() metrics.Key {
			if t := owner.target.Get(); t != defaultTarget(route) {
				return t.Pin
			}
			return s.pref().Get().Cursor.Pin
		}
		type selection struct {
			visible, target, saved metrics.Key
		}
		ui.Watch(func() selection {
			return selection{m.SelectedPin(), owner.target.Get().Pin, s.pref().Get().Cursor.Pin}
		}, func(next, _ selection) {
			// Filtering can clear Places' saved cursor without changing the
			// visible pin. Persist that pin again; fall back only if it left.
			if next.target != next.visible || next.saved != next.visible {
				s.selectPin(a, next.visible)
			}
		})
	}
	m.Mount()
}

func (s *MetricsScreen) why(a *App, r Run) string {
	m := s.page
	switch r.Command {
	case "chart.new", "chart.metric":
		if m.noTelemetry() {
			return metrics.NoTelemetry
		}
	case "toggle.hidden":
		return showHiddenReason(r.Route.Kind)
	case "row.hide":
		if r.Route.Kind == RouteMetrics {
			return "pins are not hideable failures"
		}
	case "peek", "list.open", "metrics.unpin":
		if m.targetIndex(m.visiblePins(), r.Target.Pin) < 0 {
			return "no pin at this stop"
		}
		if r.Command == "peek" && a.StageWidth() >= 1000 {
			return "peek is already visible"
		}
	}
	return ""
}

func (s *MetricsScreen) handlers(ids ...keys.CommandID) map[keys.CommandID]Handler {
	out := make(map[keys.CommandID]Handler, len(ids))
	for _, id := range ids {
		out[id] = func(a *App, r Run) {
			direction := 1
			if len(r.Keys) > 0 {
				switch r.Keys[0] {
				case "h", "k", "[":
					direction = -1
				}
			}
			if id == "jump.back" {
				if r.Count <= 1 {
					s.backToBoard(a, r.Target.Pin)
				} else {
					a.jump(r, true)
				}
				return
			}
			s.page.PeekFloat = func(_ string, body func()) { s.openPeek(a, r.Target, body) }
			s.page.Picker = func(p metricsPicker) { a.Pick(metricPickerOptions(p, r.Target)) }
			s.page.Run(id, direction, int(r.Count), r.Target.Pin)
		}
	}
	return out
}

func (s *MetricsScreen) breadcrumb(a *App, r Route) {
	if r.Kind == RouteMetrics {
		a.crumb("Metrics", "ui", "fg.default")
		a.crumb("›", "ui", "fg.muted")
		ui.DynamicOn(s.page.Filter, func(project client.ProjectID) {
			if project == "" {
				a.crumb("all projects", "ui.small", "fg.alt")
				return
			}
			a.crumb(content.Plain(string(project)), "ui.small", "kind.project")
			placeButton(a, "show all", func() {
				if a.Focus() == StageRegion {
					s.opt.Places.SetPlaceFilter(a, RouteMetrics, PlaceFilter{})
				}
			})
		})
		return
	}
	a.text("Metrics", "ui", "fg.default").Role(ui.RoleButton).Label("Metrics").Focusable().
		Disabled(func() bool { return a.Focus() != StageRegion }).OnClick(func() {
		s.backToBoard(a, a.page.Peek().target.Peek().Pin)
	})
	a.crumb("›", "ui", "fg.muted")
	a.crumb(content.Plain(string(r.Project)), "ui", "kind.project")
	a.crumb("›", "ui", "fg.muted")
	a.crumb(content.Plain(string(r.Metric)), "mono.small", "kind.literal")
}

func (s *MetricsScreen) header(a *App, r Route) {
	ui.Dynamic(func() {
		p := s.page.saved.Get()
		if _, pinned := p.Find(r.Chart); pinned {
			return
		}
		label := "pin"
		if _, pinned := p.Find(a.Target(StageRegion).Pin); pinned {
			label = "update pin"
		}
		a.Chip("chart.pin", ChipOptions{Label: label})
	})
}

func (s *MetricsScreen) pinned(a *App, id metrics.Key) {
	t := a.page.Peek().target.Peek()
	t.Pin = id
	a.SetTarget(StageRegion, t)
	if s.page.targetIndex(ui.Untrack(s.page.visiblePins), id) < 0 {
		return
	}
	s.selectPin(a, id)
	s.returnPin(a, t.Pin)
}

// Chart's uncounted Back returns to its board, even after hint jumps
// within the chart. Keep the live chart in the shared Forward history.
func (s *MetricsScreen) backToBoard(a *App, pin metrics.Key) {
	var target *Target
	if s.page.targetIndex(ui.Untrack(s.page.visiblePins), pin) >= 0 {
		t := metricPinTarget(pin)
		target = &t
	}
	if !a.jumps.BackTo(a.here(), RouteMetrics, target, a.landJump) {
		a.Navigate(Route{Kind: RouteMetrics})
	}
}

func (s *MetricsScreen) returnPin(a *App, pin metrics.Key) {
	if s.page.targetIndex(ui.Untrack(s.page.visiblePins), pin) >= 0 {
		a.jumps.RetargetPrior(RouteMetrics, metricPinTarget(pin))
	}
}

func metricPickerOptions(p metricsPicker, keep Target) PickerOptions {
	// Rows are a snapshot of held catalogue/series data. Use the opaque choice
	// index only within this picker; text escaping cannot change the closure.
	rows := make([]PickerRow, len(p.Rows))
	for i, r := range p.Rows {
		meta := content.Plain(r.Figure)
		if r.Current {
			if meta != "" {
				meta += " · "
			}
			meta += "current"
		}
		rows[i] = PickerRow{ID: strconv.Itoa(i), Group: content.Plain(r.Group), Label: content.Plain(r.Title), Detail: content.Plain(r.Description), Meta: meta}
		if p.Title == "Metric" {
			rows[i].Color = "kind.literal"
		}
	}
	return PickerOptions{Title: p.Title, Meta: content.Plain(p.Meta), Noun: "choice", Keep: keep, resultStatus: func(string) string { return p.status },
		Rows: func(query string) []PickerRow {
			var matches []PickerRow
			for _, r := range rows {
				if r.Matches(query) {
					matches = append(matches, r)
				}
			}
			return matches
		},
		Choose: func(r PickerRow) {
			if i, err := strconv.Atoi(r.ID); err == nil && i >= 0 && i < len(p.Rows) {
				p.Rows[i].Choose()
			}
		},
	}
}

func (s *MetricsScreen) reveal(_ *App, t Target, reserved float32) {
	if el := s.rows[t.Pin]; el.Valid() {
		el.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}
}

func (s *MetricsScreen) openPeek(a *App, t Target, body func()) {
	m := s.page
	a.Float(Float{Title: "Peek", Ctx: keys.Peek, Keep: t, Body: body, Run: map[keys.CommandID]Handler{"peek.keys": func(a *App, r Run) {
		if len(r.Keys) != 1 {
			return
		}
		switch r.Keys[0] {
		case "j":
			m.MoveBoard(1, 1)
		case "k":
			m.MoveBoard(-1, 1)
		case "<CR>":
			a.openMetricPeekPin()
		case "q", "K", "<Esc>":
			a.CloseFloat()
		}
	}}})
}

func (s *MetricsScreen) boardBuiltin(a *App, r Run) bool {
	m := s.page
	pins := ui.Untrack(m.visiblePins)
	at := m.targetIndex(pins, r.Target.Pin)
	n := int(max(r.Count, 1))
	if slices.Equal(r.Keys, []keys.Key{"g", "g"}) {
		if n <= len(pins) {
			s.selectPin(a, pins[n-1].Key())
		}
		return true
	}
	if len(r.Keys) != 1 {
		return false
	}
	switch r.Keys[0] {
	case "G":
		if len(pins) > 0 {
			s.selectPin(a, pins[len(pins)-1].Key())
		}
	case "j":
		m.moveBoard(pins, at, 1, n, false)
	case "k":
		m.moveBoard(pins, at, -1, n, false)
	case "<C-d>", "<C-u>":
		dir := 1
		if r.Keys[0] == "<C-u>" {
			dir = -1
		}
		m.moveBoard(pins, at, dir, n*max(1, int(a.width.Get().Height/176)), false)
	case "/", "?":
		s.search(a, r.Target, pins, r.Keys[0] == "?")
	case "n", "N":
		if s.searchText != "" && at >= 0 {
			dir := s.searchDirection
			if r.Keys[0] == "N" {
				dir = -dir
			}
			for i := at + dir; i >= 0 && i < len(pins); i += dir {
				if strings.Contains(strings.ToLower(pins[i].Caption()), s.searchText) {
					n--
					if n == 0 {
						s.selectPin(a, pins[i].Key())
						break
					}
				}
			}
		}
	default:
		return false
	}
	return true
}

func (s *MetricsScreen) search(a *App, keep Target, pins []metrics.Chart, backwards bool) {
	dir := 1
	if backwards {
		dir = -1
		slices.Reverse(pins)
	}
	p := metricsPicker{Title: "Find pin"}
	for _, c := range pins {
		p.add("", c.Caption(), false, func() { s.selectPin(a, c.Key()) })
	}
	o := metricPickerOptions(p, keep)
	// Use the same native picker. Capture the committed query only for n/N;
	// it is not a filter and does not change the visible query set.
	a.openPicker(o, pickerControls{choose: func(p *picker, row PickerRow, _ bool) {
		if row.ID == "" || row.Why != "" {
			return
		}
		s.searchText = strings.ToLower(strings.TrimSpace(p.query.Peek()))
		s.searchDirection = dir
		a.CloseFloat()
		o.Choose(row)
		a.left(spot{Route: a.page.Peek().route, Target: keep})
	}})
}
