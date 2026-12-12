package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/local"
)

func mountWorkspaceDemo(t *testing.T, scenario client.DemoScenario, configure func(local.Profile)) (*ui.Tester, local.Server) {
	t.Helper()
	profile, server, epoch, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if configure != nil {
		configure(profile)
	}
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: profile, Paired: workspaceMount, demoEpoch: epoch, Dial: func(env client.Env) *client.Client {
			return client.DemoWithScenario(design.Fixture, env, scenario)
		}})
	}, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Frame() // run the posted Dial before advancing the fixture clock
	tt.Advance(150 * time.Millisecond)
	return tt, server
}

func workspaceClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
}

func workspacePress(tt *ui.Tester, seq ...ui.Key) {
	for _, key := range seq {
		tt.Key(0, key)
	}
}

func workspaceText(t *testing.T, tt *ui.Tester, text string) {
	t.Helper()
	if !tt.HasText(text) {
		t.Fatalf("missing %q on the native workspace: %q", text, tt.Texts())
	}
}

// An assembled decision must render the recorded decision, allow authority
// only from its painted Stage readback, and clear drafts on a recorded receipt.
func TestFA3FA11WorkspaceDecisionAuthorityAndReceipt(t *testing.T) {
	tt, server := mountWorkspaceDemo(t, client.DemoNormal, nil)
	if !tt.Focused("What do you want to work on?") {
		t.Fatal("Start did not take native editor focus")
	}
	workspaceClick(t, tt, "Home")
	workspaceText(t, tt, "Failed 4")
	workspaceText(t, tt, "Needs you")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "Earlier: #1 revise · 2 notes")
	tt.Key(ui.Ctrl, ui.KeyH)
	workspacePress(tt, ui.KeySpace, ui.KeyA, ui.KeyD)
	if tt.HasExactText("READBACK") {
		t.Fatal("sidebar invoked decision authority")
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	// Capital G moves to the last choice; k lands on revise.
	tt.Key(ui.Shift, ui.KeyG)
	workspacePress(tt, ui.KeyK, ui.KeySpace, ui.KeyA, ui.KeyD)
	workspaceText(t, tt, "READBACK")
	workspacePress(tt, ui.KeyEnter, ui.KeyY)
	tt.KeyRepeat(0, ui.KeyY)
	workspaceText(t, tt, "READBACK")
	// Motion can delay the first fully visible choice; the arm starts at paint.
	tt.Advance(250 * time.Millisecond)
	tt.Advance(450 * time.Millisecond)
	workspacePress(tt, ui.KeyY)
	tt.Advance(1300 * time.Millisecond)
	workspaceText(t, tt, "answered revise")
	if raw, err := server.Read(local.Notes); err != nil || strings.Contains(string(raw), "Reported where?") {
		t.Fatalf("recorded decision left its note in local drafts: %v", err)
	}
}

// No page supplies its own fake store: the list selection must open the actual
// paired Stage stream and the Project page must read the recorded options.
func TestWorkspaceConversationProjectSettings(t *testing.T) {
	tt, _ := mountWorkspaceDemo(t, client.DemoNormal, func(profile local.Profile) {
		t.Helper()
		for _, edit := range []local.SettingEdit{
			{Path: []string{"theme"}, Value: "ember-soft"},
			{Path: []string{"reading_width"}, Value: 880},
			{Path: []string{"motion"}, Value: false},
		} {
			if err := profile.EditSetting(edit.Path, edit.Value); err != nil {
				t.Fatal(err)
			}
		}
	})
	workspaceClick(t, tt, "Conversations")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "retention policy for the event log")
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Composer"); !ok {
		t.Fatal("the selected conversation did not open its native Stage composer")
	}
	workspaceClick(t, tt, "Projects")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "a path on the server")
	workspaceText(t, tt, "websearch")
	workspacePress(tt, ui.KeySpace, ui.KeyH, ui.KeyS)
	workspaceText(t, tt, "Settings")
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Filter settings"); !ok {
		t.Fatal("Settings did not expose an accessible filter")
	}
	workspaceText(t, tt, "880 px")
	workspaceText(t, tt, "ember-soft")
}

func TestWorkspacePeekSettlesWithinStage(t *testing.T) {
	tt, _ := mountWorkspaceDemo(t, client.DemoNormal, nil)
	workspaceClick(t, tt, "Home")
	tt.Resize(999, 800)
	tt.Key(ui.Shift, ui.KeyK)
	if tt.HasText("2,335 characters") {
		t.Fatal("Peek drew a basis before its target settled")
	}
	tt.Advance(360 * time.Millisecond)
	workspaceText(t, tt, "2,335 characters")
	if b, ok := tt.Find("2,335 characters"); !ok || b.Y < 480 {
		t.Fatalf("Peek escaped the lower 40%% of the stage: %+v", b)
	}
	workspacePress(tt, ui.KeySpace, ui.KeyA, ui.KeyD, ui.KeyY)
	if tt.HasExactText("READBACK") {
		t.Fatal("read-only Peek allowed decision authority")
	}
	tt.Key(0, ui.KeyEscape)
	workspaceText(t, tt, "Needs you")
}

func TestFC15WorkspaceRetryUsesSessionClock(t *testing.T) {
	tt, _ := mountWorkspaceDemo(t, client.DemoOffline, nil)
	workspaceClick(t, tt, "Home")
	workspaceText(t, tt, "Needs you")
	// The recorded transport cuts at one second; the first retry is one
	// second later. The application and the client must agree on that epoch.
	tt.Advance(860 * time.Millisecond)
	workspaceText(t, tt, "reconnecting in 1 s")
	workspaceText(t, tt, "Review the design · render-core · #3 · #2")
	tt.Advance(60 * time.Second)
	workspaceText(t, tt, "offline 1 m")
	workspaceText(t, tt, "Review the design · render-core · #3 · #2")
}

func TestWorkspaceMetricsBoardAndChart(t *testing.T) {
	tt, _ := mountWorkspaceDemo(t, client.DemoNormal, nil)
	workspaceClick(t, tt, "Projects")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "a path on the server")
	// The fourth Work row opens Metrics filtered to the visible project.
	workspacePress(tt, ui.KeyJ, ui.KeyJ, ui.KeyJ, ui.KeyEnter)
	tt.Advance(90 * time.Millisecond)
	workspaceText(t, tt, "render-core 3 charts")
	workspaceText(t, tt, "show all")
	if tt.HasText("notes-cli 1 chart") {
		t.Fatal("Project opened the unfiltered Metrics board")
	}
	workspaceText(t, tt, "pi.durable.phase.duration")
	workspacePress(tt, ui.KeyJ, ui.KeyJ, ui.KeyEnter)
	tt.Advance(90 * time.Millisecond)
	workspaceText(t, tt, "measurements")
	if _, ok := tt.Find("Metric plot"); !ok {
		t.Fatal("pinned metric did not open a rendered Chart")
	}
}
