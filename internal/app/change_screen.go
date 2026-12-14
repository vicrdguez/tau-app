package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"tau/internal/client"
)

func placeLabelFacts(m *client.Model, opts PlaceOptions, ref client.ConvRef) labelFacts {
	text, known := m.FirstInput(ref)
	live := slices.ContainsFunc(m.Open, func(c client.Conv) bool { return c.Ref == ref && c.StreamLive })
	var start string
	if !known && opts.StartLabel != nil {
		start = opts.StartLabel(ref)
	}
	return labelFacts{StreamLive: live, FirstInput: text, FirstInputKnown: known, StartText: start}
}

func orderedConversations(m *client.Model) []client.ConvRow {
	list := slices.Clone(m.Conversations)
	slices.SortStableFunc(list, func(a, b client.ConvRow) int {
		ai := slices.IndexFunc(m.Projects, func(p client.Project) bool { return p.ID == a.Ref.Project })
		bi := slices.IndexFunc(m.Projects, func(p client.Project) bool { return p.ID == b.Ref.Project })
		if n := cmp.Compare(ai, bi); n != 0 {
			return n
		}
		return cmp.Compare(b.Ref.ID, a.Ref.ID)
	})
	return list
}

func groupedConversations(m *client.Model, opts PlaceOptions, pref placePreference, h homeLocal, mode convListMode) convListing {
	hidden := make(map[client.ConvRef]bool)
	if !pref.Hidden {
		for _, ref := range h.Runs {
			hidden[ref] = true
		}
	}
	return convItems(m, convListOptions{
		Mode: mode, Project: pref.Filter.Project, State: pref.Filter.State, Hidden: hidden,
		Ready: convReadiness{Conversations: placeReceived(m, RouteConversations, pref.Filter.Project), Inbox: m.InboxAt.Present},
		Facts: func(ref client.ConvRef) labelFacts { return placeLabelFacts(m, opts, ref) },
	})
}

func changeRows(m *client.Model, list convListing, pref placePreference, h homeLocal, group placeSection) []placeRow {
	var rows []placeRow
	for _, item := range list.Items {
		if item.Kind == projectHead {
			var total, running, failed, shown int
			for _, c := range m.Conversations {
				if c.Ref.Project == item.Ref.Project {
					total++
					if c.State == client.Running {
						running++
					}
					if c.State == client.Failed {
						failed++
					}
					if stateMatches(c.State, pref.Filter.State) && (pref.Hidden || !slices.Contains(h.Runs, c.Ref)) {
						shown++
					}
				}
			}
			var counts []string
			if pref.Filter.State != "" {
				counts = append(counts, fmt.Sprintf("%d %s shown", shown, pref.Filter.State))
			} else {
				if running > 0 {
					counts = append(counts, fmt.Sprintf("%d running", running))
				}
				if failed > 0 {
					counts = append(counts, fmt.Sprintf("%d failed", failed))
				}
			}
			counts = append(counts, fmt.Sprintf("%d in all", total))
			rows = append(rows, placeRow{key: rowKey{group: group, target: Target{Project: item.Ref.Project}, chrome: "project"}, kind: placeProjectHead, project: item.Ref.Project, detail: strings.Join(counts, " · "), change: item})
			continue
		}
		r := placeRow{key: rowKey{group: group, target: Target{Conv: item.Ref}}, kind: placeConversation, title: item.Label.Text, project: item.Ref.Project,
			conv: item.Ref, state: item.State, change: item, muted: item.Label.Muted, needsLabel: item.Label.NeedsFirstInput,
			hidden: item.State == client.Failed && slices.Contains(h.Runs, item.Ref)}
		if i := slices.IndexFunc(m.Conversations, func(c client.ConvRow) bool { return c.Ref == item.Ref }); i >= 0 {
			r.extension = convExtension(m, m.Conversations[i])
		}
		var model client.ModelID
		if r.homeModelSlot() {
			model = m.HomeModel(r.conv)
		} else if i := slices.IndexFunc(m.Open, func(c client.Conv) bool { return c.Ref == item.Ref }); i >= 0 {
			model = m.Open[i].Agent.Model
		}
		name := string(model)
		r.detail = placePlain(name[strings.LastIndex(name, "/")+1:])
		rows = append(rows, r)
	}
	return rows
}

func convExtension(m *client.Model, row client.ConvRow) string {
	for _, c := range m.Open {
		if c.Ref != row.Ref {
			continue
		}
		for _, s := range c.Settings {
			if s.IsTool || s.Kind == client.Removed {
				continue
			}
			if slices.ContainsFunc(m.Extensions, func(e client.Extension) bool { return e.Workflow && string(e.ID) == s.Name }) {
				return placePlain(s.Name)
			}
		}
	}
	for _, p := range m.Projects {
		if p.ID != row.Ref.Project {
			continue
		}
		for i := len(p.Timeline.Entries) - 1; i >= 0; i-- {
			if e := p.Timeline.Entries[i]; e.Related == row.Ref {
				if ext := extensionOfKind(e.RecordKind, "."); ext != "" {
					return placePlain(ext)
				}
			}
		}
	}
	return ""
}

// Reuse the owner-list ordering at the live mount, including the case where
// late ownership combines previously separate heads. Never flatten a group
// or append a member before the head just to keep an old index stable.
func freezeChangeRows(old, fresh []placeRow) []placeRow {
	var a, b []convItem
	byRef := make(map[client.ConvRef]placeRow, len(fresh))
	for _, r := range old {
		a = append(a, r.change)
	}
	for _, r := range fresh {
		b = append(b, r.change)
		byRef[r.change.Ref] = r
	}
	order := freezeConvOrder(a, b)
	next := make([]placeRow, 0, len(order))
	for _, item := range order {
		next = append(next, byRef[item.Ref])
	}
	return next
}

func (v *placeView) groupMotion(a *App, r Run) {
	n := signedPlaceCount(r)
	if v.kind == RouteConversations {
		v.move(a, r, func(row placeRow) bool { return row.kind == placeConversation && row.change.Kind != member }, n)
		return
	}
	rows := v.items.Peek()
	heads := make(map[rowKey]bool)
	var previous placeSection
	for _, row := range rows {
		if !row.stop() {
			continue
		}
		if row.key.group != previous || row.key.group == runningSection && row.kind == placeConversation && row.change.Kind != member {
			heads[row.key] = true
		}
		previous = row.key.group
	}
	v.move(a, r, func(row placeRow) bool { return heads[row.key] }, n)
}
