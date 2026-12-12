package app

import (
	"cmp"
	"slices"

	"tau/go/internal/client"
)

const faultExplanation = "A faulted task never runs again by itself. If it names a decision, open it and send the answer again. Hiding a fault is local to this device."

func faultRows(m *client.Model, h homeLocal, project client.ProjectID, showHidden bool, group placeSection) []placeRow {
	var rows []placeRow
	for _, p := range m.Projects {
		if project != "" && p.ID != project {
			continue
		}
		for _, f := range p.Faults {
			hidden := slices.Contains(h.Faults, hiddenTask{p.ID, f.Task})
			if hidden && !showHidden {
				continue
			}
			rows = append(rows, placeRow{key: rowKey{group: group, target: Target{Project: p.ID, Task: f.Task}}, kind: placeFault, title: placePlain(f.Kind), project: p.ID, conv: f.Conv,
				decision: f.Decision, detail: f.Error, extension: placePlain(extensionOfKind(f.Kind, ".")), at: f.EndedAt, hidden: hidden})
		}
	}
	slices.SortStableFunc(rows, func(a, b placeRow) int {
		if d := newestPlaceStamp(a.at, b.at); d != 0 {
			return d
		}
		if d := cmp.Compare(a.project, b.project); d != 0 {
			return d
		}
		return cmp.Compare(b.key.target.Task, a.key.target.Task)
	})
	return rows
}
