package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/conversations"
	"tau/internal/keys"
)

type placeSection uint8

const (
	noSection placeSection = iota
	needsSection
	failedSection
	runningSection
	activitySection
	listingSection
)

type placeRowKind uint8

const (
	placeMessage placeRowKind = iota
	placeGroup
	placeProjectHead
	placeNeed
	placeFailure
	placeFault
	placeConversation
	placeEvent
	placeProject
	placeOverflow
)

type rowKey struct {
	group  placeSection
	target Target
	chrome string
}

type placeRow struct {
	key                             rowKey
	kind                            placeRowKind
	title, detail, extension, extra string
	project                         client.ProjectID
	conv                            client.ConvRef
	decision                        client.DecisionRef
	at                              client.Stamp
	byTask                          client.TaskID
	state                           client.RunState
	change                          conversations.Item
	hidden, needsLabel, muted       bool
}

func (r placeRow) stop() bool             { return r.kind >= placeNeed }
func placeNote(key, text string) placeRow { return placeRow{key: rowKey{chrome: key}, title: text} }
func placeHead(section placeSection, text string) placeRow {
	return placeRow{key: rowKey{group: section, chrome: "head"}, kind: placeGroup, title: text}
}
func overflowRow(group placeSection, kind RouteKind, text string) placeRow {
	return placeRow{key: rowKey{group: group, target: Target{Place: kind}}, kind: placeOverflow, title: text}
}
func placePlain(s string) string { return content.Plain(s) }
func extensionOfKind(s, sep string) string {
	if h, _, ok := strings.Cut(s, sep); ok {
		return h
	}
	return ""
}

type placeSnapshot struct {
	rows                           []placeRow
	title, subtitle, empty, status string
	counts                         PlaceCounts
	freshness                      client.Stamp // last actual receipt, never an activity stamp
	pending                        bool
}

func placeProjection(m *client.Model, k RouteKind, pref placePreference, h homeLocal, opts PlaceOptions) placeSnapshot {
	f := pref.Filter
	out := placeSnapshot{title: placeName(k)}
	if m.Link.State != client.LiveLink {
		out.freshness = m.Link.LastReceived
	}
	if k == RouteHome && m.InboxAt.Present && !m.InboxLive() {
		out.freshness = m.InboxAt
	}
	if k == RouteTimeline {
		out.freshness = timelineLastReceipt(m, f.Project, out.freshness)
	}
	if k == RouteHome {
		out.counts = placeCounts(m, h)
		out.title = homeTitle(out.counts)
		out.rows = homeRows(m, h, opts, out.counts)
		events := placeData(m, RouteTimeline, "")
		out.pending = !out.counts.NeedsKnown || !out.counts.FailedKnown || !events.current
		if (!out.counts.FailedKnown || !events.current) && (out.counts.FailedReceived || events.received) {
			out.status = activityStale
		}
		return out
	}
	data := placeData(m, k, f.Project)
	out.pending = !data.current
	if out.pending && data.received {
		out.status = activityStale
	}
	if k == RouteConversations && !placeData(m, RouteTimeline, f.Project).current && len(m.Conversations) != 0 {
		// Extension labels may be derived from the latest project event.
		out.status = activityStale
	}
	switch k {
	case RouteConversations:
		list := conversations.NewPoll(m).List(conversations.ListOptions{
			Project: f.Project, State: f.State, Hidden: hiddenRuns(h), ShowHidden: pref.Hidden,
			ConversationsReady: data.received, StartLabel: opts.StartLabel,
		})
		if !data.current && list.InFlight == 0 {
			list.CountsReady = false // an incomplete list cannot establish a zero
		}
		out.subtitle = listCount(list, conversations.AllConversations)
		out.rows = changeRows(m, list, f.State, listingSection)
		if len(out.rows) == 0 {
			out.counts.Failed = list.HiddenMatches
			if out.counts.Failed > 0 && !pref.Hidden {
				out.empty = counted(out.counts.Failed, "failed run") + " hidden on this device"
			} else if !list.HasPollRows {
				out.empty = "No conversations yet."
			} else {
				name := "conversations"
				if f.State != "" {
					name = string(f.State) + " " + name
				}
				if f.Project != "" {
					name += " in " + placePlain(string(f.Project))
				}
				out.empty = "No " + name + "."
			}
		}
	case RouteTimeline:
		out.rows = eventRows(m, f.Project, activitySection)
		if len(out.rows) == 0 {
			if f.Project != "" {
				out.empty = "No events in " + placePlain(string(f.Project)) + " yet."
			} else {
				out.empty = noEvents
			}
		}
	case RouteFaults:
		out.rows = faultRows(m, h, f.Project, pref.Hidden, failedSection)
		if len(out.rows) == 0 {
			if n := len(faultRows(m, h, f.Project, true, failedSection)); n > 0 && !pref.Hidden {
				out.counts.Failed = n
				out.empty = counted(n, "faulted task") + " hidden on this device"
			} else if f.Project != "" {
				out.empty = "No faulted tasks in " + placePlain(string(f.Project)) + "."
			} else {
				out.empty = "No faulted tasks."
			}
		}
	case RouteProjects:
		for _, p := range m.Projects {
			workdir := p.Workdir
			if workdir != "" {
				workdir = "…/" + filepath.Base(workdir)
			}
			ns := 0
			var exts []string
			var missing int
			for _, e := range p.Extensions {
				exts = append(exts, placePlain(string(e.ID)))
				if e.Missing {
					missing++
				}
			}
			for _, d := range m.Inbox {
				if d.Ref.Project == p.ID && d.Status == "open" {
					ns++
				}
			}
			r := placeRow{key: rowKey{group: listingSection, target: Target{Project: p.ID}}, kind: placeProject, project: p.ID, title: placePlain(string(p.ID)), detail: placePlain(workdir), extension: strings.Join(exts, " · ")}
			if m.InboxAt.Present && ns > 0 {
				r.extra = fmt.Sprintf("◆ %d", ns)
			}
			if missing > 0 {
				r.extension = fmt.Sprintf("%s · %d missing", r.extension, missing)
			}
			out.rows = append(out.rows, r)
		}
		if len(out.rows) == 0 {
			out.empty = noProjects
		}
	}
	if out.pending && len(out.rows) == 0 && out.counts.Failed == 0 {
		out.empty = nothingReceived
		if data.received {
			out.empty = "Waiting for current data"
		}
	}
	return out
}

func snapshotEqual(a, b placeSnapshot) bool {
	return a.title == b.title && a.subtitle == b.subtitle && a.empty == b.empty && a.status == b.status &&
		a.pending == b.pending && a.counts == b.counts && a.freshness == b.freshness && slices.Equal(a.rows, b.rows)
}

const placeGutter = 28
const peekMin = 1000
const peekWidth = 440

const (
	conversationGap       = 12
	conversationMark      = 14
	conversationIndent    = 16
	conversationExtension = 30
	conversationModel     = 132
	workTimeWidth         = 84
)

type placeGrid struct {
	ext, detail, time  bool
	stamp, after, kind float32
	project, id        float32
	model              bool // a Home model slot fits, even before it has content
	label, headRoom    float32
	day                time.Time
}

// width is the drawing width inside the two 12 DIP row margins.
func placeSlots(width float32, k RouteKind, rows []placeRow, now time.Time) placeGrid {
	year, month, day := now.Date()
	g := placeGrid{day: time.Date(year, month, day, 0, 0, 0, 0, now.Location()), project: 96, id: 26}
	if width < 380 {
		g.project = 12
	}
	for _, r := range rows {
		if r.kind == placeFailure || r.kind == placeFault || r.kind == placeConversation {
			g.project = max(g.project, placeMonoWidth(string(r.project)))
			g.id = max(g.id, placeMonoWidth(rowID(r.conv)))
		}
		switch r.kind {
		case placeEvent:
			g.stamp = max(g.stamp, placeMonoWidth(placeTime(r.at, now)))
		case placeFault:
			g.after = max(g.after, placeMonoWidth(afterDecision(r)))
			g.kind = max(g.kind, min(148, placeMonoWidth(r.title)+18))
		}
	}
	switch k {
	case RouteHome:
		g.fitHomeWork(width, rows)
	case RouteConversations:
		// Unlike Home, these rows have no project or time slot. Budget
		// for the indented members, too, so all their columns stay aligned.
		label := width - conversationMark - g.id - 2*conversationGap
		if slices.ContainsFunc(rows, func(r placeRow) bool { return r.kind == placeConversation && r.change.Kind == conversations.Member }) {
			label -= conversationIndent
		}
		g.ext = label-conversationExtension-conversationGap >= 200
		g.detail = label-conversationExtension-conversationModel-2*conversationGap >= 200
	case RouteFaults:
		g.time = true
		remain := func() float32 {
			w := width - 14 - g.project - g.id - 48 - g.kind
			if g.time {
				w -= 96
			}
			if g.after > 0 {
				w -= g.after + 12
			}
			return w
		}
		if remain() < 200 {
			g.time = false
		}
		if remain() < 200 {
			g.after = 0
		}
	}
	return g
}

// Failed and Running share their ordinary work columns. A change head has
// its own count instead of the root's individual detail, and no work time.
func (g *placeGrid) fitHomeWork(width float32, rows []placeRow) {
	var indent float32
	for _, r := range rows {
		switch r.kind {
		case placeFailure, placeFault:
			g.detail = true
			g.time = g.time || r.at.Present
		case placeConversation:
			g.detail = g.detail || r.change.Kind != conversations.ChangeHead && r.detail != ""
			if r.change.Kind == conversations.Member {
				indent = conversationIndent
			}
		default:
			continue
		}
		g.ext = g.ext || r.extension != ""
	}
	base := width - conversationMark - g.project - g.id - 3*conversationGap
	// The head has an extra count next to the label, but no detail or time.
	g.headRoom = base - conversationExtension - 2*conversationGap
	label := func() float32 {
		w := base
		if g.ext {
			w -= conversationExtension + conversationGap
		}
		if g.detail {
			w -= conversationModel + conversationGap
		}
		if g.time {
			w -= workTimeWidth + conversationGap
		}
		return w
	}
	// The docked reference fits every fact beside a 58 DIP label. Keep a
	// short prefix even after the member indent, not a full reading column.
	// When the facts really don't fit, drop time, then extension, then detail.
	const labelMin = 40
	g.model = base-conversationModel-conversationGap-indent >= labelMin
	if label()-indent < labelMin {
		g.time = false
	}
	if label()-indent < labelMin {
		g.ext = false
	}
	if label()-indent < labelMin {
		g.detail = false
	}
	g.label = label()
}

// The extension is optional on a head, not its whole-change label or count.
func (g placeGrid) headFitsWithExtension(a *App, r placeRow) bool {
	small := Type("ui.small").Style()
	label := a.ctx.ShapeText(r.title, Type("ui.strong").Style(), 0).Width
	badge := a.ctx.ShapeText("· whole change", small, 0).Width
	count := a.ctx.ShapeText(changeCountText(r.change.Counts), small, 0).Width
	return label+6+badge+count <= g.headRoom // conversationRow's label/badge gap
}

func placeMonoWidth(s string) float32 { return float32(utf8.RuneCountInString(s)) * 7 }
func afterDecision(r placeRow) string {
	if r.decision.ID == "" {
		return ""
	}
	return "after " + placePlain(string(r.decision.ID))
}

func placeTextLine(a *App, s, role, ink string) ui.Element {
	return a.text(s, role, ink).Style(style.SingleLine(true), style.MinWidth(0))
}
func placeFixed(a *App, s, role, ink string) ui.Element {
	return a.text(s, role, ink).Style(style.NoWrap(true), style.Shrink(0))
}
func placeSlot(a *App, s, role, ink string, w float32, right bool) {
	justify := style.Start
	if right {
		justify = style.End
	}
	ui.Row().Style(style.Width(w), style.MinWidth(w), style.Shrink(0), style.Overflow(style.Clip), style.Justify(justify)).Children(func() { placeTextLine(a, s, role, ink) })
}
func placeButton(a *App, s string, fn func()) {
	placeFixed(a, s, "ui.small", "fg.muted").Role(ui.RoleButton).Label(s).OnClick(fn)
}

func rowID(c client.ConvRef) string {
	if c.ID == 0 {
		return ""
	}
	return fmt.Sprintf("#%d", c.ID)
}
func placeDecisionNumber(d client.DecisionRef) string {
	s := string(d.ID)
	if i := strings.LastIndex(s, "#"); i >= 0 {
		return placePlain(s[i:])
	}
	return placePlain(s)
}

func (v *placeView) paintRow(a *App, r placeRow, row ui.ListRow, grid func() placeGrid, clock func() time.Time) {
	el := row.Element()
	switch r.kind {
	case placeMessage:
		placeTextLine(a, r.title, "ui", "fg.alt").Style(style.PaddingX(12), style.PaddingY(7))
		return
	case placeGroup:
		a.text(r.title, "group", "state.stale").Style(style.MarginTop(26), style.MarginBottom(4), style.PaddingX(12))
		return
	case placeProjectHead:
		ui.Row().Style(style.Height(40), style.PaddingTop(10), style.Align(style.Center), style.Gap(8), style.PaddingX(12)).Children(func() {
			placeFixed(a, placePlain(string(r.project)), "group", "kind.worker")
			placeTextLine(a, r.detail, "ui.small", "fg.muted")
		})
		return
	}
	selected := func() bool { return a.Target(StageRegion) == r.key.target }
	active := func() bool { return selected() && a.CursorActive(StageRegion) }
	el.OnClick(func() {
		a.FocusStage()
		v.selectTarget(a, r.key.target, true, false)
		v.open(a, r.key.target, false, true)
	})
	el.Role(ui.RoleListItem).Label(v.rowReadout(r))
	inset := float32(38) // start of text past the mark and its gap
	switch r.kind {
	case placeNeed:
		inset = 36
	case placeProject:
		inset = 12
	case placeConversation:
		if r.change.Kind == conversations.Member {
			inset += 16
		}
	}
	land := func() bool {
		if rowAt(v.items.Peek(), r.key.target) < 0 {
			return false
		}
		v.selectTarget(a, r.key.target, true, false)
		return true
	}
	if r.kind != placeEvent && r.kind != placeOverflow {
		a.registerHint(StageRegion, el, inset, land)
	}
	if r.needsLabel && v.owner.Client != nil {
		a.ctx.Post(func() { v.owner.Client.WantLabel(r.conv) })
	}
	ui.Column().Style(style.Position(style.Relative), style.Background(func() style.Color {
		if selected() {
			return a.Color("surface.cursor.read")
		}
		return style.Color{}
	})).Children(func() {
		if r.kind != placeNeed {
			ui.Show(active, func() {
				ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(2), style.Background(a.paint("state.attn")))
			})
		}
		switch r.kind {
		case placeNeed:
			v.paintNeed(a, r, active, clock)
		case placeConversation:
			ui.DynamicOn(grid, func(g placeGrid) {
				conversationRow(a, r.change, r.hidden, func() {
					if v.kind == RouteHome {
						v.paintWorkSlots(a, r, g)
						return
					}
					if g.ext {
						placeSlot(a, r.extension, "mono.small", "fg.muted", conversationExtension, false)
					}
					// The count on a head describes the change. Don't reserve
					// another facts column for the root's individual model.
					if g.detail && r.change.Kind != conversations.ChangeHead {
						placeSlot(a, r.detail, "ui", "fg.alt", conversationModel, false)
					}
					placeSlot(a, rowID(r.conv), "mono.small", "kind.literal", g.id, false)
				})
			})
		case placeFailure, placeFault:
			ui.DynamicOn(grid, func(g placeGrid) { v.paintWork(a, r, g) })
		case placeEvent:
			ui.DynamicOn(grid, func(g placeGrid) { v.paintEvent(a, r, g, land) })
		case placeProject:
			ui.Row().Style(style.Align(style.Center), style.Height(28), style.PaddingX(12), style.Gap(10)).Children(func() {
				placeFixed(a, r.title, "ui", "kind.worker")
				placeFixed(a, r.detail, "mono", "fg.alt")
				placeTextLine(a, r.extension, "mono.small", "fg.muted").Style(style.Grow(1))
				placeFixed(a, r.extra, "mono.small", "state.attn")
			})
		case placeOverflow:
			ui.Row().Style(style.Height(28), style.PaddingLeft(func() float32 {
				if r.key.group == activitySection {
					return 12 + grid().stamp + 12
				}
				return 38
			})).Children(func() {
				title := placeTextLine(a, r.title, "ui.small", "fg.alt").Style(style.Grow(1), style.Height(28))
				a.registerHint(StageRegion, title, 0, land)
			})
		}
		if r.hidden {
			placeTextLine(a, "hidden on this device", "ui.small", "fg.muted").Style(style.Height(20), style.PaddingLeft(38))
		}
	})
}

func (v *placeView) rowReadout(r placeRow) string {
	var ss []string
	for _, s := range []string{r.title, string(r.project), rowID(r.conv)} {
		if s != "" {
			ss = append(ss, s)
		}
	}
	if r.kind == placeNeed {
		ss = append(ss, placeDecisionNumber(r.decision), r.detail)
	}
	if r.kind == placeFault {
		ss = append(ss, afterDecision(r), placePlain(r.detail))
	}
	if r.hidden {
		ss = append(ss, "hidden on this device")
	}
	return strings.Join(ss, " · ")
}

func (v *placeView) paintNeed(a *App, r placeRow, active func() bool, clock func() time.Time) {
	ink := func(token string) func() style.Color {
		return func() style.Color {
			if active() {
				return a.Color("surface.read")
			}
			return a.Color(token)
		}
	}
	ui.Row().Style(style.Height(26), style.PaddingX(12), style.Align(style.Center), style.Gap(10), style.Radius(4), style.Background(func() style.Color {
		if active() {
			return a.Color("state.attn")
		}
		return style.Color{}
	})).Children(func() {
		ui.Text("◆").Style(Type("mono.small").Style(), style.TextColor(ink("state.attn")), style.Width(14), style.Shrink(0))
		ui.Text(r.title).Style(Type("move").Style(), style.TextColor(ink("fg.default")), style.MinWidth(0), style.SingleLine(true))
		ui.Text(placeDecisionNumber(r.decision)).Style(Type("mono.small").Style(), style.TextColor(ink("kind.literal")), style.Shrink(0))
		ui.Box().Style(style.Grow(1), style.MinWidth(0))
		ui.Row().Style(style.Width(84), style.Shrink(0), style.Justify(style.End)).Children(func() {
			ui.Text(func() string {
				if !r.at.Present {
					return ""
				}
				return placeDuration(clock().UnixMilli() - r.at.Millis)
			}).Style(Type("mono.small").Style(), style.TextColor(ink("fg.alt")))
		})
		ui.Row().Style(style.Width(22), style.Shrink(0), style.Justify(style.End)).Children(func() {
			ui.Show(func() bool { return active() && a.Focus() == StageRegion && a.pending.Get() == "" }, func() {
				keyCapsule(func() string {
					entry := a.catalog
					scope := a.region(StageRegion).scope.Get()
					b, ok := chipBinding(entry.entries["list.open"], entry.keymap.ActiveBindings(scope.ctx, scope.mode), scope, nil)
					if !ok {
						return ""
					}
					return keys.Display(b.Sequence)
				}, a.paint("kind.literal"), a.paint("surface.bar")).AccessHidden(true)
			})
		})
	})
	ui.Row().Style(style.Height(22), style.PaddingLeft(36), style.Gap(5), style.Align(style.Center)).Children(func() {
		placeFixed(a, placePlain(string(r.project)), "ui.small", "kind.worker")
		placeTextLine(a, "· "+r.detail, "mono.small", "fg.alt")
	})
	ui.Box().Style(style.Height(6), style.Background(a.paint("surface.read")))
}

func (v *placeView) paintWork(a *App, r placeRow, g placeGrid) {
	mark, ink := "", "state.stale"
	switch {
	case r.hidden:
		mark, ink = "−", "fg.muted"
	case r.kind == placeFault || r.state == client.Failed:
		mark, ink = "×", "state.blocked"
	}
	ui.Row().Style(style.Height(28), style.Align(style.Center), style.PaddingX(12), style.Gap(conversationGap)).Children(func() {
		placeSlot(a, mark, "ui.small", ink, conversationMark, false)
		switch {
		case r.kind == placeFault && v.kind == RouteFaults:
			placeSlot(a, r.title, "mono", "kind.literal", g.kind, false)
			placeTextLine(a, r.detail, "ui", "fg.alt").Style(style.Grow(1))
		case r.kind == placeFault:
			// Keep the after clause whole; a hostile or long kind takes the cut.
			ui.Row().Style(style.MinWidth(0), style.Grow(1), style.Align(style.Center), style.Gap(5)).Children(func() {
				placeTextLine(a, r.title, "mono", "kind.literal")
				if s := afterDecision(r); s != "" && g.label >= placeMonoWidth(s)+20 {
					placeFixed(a, s, "mono.small", "fg.alt")
				}
			})
		default:
			ink := "fg.default"
			if r.muted || r.hidden {
				ink = "fg.muted"
			}
			placeTextLine(a, r.title, "ui", ink).Style(style.Grow(1))
		}
		v.paintWorkSlots(a, r, g)
	})
}

func (v *placeView) paintWorkSlots(a *App, r placeRow, g placeGrid) {
	placeSlot(a, placePlain(string(r.project)), "ui.small", "kind.worker", g.project, false)
	placeSlot(a, rowID(r.conv), "mono.small", "kind.literal", g.id, false)
	if v.kind == RouteFaults {
		if g.after > 0 {
			placeSlot(a, afterDecision(r), "mono.small", "fg.alt", g.after, false)
		}
	} else {
		head := r.change.Kind == conversations.ChangeHead
		if g.ext && (!head || r.extension != "" && g.headFitsWithExtension(a, r)) {
			placeSlot(a, r.extension, "mono.small", "fg.muted", conversationExtension, false)
		}
		if head {
			return
		}
		if g.detail {
			detail := r.detail
			if r.kind == placeFault {
				detail = "task faulted"
			}
			placeSlot(a, detail, "ui.small", "fg.alt", conversationModel, false)
		}
	}
	if g.time {
		placeSlot(a, placeTime(r.at, g.day), "mono.small", "fg.muted", workTimeWidth, true)
	}
}

func (v *placeView) paintEvent(a *App, r placeRow, g placeGrid, land func() bool) {
	ui.Row().Style(style.Height(28), style.Align(style.Center), style.Gap(12), style.PaddingX(12)).Children(func() {
		placeSlot(a, placeTime(r.at, g.day), "mono.small", "fg.muted", g.stamp, false)
		ui.DynamicOn(func() bool {
			var newest client.EntryID
			if base := v.owner.home.Get().Since.Newest; base != nil {
				newest = base[r.project]
			}
			return newer(r.at, v.owner.away.Get().Base) && r.key.target.Entry > newest && !v.owner.seen.Get()[r.key.target]
		}, func(new bool) {
			role := "ui"
			if new {
				role = "ui.strong"
			}
			title := placeTextLine(a, r.title, role, "fg.default").Style(style.Grow(1))
			a.registerHint(StageRegion, title, 0, land)
		})
		if v.kind == RouteTimeline {
			placeTextLine(a, r.extension, "mono.small", "fg.muted").Style(style.Width(76), style.Shrink(0))
		}
		placeFixed(a, placePlain(string(r.project)), "ui.small", "kind.worker")
		if r.conv.ID != 0 {
			placeFixed(a, rowID(r.conv), "mono.small", "kind.literal")
		}
	})
}

func placeDuration(ms int64) string {
	mins := max(0, ms) / 60000
	if mins >= 1440 {
		return fmt.Sprintf("%d d %d h", mins/1440, (mins%1440)/60)
	}
	if mins >= 60 {
		return fmt.Sprintf("%d h %d m", mins/60, mins%60)
	}
	if mins > 0 {
		return fmt.Sprintf("%d m", mins)
	}
	return fmt.Sprintf("%d s", max(0, ms)/1000)
}
