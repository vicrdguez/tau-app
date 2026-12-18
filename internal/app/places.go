package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

// PlaceOptions belongs to one paired session. Peek mounts read-only content;
// the list owns its cursor, placement, delay and keys. The content callback
// receives a reactive reader; a zero Target means it has no row to watch.
type PlaceOptions struct {
	PlacesFile local.PlacesFile
	HomeFile   local.HomeFile
	Client     *client.Client
	Peek       func(*App, func() PlacePeek)
	StartLabel func(client.ConvRef) string
	Now        func() time.Time // optional session clock (Demo uses its recorded epoch)
}

type PlacePeek struct {
	Target            Target
	Conversation      client.ConvRef
	Decision          client.DecisionRef
	Title, Kind, Text string
	At                client.Stamp
	ByTask            client.TaskID
}

type PlaceFilter struct {
	Project client.ProjectID `json:"project,omitempty"`
	State   client.RunState  `json:"state,omitempty"`
}

type placePreference struct {
	Filter PlaceFilter `json:"filter"`
	Cursor Target      `json:"cursor"`
	Hidden bool        `json:"showHidden,omitempty"`
}

// DemoProfile and existing paired profiles may store a cursor as a typed
// object address. The in-memory form is the same Target used by the shell.
func (p *placePreference) UnmarshalJSON(data []byte) error {
	type fields placePreference
	d := struct {
		*fields
		Cursor json.RawMessage `json:"cursor"`
	}{fields: (*fields)(p)}
	if err := json.Unmarshal(data, &d); err != nil {
		return err
	}
	if len(d.Cursor) == 0 || d.Cursor[0] != '"' {
		if len(d.Cursor) == 0 {
			return nil
		}
		return json.Unmarshal(d.Cursor, &p.Cursor)
	}
	var saved string
	if err := json.Unmarshal(d.Cursor, &saved); err != nil {
		return err
	}
	kind, addr, _ := strings.Cut(saved, " ")
	project, id, _ := strings.Cut(addr, "/")
	switch kind {
	case "project":
		p.Cursor = Target{Project: client.ProjectID(project)}
	case "conversation", "event", "fault":
		n, err := strconv.ParseUint(id, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid %s cursor: %w", kind, err)
		}
		switch kind {
		case "conversation":
			p.Cursor = Target{Conv: client.ConvRef{Project: client.ProjectID(project), ID: client.ConversationID(n)}}
		case "event":
			p.Cursor = Target{Project: client.ProjectID(project), Entry: client.EntryID(n)}
		case "fault":
			p.Cursor = Target{Project: client.ProjectID(project), Task: client.TaskID(n)}
		}
	case "decision":
		p.Cursor = Target{Decision: client.DecisionRef{Project: client.ProjectID(project), ID: client.DecisionID(id)}}
	default:
		return fmt.Errorf("invalid place cursor kind %q", kind)
	}
	return nil
}

func (p *ListPlaces) now(a *App) time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return a.ctx.Now()
}

type ListPlaces struct {
	PlaceOptions
	places            map[RouteKind]*ui.Signal[placePreference]
	home              *ui.Signal[homeLocal]
	away              *ui.Signal[sinceVisit]
	seen              *ui.Signal[map[Target]bool]
	placeErr, homeErr error
}

var nativePlaces = [...]RouteKind{RouteHome, RouteConversations, RouteTimeline, RouteFaults, RouteProjects, RouteMetrics}

func placeName(kind RouteKind) string {
	switch kind {
	case RouteHome:
		return "Home"
	case RouteConversations:
		return "Conversations"
	case RouteTimeline:
		return "Timeline"
	case RouteFaults:
		return "Faults"
	case RouteProjects:
		return "Projects"
	case RouteMetrics:
		return "Metrics"
	}
	return ""
}

func NewListPlaces(o PlaceOptions) *ListPlaces {
	p := &ListPlaces{PlaceOptions: o, places: make(map[RouteKind]*ui.Signal[placePreference]), away: ui.NewSignal(sinceVisit{}), seen: ui.NewSignalFunc(map[Target]bool(nil), maps.Equal)}
	var disk map[string]json.RawMessage
	p.placeErr = p.readPlaces(&disk)
	for _, k := range nativePlaces {
		var pref placePreference
		if b := disk[strings.ToLower(placeName(k))]; b != nil {
			if err := json.Unmarshal(b, &pref); err != nil {
				p.placeErr = err
				pref = placePreference{}
			}
		}
		pref.Filter = validPlaceFilter(k, pref.Filter)
		p.places[k] = ui.NewSignal(pref)
	}
	var h homeLocal
	if p.HomeFile.Bound() {
		raw, err := p.HomeFile.Read()
		p.homeErr = decodePlaceDocument(&h, raw, err)
	}
	p.home = ui.NewSignalFunc(h, nil)
	return p
}

// Screens supplies only the five list slots. The paired root assigns the
// remaining named Pages slots (including the actual destination readers).
func (p *ListPlaces) Screens() Pages {
	return Pages{Home: p.screen(RouteHome), Conversations: p.screen(RouteConversations), Timeline: p.screen(RouteTimeline), Faults: p.screen(RouteFaults), Projects: p.screen(RouteProjects)}
}

func (p *ListPlaces) readPlaces(dst *map[string]json.RawMessage) error {
	if !p.PlacesFile.Bound() {
		return nil
	}
	raw, err := p.PlacesFile.Read()
	return decodePlaceDocument(dst, raw, err)
}

func decodePlaceDocument(dst any, raw []byte, err error) error {
	if err == nil && len(raw) != 0 {
		err = json.Unmarshal(raw, dst)
	}
	return err
}

func (p *ListPlaces) update(a *App, k RouteKind, next placePreference) {
	sig := p.places[k]
	if sig == nil || sig.Peek() == next {
		return
	}
	if !p.PlacesFile.Bound() {
		sig.Set(next)
		return
	}
	// Preserve the other places' slots (e.g. a prior Metrics filter).
	disk := make(map[string]json.RawMessage)
	err := p.placeErr
	if err == nil {
		err = p.readPlaces(&disk)
	}
	if disk == nil {
		disk = make(map[string]json.RawMessage)
	}
	name := strings.ToLower(placeName(k))
	disk[name], _ = json.Marshal(next) // only flat, JSON-safe values
	if err == nil {
		var raw []byte
		raw, err = json.Marshal(disk)
		if err == nil {
			err = p.PlacesFile.Write(raw)
		}
	}
	if err != nil {
		a.Say(fmt.Sprintf("Could not save %s on this device: %v", local.Places, err))
		return
	}
	sig.Set(next)
}

func showHiddenReason(kind RouteKind) string {
	switch kind {
	case RouteConversations, RouteFaults:
		return ""
	default:
		return "this place does not show hidden failures"
	}
}

func validPlaceFilter(k RouteKind, f PlaceFilter) PlaceFilter {
	switch k {
	case RouteTimeline, RouteFaults, RouteMetrics:
		return PlaceFilter{Project: f.Project}
	case RouteConversations:
		switch f.State {
		case client.Running, client.Failed, client.Idle:
		default:
			f.State = ""
		}
		return f
	default:
		return PlaceFilter{}
	}
}

func (p *ListPlaces) Filter(k RouteKind) PlaceFilter {
	if sig := p.places[k]; sig != nil {
		return sig.Get().Filter
	}
	return PlaceFilter{}
}

// SetPlaceFilter also serves the links from the Project reader. It does not
// navigate or change any other place's preference.
func (p *ListPlaces) SetPlaceFilter(a *App, k RouteKind, f PlaceFilter) {
	if sig := p.places[k]; sig != nil {
		pref := sig.Peek()
		f = validPlaceFilter(k, f)
		if pref.Filter != f {
			pref.Filter, pref.Cursor = f, Target{}
			p.update(a, k, pref)
		}
	}
}

func placeFilterText(f PlaceFilter) string {
	var ss []string
	if f.Project != "" {
		ss = append(ss, string(f.Project))
	}
	if f.State != "" {
		ss = append(ss, string(f.State))
	}
	return strings.Join(ss, " · ")
}

func (v *placeView) breadcrumb(a *App, r Route) {
	a.breadcrumb(r)
	if r.Kind == RouteHome {
		ui.Show(func() bool { return a.Target(StageRegion).Decision.ID != "" }, func() {
			a.crumb("›", "ui", "fg.muted")
			a.crumb("Needs you", "ui", "fg.default")
			a.crumb("›", "ui", "fg.muted")
			ui.Text(func() string {
				t := a.Target(StageRegion)
				s := v.items.Get()
				i, n := 0, 0
				for _, r := range s {
					if r.key.group == needsSection && r.stop() {
						n++
						if r.key.target == t {
							i = n
						}
					}
				}
				return fmt.Sprintf("%d of %d", i, n)
			}).Style(Type("mono.small").Style(), style.TextColor(a.paint("fg.alt")), style.SingleLine(true))
		})
	}
	ui.DynamicOn(func() PlaceFilter { return v.owner.Filter(r.Kind) }, func(f PlaceFilter) {
		if f == (PlaceFilter{}) {
			if r.Kind == RouteConversations || r.Kind == RouteTimeline || r.Kind == RouteFaults {
				a.crumb("›", "ui", "fg.muted")
				a.crumb("all projects", "ui.small", "fg.alt")
			}
			return
		}
		a.crumb("›", "ui", "fg.muted")
		a.crumb(placePlain(placeFilterText(f)), "ui.small", "fg.alt")
		placeButton(a, "show all", func() { v.owner.SetPlaceFilter(a, r.Kind, PlaceFilter{}) })
	})
}

func (p *ListPlaces) filterPicker(a *App, kind RouteKind, keep Target) {
	projects := a.Model.SelectFunc(func(m *client.Model) []client.ProjectID {
		ids := make([]client.ProjectID, 0, len(m.Projects))
		for _, p := range m.Projects {
			ids = append(ids, p.ID)
		}
		slices.Sort(ids)
		return ids
	}, slices.Equal).Peek()
	m := a.Model.Peek()
	status := directoryStatus(&m)
	current := p.places[kind].Peek().Filter
	label := "Filter projects"
	var rows []PickerRow
	choices := make(map[string]PlaceFilter)
	add := func(id, text string, f PlaceFilter) {
		rows = append(rows, PickerRow{ID: id, Label: text})
		choices[id] = f
	}
	add("p:", "all projects", PlaceFilter{State: current.State})
	for _, id := range projects {
		add("p:"+string(id), placePlain(string(id)), PlaceFilter{Project: id, State: current.State})
	}
	if kind == RouteConversations {
		label = "Filter projects and states"
		add("s:", "all states", PlaceFilter{Project: current.Project})
		for _, state := range []client.RunState{client.Failed, client.Running, client.Idle} {
			add("s:"+string(state), string(state), PlaceFilter{Project: current.Project, State: state})
		}
	}
	a.Pick(PickerOptions{
		Title: "Filter · " + placeName(kind), Label: label, Noun: "filter", Keep: keep, resultStatus: func(string) string { return status },
		Rows: func(q string) []PickerRow {
			return slices.DeleteFunc(slices.Clone(rows), func(r PickerRow) bool { return !r.Matches(q) })
		},
		Choose: func(row PickerRow) { p.SetPlaceFilter(a, kind, choices[row.ID]) },
	})
}
