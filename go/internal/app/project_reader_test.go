package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

func projectSearch(tt *ui.Tester, backwards bool, query string) {
	var mod ui.Modifiers
	if backwards {
		mod = ui.Shift
	}
	tt.Key(mod, ui.KeySlash)
	tt.Type(query)
	tt.Key(0, ui.KeyEnter)
}

func TestProjectReaderMountedWorkLinks(t *testing.T) {
	tt, _ := mountWorkspaceDemo(t, client.DemoNormal, func(profile local.Profile) {
		if err := profile.EditSetting([]string{"motion"}, false); err != nil {
			t.Fatal(err)
		}
	})
	workspaceClick(t, tt, "Projects")
	tt.Key(ui.Shift, ui.KeyG)
	projectKey(tt, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	projectText(t, tt, "/home/vrod/src/render")
	projectSearch(tt, false, "websearch")
	projectKey(tt, ui.KeyG, ui.KeyD)
	projectText(t, tt, "no linked destination")
	projectSearch(tt, false, "Metrics")
	projectKey(tt, ui.KeyG, ui.KeyD)
	projectText(t, tt, "render-core 3 charts")
	tt.Key(ui.Ctrl, ui.KeyO)
	projectText(t, tt, "/home/vrod/src/render")
	workspaceClick(t, tt, "Home")
	projectKey(tt, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	projectKey(tt, ui.KeySpace, ui.KeyM, ui.KeyW)
	projectText(t, tt, "INSERT")
	tt.SetClipboard("untouched")
	tt.Type("project keys are note text: y / gd")
	note, found := tt.AccessByRole(ui.RoleTextField, "Note")
	if !found || !strings.Contains(note.Value, "project keys are note text: y / gd") || tt.Clipboard() != "untouched" || tt.HasText("Search Project") {
		t.Fatal("Project reader took keys from the note editor")
	}
}

func TestProjectReaderSearchMovesByRow(t *testing.T) {
	first := Target{Project: testProject, Option: client.OptionKey{Extension: "w1", Name: "base"}}
	second := Target{Project: testProject, Option: client.OptionKey{Extension: "w1", Name: "other"}}
	m := ui.NewStore(client.Model{Projects: []client.Project{{ID: testProject, Options: []client.Option{
		{Key: first.Option, Type: "string", Value: client.Scalar{Kind: client.StringScalar, Text: "café café"}},
		{Key: second.Option, Type: "string", Value: client.Scalar{Kind: client.StringScalar, Text: "café"}},
	}}}})
	tt, a, _ := projectMount(t, m, local.Server{}, nil, RouteProject)
	at := func(want Target) {
		t.Helper()
		if a.Focus() != StageRegion || a.Target(StageRegion) != want {
			t.Fatalf("search landed on %+v, want %+v", a.Target(StageRegion), want)
		}
	}
	projectSearch(tt, false, " CAFÉ ")
	at(first)
	projectKey(tt, ui.KeyN) // skip the second occurrence in the same row
	at(second)
	projectKey(tt, ui.KeyN) // wrap
	at(first)
	tt.Key(ui.Shift, ui.KeyN)
	at(second)
	projectSearch(tt, true, "café")
	at(first)
	projectKey(tt, ui.KeyN)
	at(second)
	tt.Key(ui.Shift, ui.KeyN)
	at(first)
}

func TestProjectReaderPinAndPrivacyAcrossRefresh(t *testing.T) {
	key := func(s string) client.OptionKey { return client.OptionKey{Extension: "w1", Name: s} }
	first := Target{Project: testProject, Option: key("base")}
	second := Target{Project: testProject, Option: key("other")}
	m := ui.NewStore(client.Model{Projects: []client.Project{{ID: testProject, Options: []client.Option{
		{Key: first.Option, Type: "string", Value: client.Scalar{Kind: client.StringScalar, Text: "branch"}},
		{Key: second.Option, Type: "boolean", Value: client.Scalar{Kind: client.BoolScalar, Bool: true}},
		{Key: key("token"), Type: "string", Format: "secret", Value: client.Scalar{Kind: client.StringScalar, Text: "hidden-pw-789"}},
		{Key: key("settings"), Type: "object", ValueJSON: `{"configuration":"opaque-value-789"}`},
	}}}})
	tt, a, _ := projectMount(t, m, local.Server{}, nil, RouteProject)
	projectSearch(tt, false, "other")
	for _, secret := range []string{"hidden-pw-789", "opaque-value-789"} {
		projectSearch(tt, false, secret)
		if a.Target(StageRegion) != second || strings.Contains(a.echo.Peek(), secret) {
			t.Fatal("search exposed protected option bytes")
		}
		projectText(t, tt, "No matching rows.")
	}
	projectSearch(tt, false, "base")
	projectKey(tt, ui.KeyD)
	// A refresh may remove the row named by the first d. The second d must
	// not act on a newly selected neighbor or turn the vanished row into a draft.
	m.Update(func(m *client.Model) {
		m.Projects = slices.Clone(m.Projects)
		m.Projects[0].Options = m.Projects[0].Options[1:]
	})
	tt.Frame()
	if a.Target(StageRegion) != first {
		t.Fatal("refresh retargeted the cursor")
	}
	a.SetTarget(StageRegion, second)
	tt.Frame()
	projectKey(tt, ui.KeyD)
	projectText(t, tt, "option is no longer available")
	if tt.HasText("not saved") || len(m.Peek().Outbox) != 0 {
		t.Fatal("dd on the vanished row changed an option")
	}
}

func TestProjectReaderRemovedKeysAreInert(t *testing.T) {
	m := ui.NewStore(client.Model{Projects: []client.Project{{ID: testProject, Options: []client.Option{
		{Key: client.OptionKey{Extension: "w1", Name: "base"}, Type: "string", Value: client.Scalar{Kind: client.StringScalar, Text: "first word. Next sentence."}},
	}}}})
	tt, a, _ := projectMount(t, m, local.Server{}, nil, RouteProject)
	tt.Resize(900, 300)
	projectKey(tt, ui.KeyG, ui.KeyG)
	// Start with a selected option and an overflowing page so legacy keys
	// could change either the screen position or the word under the cursor.
	tt.Key(ui.Shift, ui.KeyG)
	checkRetiredReaderKeys(t, a, tt, "h", "l", "zh", "zl", "<Left>", "<Right>", "<Up>", "<Down>")
	projectKey(tt, ui.KeyY, ui.KeyI)
	projectText(t, tt, "INSERT") // y must not intercept i as a text object
	projectKey(tt, ui.KeyEscape, ui.KeyEscape)
	if len(m.Peek().Outbox) != 0 || tt.HasText("not saved") {
		t.Fatal("retired reader keys changed an option")
	}
}

func TestProjectReaderOptionInsertDoesNotYankOrWrite(t *testing.T) {
	m := ui.NewStore(client.Model{Projects: []client.Project{{ID: testProject, Options: []client.Option{
		{Key: client.OptionKey{Extension: "w1", Name: "base"}, Type: "string"},
	}}}})
	tt, a, _ := projectMount(t, m, local.Server{}, nil, RouteProject)
	tt.Key(ui.Shift, ui.KeyG)
	projectKey(tt, ui.KeyI)
	projectText(t, tt, "INSERT")
	tt.SetClipboard("unchanged")
	tt.Type("v y / ? gd :textobjects")
	projectKey(tt, ui.KeyEscape)
	projectText(t, tt, "NORMAL")
	coveragePress(t, tt, "<leader>y")
	if tt.Clipboard() != "unchanged" {
		t.Fatal("the reader's clipboard command ran in the option editor")
	}
	coveragePress(t, tt, "v<leader>y")
	if tt.Clipboard() != "unchanged" {
		t.Fatal("the reader's clipboard command ran in the option editor's Visual mode")
	}
	projectKey(tt, ui.KeyEnter)
	projectText(t, tt, "v y / ? gd :textobjects", "1 not saved")
	if tt.Clipboard() != "unchanged" || a.Route().Kind != RouteProject || len(m.Peek().Outbox) != 0 {
		t.Fatal("option input escaped its draft boundary")
	}
}
