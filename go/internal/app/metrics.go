package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

// metricsOptions is the shell seam. The shell owns key resolution, float and
// details placement, focus, and Places persistence. Watch replaces the whole
// Metrics watch set, including on unmount; it does not start a poll in the view.
// Reactive getters (when supplied) are read inside the mounted view.
type metricsOptions struct {
	Model       *ui.Store[client.Model]
	Variant     func() Variant
	StageKeys   func() bool
	Offset      func() int     // minutes east of UTC; defaults to the desktop offset
	Width       func() float32 // available stage width, for the wide peek
	NoTelemetry func() bool
	LastProject func() client.ProjectID
	Watch       func([]client.Query)
	Picker      func(metricsPicker)
	PeekFloat   func(title string, body func())
	Echo        func(string)
	Hint        func(ui.Element, Target)
	Action      func(keys.CommandID, string) // native clicks, with the painted pin if any
	Details     func() bool
	Binding     func(keys.CommandID) keys.Binding
	Reveal      func(string, ui.Element) // register a painted pin for the shared float
	OpenChart   func(metricChart, string)
	Pinned      func(string)
	KeepWatch   func() bool        // transfer the watch straight to another Metrics route
	RouteView   func() *metricView // assembled shell supplies a view owned by its route
	BoardFilter func() client.ProjectID
	WriteFilter func(client.ProjectID)
	ReadPin     func() string
	WritePin    func(string)
	Fact        func() chartFact
}

type metricsPage struct {
	metricsOptions
	server   local.Server
	saved    *ui.Signal[*metricPins]
	readErr  error
	writeErr *ui.Signal[string]
	undo     *metricUndo
	filter   *ui.Signal[client.ProjectID]
	selected *ui.Signal[string]
	current  *ui.Signal[*metricView]
	cubes    map[client.Query]metricCachedCube // only while displayed
	announce func(string)
}

type metricStripCursor struct {
	value client.Scalar
	set   bool
}

type metricView struct {
	chart  metricChart
	from   *ui.Signal[string] // identity of the pin to update, if opened from a pin
	bucket *ui.Signal[int]
	strip  *ui.Signal[metricStripCursor]
	rows   map[client.Scalar]ui.Element
	shown  func() metricDrawing
	reader *chartReader
}

type metricUndo struct {
	index int
	chart metricChart
}

func newMetricsPage(server local.Server, opt metricsOptions) *metricsPage {
	saved, err := readMetricPins(server)
	return &metricsPage{metricsOptions: opt, server: server, saved: ui.NewSignal(&saved), readErr: err,
		writeErr: ui.NewSignal(""), filter: ui.NewSignal(client.ProjectID("")), selected: ui.NewSignal(""),
		current: ui.NewSignal[*metricView](nil)}
}

func (m *metricsPage) view() *metricView {
	if m.RouteView != nil {
		return m.RouteView()
	}
	return m.current.Get()
}

func (m *metricsPage) InChart() bool { return m.view() != nil }

func (m *metricsPage) Filter() client.ProjectID {
	if m.BoardFilter != nil {
		return m.BoardFilter()
	}
	return m.filter.Get()
}

func (m *metricsPage) SetFilter(project client.ProjectID) {
	if m.WriteFilter != nil {
		m.WriteFilter(project)
		return
	}
	m.filter.Set(project)
}

func (m *metricsPage) selectedID() string {
	if m.ReadPin != nil {
		return m.ReadPin()
	}
	return m.selected.Get()
}

func (m *metricsPage) SelectPin(id string) {
	if m.WritePin != nil {
		m.WritePin(id)
		return
	}
	m.selected.Set(id)
}
func (m *metricsPage) SelectedPin() string {
	p := m.visiblePins()
	i := m.selectedIndex(p)
	if i < 0 {
		return ""
	}
	return p[i].key()
}

func (m *metricsPage) selectedIndex(pins []metricChart) int {
	if len(pins) == 0 {
		return -1
	}
	id := m.selectedID()
	i := slices.IndexFunc(pins, func(c metricChart) bool { return c.key() == id })
	return max(0, i)
}

// visiblePins groups by first appearance without changing persisted pin order.
func (m *metricsPage) visiblePins() []metricChart {
	filter := m.Filter()
	pins := m.saved.Get().Pins
	var projects []client.ProjectID
	groups := map[client.ProjectID][]metricChart{}
	for _, c := range pins {
		if filter != "" && c.Project != filter {
			continue
		}
		if groups[c.Project] == nil {
			projects = append(projects, c.Project)
		}
		groups[c.Project] = append(groups[c.Project], c)
	}
	var shown []metricChart
	for _, p := range projects {
		shown = append(shown, groups[p]...)
	}
	return shown
}

func (m *metricsPage) offset() int {
	if m.Offset != nil {
		return m.Offset()
	}
	_, seconds := time.Now().Zone()
	return seconds / 60
}

func (m *metricsPage) latestQueries() []client.Query {
	if m.noTelemetry() {
		return nil
	}
	offset := m.offset()
	if v := m.view(); v != nil {
		return []client.Query{v.chart.query(offset)}
	}
	var qs []client.Query
	for _, p := range m.visiblePins() {
		if q := p.query(offset); !slices.Contains(qs, q) {
			qs = append(qs, q)
		}
	}
	return qs
}

func (m *metricsPage) open(c metricChart, from string) {
	if m.OpenChart != nil {
		m.OpenChart(c, from)
		return
	}
	m.setChart(c, from)
}

func (m *metricsPage) setChart(c metricChart, from string) {
	if v := m.current.Peek(); v != nil && v.chart.key() == c.key() && v.from.Peek() == from {
		return
	}
	m.current.Set(newMetricView(c, from))
}

func newMetricView(c metricChart, from string) *metricView {
	return &metricView{chart: c, from: ui.NewSignal(from), bucket: ui.NewSignal(metricRanges[c.Range].n - 1), strip: ui.NewSignal(metricStripCursor{})}
}

func (m *metricsPage) edit(c metricChart) { m.open(c, m.view().from.Peek()) }

// Back remembers a chart only when leaving the chart, not on each cut. The
// shell also calls this before it leaves Metrics for another place.
func (m *metricsPage) Back() bool {
	v := m.current.Peek()
	if v == nil {
		return false
	}
	m.remember(v.chart)
	m.current.Set(nil)
	return true
}

// Run takes a resolved command and a signed direction for motions. Pass the
// pin identity captured at the first key for row commands, never a row index.
// Global/inherited keys not specific to Metrics remain owned by the shell.
func (m *metricsPage) Run(id keys.CommandID, direction, count int, target string) bool {
	v := m.view()
	if v != nil {
		switch id {
		case "chart.time", "chart.strip":
			m.moveChart(v, id == "chart.time", direction, count)
		case "chart.pin":
			m.pin(v)
		case "chart.limits":
			d := m.drawn(m.Model.Peek(), v.chart, m.offset())
			m.say(d.limits())
		case "chart.new", "chart.metric", "chart.project", "chart.range", "chart.split", "chart.keep", "chart.plot":
			m.showPicker(m.chartPicker(id, v.chart))
		default:
			return false
		}
		return true
	}
	pins := ui.Untrack(m.visiblePins)
	at := m.targetIndex(pins, target)
	switch id {
	case "list.open":
		if at >= 0 {
			m.SelectPin(pins[at].key())
			m.open(pins[at], pins[at].key())
		}
	case "metrics.unpin":
		if at >= 0 {
			m.unpin(pins[at].key(), at)
		}
	case "metrics.restore":
		m.restore()
	case "group.next":
		m.moveBoard(pins, at, direction, count, true)
	case "list.filter_project":
		m.showPicker(m.projectsPicker(nil, false))
	case "chart.new":
		project := ui.Untrack(m.Filter)
		if at >= 0 {
			project = pins[at].Project
		} else if project == "" && m.LastProject != nil {
			project = m.LastProject()
		}
		if project == "" {
			m.showPicker(m.projectsPicker(nil, true))
		} else {
			m.showPicker(m.metricPicker(project, true))
		}
	case "peek":
		if at >= 0 && m.PeekFloat != nil && (m.Width == nil || m.Width() < 1000) {
			c := pins[at]
			m.SelectPin(c.key())
			m.PeekFloat(metricPlain(string(c.Metric)), m.Peek)
		}
	default:
		return false
	}
	return true
}

func (m *metricsPage) targetIndex(pins []metricChart, id string) int {
	if id == "" && m.ReadPin == nil {
		return m.selectedIndex(pins)
	}
	return slices.IndexFunc(pins, func(c metricChart) bool { return c.key() == id })
}

func metricMove(at, n, direction, count int) int {
	count = min(n, max(count, 1))
	if direction < 0 {
		return max(0, at-count)
	}
	if direction > 0 {
		return min(n-1, at+count)
	}
	return at
}

func (m *metricsPage) MoveBoard(direction, count int) {
	pins := ui.Untrack(m.visiblePins)
	m.moveBoard(pins, ui.Untrack(func() int { return m.selectedIndex(pins) }), direction, count, false)
}

func (m *metricsPage) moveBoard(pins []metricChart, i, direction, count int, groups bool) {
	if i < 0 {
		return
	}
	if groups {
		var heads []int
		var at int
		for j, c := range pins {
			if j == 0 || c.Project != pins[j-1].Project {
				heads = append(heads, j)
				if j <= i {
					at = len(heads) - 1
				}
			}
		}
		i = heads[metricMove(at, len(heads), direction, count)]
	} else {
		i = metricMove(i, len(pins), direction, count)
	}
	m.SelectPin(pins[i].key())
}

func (m *metricsPage) say(message string) {
	if m.Echo != nil {
		m.Echo(message)
	}
}

const metricsReadError = "Pinned charts on this device couldn't be read."

type metricPins struct {
	Pins     []metricChart `json:"pins"`
	Unpinned *metricChart  `json:"unpinned"`
}

// This is the private metrics.json document shape, not a server response.
// Marshal scalars as their original JSON types instead of the client structs.
type metricDiskChart struct {
	Project client.ProjectID  `json:"project"`
	Metric  client.MetricName `json:"metric"`
	Range   string            `json:"range,omitempty"`
	By      string            `json:"by,omitempty"`
	Filters map[string]any    `json:"filters,omitempty"`
	Plot    *metricPlot       `json:"plot,omitempty"`
}

func (c metricChart) MarshalJSON() ([]byte, error) {
	var d metricDiskChart
	d.Project, d.Metric, d.Range, d.By = c.Project, c.Metric, metricRanges[c.Range].id, c.By
	if c.Plot != (metricPlot{}) {
		d.Plot = &c.Plot
	}
	if len(c.Filters) != 0 {
		d.Filters = make(map[string]any, len(c.Filters))
	}
	for key, v := range c.Filters {
		v = metricAttr(v)
		switch v.Kind {
		case client.StringScalar:
			d.Filters[key] = v.Text
		case client.BoolScalar:
			d.Filters[key] = v.Bool
		case client.NumberScalar:
			d.Filters[key] = json.Number(v.Number)
		default:
			return nil, fmt.Errorf("invalid Metrics filter %q", key)
		}
	}
	return json.Marshal(d)
}

func (c *metricChart) UnmarshalJSON(b []byte) error {
	var d metricDiskChart
	r := json.NewDecoder(bytes.NewReader(b))
	r.UseNumber()
	if err := r.Decode(&d); err != nil {
		return err
	}
	*c = metricChart{Project: d.Project, Metric: d.Metric, Range: client.Days7, By: d.By}
	for i, s := range metricRanges {
		if d.Range != "" && d.Range == s.id {
			c.Range = client.MetricRange(i)
			break
		}
	}
	if d.Plot != nil {
		c.Plot = *d.Plot
	}
	if len(d.Filters) > 0 {
		c.Filters = make(map[string]client.Scalar, len(d.Filters))
	}
	for key, value := range d.Filters {
		var v client.Scalar
		switch value := value.(type) {
		case string:
			v = client.Scalar{Kind: client.StringScalar, Text: value}
		case bool:
			v = client.Scalar{Kind: client.BoolScalar, Bool: value}
		case json.Number:
			v = client.Scalar{Kind: client.NumberScalar, Number: string(value)}
		default:
			return fmt.Errorf("unsupported Metrics filter %q", key)
		}
		c.Filters[key] = metricAttr(v)
	}
	return nil
}

// A chart is its own identity; canonical local bytes keep the key comparable
// and detached from mutable map storage. There is no separate pin ID on disk.
func (c metricChart) key() string {
	b, _ := c.MarshalJSON() // constructed or read charts have only valid scalars
	return string(b)
}

func readMetricPins(s local.Server) (p metricPins, err error) {
	b, err := s.Read(local.Metrics)
	if err != nil || b == nil {
		return metricPins{Pins: []metricChart{}}, err
	}
	if err = json.Unmarshal(b, &p); err != nil {
		return metricPins{Pins: []metricChart{}}, err
	}
	seen := make(map[string]bool, len(p.Pins))
	p.Pins = slices.DeleteFunc(p.Pins, func(c metricChart) bool {
		id := c.key()
		duplicate := seen[id]
		seen[id] = true
		return duplicate
	})
	return p, nil
}

func (m *metricsPage) persist(p metricPins) bool {
	if m.readErr != nil {
		m.say(metricsReadError)
		return false
	}
	b, err := json.Marshal(p)
	if err == nil {
		err = m.server.Write(local.Metrics, b)
	}
	if err != nil {
		s := "Pinned charts on this device couldn't be saved."
		m.writeErr.Set(s)
		m.say(s)
		return false
	}
	m.writeErr.Set("")
	m.saved.Set(&p)
	return true
}

func (m *metricsPage) pin(v *metricView) {
	p := *m.saved.Peek()
	id := v.chart.key()
	if p.index(id) >= 0 {
		return
	}
	from := v.from.Peek()
	index := p.index(from)
	p.Pins = slices.Clone(p.Pins)
	if index >= 0 {
		p.Pins[index] = v.chart
	} else {
		p.Pins = append(p.Pins, v.chart)
	}
	if p.Unpinned != nil && p.Unpinned.key() == id {
		p.Unpinned = nil
	}
	if m.persist(p) {
		v.from.Set(id)
		if m.Pinned != nil {
			m.Pinned(id)
		} else if index >= 0 && m.selected.Peek() == from {
			m.SelectPin(id)
		}
		if index >= 0 {
			m.say("Pin updated")
		} else {
			m.say("Pinned to the board")
		}
	}
}

func (p metricPins) index(id string) int {
	return slices.IndexFunc(p.Pins, func(c metricChart) bool { return c.key() == id })
}

func (m *metricsPage) unpin(id string, boardIndex int) {
	p := *m.saved.Peek()
	i := p.index(id)
	if i < 0 {
		return
	}
	c := p.Pins[i]
	wasSelected := ui.Untrack(m.SelectedPin) == id
	p.Pins = slices.Delete(slices.Clone(p.Pins), i, i+1)
	if m.persist(p) {
		m.undo = &metricUndo{i, c}
		if wasSelected {
			pins := ui.Untrack(m.visiblePins)
			m.SelectPin("")
			if len(pins) > 0 {
				m.SelectPin(pins[min(boardIndex, len(pins)-1)].key())
			}
		}
		m.say("Unpinned " + c.caption())
	}
}

func (m *metricsPage) restore() {
	u := m.undo
	if u == nil {
		return
	}
	p := *m.saved.Peek()
	if p.index(u.chart.key()) >= 0 {
		m.undo = nil
		return
	}
	p.Pins = slices.Insert(slices.Clone(p.Pins), min(u.index, len(p.Pins)), u.chart)
	if p.Unpinned != nil && p.Unpinned.key() == u.chart.key() {
		p.Unpinned = nil
	}
	if m.persist(p) {
		m.undo = nil
		m.SelectPin(u.chart.key())
	}
}

func (m *metricsPage) remember(c metricChart) {
	p := *m.saved.Peek()
	id := c.key()
	if p.index(id) < 0 && (p.Unpinned == nil || p.Unpinned.key() != id) {
		p.Unpinned = &c
		m.persist(p)
	}
}

func (c metricChart) cutLabel() string {
	var parts []string
	if c.By != "" {
		parts = append(parts, "by "+metricPlain(c.By))
	}
	if keep := metricKept(c, " "); keep != "" {
		parts = append(parts, keep)
	}
	return strings.Join(parts, " · ")
}

func (c metricChart) caption() string {
	if cut := c.cutLabel(); cut != "" {
		return metricPlain(string(c.Metric)) + " · " + cut
	}
	return metricPlain(string(c.Metric))
}

func (c metricChart) withFilter(name string, value client.Scalar) metricChart {
	c.Filters = maps.Clone(c.Filters)
	if value.Kind == client.MissingScalar {
		delete(c.Filters, name)
	} else {
		if c.Filters == nil {
			c.Filters = make(map[string]client.Scalar)
		}
		c.Filters[name] = metricAttr(value)
	}
	return c
}
