package conversations

import (
	"cmp"
	"slices"

	"tau/internal/client"
)

type ListMode uint8

const (
	AllConversations ListMode = iota
	HomeRunning
)

type ListOptions struct {
	Mode               ListMode
	Project            client.ProjectID // empty means all projects
	State              client.RunState  // empty means all states
	Hidden             map[client.ConvRef]bool
	ShowHidden         bool
	ConversationsReady bool // a complete poll can be empty
	StartLabel         func(client.ConvRef) string
}

type ItemKind uint8

const (
	ProjectHead ItemKind = iota
	ChangeHead
	Member
	Single
)

// ChangeCounts describe distinct conversations before state or hidden filters.
type ChangeCounts struct {
	Total, Running, Failed int
	Waiting                bool
}

// ProjectCounts describe raw poll rows, including duplicates. Only Shown
// reflects the state and hidden filters.
type ProjectCounts struct {
	Total, Running, Failed, Shown int
}

type Item struct {
	Ref, Root     client.ConvRef
	Kind          ItemKind
	Label         Label
	State         client.RunState
	Hidden        bool // failed and marked hidden, even when drawn as context
	Counts        ChangeCounts
	ProjectCounts ProjectCounts // project heads only
}

type Listing struct {
	Items                             []Item
	InFlight, Running, RunningChanges int
	CountsReady                       bool
	HasPollRows                       bool // includes projects outside the filter
	HiddenMatches                     int  // for AllConversations: raw matching rows marked hidden, even with ShowHidden
}

func stateMatches(state, want client.RunState) bool {
	return want == "" || want == state || want == client.Idle && state == client.Stopped
}

// List groups the selected project scope before applying visibility filters.
// Matching children keep their root as context even when it would be filtered out.
func (p *Poll) List(opts ListOptions) Listing {
	out := Listing{
		CountsReady: opts.ConversationsReady && p.model.InboxAt.Present,
		HasPollRows: len(p.model.Conversations) != 0,
	}
	inScope := func(ref client.ConvRef) bool { return opts.Project == "" || opts.Project == ref.Project }
	projects := make(map[client.ProjectID]ProjectCounts)
	if opts.Mode == AllConversations {
		for _, row := range p.model.Conversations {
			if !inScope(row.Ref) {
				continue
			}
			counts := projects[row.Ref.Project]
			counts.Total++
			switch row.State {
			case client.Running:
				counts.Running++
			case client.Failed:
				counts.Failed++
			}
			if stateMatches(row.State, opts.State) {
				hidden := opts.Hidden[row.Ref]
				if hidden {
					out.HiddenMatches++
				}
				if opts.ShowHidden || !hidden {
					counts.Shown++
				}
			}
			projects[row.Ref.Project] = counts
		}
	}

	refs := make([]client.ConvRef, 0, len(p.rows))
	for ref := range p.rows {
		if inScope(ref) {
			refs = append(refs, ref)
		}
	}
	slices.SortFunc(refs, func(a, b client.ConvRef) int {
		if d := cmp.Compare(a.Project, b.Project); d != 0 {
			return d
		}
		return cmp.Compare(b.ID, a.ID)
	})
	groups := make(map[client.ConvRef][]client.ConvRef)
	for _, ref := range refs {
		root := p.Root(ref)
		groups[root] = append(groups[root], ref)
	}

	waiting := make(map[client.ConvRef]bool)
	for _, d := range p.model.Inbox {
		if d.Status == "open" && inScope(d.Conv) {
			// Roots for listed conversations in this scope have been resolved.
			if root, listed := p.roots[d.Conv]; listed {
				waiting[root] = true
			}
		}
	}
	label := p.labeler(opts.StartLabel, true)
	itemOf := func(ref, root client.ConvRef, kind ItemKind) Item {
		row := p.lastRow(ref)
		return Item{Ref: ref, Root: root, Kind: kind, State: row.State, Label: label(row), Hidden: row.State == client.Failed && opts.Hidden[ref]}
	}
	matches := func(item Item) bool {
		return (opts.ShowHidden || !opts.Hidden[item.Ref]) &&
			stateMatches(item.State, opts.State) &&
			(opts.Mode != HomeRunning || item.State == client.Running)
	}
	var project client.ProjectID
	shownProject := false
	for _, root := range refs {
		members, ok := groups[root]
		if !ok {
			continue
		}
		counts := ChangeCounts{Total: len(members), Waiting: waiting[root]}
		for _, ref := range members {
			switch p.lastRow(ref).State {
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
		if opts.Mode == HomeRunning && counts.Running == 0 {
			continue
		}

		head := itemOf(root, root, Single)
		head.Counts = counts
		showRoot := matches(head)
		before := len(out.Items)
		if opts.Mode == AllConversations && (!shownProject || project != root.Project) {
			ref := client.ConvRef{Project: root.Project}
			out.Items = append(out.Items, Item{Ref: ref, Kind: ProjectHead, ProjectCounts: projects[root.Project]})
		}
		if counts.Total > 1 {
			head.Kind = ChangeHead
		}
		out.Items = append(out.Items, head)
		for _, ref := range members {
			if ref != root {
				if item := itemOf(ref, root, Member); matches(item) {
					out.Items = append(out.Items, item)
					showRoot = true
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

type FailedRun struct {
	Ref   client.ConvRef
	Label Label
}

// FailedRuns supplies Home's flat failure list in project order. Each raw
// failed row can appear, but its label uses the first poll and open rows.
func (p *Poll) FailedRuns(hidden map[client.ConvRef]bool, startLabel func(client.ConvRef) string) []FailedRun {
	ranks := make(map[client.ProjectID]int, len(p.model.Projects))
	for i, project := range p.model.Projects {
		if _, found := ranks[project.ID]; !found {
			ranks[project.ID] = i + 1
		}
	}
	var refs []client.ConvRef
	for _, row := range p.model.Conversations {
		if row.State == client.Failed && !hidden[row.Ref] {
			refs = append(refs, row.Ref)
		}
	}
	slices.SortStableFunc(refs, func(a, b client.ConvRef) int {
		if d := cmp.Compare(ranks[a.Project], ranks[b.Project]); d != 0 {
			return d
		}
		return cmp.Compare(b.ID, a.ID)
	})
	label := p.labeler(startLabel, false)
	var out []FailedRun
	for _, ref := range refs {
		out = append(out, FailedRun{Ref: ref, Label: label(p.model.Conversations[p.rows[ref].first])})
	}
	return out
}
