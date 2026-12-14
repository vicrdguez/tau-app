package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
	"tau/internal/workspace"
)

const (
	identityReaderJSON = `{"Place":0,"Sidebar":0,"Project":"","Conv":{"Project":"alpha","ID":7},"Decision":{"Project":"","ID":""},"Entry":0,"Call":"","Stop":{"Kind":%d,"Entry":%d,"Block":%d,"Part":%d,"Call":%q},"Task":0,"Choice":"","Option":{"Extension":"","Name":""},"Write":"","Metric":"","Source":"","Pin":"","Fact":0}`
	identityOptionJSON = `{"Place":0,"Sidebar":0,"Project":"alpha","Conv":{"Project":"","ID":0},"Decision":{"Project":"","ID":""},"Entry":0,"Call":"","Stop":{"Kind":0,"Entry":0,"Block":0,"Part":0,"Call":""},"Task":0,"Choice":"","Option":{"Extension":"w1","Name":"model"},"Write":"","Metric":"","Source":"","Pin":"","Fact":0}`
	identityBasisJSON  = `{"Place":0,"Sidebar":0,"Project":"","Conv":{"Project":"","ID":0},"Decision":{"Project":"alpha","ID":"w1:7:design#2"},"Entry":0,"Call":"","Stop":{"Kind":0,"Entry":0,"Block":0,"Part":0,"Call":""},"Task":0,"Choice":"revise","Basis":{"BlockStart":42,"Whole":true,"Conv":{"Project":"alpha","ID":7},"Decision":{"Project":"","ID":""}},"Option":{"Extension":"","Name":""},"Write":"","Metric":"","Source":"","Pin":"","Fact":0}`
	identityChartKey   = `{"project":"alpha","metric":"work","range":"24h","by":"worker","filters":{"a":false,"n":9007199254740993,"z":"false"},"plot":{"stat":"mean","mark":"line"}}`
)

var (
	identityReader = Target{Conv: workA.Conversation, Stop: ReaderStop{Kind: ReaderText, Entry: 19, Block: 2, Part: 1}}
	identityBasis  = Target{Decision: workD.Decision, Choice: "revise", Basis: decisionAnchor{BlockStart: 42, Whole: true, Conv: workA.Conversation}}
)

func writeIdentityDoc(t *testing.T, s local.Server, doc local.Document, raw string) {
	t.Helper()
	if err := s.Write(doc, []byte(raw)); err != nil {
		t.Fatal(err)
	}
}

func requireIdentityDoc(t *testing.T, s local.Server, doc local.Document, want string) {
	t.Helper()
	got, err := s.Read(doc)
	if err != nil || string(got) != want {
		t.Fatalf("%s: %v\n got %s\nwant %s", doc, err, got, want)
	}
}

func identityDisk(t *testing.T) (local.Server, func() local.Server) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
	open := func() local.Profile {
		t.Helper()
		p, err := local.Open(filepath.Join(root, "profile"), nil)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	s := metricsServer(t, open(), "https://example.test")
	return s, func() local.Server {
		t.Helper()
		s, ok, err := open().Current()
		if !ok || err != nil {
			t.Fatalf("reopen profile: paired=%t, err=%v", ok, err)
		}
		return s
	}
}

func readIdentityWorkspace(s local.Server) *WorkspaceState {
	return installTestWorkspace(&ShellOptions{}, PairedSession{Server: s}, WorkspaceOptions{})
}

func TestIdentityWorkspace(t *testing.T) {
	s, reopen := identityDisk(t)
	writeIdentityDoc(t, s, local.Workspace, `{"sidebarVisible":false,"sidebarWidth":999,"detailsVisible":true,"groups":[{"project":"alpha","items":[{"kind":"conversation","id":7,"label":"Retained title"}],"folded":true}]}`)
	w := readIdentityWorkspace(s)
	if w.sidebarWidth != 480 {
		t.Fatalf("decoded preferred width = %v, want 480", w.sidebarWidth)
	}
	project := Route{Kind: RouteProject, Project: "alpha"}
	w.Track(workB)
	w.Track(workD)
	w.Track(project)
	w.rememberCursor(workA, identityReader)
	w.rememberCursor(workD, identityBasis)
	option := Target{Project: "alpha", Option: client.OptionKey{Extension: "w1", Name: "model"}}
	w.rememberCursor(project, option)
	w.items.SetConversationExpanded(workA.Conversation, true)
	w.saveItems()
	w.rememberSidebarWidth(316.5)
	want := `{"sidebarVisible":false,"sidebarWidth":316.5,"detailsVisible":true,"groups":[{"project":"alpha","items":[` +
		`{"kind":"conversation","id":7,"cursor":` + fmt.Sprintf(identityReaderJSON, 2, 19, 2, 1, "") + `,"label":"Retained title"},` +
		`{"kind":"decision","id":"w1:7:design#2","cursor":` + identityBasisJSON + `},{"kind":"project","cursor":` + identityOptionJSON + `}],"folded":true,"expandedRoots":[7]},` +
		`{"project":"beta","items":[{"kind":"conversation","id":7}]}]}`
	s = reopen()
	requireIdentityDoc(t, s, local.Workspace, want)
	w = readIdentityWorkspace(s)
	if got := w.itemRoutes(); !slices.Equal(got, []Route{workA, workD, project, workB}) {
		t.Fatalf("reopened route order: %+v", got)
	}
	if w.sidebarVisible || w.sidebarWidth != 316.5 || !w.DetailsVisible() || w.itemLabel(workA, itemFace{}) != "Retained title" ||
		w.items.Cursor(workA, Target{}) != identityReader || w.items.Cursor(workD, Target{}) != identityBasis || w.items.Cursor(project, Target{}) != option {
		t.Fatal("reopened workspace lost its settings, label, or cursor")
	}

	// Re-encoding the reopened workspace must keep both fold choices.
	w.saveWorkspace()
	requireIdentityDoc(t, s, local.Workspace, want)

	bad := strings.Replace(want, `"Part":1`, `"Part":1,"Future":true`, 1)
	writeIdentityDoc(t, s, local.Workspace, bad)
	w = readIdentityWorkspace(s)
	if w.problem.Peek() == "" || len(w.itemRoutes()) != 0 {
		t.Fatal("unknown nested reader field should reject the entire workspace")
	}
	w.Track(workB)
	if !slices.Equal(w.itemRoutes(), []Route{workB}) {
		t.Fatal("unreadable workspace should still accept in-memory edits")
	}
	requireIdentityDoc(t, s, local.Workspace, bad)
}

func TestWorkspaceFailedSaveKeepsInMemoryItems(t *testing.T) {
	s, _ := identityDisk(t)
	const old = `{"groups":[]}`
	writeIdentityDoc(t, s, local.Workspace, old)
	w := readIdentityWorkspace(s)
	// Replace the path after load so an actual device write fails.
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(os.Getenv("TAU_TOKEN_DIR")), "profile", "servers", "*", string(local.Workspace)))
	if err != nil || len(paths) != 1 {
		t.Fatalf("workspace path: %v %v", paths, err)
	}
	path := paths[0]
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	w.Track(workA)
	if !slices.Equal(w.itemRoutes(), []Route{workA}) || w.problem.Peek() != "Could not save this device’s workspace.json." {
		t.Fatalf("failed save: routes=%v, error=%q", w.itemRoutes(), w.problem.Peek())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	requireIdentityDoc(t, s, local.Workspace, old)
	w.Track(workB)
	if got := readIdentityWorkspace(s).itemRoutes(); !slices.Equal(got, []Route{workA, workB}) {
		t.Fatalf("later save did not persist the retained item: %v", got)
	}
}

func TestIdentityJumps(t *testing.T) {
	s, reopen := identityDisk(t)
	const old = `{"entries":[{"route":{"Kind":2},"target":{"Place":2}}],"next":1}`
	writeIdentityDoc(t, s, local.Jumps, old)
	w := readIdentityWorkspace(s)
	home := spot{Route: Route{Kind: RouteHome}, Target: Target{Place: RouteHome}}
	if got := w.readJumps().List(); got.Next != 1 || !slices.Equal(got.Entries, []spot{home}) {
		t.Fatalf("old stage jump: %+v", got)
	}

	chart := Route{Kind: RouteChart, Project: "alpha", Metric: "work", Chart: identityChartKey}
	spots := []spot{
		{Route: workA, Target: Target{Conv: workA.Conversation, Stop: ReaderStop{Kind: ReaderTool, Call: "tool-2"}}},
		{Route: workD, Target: identityBasis},
		{Route: chart, Target: Target{Pin: identityChartKey, Fact: factPlot}},
		{Route: chart, Target: Target{Sidebar: SidebarGroup, Project: "alpha"}, Region: workspace.SidebarRegion},
	}
	raw, err := json.Marshal(workspace.JumpList[Target]{Entries: spots, Next: 2})
	if err != nil {
		t.Fatal(err)
	}
	history, ok := workspace.DecodeHistory[Target](raw)
	if !ok {
		t.Fatal("fixture did not decode")
	}
	w.saveJumps(history)
	const chartRoute = `{"Kind":11,"Project":"alpha","Conversation":{"Project":"","ID":0},"Decision":{"Project":"","ID":""},"Metric":"work","Source":"","Chart":%q}`
	const chartTarget = `{"Place":0,"Sidebar":%d,"Project":%q,"Conv":{"Project":"","ID":0},"Decision":{"Project":"","ID":""},"Entry":0,"Call":"","Stop":{"Kind":0,"Entry":0,"Block":0,"Part":0,"Call":""},"Task":0,"Choice":"","Option":{"Extension":"","Name":""},"Write":"","Metric":"","Source":"","Pin":%q,"Fact":%d}`
	want := `{"entries":[` +
		`{"route":{"Kind":8,"Project":"","Conversation":{"Project":"alpha","ID":7},"Decision":{"Project":"","ID":""},"Metric":"","Source":"","Chart":""},"target":` + fmt.Sprintf(identityReaderJSON, 4, 0, 0, 0, "tool-2") + `},` +
		`{"route":{"Kind":9,"Project":"","Conversation":{"Project":"","ID":0},"Decision":{"Project":"alpha","ID":"w1:7:design#2"},"Metric":"","Source":"","Chart":""},"target":` + identityBasisJSON + `},` +
		`{"route":` + fmt.Sprintf(chartRoute, identityChartKey) + `,"target":` + fmt.Sprintf(chartTarget, 0, "", identityChartKey, 4) + `},` +
		`{"route":` + fmt.Sprintf(chartRoute, identityChartKey) + `,"target":` + fmt.Sprintf(chartTarget, 3, "alpha", "", 0) + `,"region":1}],"next":2}`
	s = reopen()
	requireIdentityDoc(t, s, local.Jumps, want)
	if got := readIdentityWorkspace(s).readJumps().List(); got.Next != 2 || !slices.Equal(got.Entries, spots) {
		t.Fatalf("reopened jumps = %+v, want index 2 and %+v", got, spots)
	}

	for name, bad := range map[string]string{
		"nested route":   strings.Replace(want, `"Conversation":{"Project":"alpha","ID":7}`, `"Conversation":{"Project":"alpha","ID":7,"Future":true}`, 1),
		"nested target":  strings.Replace(want, `"BlockStart":42`, `"BlockStart":42,"Future":true`, 1),
		"float region":   strings.Replace(want, `"region":1`, `"region":2`, 1),
		"past live end":  strings.Replace(want, `"next":2`, `"next":5`, 1),
		"oversized list": `{"entries":[` + strings.Repeat(`{"route":{"Kind":2}},`, 100) + `{"route":{"Kind":2}}],"next":100}`,
	} {
		t.Run(name, func(t *testing.T) {
			writeIdentityDoc(t, s, local.Jumps, bad)
			w := readIdentityWorkspace(s)
			if got := w.readJumps().List(); len(got.Entries) != 0 || got.Next != 0 || w.problem.Peek() == "" {
				t.Fatalf("bad jumplist should be rejected in full: %+v", got)
			}
			w.saveJumps(history)
			requireIdentityDoc(t, s, local.Jumps, bad)
		})
	}
}

func TestFullJumpPickerKeepsLiveEnd(t *testing.T) {
	s := placeServer(t)
	var entries []string
	for range 98 {
		entries = append(entries, `{"route":{"Kind":4}}`)
	}
	// Put uniquely named destinations first so the filter can select them.
	entries = append([]string{`{"route":{"Kind":7},"target":{"Place":7}}`, `{"route":{"Kind":3},"target":{"Place":3}}`}, entries...)
	const oldest = "outside the jumplist once this place is kept"
	full := `{"entries":[` + strings.Join(entries, ",") + `],"next":100}`
	writeIdentityDoc(t, s, local.Jumps, full)
	tt, a, _ := workspaceTest(t, 900, s, Route{Kind: RouteHome}, ui.NewStore(client.Model{}), WorkspaceOptions{}, nil)
	a.openJumps(Run{})
	tt.Advance(400 * time.Millisecond)
	tt.Type("Metrics")
	tt.Advance(400 * time.Millisecond)
	if !tt.HasExactText(oldest) {
		t.Fatalf("oldest jump should explain its pending eviction: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if a.Route().Kind != RouteHome || a.Focus() != FloatRegion {
		t.Fatalf("disabled jump: route=%v, focus=%v, texts=%v", a.Route(), a.Focus(), tt.Texts())
	}
	requireIdentityDoc(t, s, local.Jumps, full)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Conversations")
	tt.Advance(400 * time.Millisecond)
	tt.Key(0, ui.KeyEnter)
	if a.Route().Kind != RouteConversations || a.Target(StageRegion) != (Target{Place: RouteConversations}) {
		t.Fatal("the next-oldest jump did not survive capturing the live end")
	}
	got := readIdentityWorkspace(s).readJumps().List()
	if got.Next != 0 || len(got.Entries) != 100 || got.Entries[0].Route.Kind != RouteConversations || got.Entries[99].Route.Kind != RouteHome {
		t.Fatalf("picker did not persist the eviction, visited stop and live end: %+v", got)
	}
	a.jump(Run{Run: keys.Run{Count: 99}}, false)
	if a.Route().Kind != RouteHome {
		t.Fatal("Forward did not return to the picker's live end")
	}
}

func TestIdentityFullJumpHistory(t *testing.T) {
	s := placeServer(t)
	timeline := Route{Kind: RouteTimeline}
	at := func(i int) spot {
		return spot{Route: timeline, Target: Target{Project: "alpha", Entry: client.EntryID(i)}}
	}
	var history workspace.History[Target]
	for i := 1; i <= 101; i++ {
		history.Record(at(i), spot{})
	}
	history.Record(at(51), spot{}) // an exact duplicate moves, rather than costing a slot
	var want []spot
	for i := 2; i <= 101; i++ {
		if i != 51 {
			want = append(want, at(i))
		}
	}
	want = append(want, at(51))
	readIdentityWorkspace(s).saveJumps(history)
	check := func(index int, spots []spot) {
		t.Helper()
		if got := readIdentityWorkspace(s).readJumps().List(); got.Next != index || !slices.Equal(got.Entries, spots) {
			t.Fatalf("saved history: next=%d, entries=%d; want next=%d, entries=%d in chronological order", got.Next, len(got.Entries), index, len(spots))
		}
	}
	check(100, want)
	home := Route{Kind: RouteHome}
	_, a, _ := workspaceTest(t, 900, s, home, ui.NewStore(client.Model{}), WorkspaceOptions{}, nil)
	a.jump(Run{Run: keys.Run{Count: 100}}, true)
	if a.Route() != home {
		t.Fatal("Back beyond the available slots moved off the live page")
	}
	check(100, want)
	a.jump(Run{}, true)
	if a.Route() != timeline || a.Target(StageRegion) != at(51).Target {
		t.Fatal("Back did not land on the newest historical stop")
	}
	want = append(want[1:], spot{Route: home, Target: Target{Place: RouteHome}})
	check(98, want)
	a.jump(Run{}, false)
	if a.Route() != home || a.Target(StageRegion) != (Target{Place: RouteHome}) {
		t.Fatal("Forward did not return to the saved live stop")
	}
	check(99, want)
}
