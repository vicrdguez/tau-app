package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

const testPairCode = "FICT-9427"
const testDeviceToken = "fake-device-token-911"
const hostilePairText = "private-pair-canary"

func testRoot(t *testing.T, opts RootOptions) *ui.Tester {
	t.Helper()
	if opts.Keys == nil {
		var err error
		opts.Keys, err = keys.Load(design.Keymap)
		if err != nil {
			t.Fatal(err)
		}
	}
	opts.ReduceMotion = true
	if opts.Paired == nil {
		opts.Paired = func(PairedSession) ShellOptions {
			t.Fatal("unexpected paired mount")
			return ShellOptions{}
		}
	}
	tt := ui.NewTester(func() { MountRoot(opts) }, 820, 640)
	t.Cleanup(tt.Close)
	return tt
}

func enterPairFields(t *testing.T, tt *ui.Tester, address, code string) {
	t.Helper()
	if !tt.Focused("Server address") {
		t.Fatal("Connect did not focus the server address")
	}
	replacePairAddress(tt, address)
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Pairing code") {
		t.Fatal("Tab did not transfer focus to the pairing field")
	}
	tt.Type(code)
}

func replacePairAddress(tt *ui.Tester, address string) {
	tt.Key(0, ui.KeyEscape)
	tt.Type("c")
	tt.Type("c")
	tt.Type(address)
}

func waitRoot(t *testing.T, tt *ui.Tester, why string, ready func() bool) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for !ready() && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
	if !ready() {
		t.Fatal(why)
	}
}

func TestFC10ConnectPlainHTTPFreshConfirm(t *testing.T) {
	attempt := make(chan bool, 4)
	const address = "http://192.0.2.23:6283"
	tt := testRoot(t, RootOptions{Profile: local.Memory(), Pair: func(_ context.Context, _ local.Profile, url, code string, allowHTTP bool) (local.Server, error) {
		attempt <- allowHTTP && url == address && code == testPairCode+"y"
		return local.Server{}, fmt.Errorf("credential adapter %s: %w", testDeviceToken, client.PairCredentialStorage)
	}})
	enterPairFields(t, tt, address, testPairCode)
	if !tt.HasText("This address is not encrypted") || tt.HasText(testPairCode) {
		t.Fatal("missing non-loopback warning, or plaintext in Connect")
	}
	if field, ok := tt.AccessByRole(ui.RoleTextField, "Pairing code"); !ok || strings.Contains(field.Value, testPairCode) {
		t.Fatal("masked field absent or exposed to accessibility")
	}
	tt.Key(0, ui.KeyY)
	tt.Type("y") // printable in Insert, not approval
	tt.KeyRepeat(0, ui.KeyEnter)
	if tt.HasExactText("Pair over plain HTTP?") {
		t.Fatal("repeated field submit opened the Confirm float")
	}
	tt.Compose("未確定", 0)
	// KeyPress delivers physical Enter to the field even during preedit,
	// unlike Tester.Key, which lets the simulated input method take it.
	tt.KeyPress(0, ui.KeyEnter)
	tt.KeyRelease(0, ui.KeyEnter)
	if tt.HasExactText("Pair over plain HTTP?") || tt.HasText("未確定") {
		t.Fatal("preedit submitted or exposed unmasked input")
	}
	tt.Compose("", 0)
	tt.Key(0, ui.KeyEnter)
	if !tt.HasExactText("Pair over plain HTTP?") {
		t.Fatal("valid field submission did not open Confirm")
	}
	tt.Key(0, ui.KeyEnter)
	tt.KeyRepeat(0, ui.KeyY)
	if !tt.HasExactText("Pair over plain HTTP?") {
		t.Fatal("Enter or repeated y accepted the warning")
	}
	tt.Key(0, ui.KeyN)
	if tt.HasExactText("Pair over plain HTTP?") || !tt.Focused("Pairing code") {
		t.Fatal("n did not cancel and restore the last field")
	}
	if len(attempt) != 0 {
		t.Fatal("pair attempted before fresh confirmation")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyY)
	assertConnectProblem(t, tt, "Cannot save this device’s token", "form")
	assertConnectNoSecrets(t, tt)
	if len(attempt) != 1 || !<-attempt {
		t.Fatal("fresh y did not send precisely the confirmed address and code")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Key(0, ui.KeyEnter)
	if tt.HasExactText("Pair over plain HTTP?") {
		t.Fatal("undo recovered the submitted pairing code")
	}
}

func TestRootModalFieldDispatchAndPinnedTarget(t *testing.T) {
	km, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatal(err)
	}
	var a *App
	var runs []Run
	first := Target{Conv: client.ConvRef{Project: "first", ID: 1}}
	second := Target{Conv: client.ConvRef{Project: "second", ID: 1}}
	stage := Screen{
		Ctx: keys.List,
		View: func(a *App, _ Route) {
			field := NewModalField(ModalFieldOptions{Context: keys.Composer, Label: "Test draft"})
			a.FieldView(StageRegion, field, false).AutoFocus()
		},
		Run: map[keys.CommandID]Handler{"recover.pair": func(_ *App, r Run) { runs = append(runs, r) }},
		Why: func(_ *App, r Run) string {
			if r.Target == second {
				return "target no longer available"
			}
			return ""
		},
	}
	tt := ui.NewTester(func() {
		a = Mount(ShellOptions{Keys: km, Initial: Route{Kind: RouteHome}, Target: first,
			Pages: Pages{Home: stage, Conversations: stage}, ReduceMotion: true})
	}, 820, 640)
	t.Cleanup(tt.Close)
	tt.Type(" ") // leader starts the resolved recover.pair command
	a.SetTarget(StageRegion, second)
	tt.Frame()
	tt.Type("r")
	tt.Type("p")
	if len(runs) != 1 || runs[0].Target != first {
		t.Fatal("editor did not dispatch once on the first drawn target")
	}
	tt.Type(" ")
	tt.Type("r")
	tt.Type("p")
	if len(runs) != 1 || !tt.HasExactText("target no longer available") {
		t.Fatal("editor command bypassed shell availability")
	}

	tt.Type(" ")
	tt.Type("r")
	a.Show(Route{Kind: RouteConversations}) // same field context, different mount
	a.SetTarget(StageRegion, first)
	tt.Frame()
	if !tt.Focused("Test draft") {
		t.Fatal("the new field did not receive native focus")
	}
	tt.Type("p")
	if len(runs) != 1 {
		t.Fatalf("the old field's pending chord crossed the screen change: %+v", runs)
	}
	tt.Type(" ")
	tt.Type("r")
	tt.Type("p")
	if len(runs) != 2 || runs[1].Route.Kind != RouteConversations || runs[1].Target != first || runs[1].Click {
		t.Fatalf("the new field did not dispatch a fresh key on its own screen: %+v", runs)
	}
}

func TestRootModalFieldRestoresHostAfterUnmount(t *testing.T) {
	bound := ui.NewSignal(true)
	var shell, host int
	field := NewModalField(ModalFieldOptions{Context: keys.Field, Label: "Draft",
		OnCommit: func(FieldSnapshot) { host++ }})
	tt := ui.NewTester(func() {
		ui.DynamicOn(bound.Get, func(bound bool) {
			if !bound {
				field.View().AutoFocus()
				return
			}
			Mount(ShellOptions{Keys: defaultEditorKeys(), Initial: Route{Kind: RouteHome}, ReduceMotion: true,
				Pages: Pages{Home: Screen{Ctx: keys.Field, View: func(a *App, _ Route) {
					a.FieldView(StageRegion, field, true).AutoFocus()
				}, Run: map[keys.CommandID]Handler{"float.close": func(*App, Run) { shell++ }}}}})
		})
	}, 820, 640)
	t.Cleanup(tt.Close)
	// Escape first exits Insert, then dispatches the Normal host command.
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	if shell != 1 {
		t.Fatalf("mounted field dispatched %d shell commands, want one", shell)
	}
	bound.Set(false)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	if host != 1 || shell != 1 || !tt.Focused("Draft") {
		t.Fatalf("standalone field did not regain input: commits=%d shell=%d", host, shell)
	}
}

func TestFC13ConnectPairFailures(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, reply, want, under string
	}{
		{"unreachable", "", "", "No tau server answered", "server"},
		{"lost", "1", "", "No reply from the server. If the code was accepted, the name chosen on the server is now used", "form"},
		{"host", "1", `{"refused":{"code":"unauthorized","message":"This Host or Origin is not allowed."}}`, "This Host or Origin is not allowed. If you reach the server through a proxy, start it with tau --allow-host <name>", "server"},
		{"code", "1", `{"refused":{"code":"unauthorized","message":"The pairing code is wrong or expired."}}`, "The pairing code is wrong or expired. A code works once, for 10 minutes, and five wrong tries cancel every pending code.", "code"},
		{"current host code", "1", `{"refused":{"code":"unauthorized","message":"That code does not work."}}`, "That code does not work. A code works once", "code"},
		{"reflected host rewording", "1", `{"refused":{"code":"unauthorized","message":"This Host or Origin is not allowed. ` + hostilePairText + " " + testPairCode + " " + testDeviceToken + `"}}`, "That code does not work. A code works once", "code"},
		{"numeric protocol", "13", "", "This server speaks protocol 13; this client speaks 1.", "server"},
		{"hostile protocol", testDeviceToken, "", "This address returned an invalid Tau-Protocol header.", "server"},
		{"unbounded protocol", "123456789", "", "This address returned an invalid Tau-Protocol header.", "server"},
		{"missing protocol", "", "", "This address did not return a Tau-Protocol header.", "server"},
		{"known refusal", "1", `{"refused":{"code":"too_large","message":"The body is over 1 MiB."}}`, "Not done: The body is over 1 MiB.", "form"},
		{"other refusal", "1", `{"refused":{"code":"conflict","message":"No pairing reply ` + testPairCode + " " + hostilePairText + `"}}`, "The server refused to pair this device", "form"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pairs atomic.Int32
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				pairs.Add(1)
				b, _ := io.ReadAll(r.Body)
				if r.URL.RequestURI() != "/v1/pair" || r.Header.Get("Authorization") != "" ||
					string(b) != `{"code":"`+testPairCode+`"}` {
					t.Error("not a one-shot unauthenticated Pair POST")
				}
				if tc.name == "lost" {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error("cannot cut the Pair response")
					} else {
						conn.Close()
					}
					return
				}
				if tc.protocol != "" {
					w.Header().Set("Tau-Protocol", tc.protocol)
				}
				io.WriteString(w, tc.reply)
			}))
			defer h.Close()
			address, want := h.URL, tc.want
			if tc.name == "unreachable" {
				h.Close() // nothing is listening, so the code could not have been sent
				address += "/rewritten-prefix///"
				want = "No tau server answered at " + h.URL + ": Connection refused. Check the address, and that tau is running there."
			}
			p := local.Memory()
			tt := testRoot(t, RootOptions{Profile: p})
			enterPairFields(t, tt, address, testPairCode)
			tt.Key(0, ui.KeyEnter)
			assertConnectProblem(t, tt, want, tc.under)
			assertConnectNoSecrets(t, tt)
			if tt.HasText("tau device revoke <old name>") != (tc.name == "lost") {
				t.Error("only a lost reply should advise revoking the old name")
			}
			tt.KeyRepeat(0, ui.KeyEnter)
			tt.Advance(30 * time.Second)
			if pairs.Load() != 1 && tc.name != "unreachable" {
				t.Error("Pair did not send exactly one request")
			}
			if _, ok, err := p.Current(); ok || err != nil {
				t.Error("failed pair selected a server")
			}

			switch tc.under {
			case "code":
				tt.Type("NEW-CODE")
			case "server", "form":
				tt.Key(ui.Shift, ui.KeyTab)
				if !tt.Focused("Server address") {
					t.Fatal("did not return to the address field")
				}
				replacePairAddress(tt, "http://127.0.0.1:6284")
			}
			if tt.HasText(want) != (tc.under == "form") {
				t.Error("editing the field should hide its old error but keep form-level errors")
			}
		})
	}
}

func TestConnectRefusedFieldKeepsCodeUntilCleared(t *testing.T) {
	var requests atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		b, _ := io.ReadAll(r.Body)
		if r.URL.RequestURI() != "/v1/pair" || string(b) != `{"code":"`+testPairCode+`"}` {
			t.Error("explicit retry did not send the code still in the masked field")
		}
		w.Header().Set("Tau-Protocol", "1")
		io.WriteString(w, `{"refused":{"code":"unauthorized","message":"That code does not work."}}`)
	}))
	defer h.Close()
	tt := testRoot(t, RootOptions{Profile: local.Memory()})
	enterPairFields(t, tt, h.URL, testPairCode)
	tt.Key(0, ui.KeyEnter)
	assertConnectProblem(t, tt, "That code does not work.", "code")
	if !tt.Focused("Pairing code") {
		t.Fatal("code refusal moved the caret")
	}
	tt.SetClipboard("leave clipboard alone")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Key(ui.Cmd, ui.KeyX)
	if tt.Clipboard() != "leave clipboard alone" {
		t.Fatal("copy or cut exported the retained code")
	}
	assertConnectNoSecrets(t, tt)
	tt.KeyRepeat(0, ui.KeyEnter)
	if tt.HasExactText("pairing…") || requests.Load() != 1 {
		t.Fatal("key repeat resent a refused code")
	}
	tt.Key(0, ui.KeyEnter)
	waitRoot(t, tt, "the retained code was not sent on explicit submit", func() bool { return requests.Load() == 2 })
	assertConnectProblem(t, tt, "That code does not work.", "code")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Key(0, ui.KeyEnter)
	if tt.HasExactText("pairing…") || tt.HasText("That code does not work.") || requests.Load() != 2 {
		t.Fatal("cleared code was restored or its refusal is still visible")
	}
	assertConnectNoSecrets(t, tt)
}

func TestConnectDuplicateSubmitWhilePairing(t *testing.T) {
	for _, tc := range []struct{ name, newerFeedback string }{
		{name: "no stale status"},
		{name: "keep newer footer feedback", newerFeedback: "not available here"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			held, reply := context.WithCancel(context.Background())
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				select {
				case <-held.Done():
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Tau-Protocol", "1")
				io.WriteString(w, `{"refused":{"code":"unauthorized","message":"The pairing code is wrong or expired."}}`)
			}))
			defer h.Close()
			defer reply()
			tt := testRoot(t, RootOptions{Profile: local.Memory()})
			enterPairFields(t, tt, h.URL, testPairCode)
			tt.Key(0, ui.KeyEnter)
			waitRoot(t, tt, "Pair did not reach the loopback server", func() bool { return requests.Load() > 0 })

			tt.Key(0, ui.KeyTab)
			if !tt.Focused("Server address") {
				t.Fatal("Tab did not move focus to Server during Pair")
			}
			if _, ok := tt.AccessByRole(ui.RoleStatus, "pairing…"); !ok || !tt.HasExactText("pairing…") {
				t.Error("pending Pair should be visible and exposed as a status")
			}
			tt.Key(0, ui.KeyEnter) // another fresh press, not key repeat
			if _, ok := tt.AccessByRole(ui.RoleButton, "connect"); ok {
				t.Error("connect control is still offered during Pair")
			}
			if tc.newerFeedback != "" {
				tt.Key(0, ui.KeyEscape)
				tt.Key(ui.Ctrl, ui.KeyH) // sidebar focus is unavailable in Connect
				if !tt.HasExactText(tc.newerFeedback) {
					t.Fatal("unavailable sidebar command did not produce newer feedback")
				}
			}

			reply()
			waitRoot(t, tt, "connect control did not re-enable", func() bool {
				button, ok := tt.AccessByRole(ui.RoleButton, "connect")
				return ok && !button.Disabled
			})
			if tt.HasText("pairing…") || strings.Contains(fmt.Sprint(tt.Access()), "pairing…") {
				t.Error("completed Pair still shows pairing… despite re-enabled connect control")
			}
			if !tt.HasText("The pairing code is wrong or expired.") {
				t.Error("completed Pair did not show the code refusal")
			}
			if tc.newerFeedback != "" && !tt.HasExactText(tc.newerFeedback) {
				t.Error("Pair completion erased newer feedback")
			}
			if !tt.Focused("Server address") {
				t.Error("Pair completion moved focus away from the user's field")
			}
			if got := requests.Load(); got != 1 {
				t.Errorf("two fresh submits while Pair was held sent %d requests, want 1", got)
			}
			assertConnectNoSecrets(t, tt)
		})
	}
}

func TestConnectPendingEditsWinAndFocusStaysPut(t *testing.T) {
	const replacement = "FICT-7522"
	for _, editServer := range []bool{false, true} {
		name := "code"
		if editServer {
			name = "server"
		}
		t.Run(name, func(t *testing.T) {
			received := make(chan string, 4)
			release := make(chan struct{})
			refusal := "That code does not work."
			if editServer {
				refusal = "This Host or Origin is not allowed."
			}
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				received <- r.URL.Path + ":" + string(b)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Tau-Protocol", "1")
				fmt.Fprintf(w, `{"refused":{"code":"unauthorized","message":%q}}`, refusal)
			}))
			defer h.Close()
			tt := testRoot(t, RootOptions{Profile: local.Memory()})
			defer tt.Close()
			enterPairFields(t, tt, h.URL, testPairCode)
			tt.Key(0, ui.KeyEnter)
			next := func() string {
				waitRoot(t, tt, "Pair did not reach the loopback server", func() bool { return len(received) != 0 })
				return <-received
			}
			if next() != `/v1/pair:{"code":"`+testPairCode+`"}` {
				t.Fatal("Pair did not receive the original field values")
			}
			if !editServer {
				tt.Key(ui.Cmd, ui.KeyA)
				tt.Type(replacement)
			}
			tt.Key(0, ui.KeyTab)
			if editServer {
				replacePairAddress(tt, h.URL+"/new-prefix")
				tt.Key(0, ui.KeyTab)
				tt.Key(ui.Cmd, ui.KeyRight)
				tt.Type(replacement)
			}
			tt.Key(0, ui.KeyEnter)
			if len(received) != 0 {
				t.Fatal("second submit sent a request while Pair was still pending")
			}
			close(release)
			waitRoot(t, tt, "original attempt did not finish", func() bool { return tt.HasExactText("connect") })
			wantFocus, wantPOST := "Server address", `/v1/pair:{"code":"`+replacement+`"}`
			if editServer {
				wantFocus, wantPOST = "Pairing code", `/new-prefix/v1/pair:{"code":"`+testPairCode+replacement+`"}`
			}
			if tt.HasText(refusal) || !tt.Focused(wantFocus) {
				t.Fatal("completion showed a stale field error or took focus from the user")
			}
			tt.Key(0, ui.KeyEnter)
			if next() != wantPOST {
				t.Fatal("completion overwrote pending edits")
			}
		})
	}
}

func TestConnectStorageErrorDoesNotPublishAdapterText(t *testing.T) {
	t.Setenv("TAU_TOKEN_DIR", "")
	dir := filepath.Join(t.TempDir(), "profile")
	tokens := &connectRejectingTokens{}
	p, err := local.Open(dir, tokens)
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		switch r.URL.RequestURI() {
		case "/prefix/v1/pair":
			fmt.Fprintf(w, `{"result":{"device":"example-device","token":%q}}`, testDeviceToken)
		case "/prefix/v1/":
			if r.Header.Get("Authorization") != "Bearer "+testDeviceToken {
				t.Error("handshake did not authenticate")
			}
			io.WriteString(w, `{"refused":{"code":"unknown_call","message":"","calls":["projects"]}}`)
		default:
			t.Error("unexpected Pair or handshake address")
		}
	}))
	defer h.Close()
	tt := testRoot(t, RootOptions{Profile: p})
	enterPairFields(t, tt, h.URL+"/prefix///", testPairCode)
	tt.Key(0, ui.KeyEnter)
	assertConnectProblem(t, tt, "Cannot save this device’s token.", "form")
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Key(0, ui.KeyEnter)
	if tt.HasExactText("pairing…") || !tt.HasText("Cannot save this device’s token.") {
		t.Error("adapter failure left an undoable submitted code")
	}
	assertConnectNoSecrets(t, tt)
	if tokens.saves.Load() != 1 {
		t.Error("expected the credential adapter to reject one save")
	}
	assertRootNoSecretFiles(t, filepath.Dir(dir))
	if _, ok, err := p.Current(); ok || err != nil {
		t.Error("failed storage selected a profile")
	}
}

type connectRejectingTokens struct {
	local.Tokens
	saves atomic.Int32
}

func (s *connectRejectingTokens) Save(_, _, token string) error {
	s.saves.Add(1)
	return errors.New(hostilePairText + " " + token)
}

func TestConnectInvalidAddressBelowServer(t *testing.T) {
	tt := testRoot(t, RootOptions{Profile: local.Memory(), Pair: func(context.Context, local.Profile, string, string, bool) (local.Server, error) {
		t.Error("invalid address should not reach Pair")
		return local.Server{}, client.PairInvalidAddress
	}})
	enterPairFields(t, tt, "ftp://example.invalid", testPairCode)
	tt.Key(0, ui.KeyEnter)
	assertConnectProblem(t, tt, "HTTP(S) server address", "server")
	if !tt.Focused("Server address") {
		t.Error("invalid address should return focus to Server")
	}
	assertConnectNoSecrets(t, tt)
}

func TestConnectAddressProblemFollowsHTTPWarning(t *testing.T) {
	tt := testRoot(t, RootOptions{Profile: local.Memory(), Pair: func(context.Context, local.Profile, string, string, bool) (local.Server, error) {
		return local.Server{}, fmt.Errorf("%s: %w", testPairCode, client.ErrPlainHTTP)
	}})
	enterPairFields(t, tt, "http://192.0.2.23:6283", testPairCode)
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyY)
	problem := assertConnectProblem(t, tt, "only after confirming the warning", "server")
	warning, ok := tt.Find(connectWarning)
	if !ok || problem.Y < warning.Y+warning.H {
		t.Error("address error should follow the plain HTTP warning")
	}
	assertConnectNoSecrets(t, tt)
}

func TestConnectDoesNotClassifyUntypedErrorText(t *testing.T) {
	tt := testRoot(t, RootOptions{Profile: local.Memory(), Pair: func(context.Context, local.Profile, string, string, bool) (local.Server, error) {
		return local.Server{}, errors.New("This Host or Origin is not allowed. " + testDeviceToken)
	}})
	enterPairFields(t, tt, "http://127.0.0.1:6283", testPairCode)
	tt.Key(0, ui.KeyEnter)
	assertConnectProblem(t, tt, "Pairing did not finish", "form")
	if tt.HasText("tau --allow-host") || tt.HasText("tau device revoke") {
		t.Error("an untyped error should not claim a cause or prescribe a revoke")
	}
	assertConnectNoSecrets(t, tt)
}

func assertConnectProblem(t *testing.T, tt *ui.Tester, want, under string) ui.Rect {
	t.Helper()
	waitRoot(t, tt, "pair did not finish", func() bool { return !tt.HasExactText("pairing…") })
	var line string
	for _, s := range tt.Texts() {
		if strings.Contains(s, want) {
			line = s
			break
		}
	}
	problem, ok := tt.Find(line)
	if line == "" || !ok {
		t.Fatalf("missing Connect error containing %q", want)
	}
	server, hasServer := tt.Find("Server address")
	code, hasCode := tt.Find("Pairing code")
	if !hasServer || !hasCode {
		t.Fatal("Connect fields not drawn")
	}
	if under == "server" {
		if problem.Y < server.Y+server.H || problem.Y+problem.H > code.Y {
			t.Errorf("%q should be below Server and above Pairing code", want)
		}
	} else if problem.Y < code.Y+code.H {
		t.Errorf("%q should be below Pairing code", want)
	}
	if !strings.HasPrefix(line, "× ") {
		t.Errorf("%q is missing the × error marker", want)
	}
	return problem
}

func assertConnectNoSecrets(t *testing.T, tt *ui.Tester) {
	t.Helper()
	field, ok := tt.AccessByRole(ui.RoleTextField, "Pairing code")
	if !ok || field.Value != "" {
		t.Error("Connect lost the masked field or exposed its value")
	}
	if hasPairCanary(strings.Join(tt.Texts(), "\n")) || hasPairCanary(fmt.Sprint(tt.Access())) || hasPairCanary(tt.Clipboard()) {
		t.Error("Connect exposed a pairing canary in paint, accessibility or clipboard")
	}
}

func hasPairCanary(text string) bool {
	return strings.Contains(text, testPairCode) || strings.Contains(text, testDeviceToken) || strings.Contains(text, hostilePairText)
}

// Each token operation waits until the test regains control from the UI turn
// that started it. A synchronous call cannot complete this rendezvous.
type rootTestTokens struct {
	events chan string
	gate   chan struct{}
	slow   atomic.Bool
	value  string // token operations are sequenced by Pair -> Dial -> Forget
}

func (s *rootTestTokens) visit(service, account, op string) error {
	if !strings.HasPrefix(service, "tau http://127.0.0.1:") || account != "device token" {
		return errors.New("incorrect token item")
	}
	s.events <- op
	select {
	case <-s.gate:
		return nil
	case <-time.After(time.Second):
		s.slow.Store(true)
		return errors.New(testDeviceToken) // adapter error is never safe to display
	}
}

func (s *rootTestTokens) Save(service, account, value string) error {
	if err := s.visit(service, account, "save"); err != nil {
		return err
	}
	s.value = value
	return nil
}

func (s *rootTestTokens) Load(service, account string) (string, error) {
	if err := s.visit(service, account, "load"); err != nil {
		return "", err
	}
	return s.value, nil
}

func (s *rootTestTokens) Delete(service, account string) error {
	if err := s.visit(service, account, "delete"); err != nil {
		return err
	}
	s.value = ""
	return nil
}

func (s *rootTestTokens) release(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	waitRoot(t, tt, "missing token operation: "+want, func() bool { return len(s.events) > 0 })
	if op := <-s.events; op != want || s.slow.Load() {
		t.Fatalf("token operation = %s, want %s off the UI", op, want)
	}
	s.gate <- struct{}{}
}

func TestRootPairSavedBootAndForgetLifecycle(t *testing.T) {
	t.Setenv("TAU_TOKEN_DIR", "")
	tokens := &rootTestTokens{events: make(chan string, 8), gate: make(chan struct{}, 1)}
	dir := filepath.Join(t.TempDir(), "profile")
	p, err := local.Open(dir, tokens)
	if err != nil {
		t.Fatal(err)
	}
	var pairs, handshakes atomic.Int32
	late := make(chan struct{})
	started := make(chan struct{}, 1)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.URL.RawQuery != "" || strings.Contains(r.URL.String(), testDeviceToken) {
			t.Error("credential in URL")
		}
		if r.URL.Path == "/v1/pair" {
			pairs.Add(1)
			b, _ := io.ReadAll(r.Body)
			if string(b) != `{"code":"`+testPairCode+`"}` || r.Header.Get("Authorization") != "" {
				t.Error("incorrect pair request")
			}
			fmt.Fprintf(w, `{"result":{"device":"test-laptop","token":%q}}`, testDeviceToken)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+testDeviceToken {
			t.Error("dial lost the paired token")
		}
		switch r.URL.Path {
		case "/v1/":
			handshakes.Add(1)
			io.WriteString(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","open","projects"]}}`)
		case "/v1/inbox":
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"ops\":[[\"r\",{}]]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1/open":
			started <- struct{}{}
			<-late
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"ops\":[[\"r\",{\"conversation\":{\"id\":4},\"name\":\"stale conversation\",\"entries\":[]}]]}\n\n")
		default:
			io.WriteString(w, `{"result":{"items":[]}}`)
		}
	}))
	t.Cleanup(h.Close)
	defer func() { close(late) }()
	var mounts, unmounts, commits int
	var paired PairedSession
	var resume func()
	var focus func(bool)
	var hookRemovals int
	opts := RootOptions{
		Profile: p,
		Platform: PlatformHooks{
			OnResume: func(fn func()) func() { resume = fn; return func() { hookRemovals++ } },
			WatchFocus: func(fn func(bool)) func() {
				focus = fn
				fn(true)
				return func() { hookRemovals++ }
			},
		},
		Dial: func(env client.Env) *client.Client {
			commit := env.Commit
			env.Commit = func(fn func(*client.Model)) { commits++; commit(fn) }
			return client.Dial(env)
		},
		Paired: func(s PairedSession) ShellOptions {
			paired = s
			mounts++
			ui.OnCleanup(func() { unmounts++ })
			return ShellOptions{Initial: Route{Kind: RouteHome}, Pages: Pages{Home: Screen{
				Ctx: keys.List,
				View: func(a *App, _ Route) {
					ui.Text("Test paired page")
					ui.Button("Request forget").OnClick(func() { a.global["server.forget"](a, Run{}) })
				},
			}}}
		},
	}
	tt := testRoot(t, opts)
	enterPairFields(t, tt, h.URL, testPairCode)
	tt.Key(0, ui.KeyEnter)
	tokens.release(t, tt, "save")
	tokens.release(t, tt, "load")
	waitRoot(t, tt, "real Dial did not mount a live paired shell", func() bool {
		return tt.HasExactText("Test paired page") && paired.Model.Peek().Link.State == client.LiveLink
	})
	if pairs.Load() != 1 || mounts != 1 || tt.HasText("Pairing code") || hasPairCanary(fmt.Sprint(tt.Access())) {
		t.Fatal("pair did not replace Connect exactly once without exposing credentials")
	}
	if paired.Server.URL() != h.URL || paired.Server.Device() != "test-laptop" {
		t.Fatal("paired profile did not select the exact server and device")
	}
	assertRootNoSecretFiles(t, dir)
	old := paired
	tt.Close()
	if unmounts != 1 || hookRemovals != 2 {
		t.Fatal("closing the root did not dispose the shell and native hooks")
	}
	tt = testRoot(t, opts)
	tokens.release(t, tt, "load")
	waitRoot(t, tt, "saved boot did not Dial", func() bool {
		return mounts == 2 && paired.Model.Peek().Link.State == client.LiveLink
	})
	if paired.Client == old.Client || paired.Model == old.Model || pairs.Load() != 1 {
		t.Fatal("saved boot reused a client/store or ran Pair again")
	}
	focus(false)
	focus(true)
	before := handshakes.Load()
	resume()
	tokens.release(t, tt, "load")
	waitRoot(t, tt, "resume did not reconnect the held client", func() bool { return handshakes.Load() > before })
	waitRoot(t, tt, "resumed client did not connect", func() bool { return paired.Model.Peek().Link.State == client.LiveLink })
	if err := paired.Server.Write(local.ComposerDrafts, []byte(`{"draft":"keep until forget"}`)); err != nil {
		t.Fatal(err)
	}
	paired.Client.Show(client.Stage, client.ConvRef{Project: "test", ID: 4})
	waitRoot(t, tt, "real stream did not start", func() bool { return len(started) == 1 })
	if err := tt.Click("Request forget"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyY)
	waitRoot(t, tt, "forget did not reach token storage", func() bool { return len(tokens.events) > 0 })
	if tt.HasExactText("Test paired page") || unmounts != 2 {
		t.Fatal("forget left the closed paired view mounted")
	}
	commitsAtClose := commits
	late <- struct{}{}
	tokens.release(t, tt, "delete")
	waitRoot(t, tt, "forget did not return to Connect", func() bool { return tt.Focused("Server address") })
	resume()                  // no held client to wake
	paired.Client.Reconnect() // even a callback that retained the old handle cannot write
	tt.Advance(time.Minute)
	if commits != commitsAtClose || len(tokens.events) != 0 || tt.HasText("stale conversation") {
		t.Fatal("closed client can still commit or access the token")
	}
	if _, ok, err := p.Current(); ok || err != nil {
		t.Fatal("forget did not clear the on-disk selection")
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "servers")); err != nil || len(entries) != 0 {
		t.Fatal("forgotten server directory remains, or its parent is unreadable")
	}
	if tokens.value != "" {
		t.Fatal("forgotten device token remains")
	}
	assertRootNoSecretFiles(t, dir)
}

func assertRootNoSecretFiles(t *testing.T, dir string) {
	t.Helper()
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if strings.Contains(string(data), testPairCode) || strings.Contains(string(data), testDeviceToken) {
			return errors.New("credential persisted in the profile")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
