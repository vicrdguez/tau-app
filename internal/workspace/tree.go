package workspace

import (
	"slices"

	"tau/internal/client"
	"tau/internal/conversations"
)

// Tree is a detached snapshot of the Open section, including folded descendants.
// Its shape is project, then conversation anchors or decisions, then members.
type Tree[T comparable] []Row[T]

type Row[T comparable] struct {
	Target   T
	Route    Route
	Actual   bool // this route is an actual open item, not just context
	Folded   bool
	Children Tree[T]
}

func (w *State[T]) Tree(m *client.Model, target func(Route) T) Tree[T] {
	if len(w.groups) == 0 {
		return nil
	}
	poll := conversations.NewPoll(m)
	tree := make(Tree[T], 0, len(w.groups))
	for _, g := range w.groups {
		project := Route{Kind: RouteProject, Project: g.project}
		heading := Row[T]{Target: target(project), Route: project}
		branches := make(map[client.ConvRef]int)
		for _, item := range g.items {
			r := item.route
			switch r.Kind {
			case RouteProject:
				heading.Actual = true
			case RouteDecision:
				heading.Children = append(heading.Children, Row[T]{Target: target(r), Route: r, Actual: true})
			case RouteConversation:
				root := poll.Root(r.Conversation)
				i, found := branches[root]
				if !found {
					i = len(heading.Children)
					branches[root] = i
					anchor := Route{Kind: RouteConversation, Conversation: root}
					heading.Children = append(heading.Children, Row[T]{Target: target(anchor), Route: anchor})
				}
				branch := &heading.Children[i]
				if r.Conversation == root {
					branch.Actual = true
				} else {
					if !branch.CanFold() {
						branch.Folded = !slices.Contains(g.expandedRoots, root.ID)
					}
					branch.Children = append(branch.Children, Row[T]{Target: target(r), Route: r, Actual: true})
				}
			}
		}
		heading.Folded = g.folded && heading.CanFold()
		tree = append(tree, heading)
	}
	return tree
}

func (r Row[T]) CanFold() bool { return len(r.Children) != 0 }

func (r Row[T]) VisibleChildren() Tree[T] {
	if r.Folded {
		return nil
	}
	return r.Children
}

func (tree Tree[T]) VisibleRows() []Row[T] { return tree.appendVisible(nil) }

func (tree Tree[T]) appendVisible(rows []Row[T]) []Row[T] {
	for _, row := range tree {
		rows = append(rows, row)
		rows = row.VisibleChildren().appendVisible(rows)
	}
	return rows
}

// Nearest returns the row's stop or its outermost folded ancestor.
func (tree Tree[T]) Nearest(t T) T {
	visible, _ := tree.resolve(t)
	return visible
}

// FoldTarget returns the closest foldable row at or above the visible stop.
// A child folds its anchor, a leaf folds its project, and an empty heading
// has no fold action. The returned target identifies the row to toggle.
func (tree Tree[T]) FoldTarget(t T) T {
	_, fold := tree.resolve(t)
	return fold
}

func (tree Tree[T]) resolve(t T) (visible, fold T) {
	var zero T
	for _, row := range tree {
		if row.Target == t {
			if row.CanFold() {
				return t, t
			}
			return t, zero
		}
		if visible, fold := row.Children.resolve(t); visible != zero {
			if row.Folded {
				return row.Target, row.Target
			}
			if fold == zero {
				fold = row.Target
			}
			return visible, fold
		}
	}
	return zero, zero
}

// HiddenRoutes are the actual descendants hidden by this row's own fold.
// Context links aren't open items and don't contribute hidden activity.
func (r Row[T]) HiddenRoutes() []Route {
	if !r.Folded {
		return nil
	}
	return r.Children.appendActual(nil)
}

func (tree Tree[T]) appendActual(routes []Route) []Route {
	for _, row := range tree {
		if row.Actual {
			routes = append(routes, row.Route)
		}
		routes = row.Children.appendActual(routes)
	}
	return routes
}

// ToggleFold records a toggle on a currently foldable heading or branch.
func (w *State[T]) ToggleFold(row Row[T]) bool {
	if !row.CanFold() {
		return false
	}
	switch r := row.Route; r.Kind {
	case RouteProject:
		if g := w.group(r.Project); g != nil {
			g.folded = !row.Folded
			return true
		}
	case RouteConversation:
		return w.SetConversationExpanded(r.Conversation, row.Folded)
	}
	return false
}
