package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
)

func TestFA9MountedFaultAppearsInHomeFaultsAndSidebar(t *testing.T) {
	const id = "w1:6:design#1"
	fixture := catalogueFixture(t, func(f map[string]any) {
		saved := f["local"].(map[string]any)["openItems"].(map[string]any)
		group := saved["groups"].([]any)[1].(map[string]any)
		group["items"] = append(group["items"].([]any), map[string]any{"kind": "decision", "id": id})
	})
	tt := catalogueMount(t, fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = Route{Kind: RouteFaults} })
	tt.Advance(160 * time.Millisecond)
	workspaceText(t, tt, "w1.design_answer")
	workspaceText(t, tt, "after "+id)
	workspaceText(t, tt, "index.lock")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "faulted")
	row, ok := tt.AccessByRole(ui.RoleButton, "Review the design #1")
	if !ok || row.Description != "failed" {
		t.Fatalf("faulted continuation needs the corresponding Sidebar state: %+v", row)
	}
	r := catalogueRect(row.Bounds)
	r.Min.X = r.Max.X - 12 // the mark has its own slot after the label and number
	img := tt.Image()
	ink := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			// The small glyph is antialiased; unused slot pixels are
			// neutral. The failure mark has more red than green and blue.
			p := img.RGBAAt(x, y)
			if int(p.R)-int(p.G) > 30 && int(p.R)-int(p.B) > 15 {
				ink++
			}
		}
	}
	if ink < 4 {
		t.Fatalf("the failed Sidebar slot has %d pixels of failure ink", ink)
	}
	workspaceClick(t, tt, "Home")
	workspaceText(t, tt, "Failed 4")
	workspaceText(t, tt, "after "+id)
}

func TestFK10StartFromNotesConversationUsesItsProjectAndRecordedCreate(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) {
		o.Initial = Route{Kind: RouteConversation, Conversation: convFixtureRunning}
	})
	tt.Advance(160 * time.Millisecond)
	workspacePress(tt, ui.KeySpace, ui.KeyC, ui.KeyN)
	project, ok := tt.AccessByRole(ui.RoleButton, "Project: notes-cli")
	if !tt.Focused(startPrompt) || !ok || !catalogueRect(project.Bounds).In(catalogueRect(convBounds(t, tt, "Stage"))) || !tt.HasExactText("bare agent, claude-sonnet-4-5") {
		t.Fatalf("starting from notes-cli didn't draw its project and remembered bare model: %q", tt.Texts())
	}
	const draft = "Ship the notes CLI change."
	tt.Type(draft)
	tt.Key(ui.Super, ui.KeyEnter)
	tt.Advance(120 * time.Millisecond)
	// Only the recorded notes-cli bare create yields #6. The recorded
	// w1 render-core route would give #9, under a different project.
	stageHeader := catalogueRect(convBounds(t, tt, "Stage header"))
	if !catalogueRect(convBounds(t, tt, "#6")).In(stageHeader) || !catalogueRect(convBounds(t, tt, "notes-cli")).In(stageHeader) {
		t.Fatalf("create result didn't arrive in the notes-cli/#6 breadcrumb: %q", tt.Texts())
	}
	sidebar := catalogueRect(convBounds(t, tt, "Sidebar"))
	row, ok := tt.AccessByRole(ui.RoleButton, draft+" #6")
	if !ok || !catalogueRect(row.Bounds).In(sidebar) {
		t.Fatalf("created conversation didn't gain its labeled open item: %+v", row)
	}
}

func TestFK10UndrawnProjectPollCannotRedirectStart(t *testing.T) {
	profile, server, epoch, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	var session PairedSession
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: profile, ReduceMotion: true, demoEpoch: epoch, Paired: func(s PairedSession) ShellOptions {
			session = s
			return workspaceMount(s)
		}, Dial: func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) }})
	}, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Advance(160 * time.Millisecond)
	const draft = "Keep the project I was shown."
	tt.Type(draft)
	workspaceText(t, tt, "Project: render-core")
	workspaceText(t, tt, "⌘⏎")
	// A project poll arrives after the last paint. Leave other real
	// projects available, but remove the one named by the drawn line.
	session.Model.Update(func(m *client.Model) {
		m.Projects = slices.DeleteFunc(slices.Clone(m.Projects), func(p client.Project) bool { return p.ID == "render-core" })
	})
	tt.Key(ui.Super, ui.KeyEnter)
	workspaceText(t, tt, "Start selection changed · check the start line")
	tt.Advance(120 * time.Millisecond)
	assertStartDraft(t, server, "render-core", draft)
	if slices.ContainsFunc(session.Model.Peek().Outbox, func(p client.Pending) bool { return p.Kind == "create" }) {
		t.Fatal("an unseen project selection sent a create")
	}
}

func TestFK11RecordedCreateRefusalKeepsNativeDraft(t *testing.T) {
	var f struct {
		Refusals map[string]struct{ Reply json.RawMessage }
	}
	if err := json.Unmarshal(design.Fixture, &f); err != nil {
		t.Fatal(err)
	}
	refusal := f.Refusals["options_invalid (create w1 in render-core, a model the server no longer has)"].Reply
	if len(refusal) == 0 {
		t.Fatal("recorded create refusal missing")
	}
	tt, server, calls, release := startHTTP(t, "options render-core", string(refusal))
	const draft = "Do not discard the text if the reviewer model disappeared."
	tt.Type(draft)
	tt.Key(ui.Super, ui.KeyEnter)
	if got := nextStartCall(t, tt, calls); got.name != "create" || got.body["project"] != "render-core" || got.body["workflow"] != "w1" {
		t.Fatalf("expected the create selected on the Start line: %+v", got)
	}
	release()
	startWait(t, tt, "project options after recorded refusal", func() bool {
		return tt.HasExactText("Options · w1") && tt.HasExactText("reviewer") && !tt.HasText("starting…")
	})
	assertStartDraft(t, server, "render-core", draft)
	workspacePress(tt, ui.KeySpace, ui.KeyC, ui.KeyN)
	startWait(t, tt, "return to the kept Start draft", func() bool { return tt.Focused(startPrompt) })
	workspaceText(t, tt, "w1 can't start: its options are not all set or don't fit")
	field, ok := tt.AccessByRole(ui.RoleTextField, startPrompt)
	if !ok || field.Value != draft {
		t.Fatalf("refusal replaced the draft: %+v", field)
	}
	assertStartDraft(t, server, "render-core", draft)
	assertNoStartCall(t, tt, calls)
}

func TestFC10MountedServerNeverPrintsStoredToken(t *testing.T) {
	tt, server := mountWorkspaceDemo(t, client.DemoNormal, nil)
	secret, err := server.Token()
	if err != nil || secret == "" {
		t.Fatal("fixture must contain a paired token")
	}
	workspaceClick(t, tt, "Home")
	workspacePress(tt, ui.KeySpace, ui.KeyO, ui.KeyS)
	tt.Advance(100 * time.Millisecond)
	workspaceText(t, tt, "SERVER")
	workspaceText(t, tt, server.URL())
	workspaceText(t, tt, server.Device())
	for _, got := range tt.Texts() {
		if strings.Contains(got, secret) {
			t.Fatalf("Server float contains the stored token")
		}
	}
	for _, got := range tt.AccessAll() {
		if strings.Contains(got.Name, secret) || strings.Contains(got.Description, secret) || strings.Contains(got.Value, secret) {
			t.Fatalf("Server float exposes the token through accessibility")
		}
	}
}
