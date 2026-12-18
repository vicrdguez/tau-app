package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

const startPrompt = "What do you want to work on?"

func startTester(t *testing.T, p local.Profile, dial func(client.Env) *client.Client) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: p, Dial: dial, Paired: workspaceMount, ReduceMotion: true})
	}, 1280, 800)
	t.Cleanup(tt.Close)
	return tt
}

func TestFK7StartEnterWritesNewlineAndReopensDraft(t *testing.T) {
	p, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	dial := func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) }
	tt := startTester(t, p, dial)
	tt.Advance(100 * time.Millisecond)
	if !tt.Focused(startPrompt) || !tt.HasText("render-core") || !tt.HasExactText("w1") {
		t.Fatalf("paired launch did not draw fixture Start in Insert: %v", tt.Texts())
	}
	tt.Type("first")
	tt.Key(0, ui.KeyEnter)
	tt.Type("second")
	tt.Advance(time.Second)
	assertStartDraft(t, server, "render-core", "first\nsecond")
	if tt.HasText("starting…") || tt.HasText("conversation may have been created") {
		t.Fatal("bare Enter attempted a create")
	}
	tt.Close()
	tt = startTester(t, p, dial)
	tt.Advance(100 * time.Millisecond)
	if !tt.Focused(startPrompt) {
		t.Fatalf("reopened draft did not get focus: %v", tt.Texts())
	}
	tt.Type(" again")
	assertStartDraft(t, server, "render-core", "first\nsecond again")
}

func TestFK10StartPickersPreserveCaretAndSendDrawnModel(t *testing.T) {
	tt, server, calls, release := startHTTP(t, "options render-core", `{"result":{"conversation":6}}`)
	tt.Type("draft")
	tt.Key(0, ui.KeyLeft)
	tt.Key(ui.Alt, ui.KeyP)
	startWait(t, tt, "project picker", func() bool { return tt.HasExactText("Choose a project") })
	tt.Type("notes-cli")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("!")
	assertStartDraft(t, server, "notes-cli", "draf!t")
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Alt, ui.KeyW)
	startWait(t, tt, "workflow picker", func() bool { return tt.HasExactText("Workflow or model") })
	tt.Type("claude-sonnet")
	tt.Key(0, ui.KeyEnter)
	startWait(t, tt, "thinking picker", func() bool { return tt.HasExactText("Thinking") })
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(ui.Super, ui.KeyEnter)
	got := nextStartCall(t, tt, calls)
	if got.name != "create" || got.body["project"] != "notes-cli" || got.body["model"] != "anthropic/claude-sonnet-4-5" || len(got.body) != 2 {
		t.Fatalf("create did not match the drawn model: %+v", got)
	}
	release()
	got = nextStartCall(t, tt, calls)
	if got.name != "input" || got.body["text"] != "draf!t" || got.body["conversation"] != float64(6) {
		t.Fatalf("input lost the draft or create result: %+v", got)
	}
}

func TestStartWorkflowChordKeepsFirstDrawnProject(t *testing.T) {
	profile, _, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	const normal = `{ mode = "n", ctx = "start", seq = "<M-w>", tui = "kitty", tui_alt = "<leader>pw" }`
	km, err := keys.Load([]byte(strings.Replace(string(design.Keymap), normal,
		`{ mode = "n", ctx = "start", seq = "<leader>pw" }, `+normal, 1)))
	if err != nil {
		t.Fatal(err)
	}
	var page *startPage
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: profile, Keys: km, ReduceMotion: true,
			Dial: func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) },
			Paired: func(s PairedSession) ShellOptions {
				page = newStartPage(s.Client, s.Model, s.Server.StartFile())
				return ShellOptions{Initial: Route{Kind: RouteStart}, Pages: Pages{Start: page.screen()}}
			}})
	}, 1280, 800)
	t.Cleanup(tt.Close)
	tt.Advance(150 * time.Millisecond)
	if !tt.Focused(startPrompt) || !tt.HasExactText("w1") {
		t.Fatal("Start did not draw render-core's workflow")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Type(" ")
	page.intent.Set(startSelection{Project: "notes-cli"})
	tt.Frame()
	if !tt.HasText("notes-cli") || tt.HasExactText("w1") {
		t.Fatal("Start did not redraw for the second project")
	}
	editorKeys(tt, "pw")
	if _, ok := tt.AccessByRole(ui.RoleButton, "w1"); !ok || !tt.Focused("Filter choices") {
		t.Fatalf("workflow chord did not open the first drawn project's picker: %v", tt.Texts())
	}
}

func TestStartTabIndentsInInsertAndTraversesInNormal(t *testing.T) {
	profile, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	tt := startTester(t, profile, func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) })
	tt.Advance(150 * time.Millisecond)
	tt.Type("draft")
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(startPrompt) {
		t.Fatal("Insert Tab left the draft")
	}
	assertStartDraft(t, server, "render-core", "draft\t")
	tt.Key(ui.Shift, ui.KeyTab)
	assertStartDraft(t, server, "render-core", "draft\t")
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyTab)
	if tt.Focused(startPrompt) {
		t.Fatal("unbound Normal Tab did not traverse native focus")
	}
	tt.Key(ui.Shift, ui.KeyTab)
	assertStartField(t, tt, "draft\t")
}

func TestStartControlClickRunsDrawnDraft(t *testing.T) {
	tt, server, calls, release := startHTTP(t, "options render-core", "")
	tt.Type("before")
	tt.Key(0, ui.KeyLeft)
	clickShell(t, tt, "Project: render-core")
	startWait(t, tt, "project picker", func() bool { return tt.Focused("Filter projects") })
	tt.Type("notes-cli")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("!")
	assertStartDraft(t, server, "notes-cli", "befor!e")
	clickShell(t, tt, "start")
	if got := nextStartCall(t, tt, calls); got.name != "create" || got.body["project"] != "notes-cli" || got.body["model"] != "anthropic/claude-sonnet-4-5" || len(got.body) != 2 {
		t.Fatalf("Start control did not use the drawn project and model: %+v", got)
	}
	if !tt.HasExactText("starting…") {
		t.Fatal("click did not freeze Start")
	}
	assertNoStartCall(t, tt, calls)
	release()
}

func TestStartWorkflowPickerKeepsEligibleProjectOrder(t *testing.T) {
	var fixture map[string]json.RawMessage
	var calls map[string]json.RawMessage
	if err := json.Unmarshal(design.Fixture, &fixture); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(fixture["calls"], &calls); err != nil {
		t.Fatal(err)
	}
	calls["projects"] = json.RawMessage(`{"result":{"items":[{"project":"render-core","extensions":["w2","websearch","gone","w1","unknown"],"missing":["gone"]}]}}`)
	calls["extensions"] = json.RawMessage(`{"result":{"items":[{"name":"w1","workflow":true},{"name":"websearch"},{"name":"w2","workflow":true},{"name":"gone","workflow":true},{"name":"unbound","workflow":true}]}}`)
	var err error
	fixture["calls"], err = json.Marshal(calls)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	p, _, _, err := client.DemoProfile(raw)
	if err != nil {
		t.Fatal(err)
	}
	tt := startTester(t, p, func(env client.Env) *client.Client { return client.Demo(raw, env) })
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Alt, ui.KeyW)
	startWait(t, tt, "workflow picker", func() bool { return tt.HasExactText("Workflow or model") })
	w2, ok2 := tt.AccessByRole(ui.RoleButton, "w2")
	w1, ok1 := tt.AccessByRole(ui.RoleButton, "w1")
	if !ok2 || !ok1 || w2.Bounds.Y >= w1.Bounds.Y {
		t.Fatalf("eligible workflows not drawn in project order: w2=%+v, w1=%+v", w2, w1)
	}
	for _, name := range []string{"gone", "websearch", "unknown", "unbound"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, name); ok {
			t.Errorf("picker offered ineligible workflow %q", name)
		}
	}
}

func TestFK11StartOptionsDiagnosticKeepsDraft(t *testing.T) {
	tt, server, calls, _ := startHTTP(t, "options render-core (reviewer model gone)", "")
	startWait(t, tt, "option error from the server", func() bool {
		return tt.HasText("options don't fit: reviewer") && tt.HasText("set its options")
	})
	tt.Type("keep this draft")
	tt.Key(ui.Super, ui.KeyEnter)
	startWait(t, tt, "the workflow option in Project", func() bool {
		return tt.HasText("reviewer") && tt.HasText("a path on the server")
	})
	assertStartDraft(t, server, "render-core", "keep this draft")
	if err := tt.Click("New"); err != nil {
		t.Fatal(err)
	}
	assertStartField(t, tt, "keep this draft")
	tt.Type("!")
	assertStartDraft(t, server, "render-core", "keep this draft!")
	assertNoStartCall(t, tt, calls)
	assertStartDiagnostics(t, tt)
}

func TestFC3StartEmptyDoublePressAndUnknown(t *testing.T) {
	tt, server, calls, release := startHTTP(t, "options render-core", "")
	tt.Type("   ")
	tt.Key(ui.Super, ui.KeyEnter)
	assertNoStartCall(t, tt, calls)
	tt.Type("keep this")
	tt.KeyRepeat(ui.Super, ui.KeyEnter)
	assertNoStartCall(t, tt, calls)
	tt.Key(ui.Super, ui.KeyEnter)
	if got := nextStartCall(t, tt, calls); got.name != "create" || got.body["project"] != "render-core" || got.body["workflow"] != "w1" {
		t.Fatalf("unexpected create: %+v", got)
	}
	if !tt.HasText("starting…") {
		t.Fatalf("no in-flight indication: %v", tt.Texts())
	}
	tt.Advance(50 * time.Millisecond)
	tt.Key(ui.Super, ui.KeyEnter)
	tt.KeyRepeat(ui.Super, ui.KeyEnter)
	tt.Key(ui.Alt, ui.KeyP)
	tt.SetClipboard("unchanged")
	tt.Key(0, ui.KeySpace)
	tt.Key(0, ui.KeyY)
	if got := tt.Clipboard(); got != "unchanged" {
		t.Errorf("frozen Start copied %q", got)
	}
	tt.Key(ui.Super, ui.KeyK)
	tt.Type("yank-clip")
	if row, ok := tt.AccessByRole(ui.RoleButton, "yank to clipboard"); !ok || !row.Disabled || !strings.Contains(row.Description, "starting…") {
		t.Errorf("frozen clipboard row should explain why it is disabled: %+v", row)
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.HasExactText("Commands") || tt.Clipboard() != "unchanged" {
		t.Errorf("frozen clipboard action did not stay disabled with its reason: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Type("must not leak into draft")
	assertStartDraft(t, server, "render-core", "   keep this")
	assertNoStartCall(t, tt, calls)
	release() // close without a decisive create reply
	startWait(t, tt, "unknown create outcome", func() bool { return tt.HasText("a conversation may have been created") })
	tt.Advance(25 * time.Second)
	assertNoStartCall(t, tt, calls)
	tt.Type(" again")
	assertStartDraft(t, server, "render-core", "   keep this again")
}

func TestFC3StartLateSuccessDoesNotStealSidebarFocus(t *testing.T) {
	tt, server, calls, release := startHTTP(t, "options render-core", `{"result":{"conversation":9}}`)
	tt.Type("late create")
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Super, ui.KeyEnter)
	if got := nextStartCall(t, tt, calls); got.name != "create" {
		t.Fatal(got)
	}
	tt.Key(ui.Ctrl, ui.KeyH)
	if tt.Focused(startPrompt) {
		t.Fatal("could not leave the composer while create was in flight")
	}
	release()
	if got := nextStartCall(t, tt, calls); got.name != "input" || got.body["text"] != "late create" {
		t.Fatal(got)
	}
	startWait(t, tt, "confirmed conversation in sidebar", func() bool { return tt.HasText("late create") })
	if tt.Focused(startPrompt) {
		t.Fatal("late result returned focus to the composer")
	}
	assertStartDraft(t, server, "", "")
}

func assertStartDraft(t *testing.T, server local.Server, project, want string) {
	t.Helper()
	raw, err := server.Read(local.Start)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		StartDraft *struct{ Project, Text string }
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if want == "" && doc.StartDraft == nil {
		return
	}
	if doc.StartDraft == nil || doc.StartDraft.Project != project || doc.StartDraft.Text != want {
		t.Fatalf("local.Start = %s; want project %q, text %q", raw, project, want)
	}
}

type startCall struct {
	name string
	body map[string]any
}

func startHTTP(t *testing.T, optionsKey, createReply string, projects ...string) (*ui.Tester, local.Server, <-chan startCall, func()) {
	t.Helper()
	var fixture struct{ Calls map[string]json.RawMessage }
	if err := json.Unmarshal(design.Fixture, &fixture); err != nil {
		t.Fatal(err)
	}
	calls := make(chan startCall, 8)
	create := make(chan struct{})
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		name := strings.TrimPrefix(r.URL.Path, "/v1/")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch name {
		case "":
			io.WriteString(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","projects","extensions","models","options","create","input"]}}`)
		case "inbox":
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"ops\":[[\"r\",{}]]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "create", "input":
			calls <- startCall{name, body}
			if name == "input" {
				io.WriteString(w, `{"result":{"submission":{"id":78}}}`)
				return
			}
			select {
			case <-create:
				io.WriteString(w, createReply)
			case <-r.Context().Done():
			}
		default:
			key := name
			switch {
			case name == "options" && body["project"] == "render-core":
				key = optionsKey
			case name == "projects" && len(projects) != 0:
				key = projects[0]
			}
			if raw := fixture.Calls[key]; raw != nil {
				w.Write(raw)
			} else {
				io.WriteString(w, `{"result":{"items":[]}}`)
			}
		}
	}))
	t.Cleanup(h.Close)
	p := local.Memory()
	server, err := p.Remember(h.URL, "laptop", "start-test-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Start, []byte(`{"lastProject":"render-core","lastWorkflow":{"render-core":{"workflow":"w1"},"notes-cli":{"model":"anthropic/claude-sonnet-4-5"}},"startDraft":null}`)); err != nil {
		t.Fatal(err)
	}
	posted := make(chan struct{}, 1)
	tt := startTester(t, p, func(env client.Env) *client.Client {
		post := env.Post
		env.Post = func(fn func()) {
			post(fn)
			select {
			case posted <- struct{}{}:
			default:
			}
		}
		return client.Dial(env)
	})
	// A project and workflow can draw before options or the first live
	// stream arrive. Wait for the chip's drawn, enabled shortcut instead.
	deadline := time.After(2 * time.Second)
	ready := func() bool {
		if !tt.Focused(startPrompt) || !tt.HasExactText("⌘⏎") {
			return false
		}
		enabled := func(label string) bool {
			button, ok := tt.AccessByRole(ui.RoleButton, label)
			return ok && !button.Disabled
		}
		if len(projects) != 0 {
			return tt.HasExactText("No projects yet") && enabled("bind a project")
		}
		return tt.HasExactText("w1") && tt.HasExactText("render-core") && (enabled("start") || enabled("set its options"))
	}
	for !ready() {
		select {
		case <-posted:
			tt.Frame()
		case <-deadline:
			t.Fatalf("waiting for the drawn Start shortcut: %v", tt.Texts())
		}
	}
	return tt, server, calls, func() { close(create) }
}

func nextStartCall(t *testing.T, tt *ui.Tester, calls <-chan startCall) startCall {
	t.Helper()
	startWait(t, tt, "start call", func() bool { return len(calls) != 0 })
	return <-calls
}

func assertNoStartCall(t *testing.T, tt *ui.Tester, calls <-chan startCall) {
	t.Helper()
	// Let posted HTTP activity reach the real client before looking for a call.
	for range 10 {
		time.Sleep(time.Millisecond)
		tt.Frame()
		select {
		case got := <-calls:
			t.Fatalf("unexpected %s: %+v", got.name, got.body)
		default:
		}
	}
}

func startWait(t *testing.T, tt *ui.Tester, what string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("waiting for %s: %v", what, tt.Texts())
		}
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
}
