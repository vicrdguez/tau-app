package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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

// These tests drive the real shell, key resolver, client, store, outbox and
// HTTP transport. Only the server's replies and the basis page (another
// work item) are supplied here. No test writes a decision/outbox Model row.
var authorityRef = client.DecisionRef{Project: "render-core", ID: "w1:3:design#2"}
var authorityRoute = Route{Kind: RouteDecision, Decision: authorityRef}
var authorityFault = client.DecisionRef{Project: "render-core", ID: "w1:6:design#1"}

const authorityImageModel = "anthropic/claude-opus-4-5" // pi.agent in the #3 open fixture

const authoritySecret = "test-device-bearer-do-not-render"
const authorityConflict = "conflict (answer w1:3:design#2 after the phone answered approve)"
const authorityNotOpen = "not_open (answer w1:3:design#2 after v3 superseded it)"
const authorityRequest = `{"project":"render-core","decision":"w1:3:design#2","basis":34,"choice":"revise","annotations":[{"text":"Keep the field names.","range":{"start":2,"end":8}},{"text":"Please show the result."}]}`

type authorityCall struct {
	kind, body string
	durable    []byte
	reply      chan string
}

type authorityHarness struct {
	*testing.T
	tt        *ui.Tester
	a         *App
	c         *client.Client
	r         *Recovery
	ctx       *ui.Context
	model     *ui.Store[client.Model]
	drafts    []client.Note
	restarted []faultRestart
	server    local.Server
	profile   string
	calls     chan authorityCall
	inbox     chan string
	first     atomic.Value
	detail    atomic.Value
	fixture   map[string]any

	pngBytes []byte
	pngRef   client.SnapshotRef
	hasPNG   atomic.Bool // loopback: seeded by a prior answer or stored by putAttachment
	knownPNG *ui.Bitmap
}

func authorityFixture(t *testing.T) map[string]any {
	t.Helper()
	var f map[string]any
	if err := json.Unmarshal(design.Fixture, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func (h *authorityHarness) wire(path ...any) string {
	h.Helper()
	var v any = h.fixture
	for _, p := range path {
		switch p := p.(type) {
		case string:
			v = v.(map[string]any)[p]
		case int:
			v = v.([]any)[p]
		}
	}
	b, err := json.Marshal(v)
	if err != nil || v == nil {
		h.Fatalf("fixture %v: %v", path, err)
	}
	return string(b)
}

func newAuthorityHarness(t *testing.T, initial Route, width float32, prior *authorityHarness, reader ...func(*authorityHarness) Screen) *authorityHarness {
	t.Helper()
	h := &authorityHarness{T: t, fixture: authorityFixture(t)}
	if prior == nil {
		pic := image.NewNRGBA(image.Rect(0, 0, 32, 24))
		pic.SetNRGBA(12, 8, color.NRGBA{R: 255, G: 80, A: 255})
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, pic); err != nil {
			t.Fatal(err)
		}
		h.pngBytes = encoded.Bytes()
		h.pngRef = client.SnapshotRef{ID: authorityPNGID(h.pngBytes), Name: "capture.png"}
		h.calls, h.inbox = make(chan authorityCall, 32), make(chan string, 32)
		h.first.Store(h.wire("streams", "inbox", "first"))
		h.detail.Store(h.wire("calls", "decision", "render-core/"+string(authorityRef.ID)))
		if initial.Decision == authorityFault {
			h.hasPNG.Store(true)
			h.detail.Store(h.faultWire(false, 19, "laptop", true))
		}
		srv := httptest.NewServer(http.HandlerFunc(h.serve))
		t.Cleanup(srv.Close)
		var err error
		// Use a real profile with a temporary test token adapter directory.
		root := t.TempDir()
		t.Setenv("TAU_TOKEN_DIR", filepath.Join(root, "tokens"))
		h.profile = filepath.Join(root, "profile")
		profile, err := local.Open(h.profile, nil)
		if err != nil {
			t.Fatal(err)
		}
		h.server, err = profile.Remember(srv.URL, "laptop", authoritySecret)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		h.server, h.calls, h.inbox = prior.server, prior.calls, prior.inbox
		h.pngBytes, h.pngRef = prior.pngBytes, prior.pngRef
	}
	k, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatalf("keymap: %v", err)
	}
	h.drafts = []client.Note{
		{Decision: authorityRef, Text: "Keep the field names.", Scope: client.PassageNote, Start: 2, End: 8},
		{Decision: authorityRef, Text: "Please show the result."},
	}
	h.tt = ui.NewTester(func() {
		h.ctx = ui.Current()
		h.model = ui.NewStore(client.Model{})
		h.c = client.Dial(client.Env{Local: h.server, Now: h.ctx.Now, Post: h.ctx.Post, After: h.ctx.After, Commit: h.model.Update})
		h.r = NewRecovery(h.c, "laptop")
		h.r.FaultRestarted = func(_ *App, ref client.DecisionRef, previous client.TaskID) {
			h.restarted = append(h.restarted, faultRestart{ref, previous})
		}
		basis := func(ref client.DecisionRef) client.Decision {
			return h.model.Select(func(m *client.Model) client.Decision {
				for _, d := range m.Decisions {
					if d.Ref == ref {
						return d
					}
				}
				return client.Decision{}
			}).Get()
		}
		open := func(a *App, run Run) {
			h.r.OpenReadback(a, run, ReadbackOptions{Basis: basis(run.Route.Decision), ShownPercent: 100, Notes: h.drafts,
				KnownImage: func(ref client.SnapshotRef) *ui.Bitmap {
					if ref == h.pngRef {
						return h.knownPNG
					}
					return nil
				},
				ClearDrafts: func(sent client.Review) {
					if slices.Equal(h.drafts, sent.Notes()) {
						h.drafts = nil
					}
				}})
		}
		decision := Screen{
			Ctx: keys.Decision,
			View: func(_ *App, r Route) {
				h.c.Watch(r.Decision)
				ui.Text(func() string { return basis(r.Decision).Text })
			},
			Header: func(a *App, _ Route) {
				a.Chip("auth.answer", ChipOptions{Label: "Answer"})
				a.Chip("auth.again", ChipOptions{Label: "send again"})
			},
			Run: map[keys.CommandID]Handler{"auth.answer": open, "auth.again": open},
			Why: func(a *App, run Run) string { return h.r.ReadbackWhy(a, run, basis(run.Route.Decision)) },
		}
		if len(reader) != 0 {
			decision = reader[0](h)
		}
		page := Screen{Ctx: keys.List, View: func(*App, Route) { ui.Text("Home") }}
		pages := Pages{Decision: decision, Home: page, Start: page, Conversation: page, Project: page}
		if initial.Kind == RouteConversation {
			pages.Conversation = ConversationScreen(ConversationOptions{Client: h.c, Drafts: LoadConversationDrafts(h.server.ComposerDraftsFile())})
		}
		global := h.r.Commands()
		global["conv.new"] = func(a *App, _ Run) { a.Show(Route{Kind: RouteStart}) }
		h.a = Mount(ShellOptions{Model: h.model, Keys: k, Initial: initial, ReduceMotion: true,
			Pages: pages, Global: global,
			Sidebar: Screen{View: func(*App, Route) { ui.Text("Sidebar") }}, SidebarVisible: true})
		h.r.Observe(h.a)
	}, width, 800)
	t.Cleanup(h.c.Close)
	h.wait(func() bool {
		m := h.model.Peek()
		return m.WriteReady() && m.InboxLive() &&
			(initial.Kind != RouteDecision || recoveryDecision(&m, initial.Decision).HasText)
	})
	return h
}

func (h *authorityHarness) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Tau-Protocol", "1")
	if r.Header.Get("Authorization") != "Bearer "+authoritySecret {
		h.Error("request lost device authentication")
		http.Error(w, "unauthorized", 401)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/v1/")
	switch name {
	case "":
		fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"Choose a call","calls":["inbox","open","decision","projects","models","answer","input","setModel","stop","create","continue","setOptions","putAttachment","getAttachment"]}}`)
	case "models":
		fmt.Fprintf(w, `{"result":{"items":[{"model":%q,"imageInput":true}]}}`, authorityImageModel)
	case "putAttachment", "getAttachment":
		h.servePNG(w, r, name)
	case "inbox":
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		fmt.Fprintf(w, "data: %s\n\n", h.first.Load().(string))
		flusher.Flush()
		for {
			select {
			case frame := <-h.inbox:
				fmt.Fprintf(w, "data: %s\n\n", frame)
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
		}
	case "open":
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", h.wire("streams", "open render-core #3", "first"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	case "decision":
		fmt.Fprint(w, h.detail.Load().(string))
	case "answer", "input", "setModel", "stop", "create", "continue", "setOptions":
		b, _ := io.ReadAll(r.Body)
		durable, _ := h.server.Read(local.Outbox)
		x := authorityCall{name, string(b), durable, make(chan string, 1)}
		h.calls <- x
		select {
		case reply := <-x.reply:
			fmt.Fprint(w, reply)
		case <-r.Context().Done():
		}
	default:
		fmt.Fprint(w, `{"result":[]}`)
	}
}

func authorityPNGID(b []byte) client.SnapshotID {
	return client.SnapshotID(fmt.Sprintf("%x.png", sha256.Sum256(b)))
}

// This loopback has one downloadable object in render-core. It is not
// available until the actual upload (or a prior recorded answer) supplies it.
func (h *authorityHarness) servePNG(w http.ResponseWriter, r *http.Request, name string) {
	var req struct {
		Project  string
		ID       client.SnapshotID
		MimeType string
		Data     []byte // JSON base64
	}
	if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil || req.Project != "render-core" {
		fmt.Fprint(w, `{"refused":{"code":"bad_request","message":"Invalid attachment request"}}`)
		return
	}
	if name == "putAttachment" {
		if req.MimeType != "image/png" || !bytes.Equal(req.Data, h.pngBytes) {
			fmt.Fprint(w, `{"refused":{"code":"bad_request","message":"Not the selected PNG"}}`)
			return
		}
		h.hasPNG.Store(true)
		fmt.Fprintf(w, `{"result":{"id":%q}}`, authorityPNGID(req.Data))
		return
	}
	if req.ID != h.pngRef.ID || !h.hasPNG.Load() {
		fmt.Fprint(w, `{"refused":{"code":"not_found","message":"PNG was not stored in this project"}}`)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"mimeType": "image/png", "data": h.pngBytes}})
}

func (h *authorityHarness) readPNG() {
	h.Helper()
	var done bool
	_, err := h.c.GetAttachment("render-core", h.pngRef.ID, func(data client.AttachmentData, err error) {
		if err != nil || data.ID() != h.pngRef.ID || data.Kind() != client.AttachmentPNG || data.Bytes() != string(h.pngBytes) {
			h.Fatalf("getAttachment did not return the original PNG %s: %v", h.pngRef.ID, err)
		}
		pic, err := png.Decode(strings.NewReader(data.Bytes()))
		if err != nil {
			h.Fatal(err)
		}
		h.knownPNG = ui.NewBitmap(pic)
		done = true
	})
	if err != nil {
		h.Fatal(err)
	}
	h.wait(func() bool { return done })
}

func (h *authorityHarness) wait(f func() bool) {
	h.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if f() {
			return
		}
		time.Sleep(time.Millisecond) // real HTTP goroutine, not the UI's clock
		h.tt.Frame()
	}
	var states []string
	for _, p := range h.model.Peek().Outbox {
		states = append(states, p.Kind+":"+p.State)
	}
	h.Fatalf("timed out; route %v, UI %q, outbox %v", h.a.Route(), h.visibleText(), states)
}

func (h *authorityHarness) take(kind string) authorityCall {
	h.Helper()
	var x authorityCall
	h.wait(func() bool {
		select {
		case x = <-h.calls:
			return true
		default:
			return false
		}
	})
	if x.kind != kind {
		h.Fatalf("expected %s, got %s", kind, x.kind)
	}
	return x
}

func (h *authorityHarness) noWrite() {
	h.Helper()
	// Each rejected key is checked before the one accepted press. The Model
	// exposes a sending row synchronously, independent of HTTP scheduling.
	for _, p := range h.model.Peek().Outbox {
		if p.State == client.WriteSending {
			h.Fatalf("rejected input dispatched %s", p.Kind)
		}
	}
	select {
	case x := <-h.calls:
		h.Fatalf("unexpected %s on wire", x.kind)
	default:
	}
}

func (h *authorityHarness) press(ks ...ui.Key) {
	for _, k := range ks {
		h.tt.Key(0, k)
	}
}

func (h *authorityHarness) echo(s string) {
	h.Helper()
	if !h.tt.HasText(s) {
		h.Fatalf("missing %q; UI %q", s, h.visibleText())
	}
}

func (h *authorityHarness) openAnswer() { h.press(ui.KeySpace, ui.KeyA, ui.KeyD) }
func (h *authorityHarness) openAgain()  { h.press(ui.KeySpace, ui.KeyA, ui.KeyR) }
func (h *authorityHarness) outbox() {
	h.press(ui.KeySpace, ui.KeyR, ui.KeyU)
	h.tt.Frame() // let the panel lay out its measured body
	h.echo("OUTBOX")
}

func (h *authorityHarness) visibleText() []string {
	return slices.DeleteFunc(h.tt.Texts(), func(s string) bool { return len(s) > 250 })
}

func (h *authorityHarness) revise() authorityCall {
	h.Helper()
	h.openAnswer()
	h.press(ui.Key2)
	h.tt.Advance(400 * time.Millisecond)
	h.press(ui.KeyY)
	return h.take("answer")
}

func (h *authorityHarness) loseAnswer(x authorityCall) {
	h.Helper()
	// The client's next inbox snapshot cannot settle this lost reply until
	// the test chooses to give it a definitive answer or still-open frame.
	h.first.Store(`{"ops":[["r",{}]]}`)
	x.reply <- h.wire("refusals", "unknown (storage)", "reply")
	h.wait(func() bool {
		m := h.model.Peek()
		return h.a.Focus() == StageRegion && m.InboxLive() && hasRecoveryState(h, "answer", client.WriteUnknown)
	})
}

func assertAuthorityBody(t *testing.T, x authorityCall, want string) {
	t.Helper()
	if x.body != want {
		t.Fatalf("body = %s; want %s", x.body, want)
	}
	var file struct {
		Rows []struct{ Body, State string }
	}
	if err := json.Unmarshal(x.durable, &file); err != nil || !slices.ContainsFunc(file.Rows, func(p struct{ Body, State string }) bool {
		return p.Body == want && p.State == "sending"
	}) {
		t.Fatalf("exact sending body was not persisted before POST: %v", err)
	}
}

func TestFA1PaintArmAt399And400(t *testing.T) {
	for _, ms := range []int{399, 400} {
		t.Run(fmt.Sprint(ms), func(t *testing.T) {
			h := newAuthorityHarness(t, authorityRoute, 999, nil)
			h.a.SetTarget(StageRegion, Target{Decision: authorityRef, Choice: "revise"})
			h.tt.Frame()
			h.openAnswer()
			h.tt.Frame() // reduced-motion panel first shows its measured body in this frame
			h.echo("READBACK")
			// Tester.Advance ends by painting one extra frame of 16 ms.
			h.tt.Advance(time.Duration(ms-16) * time.Millisecond)
			h.press(ui.KeyY)
			if ms == 399 {
				h.echo("read it first")
				h.noWrite()
				h.tt.KeyRepeat(0, ui.KeyY)
				h.press(ui.KeyEnter)
				h.noWrite()
				h.press(ui.KeyY)
			}
			x := h.take("answer")
			assertAuthorityBody(t, x, authorityRequest)
		})
	}
}

func TestFA2HintEnterAndRepeatNeverConfirm(t *testing.T) {
	h := newAuthorityHarness(t, authorityRoute, 720, nil)
	if err := h.tt.Click("Answer"); err != nil {
		t.Fatal(err)
	}
	h.echo("◆ ANSWER")
	h.press(ui.Key2, ui.KeyY)
	h.echo("read it first")
	h.noWrite()
	h.tt.Advance(time.Second)
	h.cycleReadbackVariants("shown to the end")
	if err := h.tt.Click("Press Y to send this answer"); err != nil {
		t.Fatal(err)
	}
	h.echo("press y to send this answer")
	h.tt.KeyRepeat(0, ui.KeyY)
	h.press(ui.KeyEnter)
	h.noWrite()
	// Deliver two native events to the real root in one batch with no paint
	// between them. Tester's individual Key calls would each paint.
	h.ctx.Post(func() {
		h.a.rootKey(ui.KeyEvent{Key: ui.Key3})
		h.a.rootKey(ui.KeyEvent{Key: ui.KeyY})
	})
	h.tt.Frame()
	h.echo("read it first")
	h.noWrite()
	h.press(ui.Key2, ui.KeyY)
	assertAuthorityBody(t, h.take("answer"), authorityRequest)
}

func TestFA3MountedReadbackVeto(t *testing.T) {
	checkAuthorityVeto(t, "superseded", "stale basis", "closed", "not open")
}

func TestFA4ConflictUsesTheAuthoritativeReply(t *testing.T) {
	checkAuthorityVeto(t, "conflict")
}

func checkAuthorityVeto(t *testing.T, kinds ...string) {
	t.Helper()
	for _, kind := range kinds {
		t.Run(kind, func(t *testing.T) {
			h := newAuthorityHarness(t, authorityRoute, 1280, nil)
			if kind == "conflict" || kind == "not open" {
				x := h.revise()
				key := authorityConflict
				if kind == "not open" {
					key = authorityNotOpen
				}
				x.reply <- h.wire("refusals", key, "reply")
			} else {
				h.openAnswer()
				h.press(ui.Key2)
				h.tt.Advance(time.Second)
				frame := h.wire("streams", "inbox", "later", 2, "frame")
				if kind == "closed" {
					frame = `{"ops":[["r",{}]]}`
				} else if kind == "stale basis" {
					frame = `{"ops":[["s",["render-core","w1:3:design","basis"],50]]}`
				}
				h.inbox <- frame
			}
			h.wait(func() bool { return h.tt.HasText("NOT RECORDED") })
			if h.a.Route() != authorityRoute || h.a.Focus() != FloatRegion || len(h.drafts) != 2 {
				t.Fatal("reply changed route/focus or consumed drafts")
			}
			if kind == "conflict" {
				h.cycleReadbackVariants("NOT RECORDED")
				h.echo("phone answered approve")
				h.echo("0 notes")
				if slices.ContainsFunc(h.model.Peek().Inbox, func(d client.Decision) bool { return d.Ref == authorityRef }) {
					t.Fatal("conflict was not applied to the inbox")
				}
			}
			if kind == "superseded" || kind == "not open" {
				h.echo("#3")
			}
			h.press(ui.KeyY, ui.KeySpace, ui.KeyA, ui.KeyD, ui.KeySpace, ui.KeyPeriod, ui.KeySpace, ui.KeyC, ui.KeyN,
				ui.KeySpace, ui.KeyC, ui.KeyX)
			h.noWrite()
			h.echo("NOT RECORDED")
			h.press(ui.KeyQ)
			if h.a.Focus() != StageRegion || h.a.Route() != authorityRoute {
				t.Fatal("reply did not return to its basis")
			}
		})
	}
}

func TestFA8UnknownDoesNotRetryAndOnlyBasisCanResend(t *testing.T) {
	h := newAuthorityHarness(t, authorityRoute, 999, nil)
	x := h.revise()
	h.loseAnswer(x)
	h.openAnswer()
	h.echo("no reply")
	h.outbox()
	h.echo("OUTBOX")
	h.echo("open the decision to send it again")
	h.press(ui.KeySpace, ui.KeyR, ui.KeyT, ui.KeySpace, ui.KeyA, ui.KeyR, ui.KeyY, ui.KeySpace, ui.KeyC, ui.KeyN)
	h.noWrite()
	if h.a.Focus() != FloatRegion {
		t.Fatal("a global key escaped the outbox")
	}
	h.press(ui.KeyEnter)
	if h.a.Route() != authorityRoute || h.a.Focus() != StageRegion {
		t.Fatal("outbox Enter must only show the basis")
	}
	h.noWrite()
	h.a.Show(Route{Kind: RouteHome})
	h.openAgain()
	h.r.OpenReadback(h.a, Run{Run: keys.Run{Command: "auth.again"}, Route: authorityRoute}, ReadbackOptions{})
	if h.a.Focus() != StageRegion || h.a.Route().Kind != RouteHome {
		t.Fatal("non-decision route opened readback")
	}
	h.a.Show(authorityRoute)
	h.tt.Frame()
	h.drafts[0].Text = "Different local text"
	h.openAgain()
	h.echo("◆ SEND AGAIN")
	h.echo("may have been recorded")
	h.press(ui.KeyY)
	h.echo("read it first")
	h.noWrite()
	h.tt.Advance(400 * time.Millisecond)
	h.press(ui.KeyY)
	y := h.take("answer")
	assertAuthorityBody(t, y, x.body)
	if len(h.drafts) != 2 || h.drafts[0].Text != "Different local text" {
		t.Fatal("unknown or resend consumed local notes before receipt")
	}
}

func TestFA5LandedAndStillOpen(t *testing.T) {
	for _, landed := range []bool{true, false} {
		t.Run(fmt.Sprint(landed), func(t *testing.T) {
			h := newAuthorityHarness(t, authorityRoute, 999, nil)
			x := h.revise()
			if landed {
				var reply struct {
					Result struct{ Decision map[string]any }
				}
				if err := json.Unmarshal([]byte(h.wire("calls", "answer render-core/w1:3:design#2")), &reply); err != nil {
					t.Fatal(err)
				}
				var request struct{ Annotations []any }
				if err := json.Unmarshal([]byte(authorityRequest), &request); err != nil {
					t.Fatal(err)
				}
				reply.Result.Decision["annotations"] = request.Annotations
				b, _ := json.Marshal(map[string]any{"result": map[string]any{"decision": reply.Result.Decision}})
				h.detail.Store(string(b))
				h.first.Store(`{"ops":[["r",{}]]}`)
				x.reply <- h.wire("refusals", "unknown (storage)", "reply")
				h.wait(func() bool { return h.tt.HasText("the reply was lost, but it was recorded") })
				if len(h.drafts) != 0 || h.a.Focus() != StageRegion || h.a.Route() != authorityRoute || len(h.restarted) != 0 {
					t.Fatal("landed read did not clear the sent drafts in place")
				}
				h.noWrite()
				return
			}
			h.loseAnswer(x)
			h.first.Store(h.wire("streams", "inbox", "first"))
			h.c.Reconnect()
			h.wait(func() bool {
				m := h.model.Peek()
				// The new inbox proves still-open; wait for the requested
				// detail to make that same basis live again as well.
				return slices.ContainsFunc(m.Outbox, func(p client.Pending) bool { return p.State == client.WriteNotRecorded }) &&
					slices.ContainsFunc(m.Decisions, func(d client.Decision) bool { return d.Ref == authorityRef && d.Status == "open" })
			})
			if len(h.drafts) != 2 || h.a.Focus() != StageRegion || h.a.Route() != authorityRoute {
				t.Fatal("still-open verdict moved the stage or cleared drafts")
			}
			h.drafts[0].Text = "Do not silently substitute this edit"
			h.openAnswer()
			h.echo("◆ ANSWER")
			h.tt.Advance(400 * time.Millisecond)
			h.press(ui.KeyY)
			assertAuthorityBody(t, h.take("answer"), x.body)
		})
	}
}

func TestFA6FaultedResendDisplaysRecordedNotesAndImages(t *testing.T) {
	route := Route{Kind: RouteDecision, Decision: authorityFault}
	h := newAuthorityHarness(t, route, 999, nil)
	h.readPNG()
	h.openAgain()
	h.echo("◆ SEND AGAIN")
	h.echo("Original faulted note")
	h.echo("capture.png")
	h.assertNoSecrets()
	h.press(ui.Key3, ui.KeyEnter, ui.KeyY)
	h.noWrite()
	x := h.confirmAgain()
	assertAuthorityBody(t, x, h.faultRequest())
	h.assertFaultRestarts()
	x.reply <- h.faultWire(true, 33, "laptop", true)
	h.wait(func() bool { return h.tt.HasText("Sent again · w1.design_answer runs again in #6") })
	if len(h.drafts) != 2 || h.a.Route() != route || h.a.Focus() != StageRegion {
		t.Fatal("retrying old fault cleared unrelated drafts or changed page")
	}
	h.assertFaultRestarts(faultRestart{authorityFault, 19})
}

func TestFA11AnswerChipInertWhenStageDoesNotOwnNormal(t *testing.T) {
	h := newAuthorityHarness(t, authorityRoute, 1280, nil)
	h.a.SetScope(StageRegion, keys.Note, keys.Insert)
	h.tt.Frame()
	_ = h.tt.Click("Answer")
	if h.a.Focus() != StageRegion {
		t.Fatal("Insert opening was not inert")
	}
	h.a.SetScope(StageRegion, keys.Decision, keys.Normal)
	h.a.FocusSidebar()
	h.tt.Frame()
	_ = h.tt.Click("Answer")
	if h.a.Focus() != SidebarRegion {
		t.Fatal("sidebar opening was not inert")
	}
	h.a.FocusStage()
	h.tt.Frame()
	h.r.OpenOutbox(h.a)
	h.tt.Frame()
	h.echo("OUTBOX")
	_ = h.tt.Click("Answer")
	h.echo("OUTBOX")
	h.noWrite()
}

func TestAnswerPaneLayout(t *testing.T) {
	if os.Getenv("TAU_ASSETS") == "" {
		t.Skip("readback geometry requires packaged fonts")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	h := newAuthorityHarness(t, authorityRoute, 999, nil)
	h.a.SetVariant(Ember)
	h.a.SetReduceMotion(false)
	h.tt.Frame()
	bounds := func(s string) ui.Rect { return decisionNativeBounds(t, h.tt, s) }
	img := h.tt.Image()
	button := bounds("Answer")
	coral := catalogueRGBA(Ember.Color("state.attn"))
	if img.RGBAAt(int(button.X)+3, int(button.Y)+2) != coral || img.RGBAAt(int(button.X), int(button.Y)) == coral {
		t.Error("Answer needs a small rounded corner, not a square or semicircular end")
	}

	h.openAnswer()
	h.tt.Frame()
	h.press(ui.Key2)
	for range 8 {
		h.tt.Frame()
		tag, first := bounds("◆ ANSWER"), bounds("approve")
		if first.Y < tag.Y+tag.H {
			t.Errorf("opening clipped the first choice behind the tag: %+v, %+v", first, tag)
			break
		}
	}
	h.tt.Advance(500 * time.Millisecond)
	tag := catalogueRect(bounds("◆ ANSWER"))
	img = h.tt.Image()
	ink := image.Rectangle{}
	for y := tag.Min.Y; y < tag.Max.Y; y++ {
		for x := tag.Min.X + 6; x < tag.Max.X-6; x++ {
			if img.RGBAAt(x, y).R < 130 {
				ink = ink.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	top, bottom := ink.Min.Y-tag.Min.Y, tag.Max.Y-ink.Max.Y
	if ink.Empty() || top-bottom > 2 || bottom-top > 2 {
		t.Errorf("ANSWER ink not centered in its fill: top %d, bottom %d", top, bottom)
	}
	for _, width := range []float32{999, 900, 720, 640} {
		h.tt.Resize(width, 800)
		h.tt.Advance(500 * time.Millisecond)
		label, details := bounds("notes"), bounds("reads them")
		if label.Center().Y != details.Center().Y || label.Center().Y != bounds("approve").Center().Y {
			t.Errorf("width %g: notes, details and choices start on different lines: %+v, %+v, %+v", width, label, details, bounds("approve"))
		}
		if width < 999 {
			count := bounds("2 sent with the answer")
			scopes := bounds("1 on a passage · 1 on the whole")
			if count.H != 18 || count.X != scopes.X || count.Y+count.H != scopes.Y {
				t.Errorf("width %g: count and scopes should occupy consecutive lines: %+v, %+v", width, count, scopes)
			}
		}
	}
}

func TestReadbackScreenshotWidths(t *testing.T) {
	dir := os.Getenv("TAU_READBACK_SCREENSHOTS")
	if dir == "" {
		t.Skip("set TAU_READBACK_SCREENSHOTS to capture native frames")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	for _, width := range []float32{720, 999, 1280} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			h := newAuthorityHarness(t, authorityRoute, width, nil)
			h.openAnswer()
			h.press(ui.Key2)
			h.tt.Advance(400 * time.Millisecond)
			h.saveFrame(dir, "readback-answer", width)
			h.press(ui.KeyY)
			x := h.take("answer")
			h.loseAnswer(x)
			h.outbox()
			h.saveFrame(dir, "unknown-outcome", width)
		})
	}
}

func (h *authorityHarness) cycleReadbackVariants(want string) {
	h.Helper()
	previous := h.tt.Image()
	for _, variant := range []Variant{EmberSoft, EmberLight, Ember} {
		h.ctx.Post(func() { h.a.SetVariant(variant) })
		h.tt.Frame()
		h.echo(want)
		next := h.tt.Image()
		if bytes.Equal(previous.Pix, next.Pix) || h.a.Focus() != FloatRegion {
			h.Fatalf("%s did not repaint the mounted float in place", variant)
		}
		previous = next
	}
}

func (h *authorityHarness) assertNoSecrets() {
	h.Helper()
	for _, text := range h.tt.Texts() {
		if bytes.Contains([]byte(text), []byte(authoritySecret)) || strings.Contains(text, "requestId") {
			h.Fatalf("internal data in UI: %q", text)
		}
	}
}
