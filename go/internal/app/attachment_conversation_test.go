package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
)

func TestAttachmentRestoreInputRestoresBytesToPinnedConversation(t *testing.T) {
	_, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	ui.NewTester(func() {
		ctx := ui.Current()
		model := ui.NewStore(client.Model{})
		c := client.Demo(design.Fixture, client.Env{Local: server, Post: ctx.Post, After: ctx.After, Commit: model.Update})
		ui.OnCleanup(c.Close)
		d := LoadConversationDrafts(server)
		o := ConversationOptions{Client: c, Drafts: d}
		InstallAttachments(PairedSession{Client: c, Model: model, Server: server}).InstallConversation(&o)

		ref := client.ConvRef{Project: "render-core", ID: 41}
		f, err := client.NewAttachmentSnapshot(ref.Project, "nested/picture.png", string(testAttachmentPNG(t)))
		if err != nil {
			t.Fatal(err)
		}
		in := client.InputWrite{Conv: ref, Text: "keep the exact prompt", Snapshots: []client.AttachmentSnapshot{f}}
		if err := d.RestoreInput(in); err != nil {
			t.Fatal(err)
		}
		restored := LoadConversationDrafts(server).forRef(ref).Peek()
		if len(restored.Attachments) != 1 || restored.Attachments[0] != f.Ref() || restored.Text != in.Text {
			t.Fatal("restore lost the prompt or immutable reference")
		}
		stored, err := c.LoadCaptures(ref.Project, conversationAttachmentSlot(ref))
		if err != nil || len(stored) != 1 || stored[0].Bytes() != f.Bytes() {
			t.Fatal("restore failed to persist exact bytes with the pinned conversation")
		}
		in.Text = "different attempt"
		if d.RestoreInput(in) == nil || d.forRef(ref).Peek().Text != restored.Text {
			t.Fatal("restore replaced an existing draft")
		}
	}, 700, 620).Close()
}
