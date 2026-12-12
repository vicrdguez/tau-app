package app

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

// The serialized cut is the comparable address of a chart. It contains no
// samples, absolute times or colours, so a jump asks the same question anew.
type metricChartKey string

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
	rows            map[string]ui.Element // currently painted pins for float placement, not cursor state
	searchText      string
	searchDirection int
}

// InstallMetrics assigns the two named Pages before Mount. The paired root
// still owns client focus/reconnect and session shutdown.
func InstallMetrics(o *ShellOptions, server local.Server, c *client.Client, opt MetricsOptions) *MetricsScreen {
	if opt.Places == nil || o.Model == nil {
		panic("app.InstallMetrics requires the paired Model and shared Places")
	}
	tel := o.Model.Select(func(m *client.Model) bool { return m.TelemetryRefusal.Code == "unknown_call" })
	m := newMetricsPage(server, metricsOptions{Model: o.Model, Offset: opt.Offset, LastProject: opt.LastProject,
		NoTelemetry: tel.Get, Details: opt.DetailsVisible, BoardFilter: func() client.ProjectID { return opt.Places.Filter(RouteMetrics).Project }})
	if c != nil {
		m.Watch = c.WatchMetrics
	}
	s := &MetricsScreen{page: m, opt: opt, rows: make(map[string]ui.Element)}
	boardRun := s.handlers("list.open", "list.filter_project", "group.next", "metrics.unpin", "metrics.restore", "chart.new", "peek")
	boardRun["toggle.hidden"] = func(a *App, _ Run) { opt.Places.togglePlaceHidden(a, RouteMetrics) }
	o.Pages.Metrics = Screen{Ctx: keys.Metrics, View: s.mount, Breadcrumb: s.breadcrumb, Builtin: s.boardBuiltin, Reveal: s.reveal, Run: boardRun, Why: s.why}
	o.Pages.Chart = Screen{Ctx: keys.Chart, View: s.mount, Breadcrumb: s.breadcrumb, Header: s.header, Builtin: s.chartBuiltin,
		Run: s.handlers("chart.time", "chart.strip", "chart.new", "chart.project", "chart.metric", "chart.range", "chart.split", "chart.keep", "chart.plot", "chart.pin", "chart.limits", "jump.back"), Why: s.why}
	return s
}

// SetProjectFilter serves the Project work row's FilterPlace callback.
// The Project screen does the navigation and records the jump.
func (s *MetricsScreen) SetProjectFilter(a *App, id client.ProjectID) {
	s.opt.Places.SetPlaceFilter(a, RouteMetrics, PlaceFilter{Project: id})
}

func metricsRoute(k RouteKind) bool { return k == RouteMetrics || k == RouteChart }

func metricPinTarget(id string) Target { return Target{Place: RouteMetrics, Pin: metricChartKey(id)} }

func (s *MetricsScreen) pref() *ui.Signal[placePreference] { return s.opt.Places.places[RouteMetrics] }

func (s *MetricsScreen) selectPin(a *App, id string) {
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
	m.Action = func(id keys.CommandID, pin string) {
		if a.active() != owner || a.pending.Peek() != "" {
			return
		}
		t := owner.drawn
		if pin != "" {
			if m.targetIndex(ui.Untrack(m.visiblePins), pin) < 0 {
				return
			}
			s.selectPin(a, pin) // a row click targets itself, not the previous cursor
			t = metricPinTarget(pin)
		}
		a.dispatch(owner, Run{Run: keys.Run{Command: id}, Route: route, Target: t, Click: true})
	}
	m.Reveal = func(id string, el ui.Element) {
		s.rows[id] = el
		ui.OnCleanup(func() {
			if s.rows[id] == el {
				delete(s.rows, id)
			}
		})
	}
	m.ReadPin = func() string { return string(owner.target.Get().Pin) }
	m.WritePin = func(id string) { s.selectPin(a, id) }
	m.WriteFilter = func(id client.ProjectID) { s.opt.Places.SetPlaceFilter(a, RouteMetrics, PlaceFilter{Project: id}) }
	m.OpenChart = func(c metricChart, from string) {
		prev := a.here()
		r := Route{Kind: RouteChart, Project: c.Project, Metric: c.Metric, Chart: metricChartKey(c.key())}
		if prev.route == r && prev.target.Pin == metricChartKey(from) {
			return
		}
		a.land(spot{route: r, target: Target{Pin: metricChartKey(from), Fact: prev.target.Fact}}, true)
		// Board pin activation is a jump-marked command. A picker chooses later,
		// after the command returned, so record its board departure here instead.
		if prev.route.Kind == RouteMetrics && from == "" {
			a.left(prev)
		}
	}
	m.Pinned = func(id string) { s.pinned(a, id) }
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
		var c metricChart
		if json.Unmarshal([]byte(route.Chart), &c) != nil || c.Project != route.Project || c.Metric != route.Metric || c.Project == "" || c.Metric == "" {
			a.text("This chart could not be restored.", "ui", "fg.alt")
			// The previous Metrics route may have handed off a nonempty watch set.
			if m.Watch != nil {
				ui.Watch(func() bool { return true }, func(_, _ bool) { m.Watch(nil) })
			}
			return
		}
		view = newMetricView(c, string(owner.target.Peek().Pin))
		view.reader = newChartReader(a, view)
		ui.Watch(owner.target.Get, func(t, _ Target) { view.from.Set(string(t.Pin)) })
		ui.OnCleanup(func() {
			if next := a.page.Peek(); next != owner && next.route.Kind != RouteChart {
				m.remember(view.chart)
			}
		})
	} else {
		m.ReadPin = func() string {
			if t := owner.target.Get(); t != route.target() {
				return string(t.Pin)
			}
			return string(s.pref().Get().Cursor.Pin)
		}
		type selection struct {
			visible, target, saved string
		}
		ui.Watch(func() selection {
			return selection{m.SelectedPin(), string(owner.target.Get().Pin), string(s.pref().Get().Cursor.Pin)}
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
			return metricsNoTelemetry
		}
	case "toggle.hidden":
		return showHiddenReason(r.Route.Kind)
	case "row.hide":
		if r.Route.Kind == RouteMetrics {
			return "pins are not hideable failures"
		}
	case "peek", "list.open", "metrics.unpin":
		if m.targetIndex(m.visiblePins(), string(r.Target.Pin)) < 0 {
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
			s.page.Run(id, direction, int(r.Count), string(r.Target.Pin))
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
			a.crumb(metricPlain(string(project)), "ui.small", "kind.project")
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
	a.crumb(metricPlain(string(r.Project)), "ui", "kind.project")
	a.crumb("›", "ui", "fg.muted")
	a.crumb(metricPlain(string(r.Metric)), "mono.small", "kind.literal")
}

func (s *MetricsScreen) header(a *App, r Route) {
	ui.Dynamic(func() {
		p := s.page.saved.Get()
		if p.index(string(r.Chart)) >= 0 {
			return
		}
		label := "pin"
		if p.index(string(a.Target(StageRegion).Pin)) >= 0 {
			label = "update pin"
		}
		a.Chip("chart.pin", ChipOptions{Label: label})
	})
}

func metricPriorSpot(j *jumpHistory) int { return min(j.next, len(j.spots)) - 1 }

func (s *MetricsScreen) pinned(a *App, id string) {
	t := a.page.Peek().target.Peek()
	t.Pin = metricChartKey(id)
	a.SetTarget(StageRegion, t)
	if s.page.targetIndex(ui.Untrack(s.page.visiblePins), id) < 0 {
		return
	}
	s.selectPin(a, id)
	s.returnPin(a, t.Pin)
}

// Chart's uncounted Back returns to its board, even after reader jumps
// within the chart. Keep the live chart in the shared Forward history.
func (s *MetricsScreen) backToBoard(a *App, pin metricChartKey) {
	j := &a.jumps
	if j.next == len(j.spots) {
		j.append(a.here())
		j.next--
	}
	for i := j.next - 1; i >= 0; i-- {
		to := j.spots[i]
		if to.route.Kind != RouteMetrics {
			continue
		}
		if s.page.targetIndex(ui.Untrack(s.page.visiblePins), string(pin)) >= 0 {
			to.target = metricPinTarget(string(pin))
			j.spots[i] = to
		}
		if a.land(to, true) {
			j.next = i
		}
		return
	}
	a.Navigate(Route{Kind: RouteMetrics})
}

func (s *MetricsScreen) returnPin(a *App, pin metricChartKey) {
	i := metricPriorSpot(&a.jumps)
	if i >= 0 && a.jumps.spots[i].route.Kind == RouteMetrics && s.page.targetIndex(ui.Untrack(s.page.visiblePins), string(pin)) >= 0 {
		a.jumps.spots[i].target = metricPinTarget(string(pin))
	}
}

func metricPickerOptions(p metricsPicker, keep Target) PickerOptions {
	// Rows are a snapshot of held catalogue/series data. Use the opaque choice
	// index only within this picker; text escaping cannot change the closure.
	rows := make([]PickerRow, len(p.Rows))
	for i, r := range p.Rows {
		meta := metricPlain(r.Figure)
		if r.Current {
			if meta != "" {
				meta += " · "
			}
			meta += "current"
		}
		rows[i] = PickerRow{ID: strconv.Itoa(i), Group: metricPlain(r.Group), Label: metricPlain(r.Title), Detail: metricPlain(r.Description), Meta: meta}
		if p.Title == "Metric" {
			rows[i].Color = "kind.literal"
		}
	}
	return PickerOptions{Title: p.Title, Meta: metricPlain(p.Meta), Noun: "choice", Keep: keep,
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
	if el := s.rows[string(t.Pin)]; el.Valid() {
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
			a.CloseFloat()
			owner := a.page.Peek()
			a.dispatch(owner, Run{Run: keys.Run{Command: "list.open"}, Route: owner.route, Target: owner.target.Peek()})
		case "q", "K", "<Esc>":
			a.CloseFloat()
		}
	}}})
}

func (s *MetricsScreen) chartBuiltin(a *App, r Run) bool {
	// A hint selects a fact. Only a separate Enter activates that stop, using
	// exactly the same dispatcher as a physical click or the fact's command.
	if len(r.Keys) == 1 && r.Keys[0] == "<CR>" && a.active().scope.Peek().mode == keys.Normal && r.Target.Fact.command() != "" {
		r.Command = r.Target.Fact.command()
		a.dispatch(a.page.Peek(), r)
		return true
	}
	if v := s.page.view(); v != nil && v.reader != nil {
		return v.reader.run(r)
	}
	return false
}

func (s *MetricsScreen) boardBuiltin(a *App, r Run) bool {
	m := s.page
	pins := ui.Untrack(m.visiblePins)
	at := m.targetIndex(pins, string(r.Target.Pin))
	n := int(max(r.Count, 1))
	if slices.Equal(r.Keys, []keys.Key{"g", "g"}) {
		if n <= len(pins) {
			s.selectPin(a, pins[n-1].key())
		}
		return true
	}
	if len(r.Keys) != 1 {
		return false
	}
	switch r.Keys[0] {
	case "G":
		if len(pins) > 0 {
			s.selectPin(a, pins[len(pins)-1].key())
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
				if strings.Contains(strings.ToLower(pins[i].caption()), s.searchText) {
					n--
					if n == 0 {
						s.selectPin(a, pins[i].key())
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

func (s *MetricsScreen) search(a *App, keep Target, pins []metricChart, backwards bool) {
	dir := 1
	if backwards {
		dir = -1
		slices.Reverse(pins)
	}
	p := metricsPicker{Title: "Find pin"}
	for _, c := range pins {
		p.add("", c.caption(), false, func() { s.selectPin(a, c.key()) })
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
		a.left(spot{route: a.page.Peek().route, target: keep})
	}})
}
