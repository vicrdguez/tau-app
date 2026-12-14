package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/attachfiles"
	"tau/internal/client"
)

func TestAttachmentStartDraftRestoresAndRemovesExactCopy(t *testing.T) {
	profile, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	var c *client.Client
	mount := func() *ui.Tester {
		return ui.NewTester(func() {
			MountRoot(RootOptions{Profile: profile, ReduceMotion: true,
				Dial: func(env client.Env) *client.Client {
					c = client.Demo(design.Fixture, env)
					return c
				},
				Paired: func(s PairedSession) ShellOptions {
					start := newStartPage(s.Client, s.Model, s.Server.StartFile())
					InstallAttachments(s.Client, s.Model).installStart(start)
					return ShellOptions{Initial: Route{Kind: RouteStart}, Pages: Pages{Start: start.screen()}}
				}})
		}, 900, 680)
	}
	w := mount()
	w.Advance(100 * time.Millisecond)
	w.Type("Keep my prompt")
	img := testAttachmentPNG(t)
	w.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, img))))
	w.Key(ui.Cmd, ui.KeyV)
	wantAttachText(t, w, "Screenshot.png")
	if !w.Focused(startPrompt) {
		t.Fatal("capture moved focus")
	}
	assertStartDraft(t, server, "render-core", "Keep my prompt")
	w.Close()
	w = mount()
	defer w.Close()
	w.Advance(100 * time.Millisecond)
	wantAttachText(t, w, "Screenshot.png")
	clickAttach(t, w, "Inspect Screenshot.png")
	waitAttachmentText(t, w, "96 × 48 pixels")
	w.Key(0, ui.KeyEscape)
	clickAttach(t, w, "Remove Screenshot.png")
	if w.HasExactText("Screenshot.png") {
		t.Fatal("removed snapshot still in the draft")
	}
	assertStartDraft(t, server, "render-core", "Keep my prompt")
	files, err := c.LoadCaptures("render-core", startAttachmentSlot)
	if err != nil || len(files) != 0 {
		t.Fatal("removed attachment retained a device copy")
	}
}

func TestAttachmentDraftRejectsCombinedLimitsAndKeepsOldRefs(t *testing.T) {
	_, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	var model client.Model
	c := client.Demo(design.Fixture, client.Env{Local: server, Commit: func(f func(*client.Model)) { f(&model) },
		After: func(time.Duration, func()) func() { return func() {} }})
	defer c.Close()
	d := attachmentDraftSlot{c, "render-core", "test-limit"}
	old, err := client.NewAttachmentSnapshot("render-core", "solid.txt", "kept")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SaveCaptures("render-core", "test-limit", []client.AttachmentSnapshot{old}); err != nil {
		t.Fatal(err)
	}
	refs := []client.SnapshotRef{old.Ref()}

	try := func(files []attachfiles.Snapshot, save func([]client.SnapshotRef) error) {
		t.Helper()
		if err := d.add(refs, files, save); err == nil {
			t.Fatal("the additions should have failed")
		}
		kept, err := c.LoadCaptures("render-core", "test-limit")
		if err != nil || len(kept) != 1 || kept[0].Bytes() != "kept" {
			t.Fatal("a failed addition replaced the old device copy")
		}
	}
	neverSave := func([]client.SnapshotRef) error {
		t.Fatal("an over-budget selection changed draft refs")
		return nil
	}
	try(slices.Repeat([]attachfiles.Snapshot{{Name: "extra.txt", Bytes: "x"}}, 128), neverSave)
	try([]attachfiles.Snapshot{{Name: "too-big", Bytes: string(make([]byte, 16<<20))}}, neverSave)
	try([]attachfiles.Snapshot{{Name: "other.txt", Bytes: "other"}}, func(got []client.SnapshotRef) error {
		if len(got) != 2 || got[0] != old.Ref() {
			t.Fatal("capture did not preserve order and old references")
		}
		return errors.New("draft file cannot be saved")
	})
}
