//go:build attachment_e2e

package client_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

type attachmentE2E struct {
	t    *testing.T
	c    *client.Client
	m    client.Model
	post chan func()
}

func attachmentDevice(t *testing.T, server local.Server) *attachmentE2E {
	d := &attachmentE2E{t: t, post: make(chan func(), 256)}
	post := func(f func()) { d.post <- f }
	d.c = client.Dial(client.Env{Local: server, Post: post, Commit: func(f func(*client.Model)) { f(&d.m) },
		After: func(delay time.Duration, f func()) func() {
			x := time.AfterFunc(delay, func() { post(f) })
			return func() { x.Stop() }
		}})
	t.Cleanup(d.c.Close)
	d.wait("live and discovered", func() bool { return d.m.WriteReady() })
	if !d.m.Capabilities.PutAttachment || !d.m.Capabilities.GetAttachment {
		t.Fatal("real host does not advertise both attachment calls")
	}
	return d
}

func (d *attachmentE2E) wait(label string, ready func() bool) {
	d.t.Helper()
	timer := time.NewTimer(25 * time.Second)
	defer timer.Stop()
	for !ready() {
		select {
		case f := <-d.post:
			f()
		case <-timer.C:
			d.t.Fatalf("%s did not arrive; link=%+v notices=%+v", label, d.m.Link, d.m.Notices)
		}
	}
}

func (d *attachmentE2E) done(id client.WriteID) client.Pending {
	d.t.Helper()
	var result client.Pending
	d.wait("write receipt", func() bool {
		for _, p := range d.m.Outbox {
			if p.ID != id {
				continue
			}
			if p.State == client.WriteRefused || p.State == client.WriteUnknown {
				d.t.Fatalf("%s: %s: %+v", p.Kind, p.State, p.Refusal)
			}
			result = p
			return p.State == client.WriteDone
		}
		return false
	})
	return result
}

func (d *attachmentE2E) read(project client.ProjectID, id client.SnapshotID) (client.AttachmentData, error) {
	d.t.Helper()
	var called bool
	var data client.AttachmentData
	var received error
	cancel, err := d.c.GetAttachment(project, id, func(got client.AttachmentData, err error) {
		called, data, received = true, got, err
	})
	if err != nil {
		d.t.Fatal(err)
	}
	defer cancel()
	d.wait("getAttachment reply", func() bool { return called })
	return data, received
}

// Use tools/e2e/run-server.sh with TAU_FAUX=1 (unchanged), then issue
// a fresh second device code via HOME="$TAU_STATE" "$TAU_BIN" device pair reader.
// Set TAU_FAUX_SCRIPT to the same private empty script path for server and test.
func TestAttachmentE2E(t *testing.T) {
	if os.Getenv("TAU_ATTACHMENT_E2E") != "1" {
		t.Skip("set TAU_ATTACHMENT_E2E=1 for the real faux server")
	}
	url, token, device, code := os.Getenv("TAU_URL"), os.Getenv("TAU_TOKEN"), os.Getenv("TAU_DEVICE"), os.Getenv("TAU_SECOND_CODE")
	script := os.Getenv("TAU_FAUX_SCRIPT")
	if url == "" || token == "" || device == "" || code == "" || script == "" {
		t.Fatal("missing TAU_URL, TAU_DEVICE, TAU_TOKEN, TAU_SECOND_CODE or TAU_FAUX_SCRIPT")
	}
	first, err := local.Memory().Remember(url, device, token)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	second, err := client.Pair(ctx, local.Memory(), url, code, true)
	if err != nil || second.Device() == first.Device() {
		t.Fatalf("independent pairing failed: %v", err)
	}
	a, b := attachmentDevice(t, first), attachmentDevice(t, second)

	project := client.ProjectID(fmt.Sprintf("go-attachments-%d", os.Getpid()))
	work := t.TempDir()
	a.done(sendWrite(t, a.c, client.Bind{Project: project, Workdir: work}))
	a.wait("actual model supports images", func() bool {
		return slices.ContainsFunc(a.m.Models, func(m client.ModelInfo) bool { return m.ID == "faux/echo" && m.ImageInput })
	})
	created := a.done(sendWrite(t, a.c, client.Start{Project: project, Model: "faux/echo", Text: "initial turn"}))
	conv := created.Started
	if conv.ID == 0 || conv.Project != project {
		t.Fatalf("bad start receipt: %v", conv)
	}
	a.c.Show(client.Stage, conv)
	block := func(d *attachmentE2E, match func(client.Block) bool) bool {
		for _, c := range d.m.Open {
			if c.Ref == conv && slices.ContainsFunc(c.Blocks, match) {
				return true
			}
		}
		return false
	}
	a.wait("first provider reply", func() bool {
		return block(a, func(x client.Block) bool { return strings.Contains(x.Text, "echo: initial turn") })
	})

	img := pngBytes(t, true)
	if len(img) <= 1<<20 {
		t.Fatal("PNG fixture must exceed 1 MiB raw")
	}
	large := snapshot(t, project, "shot.png", img)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	names := []string{"keep.txt", "sub/keep.txt", "omit.txt"}
	originals := []string{"sienna captured", "indigo captured", "never share this"}
	for i, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(originals[i]), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files := []client.AttachmentSnapshot{large}
	for _, name := range names[:2] {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, snapshot(t, project, name, string(raw)))
	}
	if err := a.c.SaveCaptures(project, "active-chat", files); err != nil {
		t.Fatal(err)
	}
	if _, err := b.read(project, large.Ref().ID); err == nil {
		t.Fatal("selection uploaded before explicit submission")
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("changed after capture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := a.c.LoadCaptures(project, "active-chat")
	if err != nil {
		t.Fatal(err)
	}
	// The unchanged faux provider emits this tool call only if it computes
	// the full SHA-256 of the PNG in the actual model context.
	sentinel := filepath.Join(work, "provider-proof.txt")
	if err := os.WriteFile(sentinel, []byte("provider step verified"), 0600); err != nil {
		t.Fatal(err)
	}
	step, err := json.Marshal([]map[string]any{{
		"expectImage": strings.TrimSuffix(string(large.Ref().ID), ".png"),
		"tool":        "read", "arguments": map[string]string{"path": sentinel},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, step, 0600); err != nil {
		t.Fatal(err)
	}
	receipt := a.done(sendWrite(t, a.c, client.InputWrite{Conv: conv, Text: "check these files", Snapshots: saved}))
	if receipt.Submission == 0 || receipt.Conv != conv {
		t.Fatalf("input was not accepted in the existing conversation: %v", receipt)
	}
	a.wait("provider step gated by full image SHA-256", func() bool {
		return block(a, func(x client.Block) bool {
			return x.Kind == client.ToolCallBlock && x.Name == "read" && x.Argument == "path" && x.ArgumentText == sentinel
		})
	})
	b.c.Show(client.Stage, conv)
	b.wait("second device's recorded image block", func() bool {
		return block(b, func(x client.Block) bool { return x.Kind == client.ImageBlock && x.ImageBytes == img })
	})
	for i, name := range names[:2] {
		text := "Attachment: " + name + "\n" + originals[i]
		b.wait("recorded relative name and frozen text", func() bool {
			return block(b, func(x client.Block) bool { return x.Text == text })
		})
	}
	for _, f := range files {
		d, err := b.read(project, f.Ref().ID)
		if err != nil || d.Bytes() != f.Bytes() {
			t.Fatalf("second device read %q: %v, bytes=%d, want %d", f.Ref().Name, err, len(d.Bytes()), len(f.Bytes()))
		}
	}
	if _, err := b.read(project, snapshotID(originals[2], "txt")); err == nil {
		t.Fatal("unselected file was uploaded")
	}
	if block(b, func(x client.Block) bool {
		return strings.Contains(x.Text, originals[2]) || strings.Contains(x.Text, "changed after capture")
	}) {
		t.Fatal("unselected or modified bytes reached the transcript")
	}
	t.Logf("confirmed %d exact PNG bytes in conversation %d with an independent device; provider verified %s", len(img), conv.ID, large.Ref().ID)
}
