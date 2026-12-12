package app

import (
	"cmp"
	"slices"
	"time"

	"tau/go/internal/client"
)

func eventRows(m *client.Model, project client.ProjectID, group placeSection) []placeRow {
	var rows []placeRow
	for _, p := range m.Projects {
		if project != "" && p.ID != project {
			continue
		}
		text := make(map[client.EntryID]string)
		for _, b := range p.Timeline.Blocks {
			if b.Kind == client.TextBlock {
				if _, ok := text[b.Entry]; !ok {
					text[b.Entry] = placePlain(b.Text)
				}
			}
		}
		for _, e := range p.Timeline.Entries {
			title, ok := text[e.ID]
			if e.Kind != client.Record || !ok {
				continue
			}
			rows = append(rows, placeRow{key: rowKey{group: group, target: Target{Project: p.ID, Entry: e.ID}}, kind: placeEvent, title: title, project: p.ID, conv: e.Related, extension: placePlain(e.RecordKind), at: e.At, byTask: e.ByTask})
		}
	}
	slices.SortStableFunc(rows, func(a, b placeRow) int {
		if d := newestPlaceStamp(a.at, b.at); d != 0 {
			return d
		}
		if d := cmp.Compare(a.project, b.project); d != 0 {
			return d
		}
		return cmp.Compare(b.key.target.Entry, a.key.target.Entry)
	})
	return rows
}

func newestPlaceStamp(a, b client.Stamp) int {
	if a.Present != b.Present {
		if a.Present {
			return -1
		}
		return 1
	}
	return cmp.Compare(b.Millis, a.Millis)
}

func placeTime(s client.Stamp, now time.Time) string {
	if !s.Present {
		return ""
	}
	at := time.UnixMilli(s.Millis).In(now.Location())
	nowDay := now.Format("2006-01-02")
	if at.Format("2006-01-02") == nowDay {
		return at.Format("15:04")
	}
	return at.Format("Jan 02 15:04")
}
