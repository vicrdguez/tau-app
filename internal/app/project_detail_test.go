package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
	"tau/internal/projectopts"
)

const testProject client.ProjectID = "render-core"

func projectMount(t *testing.T, m *ui.Store[client.Model], s local.Server, fixture []byte, initial RouteKind) (*ui.Tester, *App, *ProjectDetail) {
	t.Helper()
	var a *App
	var p *ProjectDetail
	var call *client.Client
	tt := ui.NewTester(func() {
		ctx := ui.Current()
		if fixture != nil {
			call = client.Demo(fixture, client.Env{Local: s, Commit: m.Update, Now: ctx.Now,
				After: func(d time.Duration, f func()) func() { return ctx.After(max(d, 35*time.Millisecond), f) },
				Post:  ctx.Post})
			ui.OnCleanup(call.Close)
		}
		p = NewProjectDetail(ProjectDetailOptions{Client: call, Model: m, Drafts: s.ProjectOptionsFile()})
		home := Screen{Ctx: keys.List, View: func(*App, Route) { ui.Text("Needs you") }}
		a = Mount(ShellOptions{Model: m, Keys: defaultEditorKeys(), ReduceMotion: true,
			Initial: Route{Kind: initial, Project: testProject}, Pages: Pages{Project: p.ProjectScreen(), Home: home},
			Global: p.ProjectHandlers(), BottomRight: p.BottomDrafts})
	}, 1180, 960)
	t.Cleanup(tt.Close)
	if fixture != nil {
		for range 5 {
			tt.Advance(40 * time.Millisecond)
		}
	}
	return tt, a, p
}

func projectKey(tt *ui.Tester, seq ...ui.Key) {
	for _, key := range seq {
		tt.Key(0, key)
	}
}

func projectText(t *testing.T, tt *ui.Tester, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !tt.HasText(text) {
			t.Fatalf("missing %q in %q", text, tt.Texts())
		}
	}
}

func TestFM3ProjectWorkWaitsForReceiptsAndSurvivesDisappearance(t *testing.T) {
	m := ui.NewStore(client.Model{ProjectsAt: client.Stamp{Present: true}, Projects: []client.Project{{ID: testProject, Workdir: "/server/nonexistent", Extensions: []client.ProjectExtension{{ID: "previous", Missing: true}}}}})
	tt, a, _ := projectMount(t, m, local.Server{}, nil, RouteProject)
	projectText(t, tt, "/server/nonexistent", "a path on the server", "missing on the server", "not received")
	m.Update(func(m *client.Model) {
		m.Projects = slices.Clone(m.Projects)
		m.Projects[0].ConversationsAt = client.Stamp{Present: true}
		m.Projects[0].FaultsAt = client.Stamp{Present: true}
		m.Projects[0].Faults = []client.Fault{{Task: 2}}
		m.InboxAt = client.Stamp{Present: true}
		m.Inbox = []client.Decision{{Ref: client.DecisionRef{Project: testProject, ID: "w1:x#1"}, Status: "open"}}
		m.Conversations = []client.ConvRow{
			{Ref: client.ConvRef{Project: testProject, ID: 1}, State: client.Failed},
			{Ref: client.ConvRef{Project: testProject, ID: 2}, State: client.Running},
			{Ref: client.ConvRef{Project: "another", ID: 2}, State: client.Running},
		}
	})
	tt.Frame()
	projectText(t, tt, "2 · 1 running · 1 failed")
	m.Update(func(m *client.Model) { m.Projects = nil })
	tt.Frame()
	projectText(t, tt, "render-core", "gone from the server")
	if a.Route().Project != testProject {
		t.Fatal("poll navigated away")
	}
}

func TestFK12BindNativeFocusValidationAndAbandon(t *testing.T) {
	m := ui.NewStore(client.Model{Link: client.Link{State: client.Offline}})
	tt, _, _ := projectMount(t, m, local.Server{}, nil, RouteHome)
	projectKey(tt, ui.KeySpace, ui.KeyP, ui.KeyB)
	projectText(t, tt, "Bind a project", "INSERT", "next", "cancel", "a path on the server")
	tt.Type("wrong NAME")
	projectKey(tt, ui.KeyTab, ui.KeyTab)
	projectText(t, tt, "COMMAND", "toggle", "bind")
	projectKey(tt, ui.KeyEnter)
	projectText(t, tt, "INSERT", "Use 1–63 lowercase")
	projectKey(tt, ui.KeyEscape)
	projectText(t, tt, "COMMAND")
	projectKey(tt, ui.KeyEscape)
	if tt.HasText("Bind a project") || len(m.Peek().Outbox) != 0 {
		t.Fatalf("abandoned bind remains or sent a write: %q", tt.Texts())
	}
}

func TestFK11ProjectOpensAtFirstSchemaErrorAndUsesPinnedField(t *testing.T) {
	fields := []client.Option{
		{Key: client.OptionKey{Extension: "w1", Name: "first"}, Type: "boolean"},
		{Key: client.OptionKey{Extension: "w1", Name: "needs/value"}, Type: "string", Required: true},
		{Key: client.OptionKey{Extension: "w1", Name: "zebra"}, Type: "string", Required: true, Default: client.Scalar{Kind: client.StringScalar, Text: "main"}},
	}
	m := ui.NewStore(client.Model{Projects: []client.Project{{ID: testProject, Options: fields, OptionsAt: client.Stamp{Present: true}, OptionErrors: []client.OptionError{
		{Extension: "w1", Problem: client.Problem{Path: "/needs~1value", Message: "missing", Keyword: "required"}},
	}}}})
	_, s, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	tt, a, p := projectMount(t, m, s, nil, RouteHome)
	p.OpenOptions(a, testProject, true)
	tt.Frame()
	projectText(t, tt, "required", "default main")
	if a.Target(StageRegion).Option != fields[1].Key {
		t.Fatalf("wrong initial field: %+v", a.Target(StageRegion))
	}
	projectKey(tt, ui.KeyD)
	a.SetTarget(StageRegion, Target{Project: testProject, Option: fields[0].Key})
	tt.Frame()
	projectKey(tt, ui.KeyD)
	projectText(t, tt, "1 not saved")
	raw, err := s.Read(local.ProjectOptions)
	if err != nil || !strings.Contains(string(raw), "needs/value") || strings.Contains(string(raw), "first") {
		t.Fatalf("reset did not belong to the first drawn field: %s %v", raw, err)
	}
}

func TestFK11ProjectOpensExactFieldInTheBlockedWorkflow(t *testing.T) {
	first := client.OptionKey{Extension: "w1", Name: "model"}
	second := client.OptionKey{Extension: "w2", Name: "model"}
	m := ui.NewStore(client.Model{Projects: []client.Project{{ID: testProject, OptionsAt: client.Stamp{Present: true}, Options: []client.Option{
		{Key: first, Required: true, Format: "model"}, {Key: second, Required: true, Format: "model"},
	}}}})
	tt, a, p := projectMount(t, m, local.Server{}, nil, RouteHome)
	p.OpenOptionsAt(a, testProject, second)
	tt.Frame()
	if a.Target(StageRegion).Option != second {
		t.Fatalf("landed in the wrong workflow: %+v", a.Target(StageRegion))
	}
}

func TestProjectOptionTypedInput(t *testing.T) {
	for _, tc := range []struct {
		typ, text string
		want      client.Scalar
		valid     bool
	}{
		{"integer", "9007199254740993", client.Scalar{Kind: client.NumberScalar, Number: "9007199254740993"}, true},
		{"integer", "0.5", client.Scalar{}, false},
		{"number", "1.01e-25", client.Scalar{Kind: client.NumberScalar, Number: "1.01e-25"}, true},
		{"number", "NaN", client.Scalar{}, false},
		{"string", "", client.Scalar{Kind: client.StringScalar}, true},
	} {
		t.Run(tc.typ+"/"+tc.text, func(t *testing.T) {
			got, problem := projectopts.ParseInput(client.Option{Type: tc.typ}, tc.text)
			if got != tc.want || (problem == "") != tc.valid {
				t.Fatalf("got %+v / %q, want %+v / valid=%t", got, problem, tc.want, tc.valid)
			}
		})
	}
}

// Extend a real Demo recording with responses for the exact typed patches and
// checklist bodies used here. Demo matches the request, not just the call name.
func projectFixture(t *testing.T, records map[string]json.RawMessage) []byte {
	t.Helper()
	var root map[string]json.RawMessage
	var calls map[string]json.RawMessage
	if err := json.Unmarshal(design.Fixture, &root); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(root["calls"], &calls); err != nil {
		t.Fatal(err)
	}
	for k, v := range records {
		calls[k] = v
	}
	root["calls"], _ = json.Marshal(calls)
	out, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFC12OptionDraftsFollowOwnDoneOrRefusedReceipt(t *testing.T) {
	fixture := projectFixture(t, map[string]json.RawMessage{
		"setOptions app project reset":   json.RawMessage(`{"request":{"project":"render-core","extension":"w1","patch":{"designer":null}},"result":{"value":{"implementer":"anthropic/claude-sonnet-4-5","reviewer":"anthropic/claude-haiku-4-5"}}}`),
		"setOptions app project refusal": json.RawMessage(`{"request":{"project":"render-core","extension":"w1","patch":{"reviewer":null}},"refused":{"code":"bad_options","message":"The options of w1 do not fit.","errors":[{"path":"/reviewer","keyword":"required","message":"test receipt field error"}]}}`),
	})
	_, s, _, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	m := ui.NewStore(client.Model{})
	tt, a, p := projectMount(t, m, s, fixture, RouteProject)
	reset := func(name string) {
		a.SetTarget(StageRegion, Target{Project: testProject, Option: client.OptionKey{Extension: "w1", Name: name}})
		tt.Frame()
		projectKey(tt, ui.KeyD, ui.KeyD)
		projectText(t, tt, "1 not saved")
		projectKey(tt, ui.KeySpace, ui.KeyM, ui.KeyS)
	}
	reset("designer")
	if p.DraftCount(a) != 1 {
		t.Fatalf("cleared on Send instead of on receipt: %q", tt.Texts())
	}
	// Advance through the receipt, not through the later options renewal.
	tt.Advance(20 * time.Millisecond)
	pr, _ := projectByID(m.Peek(), testProject)
	designer, _ := projectopts.FindField(pr, client.OptionKey{Extension: "w1", Name: "designer"})
	if designer.Value.Kind != client.MissingScalar {
		t.Fatalf("the accepted reset did not project the reply: %+v", designer.Value)
	}
	if p.DraftCount(a) != 0 {
		t.Fatalf("success did not clear own drafts: %q", tt.Texts())
	}
	reset("reviewer")
	for range 3 {
		tt.Advance(40 * time.Millisecond)
	}
	projectText(t, tt, "test receipt field error", "1 not saved", "The options of w1 do not fit.")
	raw, err := s.Read(local.ProjectOptions)
	if err != nil || !strings.Contains(string(raw), "reviewer") || strings.Contains(string(raw), "designer") {
		t.Fatalf("wrong persisted drafts: %s %v", raw, err)
	}
	a.Show(Route{Kind: RouteHome})
	a.Show(Route{Kind: RouteProject, Project: testProject})
	tt.Frame()
	projectText(t, tt, "1 not saved")
	// A new controller with the same server documents is a reopened session.
	reopened, _, _ := projectMount(t, m, s, nil, RouteProject)
	projectText(t, reopened, "1 not saved")
}

func TestProjectLateOptionReceiptKeepsIdenticalNewerEdit(t *testing.T) {
	fixture := projectFixture(t, map[string]json.RawMessage{
		"setOptions delayed pair": json.RawMessage(`{"request":{"project":"render-core","extension":"w1","patch":{"designer":null,"reviewer":null}},"result":{"value":{"implementer":"anthropic/claude-sonnet-4-5"}}}`),
	})
	_, s, _, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	m := ui.NewStore(client.Model{})
	tt, a, p := projectMount(t, m, s, fixture, RouteProject)
	reset := func(name string) {
		a.SetTarget(StageRegion, Target{Project: testProject, Option: client.OptionKey{Extension: "w1", Name: name}})
		tt.Frame()
		projectKey(tt, ui.KeyD, ui.KeyD)
	}
	reset("designer")
	reset("reviewer")
	projectKey(tt, ui.KeySpace, ui.KeyM, ui.KeyS)
	projectText(t, tt, "saving…", "2 not saved")
	// Invoke the reset and save handlers without advancing the test clock.
	// This is a new revision, even though the typed value is still null.
	p.resetOption(a, Run{Target: Target{Project: testProject, Option: client.OptionKey{Extension: "w1", Name: "designer"}}})
	p.saveOptions(a, Run{Route: a.Route()})
	writes := func() []client.Pending {
		return slices.DeleteFunc(slices.Clone(m.Peek().Outbox), func(row client.Pending) bool { return row.Kind != "setOptions" })
	}
	if rows := writes(); len(rows) != 1 || rows[0].State != client.WriteSending {
		t.Fatal("the initial patch must still be in flight, with no second write sent")
	}
	// The sent patch still completes while the Project page isn't mounted.
	a.Show(Route{Kind: RouteHome})
	tt.Advance(40 * time.Millisecond)
	if rows := writes(); len(rows) != 1 || rows[0].State != client.WriteDone {
		t.Fatal("want one accepted two-field patch")
	}
	requireIdentityDoc(t, s, local.ProjectOptions, `{"drafts":[{"project":"render-core","extension":"w1","key":"designer","value":{"Kind":1,"Text":"","Bool":false,"Number":""}}]}`)
	a.Show(Route{Kind: RouteProject, Project: testProject})
	tt.Frame()
	projectText(t, tt, "1 not saved")
}

func TestProjectOptionSchemaDriftToSecret(t *testing.T) {
	const canary = "previously-plain-879"
	s := placeServer(t)
	token := client.Option{Key: client.OptionKey{Extension: "w1", Name: "token"}, Type: "string"}
	branch := client.Option{Key: client.OptionKey{Extension: "w1", Name: "branch"}, Type: "string"}
	m := ui.NewStore(client.Model{Projects: []client.Project{{ID: testProject, Options: []client.Option{token, branch}}}})
	tt, a, p := projectMount(t, m, s, nil, RouteProject)
	projectSearch(tt, false, "token")
	projectKey(tt, ui.KeyI)
	tt.Type(canary)
	projectKey(tt, ui.KeyEnter)
	projectText(t, tt, canary, "1 not saved")
	plainDoc, err := s.Read(local.ProjectOptions)
	if err != nil || !strings.Contains(string(plainDoc), canary) {
		t.Fatalf("plain draft was not persisted: %s, %v", plainDoc, err)
	}

	token.Format = "secret"
	m.Update(func(m *client.Model) {
		m.Projects = []client.Project{{ID: testProject, Options: []client.Option{token, branch}}}
	})
	tt.Frame()
	if !tt.HasExactText("not set") || tt.HasText(canary) {
		t.Fatal("draft from the old plain schema was not masked")
	}
	projectSearch(tt, false, canary)
	projectText(t, tt, "No matching rows.")
	projectSearch(tt, false, "token")
	projectKey(tt, ui.KeyI)
	if field := tt.TextInputState(); !field.Active || field.Text != "" {
		t.Fatal("replacement secret editor did not start empty")
	}
	projectKey(tt, ui.KeyEscape)
	p.saveOptions(a, Run{Route: Route{Kind: RouteProject, Project: testProject}})
	projectText(t, tt, "no longer available", "1 not saved")

	projectSearch(tt, false, "branch")
	projectKey(tt, ui.KeyD, ui.KeyD)
	projectText(t, tt, "2 not saved")
	requireIdentityDoc(t, s, local.ProjectOptions, `{"drafts":[{"project":"render-core","extension":"w1","key":"branch","value":{"Kind":1,"Text":"","Bool":false,"Number":""}}]}`)
}

func TestProjectNativeOptionEditorsRoundTripOneTypedPatchPerExtension(t *testing.T) {
	fixture := projectFixture(t, map[string]json.RawMessage{
		"options render-core":      json.RawMessage(`{"result":{"items":[{"extension":"w1","schema":{"properties":{"model":{"type":"string","format":"model","default":"openai/gpt-5.1:high"},"flag":{"type":"boolean","default":true},"amount":{"type":"number"},"base":{"type":"string"},"opaque":{"type":"object"}}},"value":{"opaque":{"flag":true}},"errors":[]},{"extension":"websearch","schema":{"properties":{"provider":{"enum":["exa","tavily"]},"token":{"type":"string","format":"secret"}}},"value":{"token":true},"errors":[]}]}}`),
		"setOptions native typed":  json.RawMessage(`{"request":{"project":"render-core","extension":"w1","patch":{"model":"anthropic/claude-sonnet-4-5:medium","flag":false,"amount":2.75,"base":"work"}},"result":{"value":{"model":"anthropic/claude-sonnet-4-5:medium","flag":false,"amount":2.75,"base":"work"}}}`),
		"setOptions native secret": json.RawMessage(`{"request":{"project":"render-core","extension":"websearch","patch":{"provider":"tavily","token":"never-in-draft-file"}},"result":{"value":{"provider":"tavily","token":true}}}`),
	})
	_, s, _, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	m := ui.NewStore(client.Model{})
	tt, a, p := projectMount(t, m, s, fixture, RouteProject)
	edit := func(ext client.ExtensionID, name string) {
		a.SetTarget(StageRegion, Target{Project: testProject, Option: client.OptionKey{Extension: ext, Name: name}})
		tt.Frame()
		projectKey(tt, ui.KeyI)
	}
	edit("w1", "opaque")
	projectText(t, tt, "not editable")
	tt.Key(ui.Shift, ui.KeyK)
	projectText(t, tt, "Schema · opaque", `"type":"object"`)
	projectKey(tt, ui.KeyEscape)
	edit("w1", "flag")
	edit("w1", "amount")
	tt.Type("NaN")
	projectKey(tt, ui.KeyEnter)
	projectText(t, tt, "Enter a finite number")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("2.75")
	projectKey(tt, ui.KeyEnter)
	edit("w1", "base")
	tt.Type("work")
	projectKey(tt, ui.KeyEnter)
	edit("w1", "model")
	tt.Type("Sonnet")
	projectKey(tt, ui.KeyEnter)
	projectText(t, tt, "Thinking")
	tt.Type("medium")
	projectKey(tt, ui.KeyEnter)
	edit("websearch", "provider")
	tt.Type("tavily")
	projectKey(tt, ui.KeyEnter)
	edit("websearch", "token")
	tt.Type("never-in-draft-file")
	if tt.HasText("never-in-draft-file") || tt.TextInputState().Text != "" {
		t.Fatal("the password was exposed")
	}
	projectKey(tt, ui.KeyEnter)
	if p.DraftCount(a) != 6 {
		t.Fatalf("wrong draft count: %q", tt.Texts())
	}
	raw, err := s.Read(local.ProjectOptions)
	if err != nil || strings.Contains(string(raw), "never-in-draft-file") || strings.Contains(string(raw), `"key":"token"`) || !strings.Contains(string(raw), "tavily") {
		t.Fatalf("incorrect private draft document: %s, %v", raw, err)
	}
	projectKey(tt, ui.KeySpace, ui.KeyM, ui.KeyS)
	for range 4 {
		tt.Advance(40 * time.Millisecond)
	}
	done := 0
	for _, w := range m.Peek().Outbox {
		if w.Kind == "setOptions" && w.Conv.Project == testProject && w.State == client.WriteDone {
			done++
		}
	}
	if done != 2 || p.DraftCount(a) != 0 {
		t.Fatalf("expected two accepted typed patches, got %d: %q", done, tt.Texts())
	}
}

func TestProjectNativeExtensionChecklistWritesAreConfirmed(t *testing.T) {
	fixture := projectFixture(t, map[string]json.RawMessage{
		"bind app project empty":       json.RawMessage(`{"request":{"project":"new-project","workdir":"/server/agent","extensions":[]},"result":{"project":{"project":"new-project","workdir":"/server/agent","extensions":[],"missing":[]}}}`),
		"removeExtensions app project": json.RawMessage(`{"request":{"project":"render-core","extensions":["w1"]},"result":{"project":{"project":"render-core","workdir":"/home/vrod/src/render","extensions":["websearch"],"missing":[]}}}`),
	})
	_, s, _, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	m := ui.NewStore(client.Model{})
	tt, a, _ := projectMount(t, m, s, fixture, RouteProject)
	projectKey(tt, ui.KeySpace, ui.KeyP, ui.KeyB)
	tt.Type("new-project")
	projectKey(tt, ui.KeyTab)
	tt.Type("/server/agent")
	projectKey(tt, ui.KeyTab, ui.KeyEnter)
	projectText(t, tt, "with no extensions", "can't be unbound")
	projectKey(tt, ui.KeyN)
	projectText(t, tt, "Bind a project")
	projectKey(tt, ui.KeyEnter, ui.KeyY)
	for range 3 {
		tt.Advance(40 * time.Millisecond)
	}
	projectKey(tt, ui.KeySpace, ui.KeyP, ui.KeyR, ui.KeyEnter)
	if tt.HasText("Its conversations stop using") {
		t.Fatal("empty selection went to confirmation")
	}
	projectKey(tt, ui.KeyDown, ui.KeySpace, ui.KeyEnter)
	projectText(t, tt, "Remove w1 from render-core?")
	projectKey(tt, ui.KeyY)
	for range 3 {
		tt.Advance(40 * time.Millisecond)
	}
	for _, kind := range []string{"bind", "removeExtensions"} {
		if !slices.ContainsFunc(m.Peek().Outbox, func(p client.Pending) bool { return p.Kind == kind && p.State == client.WriteDone }) {
			t.Fatalf("no actual %s done receipt: %q", kind, tt.Texts())
		}
	}
	if a.Route().Project != testProject {
		t.Fatal("confirmation or its receipt moved the route")
	}
}

func TestProjectNativeAddRefusalAndOfflineConfirmation(t *testing.T) {
	fixture := projectFixture(t, map[string]json.RawMessage{
		"addExtensions app refusal": json.RawMessage(`{"request":{"project":"render-core","extensions":["w2"]},"refused":{"code":"bad_request","message":"That extension doesn't fit."}}`),
		"bind app conflict":         json.RawMessage(`{"request":{"project":"render-core","workdir":"/attempted/path","extensions":[]},"refused":{"code":"conflict","message":"Other fields","project":{"project":"render-core","workdir":"/stored/server/path","extensions":["w2"],"missing":[]}}}`),
	})
	_, s, _, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	m := ui.NewStore(client.Model{})
	tt, _, _ := projectMount(t, m, s, fixture, RouteProject)
	projectKey(tt, ui.KeySpace, ui.KeyP, ui.KeyA, ui.KeyEnter)
	projectText(t, tt, "Add extensions", "to render-core")
	if tt.HasExactText("Confirm") {
		t.Fatal("an empty checklist proceeded to confirm")
	}
	projectKey(tt, ui.KeySpace, ui.KeyEnter)
	projectText(t, tt, "Add w2 to render-core?")
	projectKey(tt, ui.KeyY)
	tt.Advance(80 * time.Millisecond)
	projectText(t, tt, "The server did not accept the request: That extension doesn't fit.")
	if !slices.ContainsFunc(m.Peek().Outbox, func(w client.Pending) bool { return w.Kind == "addExtensions" && w.State == client.WriteRefused }) {
		t.Fatal("typed Add didn't reach the recorded refusal")
	}

	projectKey(tt, ui.KeySpace, ui.KeyP, ui.KeyB)
	tt.Type("render-core")
	projectKey(tt, ui.KeyTab)
	tt.Type("/attempted/path")
	projectKey(tt, ui.KeyTab, ui.KeyEnter, ui.KeyY)
	tt.Advance(80 * time.Millisecond)
	projectText(t, tt, "render-core is already bound with other fields:", "/stored/server/path", "w2")

	offline := ui.NewStore(client.Model{Projects: m.Peek().Projects, Extensions: m.Peek().Extensions})
	other, _, _ := projectMount(t, offline, local.Server{}, nil, RouteProject)
	projectKey(other, ui.KeySpace, ui.KeyP, ui.KeyA, ui.KeySpace, ui.KeyEnter, ui.KeyY)
	projectText(t, other, "offline · write when connected", "Add extensions")
	if len(offline.Peek().Outbox) != 0 {
		t.Fatal("offline confirmation sent")
	}
}

func TestFC12ProjectUnknownAndAnotherPollKeepDraft(t *testing.T) {
	_, s, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	m := ui.NewStore(client.Model{})
	tt, a, p := projectMount(t, m, s, design.Fixture, RouteProject)
	key := client.OptionKey{Extension: "w1", Name: "base"}
	a.SetTarget(StageRegion, Target{Project: testProject, Option: key})
	tt.Frame()
	projectKey(tt, ui.KeyD, ui.KeyD, ui.KeySpace, ui.KeyM, ui.KeyS) // no matching recording
	tt.Advance(80 * time.Millisecond)
	projectText(t, tt, "no reply", "1 not saved")
	m.Update(func(m *client.Model) {
		m.Projects = slices.Clone(m.Projects)
		for i, pr := range m.Projects {
			if pr.ID != testProject {
				continue
			}
			m.Projects[i].Options = slices.Clone(pr.Options)
			for j, f := range m.Projects[i].Options {
				if f.Key == key {
					m.Projects[i].Options[j].Value = client.Scalar{Kind: client.StringScalar, Text: "another device"}
				}
			}
		}
	})
	tt.Frame()
	projectText(t, tt, "default main", "1 not saved")
	if p.DraftCount(a) != 1 {
		t.Fatal("another device's poll cleared the draft")
	}
}
