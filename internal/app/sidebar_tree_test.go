package app

import (
	"bytes"
	"reflect"
	"slices"
	"testing"

	"tau/internal/client"
	"tau/internal/local"
)

func treeConv(project client.ProjectID, id client.ConversationID) Route {
	return Route{Kind: RouteConversation, Conversation: convRef(project, id)}
}

func wantTreeRows(t *testing.T, tree openTree, want ...Target) []openTreeRow {
	t.Helper()
	rows := tree.VisibleRows()
	var got []Target
	for _, row := range rows {
		got = append(got, row.Target)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("visible targets = %v, want %v", got, want)
	}
	return rows
}

func TestOpenTreeChildFirstAgreesWithHome(t *testing.T) {
	server := workspaceServer(t, `{"groups":[]}`)
	w := installTestWorkspace(&ShellOptions{}, PairedSession{Server: server}, WorkspaceOptions{})
	root, child, middle, leaf := workA, treeConv("alpha", 9), treeConv("alpha", 8), treeConv("alpha", 1)
	beta := Route{Kind: RouteProject, Project: "beta"}
	// The deepest child arrives first, and a decision is interleaved with the family.
	actual := []Route{child, workD, leaf, middle, beta}
	for _, r := range actual {
		w.Track(r)
	}
	at := client.Stamp{Present: true}
	m := client.Model{ProjectsAt: at, InboxAt: at, Projects: []client.Project{{ID: "alpha", ConversationsAt: at}},
		Open: []client.Conv{{Ref: child.Conversation}}, Conversations: []client.ConvRow{
			polled("alpha", 7, 0, "Original", client.Idle), polled("alpha", 8, 7, "Coordinator", client.Running),
			polled("alpha", 9, 8, "Worker", client.Running), polled("alpha", 10, 7, "Not open", client.Running),
			polled("alpha", 1, 0, "Separate", client.Idle),
		}}
	var homeRoot client.ConvRef
	for _, r := range homeRows(&m, homeLocal{}, PlaceOptions{}, placeCounts(&m, homeLocal{})) {
		if r.key.group == runningSection && r.key.target.Conv == child.Conversation {
			homeRoot = r.change.Root
		}
	}
	if homeRoot != root.Conversation {
		t.Fatalf("Home root for alpha #9 = %v, want alpha #7", homeRoot)
	}

	before, err := server.Read(local.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	meta, open := slices.Clone(m.Conversations), slices.Clone(m.Open)
	alphaHead, betaHead := groupHeading("alpha"), groupHeading("beta")
	tree := w.openTree(&m)
	rows := wantTreeRows(t, tree, alphaHead, defaultTarget(root), defaultTarget(workD), defaultTarget(leaf), betaHead)
	alpha, anchor, decision, solo, project := rows[0], rows[1], rows[2], rows[3], rows[4]
	if alpha.Actual || alpha.Route != (Route{Kind: RouteProject, Project: "alpha"}) ||
		anchor.Actual || anchor.Route != root || !anchor.Folded || !anchor.CanFold() || !alpha.CanFold() {
		t.Fatalf("expected navigable context heading and folded Home anchor: %+v, %+v", alpha, anchor)
	}
	if !decision.Actual || decision.Route != workD || !solo.Actual || solo.Route != leaf ||
		decision.CanFold() || solo.CanFold() || !project.Actual || project.Route != beta || project.CanFold() {
		t.Fatalf("decision, standalone conversation, or project-only heading wrong: %+v", rows[2:])
	}
	if got := anchor.HiddenRoutes(); !slices.Equal(got, []Route{child, middle}) || len(alpha.HiddenRoutes()) != 0 {
		t.Fatalf("hidden routes at folded anchor = %v, want alpha #9 and #8 only", got)
	}
	if got := nearestSidebarTarget(tree, Target{Conv: child.Conversation, Entry: 42}); got != anchor.Target {
		t.Fatalf("nearest to hidden child stop = %v, want Home anchor", got)
	}
	if got := nearestSidebarTarget(tree, defaultTarget(beta)); got != betaHead {
		t.Fatalf("real project route resolves to %v, want its sole heading", got)
	}
	if got := nearestSidebarTarget(tree, defaultTarget(treeConv("alpha", 10))); got != (Target{}) {
		t.Fatalf("unopened sibling has a visible target: %v", got)
	}
	for _, target := range []Target{defaultTarget(workD), defaultTarget(leaf)} {
		if got := tree.FoldTarget(target); got != alphaHead {
			t.Fatalf("leaf %v folds %v, want its project", target, got)
		}
	}
	if got := tree.FoldTarget(betaHead); got != (Target{}) {
		t.Fatalf("empty project heading has fold destination %v", got)
	}
	if got, err := server.Read(local.Workspace); err != nil || !bytes.Equal(got, before) ||
		!slices.Equal(w.itemRoutes(), actual) || !reflect.DeepEqual(m.Conversations, meta) || !reflect.DeepEqual(m.Open, open) {
		t.Fatalf("projection changed the workspace, real routes, or model: %v; routes=%v", err, w.itemRoutes())
	}

	w.items.SetConversationExpanded(root.Conversation, true)
	w.saveItems()
	tree = w.openTree(&m)
	rows = wantTreeRows(t, tree, alphaHead, defaultTarget(root), defaultTarget(child), defaultTarget(middle), defaultTarget(workD), defaultTarget(leaf), betaHead)
	anchor = rows[1]
	if !rows[2].Actual || rows[2].Route != child || !rows[3].Actual || rows[3].Route != middle ||
		len(anchor.Children) != 2 || anchor.Children[0].CanFold() || anchor.Children[1].CanFold() || len(anchor.HiddenRoutes()) != 0 {
		t.Fatalf("open descendants should be real, flat, and in open order: %+v", anchor)
	}
	if got := nearestSidebarTarget(tree, defaultTarget(child)); got != defaultTarget(child) {
		t.Fatalf("expanded child should be its own nearest target: %v", got)
	}
	for _, target := range []Target{defaultTarget(child), defaultTarget(middle), anchor.Target} {
		if got := tree.FoldTarget(target); got != anchor.Target {
			t.Fatalf("target %v folds %v, want its anchor", target, got)
		}
	}
	if !slices.Equal(w.itemRoutes(), actual) {
		t.Fatalf("expanding context added a real route: %v", w.itemRoutes())
	}

	w.Track(anchor.Route) // an explicit open, unlike deriving the same link
	rows = wantTreeRows(t, w.openTree(&m), alphaHead, defaultTarget(root), defaultTarget(child), defaultTarget(middle), defaultTarget(workD), defaultTarget(leaf), betaHead)
	// Real cycling is group-major: the open appends within Alpha, before Beta.
	if !rows[1].Actual || rows[1].Route != root || !slices.Equal(w.itemRoutes(), []Route{child, workD, leaf, middle, root, beta}) {
		t.Fatalf("opening root changed its visual position or the real open order: %+v; %v", rows[1], w.itemRoutes())
	}
}

func TestOpenTreePartialMetadataAndCycles(t *testing.T) {
	w := installTestWorkspace(&ShellOptions{}, PairedSession{}, WorkspaceOptions{})
	inbound, missing, lastListed := treeConv("p", 1), treeConv("p", 12), treeConv("p", 8)
	cycleRoot, lateRoot, unlisted := treeConv("p", 4), treeConv("p", 99), treeConv("q", 1)
	for _, r := range []Route{inbound, missing, unlisted} {
		w.Track(r)
	}
	m := client.Model{Conversations: []client.ConvRow{
		polled("p", 1, 9, "Inlet", client.Running), polled("p", 9, 4, "Cycle", client.Idle), polled("p", 4, 9, "Cycle root", client.Idle),
		polled("p", 12, 8, "Worker", client.Running), polled("p", 8, 99, "Owner", client.Idle),
		polled("q", 99, 0, "Different project", client.Idle),
	}}
	p, q := groupHeading("p"), groupHeading("q")
	tree := w.openTree(&m)
	rows := wantTreeRows(t, tree, p, defaultTarget(cycleRoot), defaultTarget(lastListed), q, defaultTarget(unlisted))
	if got := nearestSidebarTarget(tree, defaultTarget(inbound)); got != defaultTarget(cycleRoot) {
		t.Fatalf("cycle picked %v, want lowest cycle ID (not lower inbound ID)", got)
	}
	if got := nearestSidebarTarget(tree, defaultTarget(missing)); got != defaultTarget(lastListed) || !rows[4].Actual {
		t.Fatalf("missing metadata picked %v or lost the unlisted open route: %+v", got, rows[4])
	}
	m.Conversations = append(m.Conversations, polled("p", 99, 0, "Late owner", client.Idle))
	tree = w.openTree(&m)
	wantTreeRows(t, tree, p, defaultTarget(cycleRoot), defaultTarget(lateRoot), q, defaultTarget(unlisted))
	if got := nearestSidebarTarget(tree, defaultTarget(missing)); got != defaultTarget(lateRoot) {
		t.Fatalf("late owner did not replace the temporary anchor: %v", got)
	}
}
