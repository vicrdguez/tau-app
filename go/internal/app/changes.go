package app

import (
	"cmp"
	"slices"

	"tau/go/internal/client"
)

type convListMode uint8

const (
	allConversations convListMode = iota
	homeRunning
)

// Readiness is explicit: nonempty rows aren't proof that the last page or
// the first inbox frame arrived, and a complete response can be empty.
type convReadiness struct{ Conversations, Inbox bool }

type convListOptions struct {
	Mode    convListMode
	Project client.ProjectID // empty means all projects
	State   client.RunState  // zero means all states
	Hidden  map[client.ConvRef]bool
	Ready   convReadiness
	Facts   func(client.ConvRef) labelFacts
}

type convItemKind uint8

const (
	projectHead convItemKind = iota
	changeHead
	member
	single
)

type changeCounts struct {
	Total, Running, Failed int
	Waiting                bool
}

type convItem struct {
	Ref, Root client.ConvRef
	Kind      convItemKind
	Label     label
	State     client.RunState
	Counts    changeCounts // populated on heads, before filters
}

type convListing struct {
	Items                             []convItem
	InFlight, Running, RunningChanges int
	CountsReady                       bool
}

// rootOf memoizes every visited ref, so walking all rows is linear even
// when many workers share a long owner chain. Only the repeated part of a
// path contributes to a cycle's minimum; a chain feeding in isn't a cycle.
func rootOf(rows map[client.ConvRef]client.ConvRow, roots map[client.ConvRef]client.ConvRef, start client.ConvRef) client.ConvRef {
	if root, ok := roots[start]; ok {
		return root
	}
	var path []client.ConvRef
	seen := make(map[client.ConvRef]int)
	ref := start
	for {
		if root, ok := roots[ref]; ok {
			ref = root
			break
		}
		if i, ok := seen[ref]; ok {
			for _, other := range path[i:] {
				if other.ID < ref.ID {
					ref = other
				}
			}
			break
		}
		seen[ref] = len(path)
		path = append(path, ref)
		owner := rows[ref].Owner
		parent := client.ConvRef{Project: ref.Project, ID: owner.Conv}
		if _, ok := rows[parent]; !owner.Present || !ok {
			break
		}
		ref = parent
	}
	for _, item := range path {
		roots[item] = ref
	}
	return ref
}

func stateMatches(state, want client.RunState) bool {
	return want == "" || want == state || want == client.Idle && state == client.Stopped
}

func convItems(m *client.Model, opts convListOptions) convListing {
	out := convListing{CountsReady: opts.Ready.Conversations && opts.Ready.Inbox}
	rows := make(map[client.ConvRef]client.ConvRow, len(m.Conversations))
	refs := make([]client.ConvRef, 0, len(m.Conversations))
	for _, row := range m.Conversations {
		if opts.Project != "" && opts.Project != row.Ref.Project {
			continue
		}
		if _, seen := rows[row.Ref]; !seen {
			refs = append(refs, row.Ref)
		}
		rows[row.Ref] = row
	}
	slices.SortFunc(refs, func(a, b client.ConvRef) int {
		if d := cmp.Compare(a.Project, b.Project); d != 0 {
			return d
		}
		return cmp.Compare(b.ID, a.ID)
	})
	roots := make(map[client.ConvRef]client.ConvRef, len(refs))
	groups := make(map[client.ConvRef][]client.ConvRef)
	for _, ref := range refs {
		root := rootOf(rows, roots, ref)
		groups[root] = append(groups[root], ref)
	}

	waiting := make(map[client.ConvRef]bool)
	for _, d := range m.Inbox {
		if root, listed := roots[d.Conv]; listed && d.Status == "open" {
			waiting[root] = true
		}
	}
	open := make(map[client.ConvRef]*client.Conv, len(m.Open))
	for i := range m.Open {
		open[m.Open[i].Ref] = &m.Open[i]
	}
	itemOf := func(ref, root client.ConvRef, kind convItemKind) convItem {
		var facts labelFacts
		if opts.Facts != nil {
			facts = opts.Facts(ref)
		}
		row := rows[ref]
		return convItem{Ref: ref, Root: root, Kind: kind, State: row.State, Label: conversationLabel(row.Name, open[ref], facts)}
	}

	matches := func(item convItem) bool {
		return !opts.Hidden[item.Ref] &&
			stateMatches(item.State, opts.State) &&
			(opts.Mode != homeRunning || item.State == client.Running)
	}
	var project client.ProjectID
	shownProject := false
	for _, root := range refs {
		members, ok := groups[root]
		if !ok {
			continue
		}
		counts := changeCounts{Total: len(members), Waiting: waiting[root]}
		for _, ref := range members {
			switch rows[ref].State {
			case client.Running:
				counts.Running++
			case client.Failed:
				counts.Failed++
			}
		}
		if counts.Running > 0 || counts.Waiting {
			out.InFlight++
		}
		if counts.Running > 0 {
			out.Running += counts.Running
			out.RunningChanges++
		}
		if opts.Mode == homeRunning && counts.Running == 0 {
			continue
		}

		head := itemOf(root, root, single)
		head.Counts = counts
		showRoot := matches(head)
		before := len(out.Items)
		if opts.Mode == allConversations && (!shownProject || project != root.Project) {
			ref := client.ConvRef{Project: root.Project}
			out.Items = append(out.Items, convItem{Ref: ref, Kind: projectHead})
		}
		if counts.Total > 1 {
			head.Kind = changeHead
		}
		out.Items = append(out.Items, head)
		for _, ref := range members {
			if ref != root {
				if item := itemOf(ref, root, member); matches(item) {
					out.Items = append(out.Items, item)
					showRoot = true // keep the root as context for matching children
				}
			}
		}
		if !showRoot {
			out.Items = out.Items[:before]
			continue
		}
		project, shownProject = root.Project, true
	}
	return out
}
