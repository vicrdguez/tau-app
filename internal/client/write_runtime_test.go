package client_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

var writeConv = client.ConvRef{Project: "p", ID: 7}
var writeDecision = client.DecisionRef{Project: "p", ID: "review"}

const (
	emptyInbox   = `{"ops":[["r",{}]]}`
	openInbox    = `{"ops":[["r",{"p":{"subject":{"id":"review","subject":"subject","conversation":7,"basis":8,"title":"Review","requestedAt":5}}}]]}`
	openDecision = `{"result":{"decision":{"id":"review","conversation":7,"status":"open","basis":8,"choices":["yes","no"],"annotationImages":true},"text":"Read this"}}`
	inputDone    = `{"result":{"submission":{"id":43}}}`
)

type writeHTTP struct {
	name, body, auth string
	before           []byte
	reply            chan string
	cancelled        <-chan struct{}
}

// A real client and HTTP server. The test goroutine is the UI thread: it
// owns Model and deliberately controls the order of After and posted work.
type writeLoop struct {
	*testing.T
	*demoLoop
	c      *client.Client
	m      client.Model
	post   chan func()
	calls  chan writeHTTP
	server local.Server
	dir    string
}

func liveWrites(t *testing.T, durable bool, calls ...string) *writeLoop {
	t.Helper()
	l := &writeLoop{T: t, demoLoop: &demoLoop{now: time.UnixMilli(1794674400000)}, post: make(chan func(), 128), calls: make(chan writeHTTP, 64)}
	capture := append([]string{"inbox", "open", "input", "continue", "create", "setModel", "setOptions", "answer", "putAttachment", "stop"}, calls...)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/v1/")
		w.Header().Set("Tau-Protocol", "1")
		if name == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{"refused": map[string]any{"code": "unknown_call", "message": "Select a call", "calls": append([]string{"inbox", "open"}, calls...)}})
			return
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		if name == "projects" && slices.Contains(calls, "options") && !slices.Contains(calls, "projects") {
			fmt.Fprint(w, `{"result":{"items":[{"project":"p","extensions":["ext","other"]},{"project":"q","extensions":["ext"]}]}}`)
			return
		}
		if !slices.Contains(capture, name) {
			<-r.Context().Done()
			return
		}
		x := writeHTTP{name: name, body: string(b), auth: r.Header.Get("Authorization"), reply: make(chan string, 8), cancelled: r.Context().Done()}
		if durable && name == "input" {
			x.before, _ = l.server.Read(local.Outbox)
		}
		l.calls <- x
		stream := name == "inbox" || name == "open"
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		for {
			select {
			case body := <-x.reply:
				if !stream {
					fmt.Fprint(w, body)
					return
				}
				fmt.Fprintf(w, "data: %s\n\n", body)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	}))
	t.Cleanup(s.Close)
	p := local.Memory()
	if durable {
		l.dir = filepath.Join(t.TempDir(), "profile")
		t.Setenv("TAU_TOKEN_DIR", filepath.Join(t.TempDir(), "tokens"))
		var err error
		p, err = local.Open(l.dir, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	var err error
	l.server, err = p.Remember(s.URL, "device", "write-test-secret")
	if err != nil {
		t.Fatal(err)
	}
	l.dial()
	return l
}

func (l *writeLoop) dial() {
	l.c = client.Dial(client.Env{
		Local: l.server, Now: func() time.Time { return l.now }, After: l.after,
		Post: func(f func()) { l.post <- f }, Commit: func(f func(*client.Model)) { f(&l.m) },
	})
	l.Cleanup(l.c.Close)
}

func (l *writeLoop) take(names ...string) writeHTTP {
	l.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case f := <-l.post:
			f()
		case x := <-l.calls:
			if !slices.Contains(names, x.name) || x.auth != "Bearer write-test-secret" {
				l.Fatalf("expected authenticated %v, got %s (%s)", names, x.name, x.auth)
			}
			return x
		case <-deadline:
			l.Fatalf("no %v request", names)
		}
	}
}

func (l *writeLoop) posted() func() {
	l.Helper()
	select {
	case f := <-l.post:
		return f
	case <-time.After(3 * time.Second):
		l.Fatal("no posted event")
		return nil
	}
}

func (l *writeLoop) inbox(frame string) writeHTTP {
	l.Helper()
	x := l.take("inbox")
	x.reply <- frame
	for !l.m.WriteReady() {
		l.posted()()
	}
	return x
}

func (l *writeLoop) noWire() {
	l.Helper()
	select {
	case x := <-l.calls:
		l.Fatalf("unexpected %s request", x.name)
	case <-time.After(25 * time.Millisecond):
	}
}

func (l *writeLoop) cancelled(x writeHTTP) {
	l.Helper()
	select {
	case <-x.cancelled:
	case <-time.After(3 * time.Second):
		l.Fatalf("%s was not cancelled", x.name)
	}
}

func sendWrite(t *testing.T, c *client.Client, w client.Write) client.WriteID {
	t.Helper()
	id, err := c.Send(w)
	if err != nil || id == "" {
		t.Fatalf("Send: %q, %v", id, err)
	}
	return id
}

func writeRow(t *testing.T, m *client.Model, id client.WriteID, state string) client.Pending {
	t.Helper()
	for _, p := range m.Outbox {
		if p.ID == id && p.State == state {
			return p
		}
	}
	t.Fatalf("no %s row for %q in %+v", state, id, m.Outbox)
	return client.Pending{}
}

func TestWriteRuntimeDurableTimeoutAndIdenticalReplay(t *testing.T) {
	l := liveWrites(t, true, "input")
	l.inbox(emptyInbox)
	id := sendWrite(t, l.c, client.InputWrite{Conv: writeConv, Text: " exact\n😀 ", Mode: client.Steer})
	writeRow(t, &l.m, id, client.WriteSending)
	x := l.take("input")
	var onDisk struct {
		Rows []struct{ Body, State string }
	}
	if json.Unmarshal(x.before, &onDisk) != nil || len(onDisk.Rows) != 1 || onDisk.Rows[0].Body != x.body || onDisk.Rows[0].State != "sending" {
		t.Fatalf("request reached the server before its exact sending snapshot: %s / %s", x.before, x.body)
	}
	var payload struct {
		Project, Text, RequestID, WhenBusy string
		Conversation                       uint64
	}
	if err := json.Unmarshal([]byte(x.body), &payload); err != nil || payload.Project != "p" || payload.Conversation != 7 || payload.Text != " exact\n😀 " || payload.WhenBusy != "steer" || !strings.HasPrefix(payload.RequestID, "r-") {
		t.Fatalf("unexpected input body: %s (%v)", x.body, err)
	}
	l.advance(20*time.Second - time.Millisecond)
	writeRow(t, &l.m, id, client.WriteSending)
	l.advance(time.Millisecond)
	writeRow(t, &l.m, id, client.WriteUnknown)
	l.cancelled(x)
	l.advance(time.Second - time.Millisecond)
	l.noWire()
	l.advance(time.Millisecond)
	y := l.take("input")
	if y.body != x.body {
		t.Fatalf("retry changed its request ID/body: %s, %s", x.body, y.body)
	}
	y.reply <- inputDone
	l.posted()()
	if done := writeRow(t, &l.m, id, client.WriteDone); done.Submission != 43 {
		t.Fatalf("missing done receipt: %+v", done)
	}
}

func TestWriteRuntimeDropsPostedCompletionsAfterNewAttemptAndClose(t *testing.T) {
	l := liveWrites(t, false, "input")
	inbox := l.inbox(emptyInbox)
	id := sendWrite(t, l.c, client.InputWrite{Conv: writeConv, Text: "retry"})
	first := l.take("input")
	first.reply <- `{"result":{"submission":{"id":11}}}`
	late := l.posted()
	l.advance(21 * time.Second)
	second := l.take("input")
	late()
	writeRow(t, &l.m, id, client.WriteSending)
	second.reply <- `{"result":{"submission":{"id":12}}}`
	queued := l.posted()
	l.c.Close()
	queued()
	writeRow(t, &l.m, id, client.WriteUnknown)
	l.cancelled(inbox)
	l.advance(30 * time.Second)
	l.noWire()
}

func TestWriteRuntimeDiskFailureDoesNotDispatch(t *testing.T) {
	l := liveWrites(t, true, "input")
	l.inbox(emptyInbox)
	if err := l.server.Write(local.Workspace, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	var document string
	if err := filepath.WalkDir(l.dir, func(path string, d os.DirEntry, err error) error {
		if d != nil && d.Name() == string(local.Workspace) {
			document = filepath.Join(filepath.Dir(path), string(local.Outbox))
		}
		return err
	}); err != nil || document == "" {
		t.Fatalf("could not find server document directory: %v", err)
	}
	if err := os.Mkdir(document, 0700); err != nil {
		t.Fatal(err)
	}
	if id, err := l.c.Send(client.InputWrite{Conv: writeConv, Text: "must remain a draft"}); id != "" || err == nil || len(l.m.Outbox) != 0 || !l.m.WriteFailure.Persistence {
		t.Fatalf("write failure was not surfaced safely: %q, %v, %+v, %+v", id, err, l.m.Outbox, l.m.WriteFailure)
	}
	l.advance(time.Second)
	l.noWire()
}

func TestWriteRuntimeUnsupportedCallAndRefusedHostedAttachmentDraft(t *testing.T) {
	l := liveWrites(t, false, "putAttachment", "getAttachment", "input")
	l.inbox(emptyInbox)
	if !l.m.Capabilities.PutAttachment || !l.m.Capabilities.GetAttachment {
		t.Fatalf("no discovered attachment calls: %+v", l.m.Capabilities)
	}
	l.c.Show(client.Stage, writeConv)
	l.take("open").reply <- stoppedOpen
	l.posted()()
	id := sendWrite(t, l.c, client.Continue{Conv: writeConv})
	l.take("continue").reply <- `{"refused":{"code":"unknown_call","message":"This server has no call continue."}}`
	l.posted()()
	if writeRow(t, &l.m, id, client.WriteRefused).Refusal.Code != "unknown_call" {
		t.Fatal("unsupported call should be a typed refusal")
	}
	file := snapshot(t, "p", "a.txt", "snapshot")
	publication := sendWrite(t, l.c, client.InputWrite{Conv: writeConv, Text: "publish this", Snapshots: []client.AttachmentSnapshot{file}})
	upload := l.take("putAttachment")
	if upload.body != `{"project":"p","mimeType":"text/plain","data":"c25hcHNob3Q="}` {
		t.Fatalf("wrong upload: %s", upload.body)
	}
	digest := snapshotID("snapshot", "txt")
	upload.reply <- ackAttachment(digest)
	published := l.take("input")
	want := fmt.Sprintf(`"attachments":[{"id":%q,"name":"a.txt"}]`, digest)
	if !strings.Contains(published.body, want) || strings.Contains(published.body, "c25hcHNob3Q=") {
		t.Fatalf("submission must send the uploaded reference, not its bytes: %s", published.body)
	}
	published.reply <- inputDone
	l.posted()()
	if row := writeRow(t, &l.m, publication, client.WriteDone); row.Submission != 43 {
		t.Fatalf("missing submission receipt: %+v", row)
	}
	input := client.InputWrite{Conv: writeConv, Text: "retain the original", Attachments: []client.SnapshotRef{file.Ref()}}
	id = sendWrite(t, l.c, input)
	lookup := l.take("getAttachment")
	if want := fmt.Sprintf(`{"project":"p","id":%q}`, digest); lookup.body != want {
		t.Fatalf("hosted attachment lookup = %s, want %s", lookup.body, want)
	}
	lookup.reply <- `{"result":{"mimeType":"text/plain","data":"c25hcHNob3Q="}}`
	y := l.take("input")
	y.reply <- `{"refused":{"code":"bad_request","message":"bad input","errors":[{"path":"text","message":"blocked"}]}}`
	l.posted()()
	if p := writeRow(t, &l.m, id, client.WriteRefused); p.CanRetry || !p.CanOpenDraft || p.Refusal.Code != "bad_request" {
		t.Fatalf("wrong refusal: %+v", p)
	}
	if draft, err := l.c.OpenDraft(id); err != nil || draft.Text != input.Text || draft.Conv != input.Conv || !slices.Equal(draft.Attachments, input.Attachments) {
		t.Fatalf("draft: %+v, %v", draft, err)
	}
	if _, err := l.c.OpenDraft(id); err == nil {
		t.Fatal("opening the draft did not consume the refusal")
	}
	l.noWire()
}

func TestWriteRuntimeRestoredStandaloneUploadRetryChecksReceipt(t *testing.T) {
	for _, tc := range []struct{ name, data, state string }{
		{"matching hash", "abc", client.WriteDone},
		{"wrong hash", "other", client.WriteRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := liveWrites(t, true, "putAttachment")
			l.inbox(emptyInbox)
			l.c.Close()
			const id = "w-old-upload"
			const body = `{"project":"p","mimeType":"text/plain","data":"YWJj"}`
			saved := fmt.Sprintf(`{"device":"device","rows":[{"id":%q,"call":"putAttachment","state":"sending","at":{"Millis":%d,"Present":true},"attempt":1,"body":%q}]}`, id, l.now.UnixMilli(), body)
			if err := l.server.Write(local.Outbox, []byte(saved)); err != nil {
				t.Fatal(err)
			}
			l.reopenAttachmentSession()
			l.inbox(emptyInbox)
			if row := writeRow(t, &l.m, id, client.WriteUnknown); !row.CanRetry || row.RetryMode != client.RetryManual {
				t.Fatalf("restored upload is not manually retryable: %+v", row)
			}
			l.noWire()
			if err := l.c.Retry(id); err != nil {
				t.Fatal(err)
			}
			x := l.take("putAttachment")
			if x.body != body {
				t.Fatalf("retry changed the saved bytes: %s", x.body)
			}
			x.reply <- ackAttachment(snapshotID(tc.data, "txt"))
			l.posted()()
			row := writeRow(t, &l.m, id, tc.state)
			if tc.state == client.WriteDone && row.Attachment != snapshotID("abc", "txt") ||
				tc.state == client.WriteRefused && (row.Attachment != "" || row.Refusal.Code != "attachment_not_sent") {
				t.Fatalf("wrong upload receipt: %+v", row)
			}
		})
	}
}

func TestWriteRuntimeStartUnknownThenSeparateDraftAndNoRoute(t *testing.T) {
	l := liveWrites(t, false, "create", "setModel", "input")
	l.inbox(emptyInbox)
	start := client.Start{Project: "p", Model: "model", Thinking: "high", Text: "start draft"}
	id := sendWrite(t, l.c, start)
	first := l.take("create")
	l.advance(20 * time.Second)
	l.cancelled(first)
	if p := writeRow(t, &l.m, id, client.WriteUnknown); p.CanRetry || p.Started.ID != 0 {
		t.Fatalf("lost create leaked a follow-up: %+v", p)
	}
	l.advance(time.Second)
	l.noWire()
	id = sendWrite(t, l.c, start)
	l.take("create").reply <- `{"result":{"conversation":77}}`
	l.posted()()
	p := writeRow(t, &l.m, id, client.WriteDone)
	draft, ok := p.StartedDraft()
	if !ok || p.Started != (client.ConvRef{Project: "p", ID: 77}) || draft.Conv != p.Started || draft.Text != start.Text || len(l.m.Open) != 0 {
		t.Fatalf("create must report a draft and destination without opening it: %+v / %+v", p, draft)
	}
	level := l.take("setModel")
	l.noWire()
	level.reply <- `{"result":{}}`
	l.posted()()
	input := l.take("input")
	if !strings.Contains(input.body, `"conversation":77`) {
		t.Fatalf("start input addressed the wrong conversation: %s", input.body)
	}
	input.reply <- `{"refused":{"code":"bad_request","message":"bad draft"}}`
	l.posted()()
	i := slices.IndexFunc(l.m.Outbox, func(p client.Pending) bool { return p.Kind == "input" && p.State == client.WriteRefused })
	if i < 0 {
		t.Fatal("the follow-up input needs its own refused row")
	}
	got, err := l.c.OpenDraft(l.m.Outbox[i].ID)
	if err != nil || got.Text != start.Text || got.Conv != p.Started {
		t.Fatalf("wrong transferred draft: %+v, %v", got, err)
	}
}

func TestWriteRuntimeRestoreAfterDeviceSave(t *testing.T) {
	for _, action := range []string{"save rejected", "revoked", "closed", "child gone", "parent gone", "parent arrives"} {
		t.Run(action, func(t *testing.T) {
			l := liveWrites(t, false, "input", "create")
			inbox := l.inbox(emptyInbox)
			const text = " preserve café  \nnew line "
			id := sendWrite(t, l.c, client.InputWrite{Conv: writeConv, Text: text, Mode: client.FollowUp})
			l.take("input").reply <- `{"refused":{"code":"bad_request","message":"bad draft"}}`
			l.posted()()
			var parent, extra client.WriteID
			var create writeHTTP
			if action == "parent gone" || action == "parent arrives" {
				parent = sendWrite(t, l.c, client.Start{Project: writeConv.Project, Model: "fast", Text: "separate first message"})
				create = l.take("create")
			}
			finishCreate := func() {
				create.reply <- `{"result":{"conversation":7}}`
				l.posted()()
				l.take("input").reply <- inputDone
				l.posted()()
				for _, p := range l.m.Outbox {
					if p.Kind == "input" && p.State == client.WriteDone {
						extra = p.ID
					}
				}
				if extra == "" {
					t.Fatal("missing the separate first input")
				}
			}
			if action == "parent gone" {
				finishCreate()
			}
			if action == "revoked" {
				inbox.reply <- `{"end":{"reason":"revoked"}}`
				l.posted()()
				if l.m.Link.State != client.Revoked {
					t.Fatal("stream did not revoke the device")
				}
			}
			_ = l.c.Retry(id) // a failure to preserve until a local removal is attempted
			before := l.m.WriteFailure
			row := writeRow(t, &l.m, id, client.WriteRefused)
			tap := l.m
			rejected := errors.New("device draft save rejected")
			calls := 0
			save := func(in client.InputWrite) error {
				calls++
				if in.Conv != writeConv || in.Text != text || in.Mode != client.FollowUp || len(in.Attachments) != 0 || len(in.Snapshots) != 0 {
					t.Fatalf("wrong draft at the saver: %+v", in)
				}
				switch action {
				case "save rejected":
					return rejected
				case "closed":
					l.c.Close()
				case "child gone":
					return l.c.Forget(id)
				case "parent gone":
					return l.c.Forget(parent)
				case "parent arrives":
					finishCreate()
				}
				return nil
			}
			saved, err := l.c.Restore(tap.RefusedWithStart(row), save)
			failure, wantRows := client.WriteFailure{}, []client.WriteID{}
			var message string
			switch action {
			case "save rejected":
				if err != rejected {
					t.Fatalf("save error was hidden: %v", err)
				}
				failure, wantRows, message = before, []client.WriteID{id}, rejected.Error()
			case "closed":
				failure, wantRows, message = before, []client.WriteID{id}, "the client is closed"
			case "child gone":
				message = "this write has no refused input draft"
				failure = client.WriteFailure{ID: id, At: client.Stamp{Millis: l.now.UnixMilli(), Present: true}, Message: message}
			case "parent gone":
				wantRows = []client.WriteID{extra}
			case "parent arrives":
				wantRows = []client.WriteID{parent, extra}
			}
			if saved != (action != "save rejected") || calls != 1 || message == "" && err != nil || message != "" && (err == nil || err.Error() != message) || l.m.WriteFailure != failure {
				t.Fatalf("saved %t, saver calls %d, error %v, WriteFailure %+v; want error %q and failure %+v", saved, calls, err, l.m.WriteFailure, message, failure)
			}
			var ids []client.WriteID
			for _, p := range l.m.Outbox {
				ids = append(ids, p.ID)
			}
			if !slices.Equal(ids, wantRows) || len(l.m.Open) != 0 {
				t.Fatalf("restore changed the wrong rows or opened a destination: %v, want %v", ids, wantRows)
			}
			l.noWire()
		})
	}
}

func TestWriteRuntimeRefreshesOwnOptionsWithNewAttempt(t *testing.T) {
	l := liveWrites(t, false, "setOptions", "options")
	l.inbox(emptyInbox)
	for len(l.m.Projects) == 0 {
		l.posted()()
	}
	l.c.ReadOptions("p")
	old := l.take("options")
	change := client.SetOptions{Project: "p", Extension: "ext", Patch: map[string]client.Scalar{"k": {Kind: client.StringScalar, Text: "new"}}}
	id := sendWrite(t, l.c, change)
	l.take("setOptions").reply <- `{"result":{"value":{"k":"new"}}}`
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone)
	l.cancelled(old)
	fresh := l.take("options")
	if fresh.body != `{"project":"p"}` {
		t.Fatalf("wrong follow-up read: %s", fresh.body)
	}
	fresh.reply <- `{"result":{"items":[{"extension":"ext","schema":{"properties":{"k":{"type":"string"}}},"value":{"k":"new"}}]}}`
	l.posted()()
	if got := l.m.Projects[0].Options; len(got) != 1 || got[0].Value.Text != "new" {
		t.Fatalf("readback did not receive actual options: %+v", got)
	}
	id = sendWrite(t, l.c, change)
	l.take("setOptions").reply <- `{"refused":{"code":"bad_options","message":"Options do not fit.","errors":[{"path":"/k","keyword":"format","message":"expected format model"}]}}`
	l.posted()()
	if p := writeRow(t, &l.m, id, client.WriteRefused); p.Refusal.Code != "bad_options" || p.OptionExtension != "ext" || !slices.Equal(l.m.WriteProblems, []client.WriteProblem{{ID: id, Problem: client.Problem{Path: "/k", Keyword: "format", Message: "expected format model"}}}) {
		t.Fatalf("missing per-field rejection: %+v, %+v", p, l.m.WriteProblems)
	}
	if l.m.Projects[0].Options[0].Value.Text != "new" {
		t.Fatal("the refused option replaced authoritative values")
	}
}

func TestWriteRuntimeUnauthorizedIsNotRevocation(t *testing.T) {
	l := liveWrites(t, false, "input")
	inbox := l.inbox(emptyInbox)
	id := sendWrite(t, l.c, client.InputWrite{Conv: writeConv, Text: "one"})
	l.take("input").reply <- `{"refused":{"code":"unauthorized","message":"Send a valid device token."}}`
	l.posted()()
	writeRow(t, &l.m, id, client.WriteRefused)
	if l.m.Authorization.Code != "unauthorized" || l.m.Link.State == client.Revoked {
		t.Fatalf("wrong link facts: %+v, %+v", l.m.Authorization, l.m.Link)
	}
	held := sendWrite(t, l.c, client.InputWrite{Conv: writeConv, Text: "hold while unauthorized"})
	writeRow(t, &l.m, held, client.WriteWaiting)
	l.noWire()
	inbox.reply <- `{"end":{"reason":"revoked"}}`
	l.posted()()
	if l.m.Link.State != client.Revoked {
		t.Fatalf("no explicit revocation: %+v", l.m.Link)
	}
	if _, err := l.c.Send(client.InputWrite{Conv: writeConv, Text: "revoked"}); err == nil {
		t.Fatal("revoked device accepted a new write")
	}
	l.c.Reconnect()
	l.advance(10 * time.Second)
	l.noWire()
}

func TestWriteRuntimeUnknownAnswerUsesReadsNotAnotherAnswer(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		t.Run(fmt.Sprint(recorded), func(t *testing.T) {
			l := liveWrites(t, false, "answer", "decision")
			first := l.inbox(openInbox)
			l.c.Watch(writeDecision)
			l.take("decision").reply <- openDecision
			l.posted()()
			r, ok := l.m.Review(writeDecision, "yes", nil)
			if !ok || !r.Decision().AnnotationImages || !l.m.CanAnswer(r) {
				t.Fatalf("missing current readback/capability: %+v", r.Decision())
			}
			l.c.Watch(client.DecisionRef{}) // recovery cannot depend on the user staying on this decision
			id := l.c.Answer(r)
			if id == "" {
				t.Fatalf("Answer: %+v", l.m.WriteFailure)
			}
			x := l.take("answer")
			x.reply <- `{"unknown":{"code":"storage_failed","message":"no reply"}}`
			l.posted()()
			if p := writeRow(t, &l.m, id, client.WriteUnknown); p.CanRetry {
				t.Fatal("answer had ordinary retry enabled")
			}
			_ = l.c.Retry(id)
			l.cancelled(first)
			if recorded {
				l.inbox(emptyInbox)
				l.take("decision").reply <- `{"result":{"decision":{"id":"review","conversation":7,"status":"answered","basis":8,"choice":"yes","by":"device","choices":["yes","no"],"annotations":[]},"text":"Read this"}}`
				l.posted()()
				if p := writeRow(t, &l.m, id, client.WriteDone); !p.AnswerCleared || !p.AnswerRecovered {
					t.Fatalf("missing recovery facts: %+v", p)
				}
			} else {
				l.inbox(openInbox)
				writeRow(t, &l.m, id, client.WriteNotRecorded)
			}
			l.noWire()
		})
	}
}

func TestWriteRuntimeFaultedRecordedAnswerRetainsUploadedReferences(t *testing.T) {
	l := liveWrites(t, false, "answer", "decision")
	l.inbox(emptyInbox)
	l.c.Watch(writeDecision)
	id := strings.Repeat("c", 64) + ".png"
	l.take("decision").reply <- fmt.Sprintf(`{"result":{"decision":{"id":"review","conversation":7,"status":"answered","basis":8,"choice":"yes","continuation":14,"choices":["yes"],"annotations":[{"text":"note","attachments":[{"id":%q,"name":"capture.png"}]}]},"text":"Read this","then":{"status":"terminal","outcome":{"status":"faulted"}}}}`, id)
	l.posted()()
	r, ok := l.m.Recorded(writeDecision)
	if !ok || !l.m.CanAnswer(r) || !slices.Equal(r.NoteAttachments(0), []client.SnapshotRef{{ID: client.SnapshotID(id), Name: "capture.png"}}) {
		t.Fatalf("lost exact authoritative recorded annotations: %v, %+v", ok, r.NoteAttachments(0))
	}
	l.noWire()
}

func TestWriteRuntimeQueueCorrelatesBySubmissionNotText(t *testing.T) {
	l := liveWrites(t, false, "input")
	l.inbox(emptyInbox)
	l.c.Show(client.Stage, writeConv)
	open := l.take("open")
	open.reply <- `{"ops":[["r",{"conversation":{"id":7},"entries":[],"docs":{"pi.inbox":{"items":[{"id":43,"mode":"followUp","content":"same text"}]}}}]]}`
	l.posted()()
	id := sendWrite(t, l.c, client.InputWrite{Conv: writeConv, Text: "same text"})
	l.take("input").reply <- inputDone
	l.posted()()
	if p := writeRow(t, &l.m, id, client.WriteDone); !p.Queued || p.Submission != 43 {
		t.Fatalf("missed held queue evidence: %+v", p)
	}
	other := sendWrite(t, l.c, client.InputWrite{Conv: writeConv, Text: "same text"})
	l.take("input").reply <- `{"result":{"submission":{"id":44}}}`
	l.posted()()
	if p := writeRow(t, &l.m, other, client.WriteDone); p.Queued {
		t.Fatal("same text was mistaken for the same submission")
	}
}

func TestWriteRuntimeDemoSeedReplaysButReopenDoesNot(t *testing.T) {
	_, s, now, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	l := &demoLoop{now: now}
	var m client.Model
	env := client.Env{Local: s, Now: func() time.Time { return l.now }, After: l.after,
		Post: func(func()) { t.Fatal("Demo used a worker") }, Commit: func(f func(*client.Model)) { f(&m) }}
	c := client.DemoWithScenario(design.Fixture, env, client.DemoOutboxReplay)
	t.Cleanup(c.Close)
	if !slices.ContainsFunc(m.Outbox, func(p client.Pending) bool { return p.State == client.WriteUnknown }) {
		t.Fatal("fresh demo lost the recorded unknown input")
	}
	l.advance(200 * time.Millisecond)
	if !slices.ContainsFunc(m.Outbox, func(p client.Pending) bool {
		return p.Kind == "input" && p.State == client.WriteDone && p.Submission == 19
	}) {
		t.Fatal("fresh fixture input did not replay through the demo write driver")
	}
	id := sendWrite(t, c, client.InputWrite{Conv: render3, Text: "no recording for this input"})
	c.Close()
	m = client.Model{}
	c = client.DemoWithScenario(design.Fixture, env, client.DemoOutboxReplay)
	t.Cleanup(c.Close)
	l.advance(3 * time.Second)
	if p := writeRow(t, &m, id, client.WriteUnknown); !p.CanRetry || p.RetryMode != client.RetryManual {
		t.Fatalf("reopen reseeded or automatically resent a restored row: %+v", p)
	}
}
