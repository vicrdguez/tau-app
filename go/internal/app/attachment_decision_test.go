package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

func TestAttachmentDecisionCapturePinsPassageBeforeReadback(t *testing.T) {
	const passage = "The toolbar clips here."
	const note = "Compare this screenshot."
	var doc map[string]any
	if err := json.Unmarshal(decisionTestFixture(t, passage+"\n\nAnother passage."), &doc); err != nil {
		t.Fatal(err)
	}
	obj := func(o map[string]any, k string) map[string]any { return o[k].(map[string]any) }
	result := obj(obj(obj(obj(doc, "calls"), "decision"), decisionDemoPath), "result")
	obj(result, "decision")["annotationImages"] = true
	discovery := obj(obj(obj(obj(doc, "server"), "discovery"), "reply"), "refused")
	discovery["calls"] = append(discovery["calls"].([]any), "putAttachment", "getAttachment")
	fixture, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var review ReadbackOptions
	var attachments *AttachmentUI
	tt, a, route := mountDecisionTest(t, fixture, decisionDemoRef, 900, func(o *DecisionOptions) {
		attachments = InstallAttachments(PairedSession{Client: o.Client, Model: o.Model, Server: o.Local})
		attachments.InstallDecision(o)
		o.openReadback = func(a *App, r Run, opt ReadbackOptions) {
			review = opt
			o.Recovery.OpenReadback(a, r, opt)
		}
	})
	decisionKeys(tt, "gg mn")
	tt.Type(note)
	original := testAttachmentPNG(t)
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, original))))
	tt.Key(ui.Cmd, ui.KeyV)
	decisionText(t, tt, "Screenshot.png")
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	decisionKeys(tt, " ad")
	tt.Advance(500 * time.Millisecond)
	if len(review.Notes) != 1 || len(review.Captures) != 1 || len(review.Captures[0]) != 1 ||
		review.Captures[0][0].Bytes() != string(original) {
		t.Fatal("readback did not receive the locally captured screenshot")
	}
	n := review.Notes[0]
	if n.Scope != client.PassageNote || n.Text != note || n.Start != 0 || n.End != len(passage) {
		t.Fatalf("readback has a different passage: %+v", n)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEscape)
	if a.Route() != route || a.Focus() != StageRegion {
		t.Fatal("cancelling did not restore the decision")
	}
	m := a.Model.Peek()
	for _, p := range m.Outbox {
		if p.Kind == "answer" || p.Kind == "putAttachment" {
			t.Fatal("opening or cancelling readback sent a write")
		}
	}
	files, err := attachments.Client.LoadCaptures(route.Decision.Project, decisionAttachmentSlot(route.Decision))
	if err != nil || len(files) != 1 || files[0].Bytes() != string(original) {
		t.Fatal("cancelling readback lost the snapshot")
	}
}
