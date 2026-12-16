package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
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

const recordedStartInput = "Design a `--since <entry>` flag for `tau export --events`, so an export can resume where the last one stopped."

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
	// Stock Demo has no open frame for #9; the receipt carries the first input.
	tt.Type(recordedStartInput)
	tt.Key(ui.Super, ui.KeyEnter)
	for range 8 {
		tt.Advance(150 * time.Millisecond)
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Composer"); !ok ||
		!tt.HasExactText("send · accepted · awaiting placement") || !tt.HasExactText(strings.ReplaceAll(recordedStartInput, "`", "")) {
		t.Fatal("create did not show the first input while waiting for a conversation snapshot")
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

func TestStartPlacedFirstInputOnlyInTranscript(t *testing.T) {
	// Keep the recorded create/input replies, but add a first frame with the
	// input already in a running conversation and no items in the queue.
	fixture := catalogueFixture(t, func(f map[string]any) {
		f["streams"].(map[string]any)["open render-core #9"] = json.RawMessage(fmt.Sprintf(`{
			"request":{"project":"render-core","conversation":9},
			"first":{"ops":[["r",{
				"conversation":{"id":9},
				"entries":[{"id":42,"conversationId":9,"kind":"pi.user","model":[{"role":"user","content":%q,"timestamp":1794674400000}]}],
				"docs":{
					"pi.live":{"run":{"taskId":2,"inputs":[78],"turns":1,"first":42},"tools":[{"taskId":8,"callId":"toolu_01","name":"codemode","status":"running"}]},
					"pi.inbox":{"items":[]}
				}
			}]]}
		}`, recordedStartInput))
	})
	profile, _, _, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	tt := startTester(t, profile, func(env client.Env) *client.Client { return client.Demo(fixture, env) })
	tt.Advance(150 * time.Millisecond)
	tt.Type(recordedStartInput)
	tt.Key(ui.Super, ui.KeyEnter)
	tt.Advance(1200 * time.Millisecond)
	if !tt.HasText("running codemode") {
		t.Fatal("first snapshot did not show the running tool")
	}
	assertPlacedInput(t, tt, "send", recordedStartInput)
	tt.Advance(31 * time.Second)
	assertPlacedInput(t, tt, "send", recordedStartInput)
	workspaceKeys(tt, ui.KeySpace, ui.KeyR, ui.KeyU)
	tt.Advance(150 * time.Millisecond)
	if err := tt.Click("input · render-core #9"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Shift, ui.KeyK)
	if !tt.HasExactText("done\n" + recordedStartInput) {
		t.Error("Outbox did not show the completed first input receipt")
	}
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
			if strings.Contains(site, "/internal/app/start") {
				t.Errorf("Start %s: %s", kind, site)
			}
		}
	}
}
