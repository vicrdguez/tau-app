package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
)

func TestStartSetupBindAndReturn(t *testing.T) {
	tt, server, calls, _ := startHTTP(t, "options render-core", "", "projects (first run)")
	startWait(t, tt, "no projects and the Bind action", func() bool { return tt.HasText("No projects yet") && tt.HasText("bind a project") })
	tt.Type("keep me")
	tt.Key(ui.Super, ui.KeyEnter)
	if !tt.Focused("name") || !tt.HasExactText("Bind a project") {
		t.Fatalf("Start did not open real Bind: %q", tt.Texts())
	}
	tt.Type("scratch")
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("working directory") {
		t.Fatal("Bind did not move to the server path")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape) // permit New if returning focus resumed Insert
	if err := tt.Click("New"); err != nil {
		t.Fatal(err)
	}
	assertStartField(t, tt, "keep me")
	tt.Key(0, ui.KeyEnd)
	tt.Type("!")
	assertStartField(t, tt, "keep me!")
	assertStartDraft(t, server, "", "keep me!")
	assertNoStartCall(t, tt, calls)
	assertStartDiagnostics(t, tt)
}

func TestStartEmptyNewAndCreateReturn(t *testing.T) {
	profile, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	tt := startTester(t, profile, func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) })
	tt.Advance(150 * time.Millisecond)
	assertStartField(t, tt, "")
	for _, site := range tt.OwnedWrites() {
		t.Errorf("initial Start mount wrote during owned evaluation: %s", site)
	}
	tt.Key(ui.Super, ui.KeyEnter) // empty: stay in Start
	tt.Key(0, ui.KeyEscape)       // New is a Normal command
	if err := tt.Click("New"); err != nil {
		t.Fatal(err)
	}
	assertStartField(t, tt, "")
	// This fixture has an exact recorded create and first input, which
	// must appear in the actual Conversation, not just in a sidebar label.
	const text = "Design a `--since <entry>` flag for `tau export --events`, so an export can resume where the last one stopped."
	tt.Type(text)
	tt.Key(ui.Super, ui.KeyEnter)
	for range 8 {
		tt.Advance(150 * time.Millisecond)
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Composer"); !ok || !tt.HasText("so an export can resume where the last one stopped.") {
		t.Fatalf("create did not open the actual Conversation and first input: %q", tt.Texts())
	}
	if err := tt.Click("New"); err != nil {
		t.Fatal(err)
	}
	assertStartField(t, tt, "")
	tt.Type("第二🙂")
	assertStartField(t, tt, "第二🙂")
	assertStartDraft(t, server, "render-core", "第二🙂")
	assertStartDiagnostics(t, tt)
}

func assertStartDiagnostics(t *testing.T, tt *ui.Tester) {
	t.Helper()
	// Other mounted owners have their own diagnostic regressions. Don't
	// hide their diagnostics, or expand this test into a workspace audit.
	for kind, sites := range map[string][]string{
		"owned write": tt.OwnedWrites(), "untracked read": tt.Untracked(), "static effect": tt.StaticEffects(),
	} {
		t.Logf("native tester %s sites: %v", kind, sites)
		for _, site := range sites {
			if strings.Contains(site, "/go/internal/app/start") {
				t.Errorf("Start %s: %s", kind, site)
			}
		}
	}
}
