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

func projectCopy(t *testing.T, tt *ui.Tester, want string, keys ...ui.Key) {
	t.Helper()
	tt.SetClipboard("unchanged")
	projectKey(tt, keys...)
	if got := tt.Clipboard(); got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
}

func TestProjectReaderMountedWorkLinksAndOverrides(t *testing.T) {
	tt, _ := mountWorkspaceDemo(t, client.DemoNormal, func(profile local.Profile) {
		if err := profile.EditSetting([]string{"motion"}, false); err != nil {
			t.Fatal(err)
		}
		if err := profile.EditSetting([]string{"keys", "yank.clipboard", "<leader>y"}, "<leader>z"); err != nil {
			t.Fatal(err)
		}
	})
	workspaceClick(t, tt, "Projects")
	tt.Key(ui.Shift, ui.KeyG)
	projectKey(tt, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	projectText(t, tt, "/home/vrod/src/render")
	projectSearch(tt, false, "websearch")
	projectCopy(t, tt, "websearch tool all set\n", ui.KeySpace, ui.KeyZ, ui.KeyY)
	projectKey(tt, ui.KeyG, ui.KeyD)
	projectText(t, tt, "no linked destination")
	projectSearch(tt, false, "Metrics")
	projectKey(tt, ui.KeyG, ui.KeyD)
	projectText(t, tt, "render-core 3 charts")
	tt.Key(ui.Ctrl, ui.KeyO)
	projectText(t, tt, "/home/vrod/src/render")
	colon(tt, "yank-clip")
	projectCopy(t, tt, "Metrics\n", ui.KeyEnter)
	tt.Key(ui.Ctrl, ui.KeyH)
	projectCopy(t, tt, "unchanged", ui.KeySpace, ui.KeyZ, ui.KeyY)
	workspaceClick(t, tt, "Home")
	projectKey(tt, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	projectKey(tt, ui.KeySpace, ui.KeyM, ui.KeyW)
	projectText(t, tt, "INSERT")
	tt.Type("project keys are note text: y / gd")
	if tt.Clipboard() != "unchanged" || tt.HasText("Search Project") {
		t.Fatal("Project reader took keys from the note editor")
	}
}

func TestProjectReaderExactSearchVisualAndObjects(t *testing.T) {
	target := Target{Project: testProject, Option: client.OptionKey{Extension: "w1", Name: "base"}}
	m := ui.NewStore(client.Model{Projects: []client.Project{{ID: testProject, Options: []client.Option{
		{Key: target.Option, Type: "string", Value: client.Scalar{Kind: client.StringScalar, Text: "café café. Fin."}},
	}}}})
	tt, a, page := projectMount(t, m, local.Server{}, nil, RouteProject)
	if tt.Focused("Search Project") {
		t.Fatal("opening the reader took text focus")
	}
	projectSearch(tt, false, "café")
	if a.Target(StageRegion) != target {
		t.Fatalf("search did not land on the field: %+v", a.Target(StageRegion))
	}
	projectCopy(t, tt, "café ", ui.KeySpace, ui.KeyY, ui.KeyW)
	projectKey(tt, ui.KeyN)
	projectCopy(t, tt, "café", ui.KeySpace, ui.KeyY, ui.KeyI, ui.KeyW)
	projectCopy(t, tt, "é.", ui.KeyE, ui.KeyV, ui.KeyL, ui.KeySpace, ui.KeyY)
	projectKey(tt, ui.KeyN) // wrap to the first same-row match
	projectCopy(t, tt, "café ", ui.KeySpace, ui.KeyY, ui.KeyA, ui.KeyW)
	projectSearch(tt, true, "Fin")
	projectCopy(t, tt, "Fin.", ui.KeySpace, ui.KeyY, ui.KeyI, ui.KeyS)
	projectCopy(t, tt, "base café café. Fin.\n", ui.KeySpace, ui.KeyY, ui.KeyI, ui.KeyP)
	projectKey(tt, ui.Key0, ui.KeyV, ui.KeyI, ui.KeyW)
	projectCopy(t, tt, "base", ui.KeySpace, ui.KeyY)
	tt.Key(ui.Shift, ui.KeyV)
	projectCopy(t, tt, "base café café. Fin.\n", ui.KeySpace, ui.KeyY)
	projectCopy(t, tt, "unchanged", ui.KeyY, ui.KeyI, ui.KeyW)
	if page.register != "base" {
		t.Fatalf("unnamed register = %q, want base", page.register)
	}
	projectCopy(t, tt, "unchanged", ui.KeySpace, ui.KeyY, ui.KeyI, ui.KeyM)
	projectText(t, tt, "no message object")
	if len(m.Peek().Outbox) != 0 {
		t.Fatal("read-only commands submitted a write")
	}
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
	set := func(t Target) { a.SetTarget(StageRegion, t); tt.Frame() }
	set(first)
	projectKey(tt, ui.KeySpace)
	set(second)
	projectCopy(t, tt, "base branch\n", ui.KeyY, ui.KeyY)
	set(first)
	projectKey(tt, ui.KeySpace, ui.KeyY)
	set(second)
	projectCopy(t, tt, "base branch\n", ui.KeyY)
	for _, secret := range []string{"hidden-pw-789", "opaque-value-789"} {
		projectSearch(tt, false, secret)
		if a.Target(StageRegion) != second || strings.Contains(a.echo.Peek(), secret) {
			t.Fatal("search exposed protected option bytes")
		}
		projectText(t, tt, "pattern not found")
	}
	set(first)
	tt.Key(ui.Shift, ui.KeyV)
	tt.Key(ui.Shift, ui.KeyG)
	projectCopy(t, tt, "base branch\nother on\ntoken not set\nsettings\n", ui.KeySpace, ui.KeyY)
	set(first)
	projectKey(tt, ui.KeySpace, ui.KeyY)
	m.Update(func(m *client.Model) {
		m.Projects = slices.Clone(m.Projects)
		m.Projects[0].Options = m.Projects[0].Options[1:]
	})
	tt.Frame()
	projectCopy(t, tt, "unchanged", ui.KeyY)
	projectText(t, tt, "no longer shown")
	if a.Target(StageRegion) != first {
		t.Fatal("refresh retargeted the cursor")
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
	projectKey(tt, ui.KeyEnter)
	projectText(t, tt, "v y / ? gd :textobjects", "1 not saved")
	if tt.Clipboard() != "unchanged" || a.Route().Kind != RouteProject || len(m.Peek().Outbox) != 0 {
		t.Fatal("option input escaped its draft boundary")
	}
	projectCopy(t, tt, "base v y / ? gd :textobjects\n", ui.KeySpace, ui.KeyY, ui.KeyY)
}
