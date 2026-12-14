package workspace

import (
	"slices"

	"tau/internal/client"
)

// State owns the open items and their order. T is the shell's cursor identity;
// no part of it determines whether a route is tracked or where it belongs.
type State[T comparable] struct {
	groups []openGroup[T]
	last   Route
}

type openGroup[T comparable] struct {
	project       client.ProjectID
	items         []openItem[T]
	folded        bool
	expandedRoots []client.ConversationID
}

type openItem[T comparable] struct {
	route  Route
	cursor T
	label  string // last label, for objects that are gone
}

// Track adds a missing item without moving the cycle anchor. Receipts may
// track a route without showing it.
func (w *State[T]) Track(r Route) bool {
	r, ok := r.Item()
	if !ok || w.find(r) != nil {
		return false
	}
	project := r.ProjectID()
	i := w.groupIndex(project)
	if i < 0 {
		i = len(w.groups)
		w.groups = append(w.groups, openGroup[T]{project: project})
	}
	w.groups[i].items = append(w.groups[i].items, openItem[T]{route: r})
	return true
}

// Show tracks an item and makes it the cycle anchor. Non-item routes leave
// the anchor alone. It reports whether an item was added.
func (w *State[T]) Show(r Route) bool {
	item, ok := r.Item()
	if !ok {
		return false
	}
	added := w.Track(item)
	w.last = item
	return added
}

func (w *State[T]) Routes() []Route {
	var routes []Route
	for _, g := range w.groups {
		for _, item := range g.items {
			routes = append(routes, item.route)
		}
	}
	return routes
}

func (w *State[T]) Cycle(backward bool, count int) (Route, bool) {
	routes := w.Routes()
	if len(routes) == 0 {
		return Route{}, false
	}
	i := slices.Index(routes, w.last)
	n := max(1, count) % len(routes)
	if backward {
		if i < 0 {
			i = 0 // an initial [b starts at the bottom
		}
		n = -n
	}
	return routes[(i+len(routes)+n)%len(routes)], true
}

// Close removes a tracked item and returns its neighbor in the old order.
// A heading or conversation used only as context isn't a tracked item.
func (w *State[T]) Close(r Route) (Route, bool) {
	routes := w.Routes()
	i := slices.Index(routes, r)
	if i < 0 {
		return Route{}, false
	}
	next := Route{Kind: RouteHome}
	if i+1 < len(routes) {
		next = routes[i+1]
	} else if i > 0 {
		next = routes[i-1]
	}
	gi := w.groupIndex(r.ProjectID())
	g := &w.groups[gi]
	j := slices.IndexFunc(g.items, func(item openItem[T]) bool { return item.route == r })
	g.items = slices.Delete(g.items, j, j+1)
	if len(g.items) == 0 {
		w.groups = slices.Delete(w.groups, gi, gi+1)
	}
	if w.last == r {
		w.last = next
	}
	return next, true
}

func (w *State[T]) Cursor(r Route, fallback T) T {
	var zero T
	if item := w.find(r); item != nil && item.cursor != zero {
		return item.cursor
	}
	return fallback
}

func (w *State[T]) RememberCursor(r Route, t T) bool {
	var zero T
	if item := w.find(r); item != nil && t != zero && item.cursor != t {
		item.cursor = t
		return true
	}
	return false
}

func (w *State[T]) Label(r Route) string {
	if item := w.find(r); item != nil {
		return item.label
	}
	return ""
}

func (w *State[T]) RememberLabel(r Route, label string) bool {
	if item := w.find(r); item != nil && label != item.label {
		item.label = label
		return true
	}
	return false
}

func (w *State[T]) groupIndex(project client.ProjectID) int {
	return slices.IndexFunc(w.groups, func(g openGroup[T]) bool { return g.project == project })
}

func (w *State[T]) group(project client.ProjectID) *openGroup[T] {
	if i := w.groupIndex(project); i >= 0 {
		return &w.groups[i]
	}
	return nil
}

func (w *State[T]) find(r Route) *openItem[T] {
	if r, ok := r.Item(); ok {
		if g := w.group(r.ProjectID()); g != nil {
			for i := range g.items {
				if g.items[i].route == r {
					return &g.items[i]
				}
			}
		}
	}
	return nil
}

// SetConversationExpanded records a choice for a branch, not an open item.
// Keep it for the life of the project group: a poll can temporarily lose a
// root, and closing an actual root need not close its descendants.
func (w *State[T]) SetConversationExpanded(root client.ConvRef, expanded bool) bool {
	g := w.group(root.Project)
	if g == nil || root.ID == 0 {
		return false
	}
	i := slices.Index(g.expandedRoots, root.ID)
	switch {
	case expanded && i < 0:
		g.expandedRoots = append(g.expandedRoots, root.ID)
	case !expanded && i >= 0:
		g.expandedRoots = slices.Delete(g.expandedRoots, i, i+1)
	default:
		return false
	}
	return true
}
