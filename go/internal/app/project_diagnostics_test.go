package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

func TestProjectOptionDiagnosticsFromLoopback(t *testing.T) {
	const secret = "synthetic-secret-canary-136"
	const opaque = "synthetic-opaque-canary-136"
	const plainError = "The branch must already exist."
	const readError = "Choose a branch from this repository."
	const protectedSchema = `{"properties":{"token":{"type":"string","format":"secret"},"opaque":{"type":"object"},"model":{"type":"string","format":"model"},"mode":{"type":"string","enum":["fast","slow"]},"label":{"type":"string"}},"required":["token"]}`
	const protectedProblems = `[{"path":"/token","keyword":"required","message":"missing ` + secret + `"},{"path":"/opaque/` + opaque + `","keyword":"type","message":"invalid ` + opaque + `"},{"path":"/model","keyword":"format","message":"invalid model with ` + secret + `"},{"path":"/mode","keyword":"enum","message":"invalid mode with ` + opaque + `"},{"path":"/label","keyword":"check","message":"label check compared ` + secret + `"}]`
	var readMode, sensitiveWrites atomic.Int32
	requests := make(chan string, 8)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		reply := func(s string) { io.WriteString(w, s) }
		switch r.URL.Path {
		case "/v1/":
			reply(`{"refused":{"code":"unknown_call","message":"","calls":["inbox","projects","extensions","options","setOptions","create"]}}`)
		case "/v1/inbox":
			w.Header().Set("Content-Type", "text/event-stream")
			reply("data: {\"ops\":[[\"r\",{}]]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1/projects":
			reply(`{"result":{"items":[{"project":"render-core","workdir":"/srv/render","extensions":["w1","websearch"]}]}}`)
		case "/v1/extensions":
			reply(`{"result":{"items":[{"name":"w1","workflow":true},{"name":"websearch","workflow":false}]}}`)
		case "/v1/options":
			problems := protectedProblems
			switch readMode.Load() {
			case 1:
				reply(`{"refused":{"code":"bad_request","message":"read echoed ` + opaque + `"}}`)
				return
			case 2:
				problems = `[]`
			}
			reply(`{"result":{"items":[{"extension":"w1","schema":` + protectedSchema + `,"value":{"token":true,"opaque":{"retained":17}},"errors":` + problems + `},{"extension":"websearch","schema":{"properties":{"branch":{"type":"string"}}},"value":{"branch":"main"},"errors":[{"path":"/branch","keyword":"check","message":"` + readError + `"}]}]}}`)
		case "/v1/setOptions":
			body, _ := io.ReadAll(r.Body)
			requests <- string(body)
			var rpc struct{ Extension string }
			_ = json.Unmarshal(body, &rpc)
			if rpc.Extension == "websearch" {
				if strings.Contains(string(body), `"branch":"main"`) {
					reply(`{"result":{"value":{"branch":"main"}}}`)
					return
				}
				reply(`{"refused":{"code":"bad_request","message":"` + plainError + `","errors":[{"path":"/branch","keyword":"check","message":"` + plainError + `"}]}}`)
				return
			}
			switch sensitiveWrites.Add(1) {
			case 1:
				reply(`{"refused":{"code":"bad_options","message":"rejected ` + secret + `","errors":` + protectedProblems + `}}`)
			case 2:
				reply(`{"refused":{"code":"bad_request","message":"bad request echoed ` + secret + `"}}`)
			case 3:
				reply(`{"refused":{"code":"host_error","message":"extension said ` + opaque + `"}}`)

			}
		case "/v1/create":
			reply(`{"refused":{"code":"options_invalid","message":"workflow rejected ` + secret + `","errors":` + protectedProblems + `}}`)
		default:
			reply(`{"result":{"items":[]}}`)
		}
	}))
	t.Cleanup(host.Close)
	profile := local.Memory()
	server, err := profile.Remember(host.URL, "diagnostics-test", "synthetic-loopback-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Start, []byte(`{"lastProject":"render-core","lastWorkflow":{"render-core":{"workflow":"w1"}}}`)); err != nil {
		t.Fatal(err)
	}
	var session PairedSession
	var a *App
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: profile, ReduceMotion: true, Paired: func(s PairedSession) ShellOptions {
			session = s
			o := workspaceMount(s)
			bottom := o.BottomRight
			o.BottomRight = func(app *App) { a = app; bottom(app) }
			return o
		}})
	}, 1280, 1100)
	t.Cleanup(tt.Close)

	private := func(surface, text string) {
		t.Helper()
		if strings.Contains(text, secret) || strings.Contains(text, opaque) {
			t.Errorf("%s exposed a protected option in a public diagnostic", surface)
		}
	}
	surface := func(name string) {
		t.Helper()
		private(name+" text", strings.Join(tt.Texts(), "\n"))
		tree := tt.Access()
		for _, n := range tree.Nodes {
			private(name+" accessibility", n.Label+"\n"+n.Value+"\n"+n.Description)
		}
		private(name+" announcements", strings.Join(tree.Announcements, "\n"))
		private(name+" alerts", strings.Join(tree.Alerts, "\n"))
	}
	showProject := func() {
		a.Show(Route{Kind: RouteProject, Project: testProject})
		tt.Frame()
	}
	startWait(t, tt, "Start diagnostics", func() bool { return tt.HasText("options don't fit:") })
	projectText(t, tt, "needs options: token", "options don't fit: opaque, model, mode, label")
	surface("Start read")
	showProject()
	projectText(t, tt, "set · hidden", readError, `{"retained":17}`)
	const modelError = "expected format model"
	const enumError = "choose one of the listed values"
	const typeError = "expected object"
	for _, want := range []string{"required", modelError, enumError, typeError} {
		if !tt.HasExactText(want) {
			t.Errorf("Project read lost the typed %q diagnostic", want)
		}
	}
	surface("Project read")

	const exactSecret = `{"project":"render-core","extension":"w1","patch":{"token":"` + secret + `"}}`
	const exactPlain = `{"project":"render-core","extension":"websearch","patch":{"branch":"topic"}}`
	save := func(code, exact, echo string) {
		t.Helper()
		n := len(session.Model.Peek().Outbox)
		projectKey(tt, ui.KeySpace, ui.KeyM, ui.KeyS)
		startWait(t, tt, "refused option write", func() bool {
			rows := session.Model.Peek().Outbox
			return len(rows) > n && rows[n].State == client.WriteRefused
		})
		if len(requests) == 0 || <-requests != exact {
			t.Fatal("save changed the option RPC body")
		}
		row := session.Model.Peek().Outbox[n]
		if row.Refusal.Code != code {
			t.Error("lost refused receipt code")
		}
		private("refused receipt", row.Refusal.Message)
		for _, p := range session.Model.Peek().WriteProblems {
			if p.ID == row.ID {
				private("public write problem", p.Path+"\n"+p.Keyword+"\n"+p.Message)
			}
		}
		if !strings.Contains(a.echo.Peek(), echo) {
			t.Errorf("missing useful %s bottom echo", code)
		}
		surface("Project " + code)
		raw, err := server.Read(local.Outbox)
		var journal struct {
			Rows []struct {
				Body    string
				Refusal client.Refusal
			}
		}
		if err != nil || json.Unmarshal(raw, &journal) != nil || len(journal.Rows) <= n || journal.Rows[n].Body != exact {
			t.Fatal("journal no longer holds the exact refused RPC body")
		}
		private("journal refusal metadata", journal.Rows[n].Refusal.Message)
	}
	projectSearch(tt, false, "branch")
	projectKey(tt, ui.KeyI)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("topic")
	projectKey(tt, ui.KeyEnter)
	save("bad_request", exactPlain, plainError)
	// Replace that plain draft with a fresh good value before saving the
	// sensitive draft. The plain refusal itself remains in Outbox and Messages.
	projectKey(tt, ui.KeyI)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("main")
	projectKey(tt, ui.KeyEnter)
	projectText(t, tt, "1 not saved")
	// Acknowledging a second plain write clears only that draft.
	projectKey(tt, ui.KeySpace, ui.KeyM, ui.KeyS)
	startWait(t, tt, "acknowledged plain option", func() bool { return !tt.HasText("1 not saved") })
	if len(requests) == 0 || <-requests != `{"project":"render-core","extension":"websearch","patch":{"branch":"main"}}` {
		t.Fatal("plain retry changed its typed patch")
	}
	projectSearch(tt, false, "token")
	projectKey(tt, ui.KeyI)
	tt.Type(secret)
	projectKey(tt, ui.KeyEnter)
	save("bad_options", exactSecret, "The options of w1 do not fit.")
	save("bad_request", exactSecret, "The server did not accept the request")
	save("host_error", exactSecret, "The server refused")
	projectText(t, tt, "1 not saved")

	open := func(name string) { colon(tt, name); projectKey(tt, ui.KeyEnter) }
	for range 2 {
		open("messages")
		projectText(t, tt, "Messages", plainError)
		surface("reopened Messages")
		projectKey(tt, ui.KeyEscape)
		open("outbox")
		tt.Key(ui.Shift, ui.KeyK)
		projectText(t, tt, plainError)
		surface("plain Outbox refusal")
		projectKey(tt, ui.KeyJ, ui.KeyJ)
		projectText(t, tt, "/opaque", "/model", "/mode")
		for _, want := range []string{"/token: required", "/opaque: " + typeError, "/model: " + modelError, "/mode: " + enumError} {
			if !tt.HasText(want) {
				t.Errorf("Outbox lost safe field feedback %q", want)
			}
		}
		surface("reopened Outbox details")
		projectKey(tt, ui.KeyEscape)
	}
	for _, canary := range []string{secret, opaque} {
		projectSearch(tt, false, canary)
		projectText(t, tt, "No matching rows.")
		surface("Project search miss")
	}
	projectSearch(tt, false, "opaque")
	if a.Target(StageRegion).Option.Name != "opaque" {
		t.Fatal("search did not land on the protected option by name")
	}

	readMode.Store(1)
	session.Client.ReadOptions(testProject)
	startWait(t, tt, "options read refusal", func() bool {
		p, _ := projectByID(session.Model.Peek(), testProject)
		return p.OptionsRefusal.Code == "bad_request"
	})
	surface("Project refused read")

	readMode.Store(2)
	session.Client.ReadOptions(testProject)
	startWait(t, tt, "renewed options", func() bool {
		p, _ := projectByID(session.Model.Peek(), testProject)
		return p.OptionsRefusal.Code == "" && len(p.OptionErrors) == 1
	})
	a.Show(Route{Kind: RouteStart})
	tt.Frame()
	tt.Type("synthetic start draft")
	tt.Key(ui.Cmd, ui.KeyEnter)
	startWait(t, tt, "Start options refusal", func() bool { return a.Route().Kind == RouteProject })
	rows := session.Model.Peek().Outbox
	row := rows[len(rows)-1]
	if row.State != client.WriteRefused || row.Refusal.Code != "options_invalid" || row.OptionProblem.Path != "/token" || row.OptionProblem.Keyword != "required" {
		t.Error("Start lost its first typed options error or refused receipt")
	}
	private("Start option problem", row.OptionProblem.Message)
	private("Start refusal", row.Refusal.Message)
	if a.Target(StageRegion).Option.Name != "token" {
		t.Error("Start did not return to the field needing attention")
	}
	surface("Project after refused Start")
}
