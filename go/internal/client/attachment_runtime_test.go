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
	"strings"
	"testing"
	"time"

	"tau/go/internal/client"
	"tau/go/internal/local"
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

func TestAttachmentSubmissionRejectsPartialCapabilities(t *testing.T) {
	for _, call := range []string{"putAttachment", "getAttachment"} {
		t.Run(call, func(t *testing.T) {
			l := liveWrites(t, true, call, "input")
			l.inbox(emptyInbox)
			file := snapshot(t, "p", "file.txt", "actual")
			id, err := l.c.Send(client.InputWrite{Conv: writeConv, Text: "do not send alone", Snapshots: []client.AttachmentSnapshot{file}})
			if err == nil || id != "" || len(l.m.Outbox) != 0 {
				t.Fatalf("partial capability allowed a submission: %q, %v, %+v", id, err, l.m.Outbox)
			}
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

func TestAttachmentLegacyPreflightsActualModelAndWholeRequest(t *testing.T) {
	l := liveWrites(t, false, "models", "create", "input")
	// Handshake starts the catalogue and inbox concurrently.
	for seen := 0; seen < 2; {
		select {
		case f := <-l.post:
			f()
		case x := <-l.calls:
			switch x.name {
			case "models":
				x.reply <- `{"result":{"items":[{"model":"test/images","imageInput":true},{"model":"test/text"}]}}`
			case "inbox":
				x.reply <- emptyInbox
			default:
				t.Fatalf("unexpected startup call %s", x.name)
			}
			seen++
		case <-time.After(3 * time.Second):
			t.Fatal("inbox or catalogue did not start")
		}
	}
	for !l.m.WriteReady() || len(l.m.Models) != 2 {
		l.posted()()
	}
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
