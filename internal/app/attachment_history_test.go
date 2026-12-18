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

	"tau/internal/client"
	"tau/internal/local"
)

// Earlier's inline summary does not use the basis dock. The same recorded
// passage note and its own screenshot must also appear on the opened #1 page.
// A cached note must not depend on a subsequent poll or reader action to mount.
func TestAttachmentDecisionOpensRecordedHistory(t *testing.T) {
	const oldPassage = "Original toolbar."
	const newPassage = "Revised toolbar."
	const note = "This toolbar clips at the edge."
	const finalPassage = "Review the full request log."
	const finalNote = "The last row is also clipped."
	f := authorityFixture(t)
	obj := func(o map[string]any, k string) map[string]any { return o[k].(map[string]any) }
	calls := obj(f, "calls")
	discovery := obj(obj(obj(f, "server"), "discovery"), "reply")
	refused := obj(discovery, "refused")
	refused["calls"] = append(refused["calls"].([]any), "getAttachment")

	oldInk, newInk, noteInk := color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}, color.NRGBA{G: 255, A: 255}
	recordImage := func(name string, ink color.NRGBA, w, h int) client.SnapshotRef {
		pic := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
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
	oldFigure := recordImage("Toolbar", oldInk, 96, 48)
	newFigure := recordImage("Toolbar", newInk, 96, 48)
	capture := recordImage("Clipping.png", noteInk, 96, 48)
	logInk := color.NRGBA{R: 255, G: 170, A: 255}
	log := recordImage("Request log.png", logInk, 96, 288)
	oldRef := client.DecisionRef{Project: "render-core", ID: "w1:3:design#1"}
	oldRead := obj(obj(calls, "decision"), decisionNotesKey(oldRef))
	old := obj(oldRead, "result")
	oldBody := oldPassage + "\n\n![Toolbar][capture]\n\n[capture]: attachment:" + string(oldFigure.ID) + "\n\n"
	old["text"] = oldBody + finalPassage
	obj(old, "decision")["annotationImages"] = true
	obj(old, "decision")["annotations"] = []map[string]any{{
		"text": note, "range": map[string]int{"start": 0, "end": len(oldPassage)},
		"attachments": []client.SnapshotRef{capture},
	}, {
		"text": finalNote, "range": map[string]int{"start": len(oldBody), "end": len(oldBody) + len(finalPassage)},
		"attachments": []client.SnapshotRef{log},
	}}
	current := obj(obj(obj(calls, "decision"), decisionDemoPath), "result")
	current["text"] = newPassage + "\n\n![Toolbar][capture]\n\n[capture]: attachment:" + string(newFigure.ID)
	delete(obj(obj(f, "local"), "noteDrafts"), decisionDemoPath)
	fixture, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}

	var notes local.NotesFile
	tt, a, currentRoute := mountDecisionTest(t, fixture, decisionDemoRef, 990, func(o *DecisionOptions) {
		notes = o.Notes
		InstallAttachments(o.Client, o.Model).InstallDecision(o)
	})
	readDrafts := func() []byte {
		t.Helper()
		b, err := notes.Read()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	beforeDrafts, beforeOutbox := readDrafts(), slices.Clone(a.Model.Peek().Outbox)
	click := func(t *testing.T, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	inline := func(name, column string, ink color.NRGBA) ui.Rect {
		t.Helper()
		var r ui.Rect
		waitRoot(t, tt, "inline pixels missing for "+name, func() bool {
			var ok bool
			r, ok = tt.Find("Inspect " + name)
			return ok && color.NRGBAModel.Convert(tt.Image().At(int(r.X+r.W/2), int(r.Y+r.H/2))) == ink
		})
		prose := decisionNativeBounds(t, tt, column)
		if !nearDIP(r.W, prose.W) || !nearDIP(r.X, prose.X) || !nearDIP(r.H, r.W/2) {
			t.Fatalf("%s: picture %v does not fill prose column %v at 2:1", name, r, prose)
		}
		return r
	}
	closeInspect := func(t *testing.T, name string, ink color.NRGBA, restoreOpener bool) {
		t.Helper()
		if !tt.Focused("Close attachment preview") {
			t.Fatalf("Inspect %s did not open the viewer", name)
		}
		tt.Advance(100 * time.Millisecond)
		waitRoot(t, tt, "snapshot did not decode", func() bool { return tt.HasText("96 × 48 pixels") })
		r := decisionNativeBounds(t, tt, "Full size: "+name)
		if got := color.NRGBAModel.Convert(tt.Image().At(int(r.X)+48, int(r.Y)+24)); got != ink {
			t.Fatalf("%s displayed the wrong snapshot: pixel %v, want %v", name, got, ink)
		}
		tt.Key(0, ui.KeyEscape)
		if tt.HasText("Close attachment preview") || a.Focus() != StageRegion {
			t.Fatal("Escape did not close the viewer and return to the stage")
		}
		if restoreOpener && !tt.Focused("Inspect "+name) {
			t.Fatalf("Escape did not restore focus to Inspect %s", name)
		}
	}
	clickInspect := func(t *testing.T, name string, ink color.NRGBA) {
		t.Helper()
		click(t, "Inspect "+name)
		closeInspect(t, name, ink, true)
	}
	focusedInspect := func(t *testing.T, name string, ink color.NRGBA) {
		t.Helper()
		cursor := a.Target(StageRegion)
		if err := tt.Focus("Inspect " + name); err != nil {
			t.Fatal(err)
		}
		if !tt.Focused("Inspect "+name) || a.Target(StageRegion) != cursor {
			t.Fatal("focusing the image did not leave the reader cursor in place")
		}
		tt.Key(ui.Shift, ui.KeyEnter)
		tt.KeyRepeat(0, ui.KeyEnter)
		if tt.HasText("Close attachment preview") {
			t.Fatal("modified or repeated Enter opened the viewer")
		}
		tt.Key(0, ui.KeyEnter)
		closeInspect(t, name, ink, true)
		if a.Target(StageRegion) != cursor {
			t.Fatal("inspect moved the reader cursor")
		}
	}
	decisionText(t, tt, newPassage)
	inline("Toolbar", newPassage, newInk)
	decisionNativeCapture(t, tt, "inline-current-review")
	decisionKeys(tt, "gg")
	first := a.Target(StageRegion) // the paragraph before the figure
	decisionKeys(tt, "ggj\n")      // open from the figure passage, not the image button
	closeInspect(t, "Toolbar", newInk, false)
	decisionKeys(tt, "gg")
	t.Run("focused-current-image", func(t *testing.T) { focusedInspect(t, "Toolbar", newInk) })
	t.Run("reader-after-pointer-inspect", func(t *testing.T) {
		decisionKeys(tt, "ggj")
		clickInspect(t, "Toolbar", newInk)
		decisionKeys(tt, "gg\n")
		if a.Target(StageRegion) != first || tt.HasText("Close attachment preview") {
			t.Fatal("after moving to the first paragraph, Enter still targeted the prior Inspect opener")
		}
	})
	t.Run("space-leader-after-inspect", func(t *testing.T) {
		clickInspect(t, "Toolbar", newInk)
		decisionKeys(tt, " mn") // keep focus on Inspect until Space reaches the reader
		if active, _ := tt.TextInputActive(); !active {
			t.Fatal("Space m n did not open the passage note editor")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Key(0, ui.KeyEscape)
	})
	decisionKeys(tt, "Gk")
	pick := a.Target(StageRegion)
	if pick.Choice != "revise" {
		t.Fatal("did not land on the current decision's revise choice")
	}
	stage := ui.Point{X: 500, Y: 400}
	tt.Scroll(stage, 0, -1000)
	click(t, "› Earlier: #1 revise · 2 notes")
	decisionText(t, tt, note)
	inline("Clipping.png", note, noteInk)
	click(t, "Open #1")
	tt.Advance(100 * time.Millisecond) // let the normal Watch read settle
	oldRoute := Route{Kind: RouteDecision, Decision: oldRef}
	if a.Route() != oldRoute || a.Focus() != StageRegion || a.Target(StageRegion).Choice != "" || tt.HasExactText(newPassage) {
		t.Fatal("history navigation leaked the current decision's route, focus or choice")
	}
	paragraph := decisionNativeBounds(t, tt, oldPassage)
	card := decisionNativeBounds(t, tt, note)
	picture := inline("Clipping.png", note, noteInk)
	if card.Y < paragraph.Y+paragraph.H || picture.Y < card.Y+card.H || picture.Y+picture.H > 800 {
		t.Fatalf("recorded note not visible beneath its original passage: paragraph=%v note=%v picture=%v", paragraph, card, picture)
	}
	decisionNativeCapture(t, tt, "inline-earlier-recorded-note")
	t.Run("focused-recorded-image", func(t *testing.T) {
		decisionKeys(tt, "ggjj") // land on the final paragraph, not the note's original passage
		if got := a.Target(StageRegion).Basis.BlockStart; got != len(oldBody) {
			t.Fatalf("reader cursor = %d, want final paragraph at %d", got, len(oldBody))
		}
		tt.Scroll(stage, 0, -1000)
		focusedInspect(t, "Clipping.png", noteInk)
	})
	tt.Scroll(stage, 0, -1000)
	clickInspect(t, "Clipping.png", noteInk)
	tt.Scroll(stage, 0, 400)
	inline("Toolbar", oldPassage, oldInk)
	clickInspect(t, "Toolbar", oldInk)
	tt.Resize(1440, 800)
	waitRoot(t, tt, "the tall note did not render in the margin", func() bool {
		r, ok := tt.Find("Inspect Request log.png")
		return ok && nearDIP(r.H, 960)
	})
	tt.Advance(100 * time.Millisecond)
	tt.Scroll(stage, 0, 5000)
	end := decisionNativeBounds(t, tt, "Inspect Request log.png")
	if y := end.Y + end.H; y >= 774 || color.NRGBAModel.Convert(tt.Image().At(int(end.X)+8, int(y)-8)) != logInk {
		decisionNativeCapture(t, tt, "inline-earlier-margin-unreachable")
		t.Fatalf("the bottom of a tall note cannot scroll into view: %v", end)
	}
	long := decisionNativeBounds(t, tt, "Inspect Request log.png")
	margin := decisionNativeBounds(t, tt, "Decision notes margin")
	if long.X != margin.X || long.W != margin.W || !nearDIP(long.H, 3*margin.W) {
		t.Fatalf("tall note %v does not fill its own column %v", long, margin)
	}
	decisionNativeCapture(t, tt, "inline-earlier-margin-bottom")
	tt.Resize(990, 800)
	tt.Key(ui.Ctrl, ui.KeyO)
	tt.Advance(100 * time.Millisecond)
	decisionText(t, tt, newPassage)
	if a.Route() != currentRoute || a.Focus() != StageRegion || a.Target(StageRegion) != pick || tt.HasExactText(note) {
		t.Fatal("returning from history changed the current decision or its reader target")
	}
	tt.Scroll(stage, 0, -1000)
	clickInspect(t, "Toolbar", newInk)
	if !bytes.Equal(readDrafts(), beforeDrafts) || !slices.Equal(a.Model.Peek().Outbox, beforeOutbox) {
		t.Fatal("viewing history changed the draft file or outbox")
	}
}
