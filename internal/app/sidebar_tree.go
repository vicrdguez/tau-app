package app

import (
	"slices"

	"tau/internal/client"
)

// openTree is a snapshot of the Open section, including folded descendants.
// Its shape is project, then conversation anchors or decisions, then members.
// Only WorkspaceState owns open items; a context row is just a destination.
type openTree []openTreeRow

type openTreeRow struct {
	target   Target
	route    Route
	actual   bool // this route is an actual open item, not just context
	folded   bool
	children openTree
}

func (w *WorkspaceState) openTree(m *client.Model) openTree {
	w.changed.Get()
	if len(w.groups) == 0 {
		return nil
	}
	// Index the same poll rows as Home. Live streams and workspace items don't
	// complete an owner chain whose poll metadata hasn't arrived.
	rows := make(map[client.ConvRef]client.ConvRow, len(m.Conversations))
	for _, row := range m.Conversations {
		rows[row.Ref] = row
	}
	roots := make(map[client.ConvRef]client.ConvRef)
	tree := make(openTree, 0, len(w.groups))
	for _, g := range w.groups {
		heading := openTreeRow{target: groupHeading(g.project), route: Route{Kind: RouteProject, Project: g.project}}
		branches := make(map[client.ConvRef]int)
		for _, item := range g.items {
			r := item.route
			switch r.Kind {
			case RouteProject:
				heading.actual = true
			case RouteDecision:
				heading.children = append(heading.children, openTreeRow{target: r.target(), route: r, actual: true})
			case RouteConversation:
				root := rootOf(rows, roots, r.Conversation)
				i, found := branches[root]
				if !found {
					i = len(heading.children)
					branches[root] = i
					anchor := Route{Kind: RouteConversation, Conversation: root}
					heading.children = append(heading.children, openTreeRow{target: anchor.target(), route: anchor})
				}
				branch := &heading.children[i]
				if r.Conversation == root {
					branch.actual = true
				} else {
					if !branch.canFold() {
						branch.folded = !slices.Contains(g.expandedRoots, root.ID)
					}
					branch.children = append(branch.children, openTreeRow{target: r.target(), route: r, actual: true})
				}
			}
		}
		heading.folded = g.folded && heading.canFold()
		tree = append(tree, heading)
	}
	return tree
}

func (r openTreeRow) canFold() bool { return len(r.children) != 0 }

func (r openTreeRow) visibleChildren() openTree {
	if r.folded {
		return nil
	}
	return r.children
}

func (tree openTree) visibleRows() []openTreeRow { return tree.appendVisible(nil) }

func (tree openTree) appendVisible(rows []openTreeRow) []openTreeRow {
	for _, row := range tree {
		rows = append(rows, row)
		rows = row.visibleChildren().appendVisible(rows)
	}
	return rows
}

// nearest returns the row itself or its outermost folded ancestor. It also
// accepts a page/cursor target; a route not represented in Open returns zero.
func (tree openTree) nearest(t Target) Target {
	switch r := workspaceItem(t); r.Kind {
	case RouteProject:
		t = groupHeading(r.Project)
	case RouteConversation, RouteDecision:
		t = r.target()
	}
	visible, _ := tree.resolve(t)
	return visible
}

// foldTarget returns the closest foldable row at or above the visible stop.
// A child folds its anchor, a leaf folds its project, and an empty heading
// has no fold action. The returned target identifies the row to toggle.
func (tree openTree) foldTarget(t Target) Target {
	_, fold := tree.resolve(t)
	return fold
}

func (tree openTree) resolve(t Target) (visible, fold Target) {
	for _, row := range tree {
		if row.target == t {
			if row.canFold() {
				return t, t
			}
			return t, Target{}
		}
		if visible, fold := row.children.resolve(t); visible != (Target{}) {
			if row.folded {
				return row.target, row.target
			}
			if fold == (Target{}) {
				fold = row.target
			}
			return visible, fold
		}
	}
	return Target{}, Target{}
}

// hiddenRoutes are the actual descendants hidden by this row's own fold.
// Context links aren't open items and don't contribute hidden activity.
func (r openTreeRow) hiddenRoutes() []Route {
	if !r.folded {
		return nil
	}
	return r.children.appendActual(nil)
}

func (tree openTree) appendActual(routes []Route) []Route {
	for _, row := range tree {
		if row.actual {
			routes = append(routes, row.route)
		}
		routes = row.children.appendActual(routes)
	}
	return routes
}
