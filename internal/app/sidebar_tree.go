package app

import (
	"tau/internal/client"
	"tau/internal/workspace"
)

type openTree = workspace.Tree[Target]
type openTreeRow = workspace.Row[Target]

func (w *WorkspaceState) openTree(m *client.Model) openTree {
	w.changed.Get()
	return w.items.Tree(m, sidebarRouteTarget)
}

func sidebarRouteTarget(r Route) Target {
	if r.Kind == RouteProject {
		return groupHeading(r.Project)
	}
	return defaultTarget(r)
}

// A restored jump may hold an old page target or a stop within that page.
// Convert it at the shell boundary so the tree only deals in sidebar stops.
func nearestSidebarTarget(tree openTree, t Target) Target {
	if r := workspaceItem(t); r.Kind != RouteConnect {
		t = sidebarRouteTarget(r)
	}
	return tree.Nearest(t)
}
