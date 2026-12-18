package app

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/conversations"
	"tau/internal/keys"
)

type placeView struct {
	owner *ListPlaces
	kind  RouteKind
	items *ui.Memo[[]placeRow]
	list  *ui.ListElement[placeRow, rowKey]
	drawn []placeRow

	search rowSearch
}

func (p *ListPlaces) screen(k RouteKind) Screen {
	v := &placeView{owner: p, kind: k}
	run := map[keys.CommandID]Handler{
		"list.open":           func(a *App, r Run) { v.open(a, r.Target, false, r.Click) },
		"goto.linked":         func(a *App, r Run) { v.open(a, r.Target, true, r.Click) },
		"group.next":          v.groupMotion,
		"row.hide":            v.hide,
		"peek":                func(a *App, r Run) { v.openPeek(a, r.Target) },
		"toggle.hidden":       func(a *App, _ Run) { v.toggleHidden(a) },
		"list.filter_project": func(a *App, r Run) { p.filterPicker(a, v.kind, r.Target) },
	}
	v.homeCommands(run)
	return Screen{Ctx: keys.List, View: v.mount, Breadcrumb: v.breadcrumb, Run: run, Why: v.why, Builtin: v.builtin, Reveal: v.reveal}
}

func (v *placeView) mount(a *App, _ Route) {
	p, k := v.owner, v.kind
	pref := p.places[k]
	switch k {
	case RouteHome, RouteConversations:
		mountEventDemand(a.ctx, p.Client, func() eventDemand { return eventDemand{active: true} })
	case RouteTimeline:
		mountEventDemand(a.ctx, p.Client, func() eventDemand {
			if p.away.Get().Base.Present {
				return eventDemand{active: true} // the since-visit line is global
			}
			return eventDemand{project: pref.Get().Filter.Project, active: true}
		})
	}
	// No list has Select or OnActivate. The shell owns focus and every key;
	// the list only virtualizes paint and scrolls to the shell's typed stop.
	snap := a.Model.SelectFunc(func(m *client.Model) placeSnapshot {
		return placeProjection(m, k, pref.Get(), p.home.Get(), p.PlaceOptions)
	}, snapshotEqual)
	var prev []placeRow
	var lastFilter PlaceFilter
	var lastHidden, initiallyReady bool
	v.items = ui.NewMemoFunc(func() []placeRow {
		snapshot := snap.Get()
		fresh := snapshot.rows
		state := pref.Get()
		sameFilter := lastFilter == state.Filter && lastHidden == state.Hidden
		if a.CursorActive(StageRegion) && sameFilter && (k == RouteHome || initiallyReady) {
			group := noSection // all sections in a single-place list
			if k == RouteHome {
				if i := rowAt(prev, a.Target(StageRegion)); i >= 0 {
					group = prev[i].key.group
				}
			}
			// Home's other groups can receive their first frames and sort
			// without disturbing the cursor's own group or its object ID.
			if k != RouteHome || group != noSection {
				fresh = freezePlaceRows(prev, fresh, group)
			}
		}
		initiallyReady = sameFilter && initiallyReady || !snapshot.pending
		prev, lastFilter, lastHidden = fresh, state.Filter, state.Hidden
		return fresh
	}, slices.Equal)
	now := ui.NewSignal(p.now(a))
	var cancel func()
	var tick func()
	tick = func() { now.Set(p.now(a)); cancel = a.ctx.After(time.Minute, tick) }
	cancel = a.ctx.After(time.Minute, tick)
	ui.OnCleanup(func() { cancel() })
	grid := ui.NewMemo(func() placeGrid {
		w := a.StageWidth() - 2*(placeGutter+12)
		if a.StageWidth() >= peekMin {
			w -= peekWidth
		}
		return placeSlots(w, k, v.items.Get(), now.Get())
	})
	ui.Row().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Overflow(style.Clip), style.PaddingX(placeGutter), style.PaddingTop(28)).Children(func() {
			v.header(a, snap.Get)
			if k == RouteHome || k == RouteTimeline {
				v.sinceLine(a, now.Get)
			}
			if k == RouteFaults {
				a.text(faultExplanation, "ui", "fg.alt").Style(style.MaxWidth(640), style.PaddingX(12), style.MarginTop(6))
			}
			ui.Show(func() bool { return len(v.items.Get()) == 0 }, func() { v.empty(a, snap.Get) })
			// Do not unmount on emptiness: the shell may still hold a pinned target
			// and the virtualizer preserves its offset across initial/late frames.
			v.list = ui.List(v.items, func(r placeRow) rowKey { return r.key }, func(r placeRow, row ui.ListRow) { v.paintRow(a, r, row, grid.Get, now.Get) }).EstimatedRowHeight(28)
			v.list.TabStop(false).Style(style.Grow(1), style.MinHeight(0), style.MarginTop(func() float32 {
				if k == RouteConversations {
					return 0
				}
				return 18
			})).Label(placeName(k) + " list")
			if p.Client != nil {
				switch k {
				case RouteHome:
					v.watchHomeModels(a, grid.Get)
				case RouteTimeline:
					v.pageOlder(a)
				}
			}
		})
		ui.Show(func() bool { return a.StageWidth() >= peekMin }, func() {
			ui.Column().Style(style.Width(peekWidth), style.Shrink(0), style.MinHeight(0), style.Overflow(style.Clip), style.Padding(28, 28, 16, 27), style.BorderWidth(0, 0, 0, 1), style.BorderColor(a.paint("border.hairline"))).Role(ui.RoleGroup).Label("Peek").Children(func() {
				if p.Peek != nil {
					ui.Show(func() bool {
						m := a.top.Get()
						return m == nil || m.view.Ctx != keys.Peek
					}, func() { v.mountPeek(a, false) })
				}
			})
		})
	})
	// A motion reads the same list snapshot as the last frame, just as Run
	// carries the shell's drawn cursor rather than an unpainted target.
	v.drawn = nil
	frame := ui.OnFrame(func(ui.Frame) bool {
		v.drawn = v.items.Peek()
		return false
	})
	first := true
	type cursorRows struct {
		rows    []placeRow
		pending bool
	}
	ui.WatchFunc(func() cursorRows { return cursorRows{v.items.Get(), snap.Get().pending} }, func(next, before cursorRows) {
		frame.Start()
		target := a.Target(StageRegion)
		if first {
			first = false
			// Restore this device's saved stop on mount, not in the view body.
			// An explicit target from a jump or link takes precedence.
			if saved := pref.Peek().Cursor; target == defaultTarget(Route{Kind: k}) && saved != (Target{}) {
				a.SetTarget(StageRegion, saved)
			}
		}
		v.reconcile(a, next.rows, before.rows, next.pending)
	}, func(a, b cursorRows) bool { return a.pending == b.pending && slices.Equal(a.rows, b.rows) })
	ui.Watch(a.Focus, func(on, _ Region) {
		if on == StageRegion {
			v.reconcile(a, v.items.Peek(), nil, snap.Peek().pending)
		}
	})
	ui.Watch(func() Target { return a.Target(StageRegion) }, func(t, _ Target) { v.reveal(a, t, 0) })
	lastPreference := pref.Peek()
	ui.Watch(pref.Get, func(next, _ placePreference) {
		previous := lastPreference
		lastPreference = next
		if next.Filter != previous.Filter {
			if i := slices.IndexFunc(v.items.Peek(), placeRow.stop); i >= 0 {
				v.selectTarget(a, v.items.Peek()[i].key.target, false, false)
			}
		}
	})
}

func freezePlaceRows(old, fresh []placeRow, section placeSection) []placeRow {
	if len(old) == 0 || slices.Equal(old, fresh) {
		return fresh
	}
	ranks := make(map[rowKey]int, len(old))
	for i, r := range old {
		ranks[r.key] = i + 1
	}
	out := slices.Clone(fresh)
	for i := 0; i < len(out); {
		r := out[i]
		if r.kind == placeMessage || r.kind == placeGroup || r.kind == placeOverflow || section != noSection && r.key.group != section {
			i++
			continue
		}
		j := i + 1
		for j < len(out) && out[j].key.group == r.key.group && out[j].kind != placeOverflow && out[j].kind != placeMessage && out[j].kind != placeGroup {
			j++
		}
		if r.kind == placeConversation || r.kind == placeProjectHead {
			var previous []placeRow
			for _, s := range old {
				if s.key.group == r.key.group && (s.kind == placeConversation || s.kind == placeProjectHead) {
					previous = append(previous, s)
				}
			}
			copy(out[i:j], freezeChangeRows(previous, out[i:j]))
		} else {
			rank := func(key rowKey) int {
				if at := ranks[key]; at != 0 {
					return at
				}
				return len(old) + 1
			}
			slices.SortStableFunc(out[i:j], func(a, b placeRow) int { return cmp.Compare(rank(a.key), rank(b.key)) })
		}
		i = j
	}
	return out
}

func (v *placeView) header(a *App, snapshot func() placeSnapshot) {
	ui.Row().Style(style.Height(30), style.Align(style.Center), style.Gap(10), style.PaddingX(12)).Children(func() {
		ui.Text(func() string { return snapshot().title }).Role(ui.RoleHeading).Style(Type("title.page").Style(), style.TextColor(a.paint("state.attn")), style.SingleLine(true))
		ui.Show(func() bool { return v.kind == RouteHome && snapshot().counts.NeedsKnown && snapshot().counts.Needs > 0 }, func() {
			ui.Text(func() string { return fmt.Sprint(snapshot().counts.Needs) }).Style(
				Type("mono.small").Style(), style.TextColor(a.paint("state.attn")), style.Shrink(0))
		})
		ui.Text(func() string { return snapshot().status }).Role(ui.RoleStatus).
			Style(Type("ui.small").Style(), style.TextColor(a.paint("state.stale")), style.SingleLine(true))
		if v.kind == RouteTimeline {
			// A new stamp must not move the entire event viewport to make room
			// for the old receipt. Keep it inside the fixed-height heading.
			ui.Text(func() string { return placeReceiptLabel(snapshot().freshness) }).
				Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")), style.SingleLine(true))
		}
	})
	ui.Show(func() bool {
		return snapshot().subtitle != "" || v.kind != RouteTimeline && snapshot().freshness.Present
	}, func() {
		ui.Row().Style(style.Height(22), style.Gap(12), style.PaddingX(12), style.Align(style.Center)).Children(func() {
			ui.Text(func() string { return snapshot().subtitle }).Role(ui.RoleStatus).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")))
			ui.Text(func() string { return placeReceiptLabel(snapshot().freshness) }).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")))
		})
	})
}

func placeReceiptLabel(at client.Stamp) string {
	if at.Present {
		return "as of " + time.UnixMilli(at.Millis).Format("15:04")
	}
	return ""
}

func (v *placeView) empty(a *App, snapshot func() placeSnapshot) {
	pref := v.owner.places[v.kind]
	ui.Row().Style(style.Align(style.Center), style.Gap(10), style.PaddingX(12), style.MarginTop(14)).Children(func() {
		ui.Text(func() string { return snapshot().empty }).Style(Type("ui").Style(), style.TextColor(a.paint("fg.alt")), style.SingleLine(true))
		ui.Show(func() bool {
			return snapshot().counts.Failed > 0 && (v.kind == RouteFaults || v.kind == RouteConversations)
		}, func() {
			a.Chip("toggle.hidden", ChipOptions{Label: "show hidden"})
		})
		ui.DynamicOn(func() string {
			s, f := snapshot(), pref.Get().Filter
			if s.empty == "" || s.pending || s.counts.Failed > 0 || f == (PlaceFilter{}) {
				return ""
			}
			if f.State != "" {
				return "show all"
			}
			return "show all projects"
		}, func(label string) {
			if label != "" {
				placeButton(a, label, func() { v.owner.SetPlaceFilter(a, v.kind, PlaceFilter{}) })
			}
		})
	})
}

func (v *placeView) sinceLine(a *App, clock func() time.Time) {
	base := v.owner.away
	facts := a.Model.Select(func(m *client.Model) sinceFacts { return sinceOf(m, base.Get()) })
	parts := ui.NewMemoFunc(func() []string {
		s := base.Get()
		if !s.Base.Present {
			return nil
		}
		f := facts.Get()
		out := []string{"◷", "Since " + time.UnixMilli(s.Base.Millis).In(clock().Location()).Format("15:04") + " on this device", "away " + placeDuration(s.AwayMS)}
		if f.Pending {
			out = append(out, "counts "+activityStale)
		}
		if f.Decisions > 0 {
			out = append(out, fmt.Sprintf("%d new for you", f.Decisions))
		}
		if f.Faults > 0 {
			out = append(out, counted(f.Faults, "new fault"))
		}
		if f.Events > 0 {
			out = append(out, counted(f.Events, "event"))
		}
		w := a.StageWidth() - 80
		if a.StageWidth() >= peekMin {
			w -= peekWidth
		}
		used := float32(0)
		for i, text := range out {
			used += placeMonoWidth(text) + 10
			if used > w {
				return out[:i]
			}
		}
		return out
	}, slices.Equal)
	ui.Show(func() bool { return len(parts.Get()) > 0 }, func() {
		ui.Row().Style(style.Height(24), style.PaddingX(12), style.Align(style.Center), style.Gap(6)).Role(ui.RoleStatus).Children(func() {
			ui.For(parts, func(s string) string { return s }, func(s string) {
				if s == "◷" {
					placeFixed(a, s, "ui.small", "state.stale")
					return
				}
				if !strings.HasPrefix(s, "Since ") {
					placeFixed(a, "·", "ui.small", "fg.muted")
				}
				placeFixed(a, s, "ui.small", "fg.alt")
			})
		})
	})
}

func rowAt(rows []placeRow, t Target) int {
	return slices.IndexFunc(rows, func(r placeRow) bool { return r.stop() && r.key.target == t })
}
func (v *placeView) reconcile(a *App, rows, before []placeRow, pending bool) {
	if !a.CursorActive(StageRegion) {
		return
	}
	t := a.Target(StageRegion)
	if rowAt(rows, t) >= 0 {
		return
	}
	at := rowAt(before, t)
	if pending && at < 0 {
		if t != defaultTarget(Route{Kind: v.kind}) {
			return // a saved stop may not be in the first reply
		}
		if v.kind != RouteHome && v.kind != RouteTimeline {
			return // don't auto-select from an incomplete initial list
		}
	}
	if at >= 0 && before[at].kind == placeNeed {
		a.Say("answered elsewhere")
	}
	if at >= 0 {
		for i := at + 1; i < len(before); i++ {
			if rowAt(rows, before[i].key.target) >= 0 {
				v.selectTarget(a, before[i].key.target, false, false)
				return
			}
		}
		for i := at - 1; i >= 0; i-- {
			if rowAt(rows, before[i].key.target) >= 0 {
				v.selectTarget(a, before[i].key.target, false, false)
				return
			}
		}
	}
	if i := slices.IndexFunc(rows, placeRow.stop); i >= 0 {
		v.selectTarget(a, rows[i].key.target, false, false)
	} else if t != defaultTarget(Route{Kind: v.kind}) {
		a.SetTarget(StageRegion, defaultTarget(Route{Kind: v.kind}))
	}
}

func (v *placeView) selectTarget(a *App, t Target, persist, markSeen bool) {
	rows := v.items.Peek()
	to := rowAt(rows, t)
	if to < 0 {
		return
	}
	from := rowAt(rows, a.Target(StageRegion))
	if markSeen && from >= 0 && from != to && v.owner.away.Peek().Base.Present {
		seen := maps.Clone(v.owner.seen.Peek())
		if seen == nil {
			seen = make(map[Target]bool)
		}
		for _, r := range rows[min(from, to) : max(from, to)+1] {
			if r.kind == placeEvent && r.key.target != t {
				seen[r.key.target] = true
			}
		}
		v.owner.seen.Set(seen)
	}
	a.SetTarget(StageRegion, t)
	v.reveal(a, t, 0)
	if persist {
		p := v.owner.places[v.kind].Peek()
		p.Cursor = t
		v.owner.update(a, v.kind, p)
	}
}

func (v *placeView) reveal(_ *App, t Target, reserved float32) {
	if v.list != nil {
		if i := rowAt(v.items.Peek(), t); i >= 0 {
			if reserved > 0 {
				v.list.Reveal(i, 0, 28+12)
			} else {
				v.list.ScrollTo(i, 0)
			}
		}
	}
}

func (v *placeView) why(a *App, r Run) string {
	switch r.Command {
	case "list.filter_project":
		if v.kind == RouteHome || v.kind == RouteProjects {
			return "this place has no filter"
		}
	case "toggle.hidden":
		return showHiddenReason(v.kind)
	case "peek":
		if v.owner.Peek == nil {
			return "peek content is unavailable"
		}
		if a.StageWidth() >= peekMin {
			return "" // the rail already shows this row
		}
		i := rowAt(v.items.Get(), r.Target)
		if i < 0 || v.items.Get()[i].kind == placeOverflow {
			return "no row to peek"
		}
	case "list.open", "goto.linked", "row.hide":
		rows := v.items.Get()
		i := rowAt(rows, r.Target)
		if i < 0 {
			return "row is gone"
		}
		row := rows[i]
		if r.Command == "row.hide" {
			if row.kind != placeFault && row.state != client.Failed {
				return "only failures can be hidden"
			}
			return ""
		}
		if _, ok := v.destination(row, r.Command == "goto.linked"); !ok {
			return "no linked object"
		}
	}
	return ""
}

func (v *placeView) destination(r placeRow, linked bool) (Route, bool) {
	if r.kind == placeOverflow && !linked {
		return Route{Kind: r.key.target.Place}, true
	}
	if r.kind == placeProject && !linked {
		return Route{Kind: RouteProject, Project: r.project}, true
	}
	if r.decision.ID != "" && !linked {
		return Route{Kind: RouteDecision, Decision: r.decision}, true
	}
	if r.conv.ID != 0 {
		return Route{Kind: RouteConversation, Conversation: r.conv}, true
	}
	return Route{}, false
}

func (v *placeView) open(a *App, t Target, linked, click bool) {
	rows := v.items.Peek()
	i := rowAt(rows, t)
	if i < 0 {
		a.Say("row is gone")
		return
	}
	r := rows[i]
	to, ok := v.destination(r, linked)
	if !ok {
		a.Say("no linked object")
		return
	}
	if r.kind == placeOverflow {
		filter := PlaceFilter{}
		if to.Kind == RouteConversations {
			filter.State = client.Failed
		}
		pref := v.owner.places[to.Kind].Peek()
		pref.Filter, pref.Cursor, pref.Hidden = filter, Target{}, false
		v.owner.update(a, to.Kind, pref)
	}
	if click {
		a.Navigate(to)
	} else {
		a.Show(to)
	}
}

func (v *placeView) hide(a *App, r Run) {
	rows := v.items.Peek()
	i := rowAt(rows, r.Target)
	if i < 0 {
		return
	}
	row := rows[i]
	p := v.owner
	switch {
	case row.kind == placeFault:
		p.toggleFailure(a, row.key.target)
	case row.state == client.Failed:
		p.toggleFailure(a, Target{Conv: row.conv})
	default:
		return
	}
	v.reconcile(a, v.items.Peek(), rows, false)
	pref := p.places[v.kind].Peek()
	pref.Cursor = a.Target(StageRegion)
	p.update(a, v.kind, pref)
}

// toggleFailure is shared by actual failed list rows and open Sidebar items.
// It changes device preferences only, never the open item or server state.
func (p *ListPlaces) toggleFailure(a *App, t Target) {
	h := p.home.Peek()
	if t.Task != 0 {
		h.Faults = togglePlaceID(h.Faults, hiddenTask{t.Project, t.Task})
	} else {
		h.Runs = togglePlaceID(h.Runs, t.Conv)
	}
	p.updateHome(a, h)
}

func togglePlaceID[T comparable](ids []T, id T) []T {
	out := slices.Clone(ids)
	if i := slices.Index(out, id); i >= 0 {
		return slices.Delete(out, i, i+1)
	}
	return append(out, id)
}

func (v *placeView) toggleHidden(a *App) { v.owner.togglePlaceHidden(a, v.kind) }

func (p *ListPlaces) togglePlaceHidden(a *App, kind RouteKind) {
	pref := p.places[kind].Peek()
	pref.Hidden = !pref.Hidden
	p.update(a, kind, pref)
}

func signedPlaceCount(r Run) int {
	n := max(1, int(r.Count))
	if len(r.Keys) > 0 {
		switch r.Keys[0] {
		case "[", "k", "<C-u>":
			return -n
		}
	}
	return n
}

func (v *placeView) move(a *App, r Run, keep func(placeRow) bool, n int) {
	rows := v.items.Peek()
	at := rowAt(rows, r.Target)
	step := 1
	if n < 0 {
		step = -1
	}
	if at < 0 && n < 0 {
		at = len(rows)
	}
	next := -1
	for i := at + step; i >= 0 && i < len(rows); i += step {
		if rows[i].stop() && keep(rows[i]) {
			next = i
			n -= step
			if n == 0 {
				break
			}
		}
	}
	if next >= 0 {
		v.selectTarget(a, rows[next].key.target, true, true)
	}
}

func (v *placeView) builtin(a *App, r Run) bool {
	seq := r.Keys
	if len(seq) == 0 {
		return false
	}
	switch {
	case slices.Equal(seq, []keys.Key{"g", "g"}):
		rows := v.items.Peek()
		n := max(1, r.Count)
		for _, row := range rows {
			if row.stop() {
				n--
				if n == 0 {
					v.selectTarget(a, row.key.target, true, true)
					break
				}
			}
		}
		return true
	case slices.Equal(seq, []keys.Key{"G"}):
		rows := v.items.Peek()
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].stop() {
				v.selectTarget(a, rows[i].key.target, true, true)
				break
			}
		}
		return true
	case len(seq) == 1:
		switch seq[0] {
		case "j", "k":
			v.move(a, r, placeRow.stop, signedPlaceCount(r))
			return true
		case "<C-d>", "<C-u>":
			first, last := v.list.Visible()
			v.move(a, r, placeRow.stop, max(1, (last-first)/2)*signedPlaceCount(r))
			return true
		case "/", "?", "n", "N":
			return v.search.key(a, r, placeName(v.kind), func() []rowSearchStop {
				var stops []rowSearchStop
				for _, row := range v.drawn {
					if row.stop() {
						stops = append(stops, rowSearchStop{row.key.target, row.title})
					}
				}
				return stops
			}, func(t Target) bool {
				if rowAt(v.items.Peek(), t) < 0 {
					return false
				}
				v.selectTarget(a, t, true, false)
				a.left(spot{Route: r.Route, Target: r.Target})
				return true
			})
		}
	}
	return false
}

func (v *placeView) openPeek(a *App, t Target) {
	if v.owner.Peek == nil || a.StageWidth() >= peekMin {
		return
	}
	a.Float(Float{Ctx: keys.Peek, Title: "Peek", Keep: t, Body: func() {
		ui.Show(func() bool { m := a.top.Get(); return m != nil && m.view.Ctx == keys.Peek }, func() {
			ui.Column().Style(style.PaddingX(24)).Children(func() { v.mountPeek(a, true) })
		})
	}, Foot: func() { peekFloatFoot(a) }, Run: map[keys.CommandID]Handler{
		"peek.keys": func(a *App, r Run) {
			if len(r.Keys) != 1 {
				return
			}
			switch r.Keys[0] {
			case "j", "k":
				r.Target = a.page.Peek().drawn
				v.move(a, r, placeRow.stop, signedPlaceCount(r))
			case "<CR>":
				if r.Target != (Target{}) {
					v.open(a, r.Target, false, true)
				}
			case "q", "K", "<Esc>":
				a.CloseFloat()
			}
		},
	}})
}

func (v *placeView) mountPeek(a *App, inFloat bool) {
	read := ui.NewMemo(func() placeRow {
		t := a.Target(StageRegion)
		rows := v.items.Get()
		if i := rowAt(rows, t); i >= 0 && rows[i].kind != placeOverflow {
			return rows[i]
		}
		return placeRow{}
	})
	settled := ui.NewSignal(Target{})
	ui.Watch(func() Target { return read.Get().key.target }, func(next, _ Target) {
		settled.Set(Target{})
		if next != (Target{}) {
			ui.OnCleanup(a.ctx.After(300*time.Millisecond, func() { settled.Set(next) }))
		}
	})
	shown := ui.NewMemo(func() placeRow {
		row := read.Get()
		if row.key.target == settled.Get() {
			return row
		}
		return placeRow{}
	})
	if inFloat {
		ui.Watch(func() Target { return shown.Get().key.target }, func(t, _ Target) { a.SetTarget(FloatRegion, t) })
	}
	ui.DynamicOn(func() conversations.Item { return shown.Get().change }, func(item conversations.Item) { changePeek(a, item) })
	v.owner.Peek(a, func() PlacePeek {
		r := shown.Get()
		return PlacePeek{Target: r.key.target, Conversation: r.conv, Decision: r.decision, Title: r.title, Kind: r.extension, Text: r.detail, At: r.at, ByTask: r.byTask}
	})
}

func (v *placeView) pageOlder(a *App) {
	p := v.owner
	// Check the native list's actual last visible row; requests are queued
	// after paint, and the client owns cursors, in-flight and end-of-log state.
	loaded := a.Model.SelectFunc(func(m *client.Model) []client.ConvRef {
		var refs []client.ConvRef
		id := p.Filter(v.kind).Project
		for _, pr := range m.Projects {
			c := pr.Timeline
			if (id == "" || pr.ID == id) && c.Ref.ID != 0 && len(c.Entries) > 0 && m.EventsCurrent(pr.ID) && !c.OlderDone && !c.OlderPending {
				refs = append(refs, c.Ref)
			}
		}
		return refs
	}, slices.Equal)
	check := ui.OnFrame(func(ui.Frame) bool {
		_, last := v.list.Visible()
		if len(v.items.Peek()) > 0 && last >= len(v.items.Peek())-1 {
			for _, ref := range loaded.Peek() {
				p.Client.Older(ref)
			}
		}
		return false
	})
	v.list.OnScroll(func(e ui.ScrollEvent) bool {
		_, dy := e.Distance()
		moved := v.list.ScrollBy(dy)
		check.Start()
		return moved
	})
	ui.WatchFunc(v.items.Get, func(_, _ []placeRow) { check.Start() }, slices.Equal)
	ui.WatchFunc(loaded.Get, func(_, _ []client.ConvRef) { check.Start() }, slices.Equal)
	ui.Watch(v.list.Size().Get, func(_, _ ui.Size) { check.Start() })
	ui.Watch(func() Target { return a.Target(StageRegion) }, func(_, _ Target) { check.Start() })
}
