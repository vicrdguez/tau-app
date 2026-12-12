package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

// Earlier's inline summary does not use the basis dock. The same recorded
// passage note and its own screenshot must also appear on the opened #1 page.
// A cached note must not depend on a subsequent poll or reader action to mount.
func TestAttachmentDecisionOpensRecordedHistory(t *testing.T) {
	const oldPassage = "Original toolbar."
	const newPassage = "Revised toolbar."
	const note = "This toolbar clips at the edge."
	f := authorityFixture(t)
	obj := func(o map[string]any, k string) map[string]any { return o[k].(map[string]any) }
	calls := obj(f, "calls")
	discovery := obj(obj(obj(f, "server"), "discovery"), "reply")
	refused := obj(discovery, "refused")
	refused["calls"] = append(refused["calls"].([]any), "getAttachment")

	oldInk, newInk, noteInk := color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}, color.NRGBA{G: 255, A: 255}
	recordImage := func(name string, ink color.NRGBA) client.SnapshotRef {
		pic := image.NewNRGBA(image.Rect(0, 0, 96, 48))
		for y := range 48 {
			for x := range 96 {
				pic.SetNRGBA(x, y, ink)
			}
		}
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, pic); err != nil {
			t.Fatal(err)
		}
		id := authorityPNGID(encoded.Bytes())
		calls["getAttachment "+string(id)] = map[string]any{
			"request": map[string]any{"project": "render-core", "id": id},
			"result":  map[string]any{"mimeType": "image/png", "data": encoded.Bytes()},
		}
		return client.SnapshotRef{ID: id, Name: name}
	}
	oldFigure := recordImage("Toolbar", oldInk)
	newFigure := recordImage("Toolbar", newInk)
	capture := recordImage("Clipping.png", noteInk)
	oldRef := client.DecisionRef{Project: "render-core", ID: "w1:3:design#1"}
	oldRead := obj(obj(calls, "decision"), decisionNotesKey(oldRef))
	old := obj(oldRead, "result")
	old["text"] = oldPassage + "\n\n![Toolbar](attachment:" + string(oldFigure.ID) + ")"
	obj(old, "decision")["annotationImages"] = true
	obj(old, "decision")["annotations"] = []map[string]any{{
		"text": note, "range": map[string]int{"start": 0, "end": len(oldPassage)},
		"attachments": []client.SnapshotRef{capture},
	}}
	current := obj(obj(obj(calls, "decision"), decisionDemoPath), "result")
	current["text"] = newPassage + "\n\n![Toolbar](attachment:" + string(newFigure.ID) + ")"
	delete(obj(obj(f, "local"), "noteDrafts"), decisionDemoPath)
	fixture, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}

	var server local.Server
	tt, a, currentRoute := mountDecisionTest(t, fixture, decisionDemoRef, 990, func(o *DecisionOptions) {
		server = o.Local
		InstallAttachments(PairedSession{Client: o.Client, Model: o.Model, Server: server}).InstallDecision(o)
	})
	readDrafts := func() []byte {
		t.Helper()
		b, err := server.Read(local.Notes)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	beforeDrafts, beforeOutbox := readDrafts(), slices.Clone(a.Model.Peek().Outbox)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	inspect := func(name string, ink color.NRGBA) {
		t.Helper()
		click("Inspect " + name)
		tt.Advance(100 * time.Millisecond)
		waitRoot(t, tt, "snapshot did not decode", func() bool { return tt.HasText("96 × 48 pixels") })
		r := decisionNativeBounds(t, tt, "Full size: "+name)
		if got := color.NRGBAModel.Convert(tt.Image().At(int(r.X)+48, int(r.Y)+24)); got != ink {
			t.Fatalf("%s displayed the wrong snapshot: pixel %v, want %v", name, got, ink)
		}
		tt.Key(0, ui.KeyEscape)
		if !tt.Focused("Inspect "+name) || a.Focus() != StageRegion {
			t.Fatal("inspect did not return to its stage opener")
		}
	}
	decisionText(t, tt, newPassage)
	inspect("Toolbar", newInk)
	decisionKeys(tt, "Gk")
	pick := a.Target(StageRegion)
	if pick.Choice != "revise" {
		t.Fatal("did not land on the current decision's revise choice")
	}
	stage := ui.Point{X: 500, Y: 400}
	tt.Scroll(stage, 0, -1000)
	click("› Earlier: #1 revise · 1 notes")
	decisionText(t, tt, note)
	click("Open #1")
	tt.Advance(100 * time.Millisecond) // let the normal Watch read settle
	oldRoute := Route{Kind: RouteDecision, Decision: oldRef}
	if a.Route() != oldRoute || a.Focus() != StageRegion || a.Target(StageRegion).Choice != "" || tt.HasExactText(newPassage) {
		t.Fatal("history navigation leaked the current decision's route, focus or choice")
	}
	paragraph := decisionNativeBounds(t, tt, oldPassage)
	card := decisionNativeBounds(t, tt, note)
	figure := decisionNativeBounds(t, tt, "Inspect Toolbar")
	if card.Y < paragraph.Y+paragraph.H || card.Y+card.H > figure.Y || card.Y+card.H > 800 {
		t.Fatalf("recorded note not visible beneath its original passage: paragraph=%v note=%v figure=%v", paragraph, card, figure)
	}
	decisionKeys(tt, " ts")
	decisionNativeBounds(t, tt, note) // switching to literal source keeps the recorded card
	decisionKeys(tt, " ts")
	decisionNativeBounds(t, tt, note)
	inspect("Clipping.png", noteInk)
	inspect("Toolbar", oldInk)
	tt.Key(ui.Ctrl, ui.KeyO)
	tt.Advance(100 * time.Millisecond)
	decisionText(t, tt, newPassage)
	if a.Route() != currentRoute || a.Focus() != StageRegion || a.Target(StageRegion) != pick || tt.HasExactText(note) {
		t.Fatal("returning from history changed the current decision or its reader target")
	}
	tt.Scroll(stage, 0, -1000)
	inspect("Toolbar", newInk)
	if !bytes.Equal(readDrafts(), beforeDrafts) || !slices.Equal(a.Model.Peek().Outbox, beforeOutbox) {
		t.Fatal("viewing history changed the draft file or outbox")
	}
}
