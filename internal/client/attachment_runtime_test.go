package client_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"tau/internal/client"
	"tau/internal/local"
)

func pngBytes(t *testing.T, large bool) string {
	t.Helper()
	n := 2
	if large {
		n = 680
	}
	pic := image.NewNRGBA(image.Rect(0, 0, n, n))
	var x uint32 = 23
	for i := range pic.Pix {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		pic.Pix[i] = byte(x)
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&b, pic); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func snapshot(t *testing.T, p client.ProjectID, name, data string) client.AttachmentSnapshot {
	t.Helper()
	a, err := client.NewAttachmentSnapshot(p, name, data)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func snapshotID(data, extension string) client.SnapshotID {
	return client.SnapshotID(fmt.Sprintf("%x.%s", sha256.Sum256([]byte(data)), extension))
}

func ackAttachment(id client.SnapshotID) string {
	return fmt.Sprintf(`{"result":{"id":%q}}`, id)
}

func expectUpload(t *testing.T, l *writeLoop, project, mime, data string) writeHTTP {
	t.Helper()
	x := l.take("putAttachment")
	var got struct{ Project, MimeType, Data string }
	if err := json.Unmarshal([]byte(x.body), &got); err != nil || got.Project != project ||
		got.MimeType != mime || got.Data != base64.StdEncoding.EncodeToString([]byte(data)) {
		t.Fatalf("wrong upload: project=%s MIME=%s, base64 length=%d", got.Project, got.MimeType, len(got.Data))
	}
	return x
}

func TestAttachmentCaptureIntegrity(t *testing.T) {
	good := pngBytes(t, false)
	a := snapshot(t, "p", "nested/.visible.png", good)
	if a.Project() != "p" || a.Bytes() != good || a.Ref().Name != "nested/.visible.png" ||
		a.Ref().ID != snapshotID(good, "png") || a.Kind() != client.AttachmentPNG {
		t.Fatal("capture did not preserve the selected PNG")
	}
	apng := binary.BigEndian.AppendUint32(nil, 8)
	apng = append(apng, "acTL"...)
	apng = binary.BigEndian.AppendUint64(apng, 1<<32)
	apng = binary.BigEndian.AppendUint32(apng, crc32.ChecksumIEEE(apng[4:]))
	for _, tc := range []struct{ name, data string }{
		{"../f", "a"}, {"/f", "a"}, {"C:f", "a"}, {"a\\b", "a"}, {"a/./b", "a"}, {"x\x00", "a"},
		{"short.png", good[:len(good)-1]}, {"changed.png", good[:44] + "X" + good[45:]},
		{"trailing.png", good + "garbage"}, {"animated.png", good[:33] + string(apng) + good[33:]},
		{"large.bin", strings.Repeat("x", (16<<20)+1)},
	} {
		if _, err := client.NewAttachmentSnapshot("p", tc.name, tc.data); err == nil {
			t.Errorf("accepted invalid %q", tc.name)
		}
	}
}

func TestAttachmentCapturePersistsPrivatelyWithoutTransport(t *testing.T) {
	l := liveWrites(t, true, "putAttachment", "getAttachment")
	a := snapshot(t, "p", "sub/keep.txt", "vivid")
	if err := l.c.SaveCaptures("p", "draft/1", []client.AttachmentSnapshot{a}); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(l.dir, "servers", "*", "capture-*"))
	if len(files) != 1 {
		t.Fatalf("expected one private capture document: %v", files)
	}
	info, err := os.Stat(files[0])
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("capture document has unexpected permissions: %v, %v", info, err)
	}
	if err := l.c.SaveCaptures("q", "draft/1", []client.AttachmentSnapshot{a}); err == nil {
		t.Fatal("saved a capture in the wrong project")
	}
	l.reopenAttachmentSession()
	got, err := l.c.LoadCaptures("p", "draft/1")
	if err != nil || len(got) != 1 || got[0].Ref() != a.Ref() || got[0].Bytes() != a.Bytes() {
		t.Fatalf("reopened capture: %v, %v", got, err)
	}
	got, err = l.c.LoadCaptures("q", "draft/1")
	if err != nil || len(got) != 0 {
		t.Fatalf("project crossed into another draft: %v, %v", got, err)
	}
	if err := l.c.SaveCaptures("p", "draft/1", nil); err != nil {
		t.Fatal(err)
	}
	if got, err := l.c.LoadCaptures("p", "draft/1"); err != nil || len(got) != 0 {
		t.Fatalf("discard left capture behind: %v, %v", got, err)
	}
	l.inbox(emptyInbox)
	l.noWire()
	l.c.Close()
	if _, err := l.c.LoadCaptures("p", "draft/1"); err == nil {
		t.Fatal("closed session read captures")
	}
	if err := l.c.SaveCaptures("p", "draft/1", []client.AttachmentSnapshot{a}); err == nil {
		t.Fatal("closed session accepted captures")
	}
}

func (l *writeLoop) reopenAttachmentSession() {
	l.c.Close()
	for len(l.post) != 0 {
		(<-l.post)()
	}
	l.m = client.Model{}
	l.c = client.Dial(client.Env{
		Local: l.server, Now: func() time.Time { return l.now }, After: l.after,
		Post: func(f func()) { l.post <- f }, Commit: func(f func(*client.Model)) { f(&l.m) },
	})
	l.Cleanup(l.c.Close)
}

func TestAttachmentSubmissionDurableBeforeFirstUploadAndRefusalRetainsDraft(t *testing.T) {
	for _, tc := range []struct{ name, response, code string }{
		{"wrong hash", ackAttachment(snapshotID("wrong", "txt")), "attachment_not_sent"},
		{"server refusal", `{"refused":{"code":"too_large","message":"Upload refused"}}`, "too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := liveWrites(t, true, "putAttachment", "getAttachment", "input")
			l.inbox(emptyInbox)
			a := snapshot(t, "p", "nested/keep.txt", "original")
			b := snapshot(t, "p", "other.bin", "\x00\xff")
			in := client.InputWrite{Conv: writeConv, Text: "deliver these", Snapshots: []client.AttachmentSnapshot{a, b}}
			id := sendWrite(t, l.c, in)
			up := expectUpload(t, l, "p", "text/plain", "original")
			raw, err := l.server.Read(local.Outbox)
			if err != nil || !bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString([]byte("original")))) ||
				!bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString([]byte("\x00\xff")))) {
				t.Fatal("first upload started before the exact selection was durable")
			}
			up.reply <- tc.response
			l.posted()()
			if got := writeRow(t, &l.m, id, client.WriteRefused).Refusal.Code; got != tc.code {
				t.Fatalf("upload refusal code = %q, want %q", got, tc.code)
			}
			l.noWire()
			l.reopenAttachmentSession()
			l.inbox(emptyInbox)
			draft, err := l.c.OpenDraft(id)
			if err != nil || draft.Text != in.Text || len(draft.Snapshots) != 2 ||
				draft.Snapshots[0].Ref() != a.Ref() || draft.Snapshots[0].Bytes() != "original" ||
				draft.Snapshots[1].Ref() != b.Ref() || draft.Snapshots[1].Bytes() != "\x00\xff" {
				t.Fatalf("lost refused draft: %+v, %v", draft, err)
			}
		})
	}
}

func TestAttachmentWriteCannotDispatchAfterSaveFails(t *testing.T) {
	l := liveWrites(t, true, "putAttachment", "getAttachment", "input")
	l.inbox(emptyInbox)
	a := snapshot(t, "p", "keep.txt", "recover this")
	if err := l.c.SaveCaptures("p", "current", []client.AttachmentSnapshot{a}); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(l.dir, "servers", "*"))
	if len(files) != 1 {
		t.Fatalf("server directory: %v", files)
	}
	if err := os.Mkdir(filepath.Join(files[0], "outbox.json"), 0700); err != nil {
		t.Fatal(err)
	}
	id, err := l.c.Send(client.InputWrite{Conv: writeConv, Text: "do not send alone", Snapshots: []client.AttachmentSnapshot{a}})
	if err == nil || id != "" || !l.m.WriteFailure.Persistence || len(l.m.Outbox) != 0 {
		t.Fatalf("failed save published a write: %q, %v, %+v", id, err, l.m.WriteFailure)
	}
	if got, err := l.c.LoadCaptures("p", "current"); err != nil || len(got) != 1 || got[0].Bytes() != a.Bytes() {
		t.Fatal("save failure lost device draft")
	}
	l.noWire()
}

func TestAttachmentOrderedInputRetryUsesSameProjectBytesRefsAndID(t *testing.T) {
	l := liveWrites(t, true, "putAttachment", "getAttachment", "input")
	l.inbox(emptyInbox)
	a := snapshot(t, "p", "sub/a.txt", "first")
	b := snapshot(t, "p", "b.bin", "\x00\xff")
	wrong := client.ConvRef{Project: "q", ID: writeConv.ID}
	if _, err := l.c.Send(client.InputWrite{Conv: wrong, Text: "do not send", Snapshots: []client.AttachmentSnapshot{a}}); err == nil {
		t.Fatal("accepted a cross-project capture")
	}
	tooMany := make([]client.AttachmentSnapshot, 129)
	for i := range tooMany {
		tooMany[i] = a
	}
	large := snapshot(t, "p", "large.txt", strings.Repeat("a", 8<<20))
	for _, bad := range [][]client.AttachmentSnapshot{tooMany, {large, large, a}} {
		if _, err := l.c.Send(client.InputWrite{Conv: writeConv, Text: "do not send", Snapshots: bad}); err == nil {
			t.Fatal("accepted a selection over the submission limit")
		}
	}
	l.noWire()
	id := sendWrite(t, l.c, client.InputWrite{Conv: writeConv, Text: "exact", Snapshots: []client.AttachmentSnapshot{a, b}})
	uploads := func() writeHTTP {
		expectUpload(t, l, "p", "text/plain", "first").reply <- ackAttachment(snapshotID("first", "txt"))
		expectUpload(t, l, "p", "application/octet-stream", "\x00\xff").reply <- ackAttachment(snapshotID("\x00\xff", "bin"))
		return l.take("input")
	}
	final := uploads()
	wantRefs := fmt.Sprintf(`"attachments":[{"id":%q,"name":"sub/a.txt"},{"id":%q,"name":"b.bin"}]`, a.Ref().ID, b.Ref().ID)
	if !strings.Contains(final.body, wantRefs) || !strings.Contains(final.body, `"project":"p","conversation":7`) {
		t.Fatalf("wrong ordered submission: %s", final.body)
	}
	l.advance(20 * time.Second)
	l.cancelled(final)
	writeRow(t, &l.m, id, client.WriteUnknown)
	l.reopenAttachmentSession()
	l.inbox(emptyInbox)
	l.noWire()
	if err := l.c.Retry(id); err != nil {
		t.Fatal(err)
	}
	replay := uploads()
	if replay.body != final.body {
		t.Fatalf("retry changed exact input: %s vs %s", final.body, replay.body)
	}
	replay.reply <- inputDone
	l.posted()()
	if writeRow(t, &l.m, id, client.WriteDone).Submission != 43 {
		t.Fatal("missing final receipt")
	}
}

func TestAttachmentStartPreflightUnknownAndFirstInput(t *testing.T) {
	for _, tc := range []string{"known", "unknown"} {
		t.Run(tc, func(t *testing.T) {
			l := liveWrites(t, true, "putAttachment", "getAttachment", "create", "input")
			l.inbox(emptyInbox)
			a := snapshot(t, "p", "file.txt", "attachment")
			start := client.Start{Project: "p", Model: "test/images", Text: "open with this", Snapshots: []client.AttachmentSnapshot{a}}
			id := sendWrite(t, l.c, start)
			expectUpload(t, l, "p", "text/plain", a.Bytes()).reply <- ackAttachment(a.Ref().ID)
			create := l.take("create")
			if tc == "unknown" {
				l.advance(20 * time.Second)
				l.cancelled(create)
				writeRow(t, &l.m, id, client.WriteUnknown)
				l.reopenAttachmentSession()
				l.inbox(emptyInbox)
				if _, err := l.c.Send(start); err == nil {
					t.Fatal("unknown create allowed duplicate creation")
				}
				l.noWire()
				return
			}
			create.reply <- `{"result":{"conversation":77}}`
			in := l.take("input")
			if !strings.Contains(in.body, `"project":"p","conversation":77`) || !strings.Contains(in.body, string(a.Ref().ID)) {
				t.Fatalf("create lost or redirected first input: %s", in.body)
			}
			p := writeRow(t, &l.m, id, client.WriteDone)
			draft, ok := p.StartedDraft()
			if !ok || len(draft.Snapshots) != 1 || draft.Snapshots[0].Bytes() != a.Bytes() {
				t.Fatal("create receipt dropped first input bytes")
			}
			in.reply <- `{"refused":{"code":"bad_request","message":"try again"}}`
			l.posted()()
			for _, p := range l.m.Outbox {
				if p.Kind == "input" && p.State == client.WriteRefused {
					d, e := l.c.OpenDraft(p.ID)
					if e == nil && len(d.Snapshots) == 1 && d.Snapshots[0].Bytes() == a.Bytes() && d.Conv.ID == 77 {
						return
					}
				}
			}
			t.Fatal("failed first input did not retain exact draft")
		})
	}
}

const astraModel = "openai/gpt-6.3-astra"
const astraCatalogue = `{"result":{"items":[{"model":"openai/gpt-6.3-astra","name":"GPT-6.3 Astra","imageInput":true}]}}`

func TestAttachmentWorkflowPNG(t *testing.T) {
	const prompt = "Review this image.\nKeep the original prompt."
	const name = "screen.png"
	const refusal = `{"refused":{"code":"image_unsupported","message":"The workflow model does not accept images"}}`
	png := pngBytes(t, false)
	ref := client.SnapshotRef{ID: snapshotID(png, "png"), Name: name}
	for _, tc := range []struct {
		name       string
		workflow   client.ExtensionID
		model      client.ModelID
		create     string
		inputReply string
	}{
		{"explicit_Astra", "", astraModel, `{"project":"p","model":"openai/gpt-6.3-astra"}`, inputDone},
		{"workflow_accepted", "keel", "", `{"project":"p","workflow":"keel"}`, inputDone},
		{"workflow_refused", "keel", "", `{"project":"p","workflow":"keel"}`, refusal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := liveWrites(t, true, "models", "putAttachment", "getAttachment", "create", "input")
			attachmentCatalogue(t, l, astraCatalogue, 1)
			start := client.Start{Project: "p", Workflow: tc.workflow, Model: tc.model, Text: prompt,
				Snapshots: []client.AttachmentSnapshot{snapshot(t, "p", name, png)}}
			id, err := l.c.Send(start)
			if err != nil || id == "" {
				if len(l.m.Outbox) != 0 {
					t.Errorf("failed start left a write in Outbox: %+v", l.m.Outbox)
				}
				l.noWire()
				t.Fatalf("Start: %q, %v", id, err)
			}
			expectUpload(t, l, "p", "image/png", png).reply <- ackAttachment(ref.ID)
			create := l.take("create")
			if create.body != tc.create {
				t.Fatalf("create = %s, want %s", create.body, tc.create)
			}
			wantConv := client.ConvRef{Project: "p", ID: 77}
			create.reply <- `{"result":{"conversation":77}}`
			in := l.take("input")
			var body struct {
				Project      client.ProjectID
				Conversation client.ConversationID
				Text         string
				Attachments  []client.SnapshotRef
				Image        json.RawMessage
			}
			if json.Unmarshal([]byte(in.body), &body) != nil || body.Project != wantConv.Project ||
				body.Conversation != wantConv.ID || body.Text != prompt || len(body.Image) != 0 ||
				!slices.Equal(body.Attachments, []client.SnapshotRef{ref}) {
				t.Fatalf("wrong first input: %s", in.body)
			}
			in.reply <- tc.inputReply
			l.posted()()
			if row := writeRow(t, &l.m, id, client.WriteDone); row.Started != wantConv {
				t.Fatalf("create reported the wrong conversation: %+v", row)
			}
			i := slices.IndexFunc(l.m.Outbox, func(p client.Pending) bool { return p.Kind == "input" })
			if i < 0 {
				t.Fatal("missing first input in Outbox")
			}
			row := l.m.Outbox[i]
			if tc.inputReply == refusal {
				want := client.Refusal{Code: "image_unsupported", Message: "The workflow model does not accept images"}
				if row.State != client.WriteRefused || row.Refusal != want || !row.CanOpenDraft || row.CanRetry {
					t.Fatalf("first input did not surface a recoverable refusal: %+v", row)
				}
				draft, err := l.c.OpenDraft(row.ID)
				if err != nil || draft.Conv != wantConv || draft.Text != prompt || len(draft.Attachments) != 0 ||
					len(draft.Snapshots) != 1 || draft.Snapshots[0].Ref() != ref || draft.Snapshots[0].Bytes() != png {
					t.Fatalf("first input did not recover the original draft in %v: %+v, %v", wantConv, draft, err)
				}
			} else if row.State != client.WriteDone || row.Submission != 43 {
				t.Fatalf("first input not acknowledged: %+v", row)
			}
			l.noWire()
		})
	}
}

func rejectAttachmentWrite(t *testing.T, l *writeLoop, w client.Write) error {
	t.Helper()
	id, err := l.c.Send(w)
	if id != "" || err == nil || len(l.m.Outbox) != 0 {
		t.Fatalf("%T should be rejected without a write: %q, %v, outbox=%+v", w, id, err, l.m.Outbox)
	}
	return err
}

func TestAttachmentWorkflowPNGPreflight(t *testing.T) {
	l := liveWrites(t, true, "models", "putAttachment", "getAttachment", "create", "input")
	start := client.Start{Project: "p", Workflow: "keel", Text: "keep draft",
		Snapshots: []client.AttachmentSnapshot{snapshot(t, "p", "screen.png", pngBytes(t, false))}}
	if err := rejectAttachmentWrite(t, l, start); err.Error() != "attachment capabilities are not known yet" {
		t.Fatalf("expected a discovery refusal, not an offline or model refusal: %v", err)
	}
	attachmentCatalogue(t, l, astraCatalogue, 1)
	start.Model = astraModel
	rejectAttachmentWrite(t, l, start)
	l.noWire()
}

func TestAttachmentPNGInputRequiresLiveImageModel(t *testing.T) {
	l := liveWrites(t, true, "models", "putAttachment", "getAttachment", "input")
	attachmentCatalogue(t, l, astraCatalogue, 1)
	in := client.InputWrite{Conv: writeConv, Text: "keep draft",
		Snapshots: []client.AttachmentSnapshot{snapshot(t, "p", "screen.png", pngBytes(t, false))}}
	l.c.Show(client.Stage, writeConv)
	open := l.take("open")
	open.reply <- runningOpen // live, but has not advertised a model
	l.posted()()
	rejectAttachmentWrite(t, l, in)
	open.reply <- `{"ops":[["r",{"conversation":{"id":7},"entries":[],"docs":{"pi.agent":{"model":{"provider":"openai","modelId":"gpt-6.3-astra"}}}}]]}`
	l.posted()()
	open.reply <- failedStream
	l.posted()()
	if len(l.m.Open) != 1 || l.m.Open[0].StreamLive || l.m.Open[0].Agent.Model != astraModel || !l.m.WriteReady() {
		t.Fatal("expected a stale image-capable conversation with writes otherwise ready")
	}
	rejectAttachmentWrite(t, l, in)
	l.noWire()
}

func TestAttachmentSubmissionRejectsPartialCapabilities(t *testing.T) {
	for _, call := range []string{"putAttachment", "getAttachment"} {
		t.Run(call, func(t *testing.T) {
			l := liveWrites(t, true, call, "create", "input")
			l.inbox(emptyInbox)
			file := snapshot(t, "p", "file.txt", "actual")
			png := snapshot(t, "p", "screen.png", pngBytes(t, false))
			rejectAttachmentWrite(t, l, client.InputWrite{Conv: writeConv, Text: "do not send alone", Snapshots: []client.AttachmentSnapshot{file}})
			rejectAttachmentWrite(t, l, client.Start{Project: "p", Workflow: "keel", Text: "do not send alone", Snapshots: []client.AttachmentSnapshot{png}})
			l.noWire()
		})
	}
}

func TestAttachmentCreateWithoutDurableFirstInputDoesNotLoseCapture(t *testing.T) {
	l := liveWrites(t, true, "putAttachment", "getAttachment", "create", "input", "setModel")
	l.inbox(emptyInbox)
	a := snapshot(t, "p", "file.txt", "attachment")
	id := sendWrite(t, l.c, client.Start{Project: "p", Model: "test/images", Thinking: "high", Snapshots: []client.AttachmentSnapshot{a}})
	expectUpload(t, l, "p", "text/plain", a.Bytes()).reply <- ackAttachment(a.Ref().ID)
	l.take("create").reply <- `{"result":{"conversation":77}}`
	thinking := l.take("setModel")
	paths, _ := filepath.Glob(filepath.Join(l.dir, "servers", "*", "outbox.json"))
	if len(paths) != 1 {
		t.Fatalf("cannot find saved create: %v", paths)
	}
	outbox := paths[0]
	if err := os.Rename(outbox, outbox+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outbox, 0700); err != nil {
		t.Fatal(err)
	}
	thinking.reply <- `{"result":{}}`
	l.posted()()
	if !l.m.WriteFailure.Persistence {
		t.Fatal("failed first-input save did not surface")
	}
	l.noWire()
	l.c.Close()
	if err := os.Remove(outbox); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(outbox+".saved", outbox); err != nil {
		t.Fatal(err)
	}
	l.now = l.now.Add(2 * time.Minute)
	l.reopenAttachmentSession()
	l.inbox(emptyInbox)
	p := writeRow(t, &l.m, id, client.WriteDone)
	d, ok := p.StartedDraft()
	if !ok || d.Conv.ID != 77 || len(d.Snapshots) != 1 || d.Snapshots[0].Bytes() != a.Bytes() {
		t.Fatal("the create receipt replaced the only durable draft before its first input was saved")
	}
	l.noWire()
}

func attachmentCatalogue(t *testing.T, l *writeLoop, catalogue string, modelCount int) {
	t.Helper()
	// Handshake starts the catalogue and inbox concurrently.
	first := l.take("models", "inbox")
	if first.name == "models" {
		first.reply <- catalogue
		l.take("inbox").reply <- emptyInbox
	} else {
		first.reply <- emptyInbox
		l.take("models").reply <- catalogue
	}
	for !l.m.WriteReady() || len(l.m.Models) != modelCount {
		l.posted()()
	}
}

func TestAttachmentLegacyPreflightsActualModelAndWholeRequest(t *testing.T) {
	l := liveWrites(t, false, "models", "create", "input")
	attachmentCatalogue(t, l, `{"result":{"items":[{"model":"test/images","imageInput":true},{"model":"test/text"}]}}`, 2)
	small := snapshot(t, "p", "screen.png", pngBytes(t, false))
	large := snapshot(t, "p", "large.png", pngBytes(t, true))
	text := snapshot(t, "p", "sub/n.txt", "original")
	binary := snapshot(t, "p", "raw.bin", "\x00")
	for _, tc := range []struct {
		model client.ModelID
		files []client.AttachmentSnapshot
	}{
		{"test/text", []client.AttachmentSnapshot{small}},
		{"missing", []client.AttachmentSnapshot{small}},
		{"test/images", []client.AttachmentSnapshot{large}},
		{"test/images", []client.AttachmentSnapshot{small, small}},
		{"test/images", []client.AttachmentSnapshot{binary}},
	} {
		if id, err := l.c.Send(client.Start{Project: "p", Model: tc.model, Text: "do not send alone", Snapshots: tc.files}); id != "" || err == nil {
			t.Fatalf("legacy accepted unsupported submission for %s: %q, %v", tc.model, id, err)
		}
	}
	l.noWire()
	sendWrite(t, l.c, client.Start{Project: "p", Model: "test/images", Text: "prompt", Snapshots: []client.AttachmentSnapshot{small, text}})
	l.take("create").reply <- `{"result":{"conversation":77}}`
	in := l.take("input")
	var body struct {
		Text        string
		Attachments []any
		Image       struct{ MimeType, Data string }
	}
	if json.Unmarshal([]byte(in.body), &body) != nil || body.Text != "prompt\n\nsub/n.txt:\noriginal" ||
		len(body.Attachments) != 0 || body.Image.MimeType != "image/png" || body.Image.Data != base64.StdEncoding.EncodeToString([]byte(small.Bytes())) {
		t.Fatalf("legacy input changed bytes or omitted file: %s", in.body)
	}
}

func TestAttachmentAnswerWaitsForFreshConfirmationAndRecoversStoredReview(t *testing.T) {
	l := liveWrites(t, true, "decision", "answer", "putAttachment", "getAttachment")
	l.inbox(openInbox)
	l.c.Watch(writeDecision)
	l.take("decision").reply <- openDecision
	l.posted()()
	a := snapshot(t, "p", "review/image.png", pngBytes(t, false))
	note := client.Note{Scope: client.PassageNote, Start: 0, End: 4, Text: "same passage"}
	r, ok := l.m.ReviewWithCaptures(writeDecision, "yes", []client.Note{note}, [][]client.AttachmentSnapshot{{a}})
	if !ok || !l.m.CanAnswer(r) || len(r.NoteAttachments(0)) != 1 || r.NoteAttachments(0)[0] != a.Ref() {
		t.Fatal("readback did not pin selected image")
	}
	l.noWire() // cancel the readback by dropping it; reopening is still local
	r, _ = l.m.ReviewWithCaptures(writeDecision, "yes", []client.Note{note}, [][]client.AttachmentSnapshot{{a}})
	id := l.c.Answer(r)
	if id == "" {
		t.Fatal("fresh answer was not accepted")
	}
	expectUpload(t, l, "p", "image/png", a.Bytes()).reply <- ackAttachment(a.Ref().ID)
	final := l.take("answer")
	if !strings.Contains(final.body, `"range":{"start":0,"end":4}`) || !strings.Contains(final.body, string(a.Ref().ID)) {
		t.Fatalf("answer did not keep image on the note: %s", final.body)
	}
	l.advance(20 * time.Second)
	l.cancelled(final)
	writeRow(t, &l.m, id, client.WriteUnknown)
	renewed := l.take("inbox") // leave reconciliation pending; show the pinned decision and review first
	_ = renewed
	stored, ok := l.m.Stored(id)
	if !ok || stored.NoteAttachments(0)[0] != a.Ref() {
		t.Fatal("stored review lost refs")
	}
	if forbidden := l.c.Answer(stored); forbidden != "" {
		t.Fatal("stale/renewing connection allowed answer")
	}
	l.reopenAttachmentSession()
	l.inbox(emptyInbox)
	l.take("decision").reply <- `{"unknown":{"code":"busy","message":"No current evidence"}}`
	l.posted()()
	l.c.Watch(writeDecision)
	l.take("decision").reply <- openDecision
	l.posted()()
	stored, ok = l.m.Stored(id)
	if !ok || !l.m.CanAnswer(stored) || stored.NoteAttachments(0)[0] != a.Ref() {
		t.Fatal("restored readback has no exact answer")
	}
	if got := l.c.Answer(stored); got != id {
		t.Fatalf("stored answer changed row: %q vs %q", got, id)
	}
	expectUpload(t, l, "p", "image/png", a.Bytes()).reply <- ackAttachment(a.Ref().ID)
	if retry := l.take("answer"); retry.body != final.body {
		t.Fatalf("stored answer changed body: %s", retry.body)
	}
}

func TestAttachmentTransferInterruptionDiscardsLateUploadReceipt(t *testing.T) {
	l := liveWrites(t, false, "putAttachment", "getAttachment", "create")
	inbox := l.inbox(emptyInbox)
	a := snapshot(t, "p", "file.txt", "frozen capture")
	id := sendWrite(t, l.c, client.Start{Project: "p", Model: "model", Text: "first input", Snapshots: []client.AttachmentSnapshot{a}})
	upload := expectUpload(t, l, "p", "text/plain", a.Bytes())
	upload.reply <- ackAttachment(a.Ref().ID)
	late := l.posted()

	l.c.Reconnect()
	l.cancelled(inbox)
	p := writeRow(t, &l.m, id, client.WriteRefused)
	draft, ok := p.RecoveredDraft()
	if p.Refusal.Code != "attachment_not_sent" || p.Started != (client.ConvRef{}) ||
		!ok || draft.Text != "first input" || len(draft.Snapshots) != 1 ||
		draft.Snapshots[0].Ref() != a.Ref() || draft.Snapshots[0].Bytes() != a.Bytes() {
		t.Fatalf("interrupted upload did not retain the unsent draft: %+v, %+v", p, draft)
	}
	l.inbox(emptyInbox)
	late()
	writeRow(t, &l.m, id, client.WriteRefused)
	l.noWire() // not even a create after reconnect
}

func TestAttachmentReadDeadlineDetachesCallbackBeforeLateReply(t *testing.T) {
	l := liveWrites(t, false, "getAttachment")
	l.inbox(emptyInbox)
	const content = "frozen capture"
	want := snapshotID(content, "txt")
	good := fmt.Sprintf(`{"result":{"mimeType":"text/plain","data":%q}}`, base64.StdEncoding.EncodeToString([]byte(content)))
	var cancel func()
	var err error
	calls := 0
	cancel, err = l.c.GetAttachment("p", want, func(d client.AttachmentData, err error) {
		calls++
		if err == nil || d.Bytes() != "" {
			t.Fatalf("deadline delivered data instead of an error: %+v, %v", d, err)
		}
		cancel() // a callback may dispose of its own request
	})
	if err != nil {
		t.Fatal(err)
	}
	x := l.take("getAttachment")
	x.reply <- good
	late := l.posted()
	l.advance(20*time.Second - time.Millisecond)
	if calls != 0 {
		t.Fatal("attachment timed out before its deadline")
	}
	l.advance(time.Millisecond)
	late()
	if calls != 1 {
		t.Fatalf("callback count after deadline and late delivery: %d", calls)
	}

	_, err = l.c.GetAttachment("p", want, func(d client.AttachmentData, err error) {
		calls++
		if err != nil || d.Bytes() != content {
			t.Fatalf("replacement read: %+v, %v", d, err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	l.take("getAttachment").reply <- good
	l.posted()()
	l.advance(20 * time.Second)
	if calls != 2 {
		t.Fatalf("callback count after successful replacement and its deadline: %d", calls)
	}
}

func TestAttachmentReadRejectsUntrustedPayloadAndDiscardsCancelledOrStale(t *testing.T) {
	l := liveWrites(t, false, "getAttachment")
	l.inbox(emptyInbox)
	img := pngBytes(t, false)
	want := snapshotID(img, "png")
	good := fmt.Sprintf(`{"result":{"mimeType":"image/png","data":%q}}`, base64.StdEncoding.EncodeToString([]byte(img)))
	for _, id := range []client.SnapshotID{"file:///tmp/a.png", "http://example.org/file.png", "attachment:" + want} {
		if _, err := l.c.GetAttachment("p", id, func(client.AttachmentData, error) {}); err == nil {
			t.Fatalf("accepted path or URL %q", id)
		}
	}
	for _, frame := range []string{
		strings.Replace(good, "image/png", "text/plain", 1),
		`{"result":{"mimeType":"image/png","data":"eAo="}}`,
		`{"result":{"mimeType":"image/png","data":"eA==\n"}}`,
		`{"result":{"mimeType":"image/png","data":""}}`,
		good,
	} {
		var called bool
		_, err := l.c.GetAttachment("q", want, func(d client.AttachmentData, err error) {
			called = true
			if frame == good {
				if err != nil || d.Bytes() != img || d.Kind() != client.AttachmentPNG {
					t.Fatalf("validated fetch: %v, bytes=%d", err, len(d.Bytes()))
				}
			} else if err == nil || d.Bytes() != "" {
				t.Fatal("exposed invalid payload")
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		x := l.take("getAttachment")
		if x.body != fmt.Sprintf(`{"project":"q","id":%q}`, want) {
			t.Fatalf("download must name exactly its project and ID: %s", x.body)
		}
		x.reply <- frame
		l.posted()()
		if !called {
			t.Fatal("missing download callback")
		}
	}
	callback := func(client.AttachmentData, error) { t.Fatal("stale read delivered") }
	cancel, err := l.c.GetAttachment("p", want, callback)
	if err != nil {
		t.Fatal(err)
	}
	x := l.take("getAttachment")
	cancel()
	l.cancelled(x)
	_, _ = l.c.GetAttachment("p", want, callback)
	l.take("getAttachment").reply <- good
	posted := l.posted()
	l.c.Reconnect()
	posted()
	l.inbox(emptyInbox)
	_, _ = l.c.GetAttachment("p", want, callback)
	x = l.take("getAttachment")
	l.c.Close()
	l.cancelled(x)
	if _, err := l.c.GetAttachment("p", want, callback); err == nil {
		t.Fatal("closed session accepted download")
	}
}
