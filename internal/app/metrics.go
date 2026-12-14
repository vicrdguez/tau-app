package app

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
	"tau/internal/local"
	"tau/internal/metrics"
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
	Action      func(keys.CommandID, metrics.Key) // native clicks, with the painted pin if any
	Details     func() bool
	Binding     func(keys.CommandID) keys.Binding
	Reveal      func(metrics.Key, ui.Element) // register a painted pin for the shared float
	OpenChart   func(metrics.Chart, metrics.Key)
	Pinned      func(metrics.Key)
	KeepWatch   func() bool        // transfer the watch straight to another Metrics route
	RouteView   func() *metricView // assembled shell supplies a view owned by its route
	BoardFilter func() client.ProjectID
	WriteFilter func(client.ProjectID)
	ReadPin     func() metrics.Key
	WritePin    func(metrics.Key)
	Fact        func() chartFact
}

type metricsPage struct {
	metricsOptions
	file     local.MetricsFile
	saved    *ui.Signal[*metrics.Pins]
	readErr  error
	writeErr *ui.Signal[string]
	undo     *metrics.Undo
	filter   *ui.Signal[client.ProjectID]
	selected *ui.Signal[metrics.Key]
	current  *ui.Signal[*metricView]
	cache    *metrics.Cache // only while displayed
	announce func(string)
}

type metricStripCursor struct {
	value client.Scalar
	set   bool
}

type metricView struct {
	chart  metrics.Chart
	from   *ui.Signal[metrics.Key] // identity of the pin to update, if opened from a pin
	bucket *ui.Signal[int]
	strip  *ui.Signal[metricStripCursor]
	rows   map[client.Scalar]ui.Element
	shown  func() metrics.Drawing
}

func newMetricsPage(file local.MetricsFile, opt metricsOptions) *metricsPage {
	saved, err := readMetricPins(file)
	return &metricsPage{metricsOptions: opt, file: file, saved: ui.NewSignal(&saved), readErr: err,
		writeErr: ui.NewSignal(""), filter: ui.NewSignal(client.ProjectID("")), selected: ui.NewSignal(metrics.Key("")),
		current: ui.NewSignal[*metricView](nil)}
}

func (m *metricsPage) view() *metricView {
	if m.RouteView != nil {
		return m.RouteView()
	}
	return m.current.Get()
}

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

func (m *metricsPage) selectedID() metrics.Key {
	if m.ReadPin != nil {
		return m.ReadPin()
	}
	return m.selected.Get()
}

func (m *metricsPage) SelectPin(id metrics.Key) {
	if m.WritePin != nil {
		m.WritePin(id)
		return
	}
	m.selected.Set(id)
}
func (m *metricsPage) SelectedPin() metrics.Key {
	p := m.visiblePins()
	i := m.selectedIndex(p)
	if i < 0 {
		return ""
	}
	return p[i].Key()
}

func (m *metricsPage) selectedIndex(pins []metrics.Chart) int {
	if len(pins) == 0 {
		return -1
	}
	id := m.selectedID()
	i := slices.IndexFunc(pins, func(c metrics.Chart) bool { return c.Key() == id })
	return max(0, i)
}

func (m *metricsPage) visiblePins() []metrics.Chart {
	filter := m.Filter()
	return m.saved.Get().Visible(filter)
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
		return []client.Query{v.chart.Query(offset)}
	}
	var qs []client.Query
	for _, p := range m.visiblePins() {
		if q := p.Query(offset); !slices.Contains(qs, q) {
			qs = append(qs, q)
		}
	}
	return qs
}

func (m *metricsPage) open(c metrics.Chart, from metrics.Key) {
	if m.OpenChart != nil {
		m.OpenChart(c, from)
		return
	}
	m.setChart(c, from)
}

func (m *metricsPage) setChart(c metrics.Chart, from metrics.Key) {
	if v := m.current.Peek(); v != nil && v.chart.Key() == c.Key() && v.from.Peek() == from {
		return
	}
	m.current.Set(newMetricView(c, from))
}

func newMetricView(c metrics.Chart, from metrics.Key) *metricView {
	return &metricView{chart: c, from: ui.NewSignal(from), bucket: ui.NewSignal(metrics.Range(c.Range).Buckets - 1), strip: ui.NewSignal(metricStripCursor{})}
}

func (m *metricsPage) edit(c metrics.Chart) { m.open(c, m.view().from.Peek()) }

// Run takes a resolved command and a signed direction for motions. Pass the
// pin identity captured at the first key for row commands, never a row index.
// Global/inherited keys not specific to Metrics remain owned by the shell.
func (m *metricsPage) Run(id keys.CommandID, direction, count int, target metrics.Key) bool {
	v := m.view()
	if v != nil {
		switch id {
		case "chart.time", "chart.strip":
			m.moveChart(v, id == "chart.time", direction, count)
		case "chart.pin":
			m.pin(v)
		case "chart.limits":
			d := m.drawn(m.Model.Peek(), v.chart, m.offset())
			m.say(d.Limits())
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
			m.SelectPin(pins[at].Key())
			m.open(pins[at], pins[at].Key())
		}
	case "metrics.unpin":
		if at >= 0 {
			m.unpin(pins[at].Key(), at)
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
			m.SelectPin(c.Key())
			m.PeekFloat(content.Plain(string(c.Metric)), m.Peek)
		}
	default:
		return false
	}
	return true
}

func (m *metricsPage) targetIndex(pins []metrics.Chart, id metrics.Key) int {
	if id == "" && m.ReadPin == nil {
		return m.selectedIndex(pins)
	}
	return slices.IndexFunc(pins, func(c metrics.Chart) bool { return c.Key() == id })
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

func (m *metricsPage) moveBoard(pins []metrics.Chart, i, direction, count int, groups bool) {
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
	m.SelectPin(pins[i].Key())
}

func (m *metricsPage) say(message string) {
	if m.Echo != nil {
		m.Echo(message)
	}
}

const metricsReadError = "Pinned charts on this device couldn't be read."

func readMetricPins(file local.MetricsFile) (metrics.Pins, error) {
	b, err := file.Read()
	if err != nil {
		return metrics.Pins{}, err
	}
	return metrics.DecodePins(b)
}

func (m *metricsPage) persist(p metrics.Pins) bool {
	if m.readErr != nil {
		m.say(metricsReadError)
		return false
	}
	b, err := json.Marshal(p)
	if err == nil {
		err = m.file.Write(b)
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
	from := v.from.Peek()
	p, updated, changed := m.saved.Peek().Pin(v.chart, from)
	if !changed || !m.persist(p) {
		return
	}
	id := v.chart.Key()
	v.from.Set(id)
	if m.Pinned != nil {
		m.Pinned(id)
	} else if updated && m.selected.Peek() == from {
		m.SelectPin(id)
	}
	if updated {
		m.say("Pin updated")
	} else {
		m.say("Pinned to the board")
	}
}

func (m *metricsPage) unpin(id metrics.Key, boardIndex int) {
	p, undo := m.saved.Peek().Unpin(id)
	if undo == nil {
		return
	}
	wasSelected := ui.Untrack(m.SelectedPin) == id
	if m.persist(p) {
		m.undo = undo
		if wasSelected {
			pins := ui.Untrack(m.visiblePins)
			m.SelectPin("")
			if len(pins) > 0 {
				m.SelectPin(pins[min(boardIndex, len(pins)-1)].Key())
			}
		}
		m.say("Unpinned " + undo.Caption())
	}
}

func (m *metricsPage) restore() {
	p, id := m.saved.Peek().Restore(m.undo)
	if id == "" {
		m.undo = nil
		return
	}
	if m.persist(p) {
		m.undo = nil
		m.SelectPin(id)
	}
}

func (m *metricsPage) remember(c metrics.Chart) {
	if p, changed := m.saved.Peek().Remember(c); changed {
		m.persist(p)
	}
}
