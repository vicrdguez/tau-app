package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

func TestDemoDocumentsReopenDesktop(t *testing.T) {
	tt, _ := mountWorkspaceDemo(t, client.DemoNormal, nil)
	desktopDraftValue(t, tt, startPrompt, "")
	workspaceText(t, tt, "Project: render-core")
	workspaceText(t, tt, "w1 workflow")

	// Inspect the seeded sidebar before navigating to anything that might
	// add those same items. Visit its saved conversation and composer.
	workspaceText(t, tt, "Hide sidebar")
	var previousY float32
	for _, label := range []string{"Open items for notes-cli", "Open items for render-core", "Open items for forecasts"} {
		r, ok := tt.Find(label)
		if !ok || r.Y <= previousY {
			t.Fatalf("missing or out-of-order workspace group %q: %v", label, tt.Texts())
		}
		previousY = r.Y
	}
	openDemoDraftConversation(t, tt)
	desktopDraftValue(t, tt, "Composer", "")

	// Enter follows the saved Places cursor rather than a row selected by
	// the test. Home also uses its separately saved since-you-left base.
	workspaceClick(t, tt, "Home")
	workspaceText(t, tt, "away 4 h 10 m")
	workspaceText(t, tt, "3 new for you")
	workspaceText(t, tt, "Failed 4")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "Your notes · 3 · not sent")
	for _, text := range []string{
		"Reported where? Say what the command prints.",
		"Measure it on the render-core store before you build.",
		"Close. Answer the two notes and I'll approve.",
	} {
		workspaceText(t, tt, text)
	}
	workspaceClick(t, tt, "Conversations")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "Design a retention policy for the event log")

	workspaceClick(t, tt, "Metrics")
	tt.Advance(90 * time.Millisecond)
	for _, text := range []string{"render-core 3 charts", "notes-cli 1 chart", "forecasts 1 chart", "by model · kind output", "pi.ai.cost", "phase implement", "pi.durable.tasks.active"} {
		workspaceText(t, tt, text)
	}
}

func TestDemoDocumentsDesktopComposerLegacyAndUnreadable(t *testing.T) {
	for _, tc := range []struct {
		name, stored, initial string
	}{
		{"legacy string", `{"notes-cli/4":"keep this desktop draft"}`, "keep this desktop draft"},
		{"unreadable value", `{"notes-cli/4":17}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile, server, _, err := client.DemoProfile(design.Fixture)
			if err != nil {
				t.Fatal(err)
			}
			if err := server.Write(local.ComposerDrafts, []byte(tc.stored)); err != nil {
				t.Fatal(err)
			}
			tt := startTester(t, profile, func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) })
			tt.Advance(150 * time.Millisecond)
			openDemoDraftConversation(t, tt)
			desktopDraftValue(t, tt, "Composer", tc.initial)
			workspacePress(tt, ui.KeyI)
			tt.Type("!")
			tt.Frame()
			desktopDraftValue(t, tt, "Composer", tc.initial+"!")
			if tc.initial == "" {
				workspaceText(t, tt, "Could not save composer draft")
				if got, err := server.Read(local.ComposerDrafts); err != nil || string(got) != tc.stored {
					t.Fatalf("unreadable draft changed: %q (%v)", got, err)
				}
			}
		})
	}
}

func TestDemoDocumentsDesktopSaveFailurePolicies(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
	dir := filepath.Join(root, "profile")
	profile, err := local.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := profile.Remember("https://example.test", "draft-test", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Workspace, []byte(`{"sidebarVisible":true,"groups":[]}`)); err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Places, []byte(`{"conversations":{"cursor":"conversation render-core/7"}}`)); err != nil {
		t.Fatal(err)
	}
	tt := startTester(t, profile, func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) })
	tt.Advance(150 * time.Millisecond)
	workspaceClick(t, tt, "Conversations")

	// Interfere only after the stores have read usable documents. A directory
	// at the file path makes saving fail even if the test runs as root.
	for _, doc := range []local.Document{local.Workspace, local.Places} {
		paths, err := filepath.Glob(filepath.Join(dir, "servers", "*", string(doc)))
		if err != nil || len(paths) != 1 {
			t.Fatalf("locate %s: %v (%v)", doc, paths, err)
		}
		if err := os.Rename(paths[0], paths[0]+".original"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(paths[0], 0700); err != nil {
			t.Fatal(err)
		}
	}
	workspacePress(tt, ui.KeySpace, ui.KeyP, ui.KeyF)
	tt.Type("notes-cli")
	workspacePress(tt, ui.KeyEnter)
	workspaceText(t, tt, "Could not save places.json")
	// The failed filter must not replace the old place/cursor. Enter still
	// opens the render-core reader, not a notes-cli conversation.
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "Design a retention policy for the event log")

	workspaceClick(t, tt, "Hide sidebar")
	workspaceText(t, tt, "Could not save this device’s workspace.json.")
	workspaceText(t, tt, "Show sidebar") // unlike Places, Workspace keeps the in-memory change
}

func openDemoDraftConversation(t *testing.T, tt *ui.Tester) {
	t.Helper()
	workspaceClick(t, tt, "Port the config loader from JSON to TOML. Keep reading notes.json for one release and warn when it is used. #4")
	tt.Advance(80 * time.Millisecond)
}

func desktopDraftValue(t *testing.T, tt *ui.Tester, label, want string) {
	t.Helper()
	field, ok := tt.AccessByRole(ui.RoleTextField, label)
	if !ok || field.Value != want {
		t.Fatalf("%s = %q, want %q (found %t); screen: %v", label, field.Value, want, ok, tt.Texts())
	}
}
