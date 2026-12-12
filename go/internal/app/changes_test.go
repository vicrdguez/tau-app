package app

import (
	"slices"
	"testing"

	"tau/go/internal/client"
)

func convRef(p client.ProjectID, id client.ConversationID) client.ConvRef {
	return client.ConvRef{Project: p, ID: id}
}

func polled(p client.ProjectID, id, owner client.ConversationID, name string, state client.RunState) client.ConvRow {
	return client.ConvRow{Ref: convRef(p, id), Name: name, Owner: client.Owner{Conv: owner, Present: owner != 0}, State: state}
}

func TestChanges01OwnerlessIsSingle(t *testing.T) {
	m := client.Model{Conversations: []client.ConvRow{polled("p", 12, 0, "Only", client.Idle)}}
	items := convItems(&m, convListOptions{}).Items
	if len(items) != 2 || items[0].Kind != projectHead || items[1].Kind != single || items[1].Ref != convRef("p", 12) {
		t.Fatalf("ownerless conversation should be an ordinary row under its project: %+v", items)
	}
}

func TestChanges02OwnerChainAndNewestMembers(t *testing.T) {
	m := client.Model{Conversations: []client.ConvRow{
		polled("p", 8, 3, "Coordinator", client.Idle),
		polled("p", 22, 0, "Newer change", client.Idle),
		polled("p", 3, 0, "Root", client.Idle),
		polled("p", 12, 8, "Worker", client.Running),
	}}
	items := convItems(&m, convListOptions{}).Items
	requireRefs(t, items, convRef("p", 22), convRef("p", 3), convRef("p", 12), convRef("p", 8))
	if h := items[2]; h.Kind != changeHead || h.Counts != (changeCounts{Total: 3, Running: 1}) {
		t.Fatalf("root head with total and running count: %+v", h)
	}
	for _, item := range items[3:] {
		if item.Kind != member || item.Root != convRef("p", 3) {
			t.Fatalf("indented member of #3: %+v", item)
		}
	}
}

func TestChanges03StopsAtLastListedOwner(t *testing.T) {
	m := client.Model{Conversations: []client.ConvRow{
		polled("p", 8, 99, "Owned from event log", client.Idle),
		polled("p", 12, 8, "Worker", client.Idle),
		polled("p", 7, 99, "Unrelated", client.Idle),
	}}
	items := convItems(&m, convListOptions{}).Items
	requireRefs(t, items, convRef("p", 8), convRef("p", 12), convRef("p", 7))
	if items[1].Kind != changeHead || items[3].Kind != single {
		t.Fatalf("missing owner collapsed independent changes: %+v", items)
	}
}

func TestChanges04LowestCycleIDExcludesInboundPath(t *testing.T) {
	rows := []client.ConvRow{
		polled("p", 1, 9, "Feeds into cycle", client.Idle),
		polled("p", 9, 4, "Cycle", client.Idle),
		polled("p", 4, 9, "Cycle root", client.Idle),
		polled("p", 12, 12, "Self", client.Idle),
	}
	m := client.Model{Conversations: rows}
	first := convItems(&m, convListOptions{}).Items
	requireRefs(t, first, convRef("p", 12), convRef("p", 4), convRef("p", 9), convRef("p", 1))
	if first[1].Kind != single || first[2].Kind != changeHead {
		t.Fatalf("unexpected self-loop or multi-node cycle: %+v", first)
	}
	m.Conversations = slices.Clone(rows)
	slices.Reverse(m.Conversations)
	if got := convItems(&m, convListOptions{}).Items; !slices.Equal(got, first) {
		t.Fatalf("cycle depends on source order: %+v versus %+v", first, got)
	}
}

func TestChanges05LaterPageJoinsExistingRoot(t *testing.T) {
	root, child := polled("p", 3, 0, "Root", client.Idle), polled("p", 12, 3, "Worker", client.Running)
	m := client.Model{Conversations: []client.ConvRow{root}}
	before := convItems(&m, convListOptions{}).Items
	m.Conversations = []client.ConvRow{root, child}
	after := convItems(&m, convListOptions{}).Items
	if before[1].Kind != single || after[1].Kind != changeHead || after[2].Root != root.Ref || after[2].Ref != child.Ref {
		t.Fatalf("later page failed to join its owner: before %+v, after %+v", before, after)
	}
}

func TestChanges06SameIDsInTwoProjects(t *testing.T) {
	m := client.Model{Conversations: []client.ConvRow{
		polled("a", 2, 1, "A child", client.Idle),
		polled("b", 2, 1, "B child", client.Running),
		polled("b", 1, 0, "B root", client.Idle),
	}}
	items := convItems(&m, convListOptions{}).Items
	requireRefs(t, items, convRef("a", 2), convRef("b", 1), convRef("b", 2))
	if items[1].Kind != single || items[1].Root != convRef("a", 2) || items[3].Counts.Running != 1 || items[4].Root != convRef("b", 1) {
		t.Fatalf("groups crossed project boundary: %+v", items)
	}
}

func TestChanges07FailedAndHiddenKeepRootAndUnfilteredCounts(t *testing.T) {
	m := changeFixture()
	opts := convListOptions{
		State: client.Failed, Hidden: map[client.ConvRef]bool{convRef("p", 6): true, convRef("p", 3): true},
	}
	got := convItems(&m, opts)
	requireRefs(t, got.Items, convRef("p", 3), convRef("p", 5))
	if h := got.Items[1]; h.Kind != changeHead || h.Counts != (changeCounts{Total: 5, Running: 1, Failed: 2}) || got.InFlight != 2 {
		t.Fatalf("filters lost head context or changed scope counts: %+v", got)
	}
	opts.Hidden[convRef("p", 5)] = true
	if got := convItems(&m, opts); len(got.Items) != 0 || got.InFlight != 2 {
		t.Fatalf("empty filtered group or count disappeared: %+v", got)
	}
}

func TestChanges08OpenDecisionCountsOnceAndClosingDropsIt(t *testing.T) {
	m := client.Model{Conversations: []client.ConvRow{
		polled("p", 3, 0, "Root", client.Idle),
		polled("p", 4, 3, "Worker", client.Idle),
		polled("other", 9, 0, "Other", client.Idle),
	}}
	m.Inbox = []client.Decision{
		{Ref: client.DecisionRef{Project: "p", ID: "a"}, Conv: convRef("p", 4), Status: "open"},
		{Ref: client.DecisionRef{Project: "p", ID: "b"}, Conv: convRef("p", 3), Status: "open"},
		{Ref: client.DecisionRef{Project: "p", ID: "c"}, Conv: convRef("p", 9), Status: "open"},
	}
	opts := convListOptions{}
	got := convItems(&m, opts)
	if got.InFlight != 1 || got.Items[3].Counts != (changeCounts{Total: 2, Waiting: true}) {
		t.Fatalf("open decisions must count once per root and only for listed project refs: %+v", got)
	}
	m.Inbox = []client.Decision{{Ref: m.Inbox[0].Ref, Conv: m.Inbox[0].Conv, Status: "answered"}}
	if got := convItems(&m, opts); got.InFlight != 0 || got.Items[3].Counts.Waiting {
		t.Fatalf("closed decision still counts: %+v", got)
	}
}

func TestHomeRunningGroupsOnlyRunningMembers(t *testing.T) {
	m := changeFixture()
	m.Conversations = append(m.Conversations,
		polled("p", 8, 3, "Second worker", client.Running),
		polled("q", 5, 0, "Running root", client.Running),
		polled("q", 6, 5, "Idle child", client.Idle),
	)
	got := convItems(&m, convListOptions{Mode: homeRunning})
	requireRefs(t, got.Items, convRef("p", 9), convRef("p", 3), convRef("p", 8), convRef("p", 7), convRef("q", 5))
	if got.Running != 4 || got.RunningChanges != 3 || got.Items[1].Counts.Running != 2 || got.Items[4].Kind != changeHead {
		t.Fatalf("running roots must not repeat or count twice: %+v", got)
	}
}

func changeFixture() client.Model {
	return client.Model{Conversations: []client.ConvRow{
		polled("p", 3, 0, "Original root", client.Idle),
		polled("p", 4, 3, "Idle child", client.Idle),
		polled("p", 5, 3, "Failed child", client.Failed),
		polled("p", 6, 3, "Hidden failure", client.Failed),
		polled("p", 7, 3, "Running child", client.Running),
		polled("p", 9, 0, "Other worker", client.Running),
	}}
}

func requireRefs(t *testing.T, items []convItem, want ...client.ConvRef) {
	t.Helper()
	var refs []client.ConvRef
	for _, item := range items {
		if item.Kind != projectHead {
			refs = append(refs, item.Ref)
		}
	}
	if !slices.Equal(refs, want) {
		t.Fatalf("row targets = %v; want %v", refs, want)
	}
}
