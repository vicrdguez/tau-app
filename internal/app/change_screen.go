package app

import (
	"fmt"
	"slices"
	"strings"

	"tau/internal/client"
	"tau/internal/conversations"
)

func hiddenRuns(h homeLocal) map[client.ConvRef]bool {
	hidden := make(map[client.ConvRef]bool, len(h.Runs))
	for _, ref := range h.Runs {
		hidden[ref] = true
	}
	return hidden
}

func changeRows(m *client.Model, list conversations.Listing, state client.RunState, group placeSection) []placeRow {
	var rows []placeRow
	for _, item := range list.Items {
		if item.Kind == conversations.ProjectHead {
			c := item.ProjectCounts
			var counts []string
			if state != "" {
				counts = append(counts, fmt.Sprintf("%d %s shown", c.Shown, state))
			} else {
				if c.Running > 0 {
					counts = append(counts, fmt.Sprintf("%d running", c.Running))
				}
				if c.Failed > 0 {
					counts = append(counts, fmt.Sprintf("%d failed", c.Failed))
				}
			}
			counts = append(counts, fmt.Sprintf("%d in all", c.Total))
			// Keep only the ordering identity; equality should use the drawn
			// detail, not project counts this filter doesn't display.
			change := conversations.Item{Ref: item.Ref, Kind: item.Kind}
			rows = append(rows, placeRow{key: rowKey{group: group, target: Target{Project: item.Ref.Project}, chrome: "project"}, kind: placeProjectHead, project: item.Ref.Project, detail: strings.Join(counts, " · "), change: change})
			continue
		}
		r := placeRow{key: rowKey{group: group, target: Target{Conv: item.Ref}}, kind: placeConversation, title: item.Label.Text, project: item.Ref.Project,
			conv: item.Ref, state: item.State, change: item, muted: item.Label.Muted, needsLabel: item.Label.NeedsFirstInput,
			hidden: item.Hidden, extension: convExtension(m, item.Ref)}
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

func convExtension(m *client.Model, ref client.ConvRef) string {
	for _, c := range m.Open {
		if c.Ref != ref {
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
		if p.ID != ref.Project {
			continue
		}
		for i := len(p.Timeline.Entries) - 1; i >= 0; i-- {
			if e := p.Timeline.Entries[i]; e.Related == ref {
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
	var a, b []conversations.Item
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
		v.move(a, r, func(row placeRow) bool {
			return row.kind == placeConversation && row.change.Kind != conversations.Member
		}, n)
		return
	}
	rows := v.items.Peek()
	heads := make(map[rowKey]bool)
	var previous placeSection
	for _, row := range rows {
		if !row.stop() {
			continue
		}
		if row.key.group != previous || row.key.group == runningSection && row.kind == placeConversation && row.change.Kind != conversations.Member {
			heads[row.key] = true
		}
		previous = row.key.group
	}
	v.move(a, r, func(row placeRow) bool { return heads[row.key] }, n)
}
