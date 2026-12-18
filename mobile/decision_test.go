package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

const decisionHomeLabel = "Review the design, render-core #3"

var phoneDecisionRef = client.DecisionRef{Project: "render-core", ID: "w1:3:design#phone"}

const recordedDecisionKey = "render-core/w1:3:design#2"
const phoneDecisionKey = "render-core/w1:3:design#phone"

const archiving = "I recommend hiding archived conversations from the project list. You can still find them in search and restore them later.\n\nThe alternative is to keep them at the bottom of the list, under a separate heading."

// Replace just the decision recording, retaining the real Demo protocol,
// project catalogue, inbox and Home route. No UI injection or fake client.
func decisionRecording(t *testing.T, o appOptions, title, body string, basis int, alter func(map[string]any)) appOptions {
	t.Helper()
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(design.Fixture))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		t.Fatal(err)
	}
	calls := root["calls"].(map[string]any)
	decisions := calls["decision"].(map[string]any)
	// Give the test document its own ref. Demo decorates the original
	// design#2 with extra diagrams; don't alter that recording or its overlay.
	original := decisions[recordedDecisionKey].(map[string]any)["result"].(map[string]any)["decision"].(map[string]any)
	row := map[string]any{}
	for k, v := range original {
		row[k] = v
	}
	row["id"], row["title"], row["basis"] = phoneDecisionRef.ID, title, basis
	decisions[phoneDecisionKey] = map[string]any{"result": map[string]any{"decision": row, "text": body}}
	inbox := root["streams"].(map[string]any)["inbox"].(map[string]any)
	inbox["later"] = nil
	first := inbox["first"].(map[string]any)["ops"].([]any)[0].([]any)[1].(map[string]any)
	first["render-core"].(map[string]any)["w1:3:design"].(map[string]any)["id"] = phoneDecisionRef.ID
	if alter != nil {
		alter(root)
	}
	fixture, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	o.Dial = func(env client.Env) *client.Client { return client.Demo(fixture, env) }
	return o
}

func cleanDecisionDemo(t *testing.T) appOptions {
	t.Helper()
	o := demoOptions(t)
	if err := o.Server.Write(local.Notes, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	setPhoneSetting(t, o.Profile, []string{"theme"}, "tau-paper")
	return o
}

func openPhoneDecision(t *testing.T, p *ui.Tester) {
	t.Helper()
	tap(t, p, decisionHomeLabel)
	p.Advance(60 * time.Millisecond)
	visible(t, p, "render-core · w1:3:design#phone")
}

func typePhoneNote(t *testing.T, p *ui.Tester, text string) {
	t.Helper()
	if !p.Focused("Note text") {
		tap(t, p, "Note text")
	}
	p.Type(text)
	p.Frame()
}

func TestPhoneDecisionNotes(t *testing.T) {
	for _, w := range []float32{320, 390} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			h := w * 2
			o := decisionRecording(t, cleanDecisionDemo(t), "How should archiving work?", archiving, 34, nil)
			p := mountPhone(t, o, w, h)
			defer func() { p.Close() }()
			outboxBefore, err := o.Server.Read(local.Outbox)
			if err != nil {
				t.Fatal(err)
			}
			openPhoneDecision(t, p)
			visible(t, p, "How should archiving work?", "I recommend hiding archived", "The alternative is to keep them")
			tap(t, p, "Add note")
			visible(t, p, "Choose a block", "Whole document")
			snapshot(t, p, fmt.Sprintf("%g-decision-select", w))

			tap(t, p, "Whole document")
			typePhoneNote(t, p, "Clarify the rollout.")
			p.SetInsets(26, 8, 255, 10)
			save := target(t, p, "Save note")
			if save.Y < 26 || save.Y+save.H > h-255 || save.X < 10 || save.X+save.W > w-8 {
				t.Fatalf("Save note outside safe area with keyboard: %v", save)
			}
			snapshot(t, p, fmt.Sprintf("%g-decision-keyboard", w))
			tap(t, p, "Save note")
			p.SetInsets(26, 8, 24, 10)
			visible(t, p, "Clarify the rollout.")

			tap(t, p, "Add note")
			tap(t, p, "Add note to block 1")
			typePhoneNote(t, p, "Keep open decisions visible.")
			tap(t, p, "Save note")
			visible(t, p, "Keep open decisions visible.", "Clarify the rollout.")
			snapshot(t, p, fmt.Sprintf("%g-decision-notes", w))
			tap(t, p, "Edit note on block 1")
			// Edit a saved note, then discard this uncommitted change with Back.
			typePhoneNote(t, p, " NOT SAVED")
			p.Key(0, ui.KeyBack)
			visible(t, p, "Keep open decisions visible.")
			if p.HasText("NOT SAVED") || p.HasText("Needs you") {
				t.Fatal("Back didn't dismiss just the editor")
			}
			tap(t, p, "Edit note on block 1")
			p.Key(0, ui.KeyEnd)
			typePhoneNote(t, p, " Also in search.")
			tap(t, p, "Save note")
			visible(t, p, "Also in search.")
			p.Key(0, ui.KeyBack)
			visible(t, p, "Needs you")
			p.Close()

			p = mountPhone(t, o, w, h)
			openPhoneDecision(t, p)
			visible(t, p, "Also in search.", "Clarify the rollout.")
			tap(t, p, "Edit note on block 1")
			tap(t, p, "Delete note")
			if p.HasText("Also in search.") {
				t.Fatal("deleted note still in context")
			}
			tap(t, p, "Edit whole document note")
			tap(t, p, "Delete note")
			p.Key(0, ui.KeyBack)
			openPhoneDecision(t, p)
			if p.HasText("Also in search.") || p.HasText("Clarify the rollout.") {
				t.Fatal("deleted drafts restored")
			}
			if pending, err := o.Server.Read(local.Outbox); err != nil || !bytes.Equal(pending, outboxBefore) {
				t.Fatalf("note-only edits affected the outbox: %q (%v)", pending, err)
			}
		})
	}
}

func TestPhoneDecisionScrollAndBack(t *testing.T) {
	body := ""
	for i := range 24 {
		body += fmt.Sprintf("Passage %02d: read down the proposal, then choose a block without scrolling back to the beginning.\n\n", i+1)
	}
	p := mountPhone(t, decisionRecording(t, cleanDecisionDemo(t), "A long request", body, 34, nil), 320, 640)
	defer p.Close()
	openPhoneDecision(t, p)
	swipe := func(y, end float32) {
		p.FingerDown(ui.Point{X: 150, Y: y})
		p.FingerMove(ui.Point{X: 150, Y: y - 12}) // cross touch slop, then drag
		p.FingerMove(ui.Point{X: 150, Y: end})
		p.Advance(140 * time.Millisecond) // pause before release to measure position without fling
		p.FingerUp(ui.Point{X: 150, Y: end})
		p.Frame()
	}
	const passage = "Passage 05: read down the proposal, then choose a block without scrolling back to the beginning."
	start := target(t, p, passage)
	swipe(530, 260)
	before := target(t, p, passage)
	if before.Y >= start.Y || before.Y < 86 || before.Y+before.H > 616 {
		t.Fatalf("ordinary scrolling didn't bring passage 5 into view: %v -> %v", start, before)
	}
	tap(t, p, "Add note")
	if after := target(t, p, passage); before != after {
		t.Fatalf("entering note mode moved reader: %v -> %v", before, after)
	}
	swipe(540, 310)
	if after := target(t, p, "Add note to block 5"); after.Y >= before.Y {
		t.Fatalf("couldn't scroll while choosing a block: %v vs %v", after, before)
	}
	tap(t, p, "Whole document")
	visible(t, p, "Whole document note")
	p.Key(0, ui.KeyBack)
	tap(t, p, "Add note")
	p.Key(0, ui.KeyBack)
	if p.HasText("Needs you") {
		t.Fatal("Back in note mode exited the reader")
	}
	target(t, p, "Add note")
	p.Key(0, ui.KeyBack)
	visible(t, p, "Needs you")
}

func TestPhoneDecisionStaleDrafts(t *testing.T) {
	o := cleanDecisionDemo(t)
	original := decisionRecording(t, o, "Original request", archiving, 34, nil)
	p := mountPhone(t, original, 390, 780)
	openPhoneDecision(t, p)
	tap(t, p, "Add note")
	tap(t, p, "Add note to block 1")
	typePhoneNote(t, p, "An older block draft")
	tap(t, p, "Save note")
	p.Close()

	for _, v := range []struct {
		basis int
		text  string
	}{{35, archiving}, {34, archiving + " Revised."}} {
		p = mountPhone(t, decisionRecording(t, o, "Revised request", v.text, v.basis, nil), 390, 780)
		openPhoneDecision(t, p)
		tap(t, p, "Earlier drafts")
		visible(t, p, "An older block draft")
		if _, ok := p.Find("Edit note on block 1"); ok {
			t.Fatal("old note was reattached to a new version")
		}
		p.Close()
	}
	p = mountPhone(t, original, 390, 780)
	defer p.Close()
	openPhoneDecision(t, p)
	target(t, p, "Edit note on block 1")
}

func TestPhoneDecisionNotesIOErrors(t *testing.T) {
	root, tokens := t.TempDir(), t.TempDir()
	for _, dir := range []string{root, tokens} {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TAU_TOKEN_DIR", tokens)
	profile, err := local.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	server, err := profile.Remember("https://phone.example.test", "test-phone", "demo-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Write(local.Notes, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(root, "servers", "*", string(local.Notes)))
	if err != nil || len(files) != 1 {
		t.Fatalf("can't find test device's note file: %v (%v)", files, err)
	}
	o := decisionRecording(t, appOptions{Profile: profile, Server: server, Demo: true}, "A request", archiving, 34, nil)
	p := mountPhone(t, o, 390, 780)
	openPhoneDecision(t, p)
	tap(t, p, "Add note")
	tap(t, p, "Whole document")
	typePhoneNote(t, p, "Don't lose this text.")
	if err := os.WriteFile(files[0], []byte(`broken`), 0600); err != nil {
		t.Fatal(err)
	}
	tap(t, p, "Save note")
	visible(t, p, "Couldn't save")
	if field, ok := p.AccessNamed("Note text"); !ok || field.Value != "Don't lose this text." {
		t.Fatalf("failed save lost editor input: %+v", field)
	}
	if err := os.WriteFile(files[0], []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	tap(t, p, "Save note")
	visible(t, p, "Don't lose this text.")
	p.Close()

	bad := []byte(`{"phoneDrafts":42}`)
	if err := os.WriteFile(files[0], bad, 0600); err != nil {
		t.Fatal(err)
	}
	p = mountPhone(t, o, 390, 780)
	defer p.Close()
	openPhoneDecision(t, p)
	visible(t, p, "Couldn't read notes", "I recommend hiding archived")
	raw, err := os.ReadFile(files[0])
	if err != nil || !bytes.Equal(raw, bad) {
		t.Fatalf("corrupted drafts changed: %q (%v)", raw, err)
	}
}

func TestPhoneDecisionReadStatus(t *testing.T) {
	for _, v := range []struct {
		name, want string
		reply      any
	}{
		{"refused", "The server refused to open this request", map[string]any{"refused": map[string]any{"code": "not_found", "message": "No such request"}}},
		{"no detail yet", "Still waiting for the request", nil},
	} {
		t.Run(v.name, func(t *testing.T) {
			o := decisionRecording(t, cleanDecisionDemo(t), "Readable request", archiving, 34, func(root map[string]any) {
				calls := root["calls"].(map[string]any)["decision"].(map[string]any)
				calls[phoneDecisionKey] = v.reply
			})
			p := mountPhone(t, o, 390, 780)
			defer p.Close()
			openPhoneDecision(t, p)
			p.Advance(5 * time.Second)
			visible(t, p, v.want)
			if _, ok := p.Find("Add note"); ok {
				t.Fatal("notes enabled without the request")
			}
		})
	}
}

func TestPhoneDecisionSupersededWhileEditing(t *testing.T) {
	o := demoOptions(t) // the real recording replaces design#2 with design#3
	p := mountPhone(t, o, 390, 780)
	defer p.Close()
	tap(t, p, decisionHomeLabel)
	p.Advance(60 * time.Millisecond)
	visible(t, p, "render-core · w1:3:design#2")
	if _, ok := p.Find("Edit note on block 1"); ok {
		t.Fatal("an unbound demo fixture draft was attached to the document")
	}
	tap(t, p, "Add note")
	tap(t, p, "Whole document")
	typePhoneNote(t, p, "A draft for version 2 only.")
	p.Advance(3600 * time.Millisecond)
	visible(t, p, "Saving keeps this draft with the version you opened")
	tap(t, p, "Save note")
	visible(t, p, "render-core · w1:3:design#2", "This request was replaced", "A draft for version 2 only.")
	if _, ok := p.Find("Add note"); ok {
		t.Fatal("started a new edit on a superseded request")
	}
	p.Key(0, ui.KeyBack)
	tap(t, p, decisionHomeLabel) // now the same Home label names the replacement ref
	p.Advance(60 * time.Millisecond)
	visible(t, p, "render-core · w1:3:design#3")
	if p.HasText("A draft for version 2 only.") {
		t.Fatal("old editor retargeted to the replacement request")
	}
	tap(t, p, "Earlier drafts")
	visible(t, p, "w1:3:design#2 · basis #34", "A draft for version 2 only.")
}

func TestPhoneDecisionInlineFigure(t *testing.T) {
	id, data := phoneFigurePNG(t, 300)
	tall := image.NewRGBA(image.Rect(0, 0, 80, 320))
	draw.Draw(tall, tall.Bounds(), image.NewUniform(figureCorner), image.Point{}, draw.Src)
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, tall); err != nil {
		t.Fatal(err)
	}
	tallID := fmt.Sprintf("%x.png", sha256.Sum256(pngData.Bytes()))
	caption := "Full request list, including the source identifier " + strings.Repeat("0123456789abcdef", 9) + " and its last result."
	opener := "Inspect figure: " + caption
	const empty = "Inspect figure: Published figure"
	prefix := "Review the latest results.\r\n\r\n"
	passage := "![" + caption + "][results]"
	body := prefix + passage + "\r\n\r\n![](attachment:" + tallID + ")\r\n\r\nEnd of report.\r\n\r\n[results]: attachment:" + id
	o := decisionRecording(t, cleanDecisionDemo(t), "Published results", body, 34, func(root map[string]any) {
		caps := root["server"].(map[string]any)["discovery"].(map[string]any)["reply"].(map[string]any)["refused"].(map[string]any)
		caps["calls"] = append(caps["calls"].([]any), "getAttachment")
		for key, value := range map[string]string{id: data, tallID: base64.StdEncoding.EncodeToString(pngData.Bytes())} {
			root["calls"].(map[string]any)["getAttachment "+key] = map[string]any{
				"request": map[string]any{"project": "render-core", "id": key},
				"result":  map[string]any{"mimeType": "image/png", "data": value},
			}
		}
	})
	p := mountPhone(t, o, 320, 640)
	defer p.Close()
	openPhoneDecision(t, p)
	awaitPhone(t, p, func() bool { return target(t, p, opener).H >= 99 && target(t, p, empty).H >= 992 })
	var pic, desc ui.Rect
	for _, w := range []float32{320, 390} {
		p.Resize(w, 2*w)
		wantWidth := w - 72
		awaitPhone(t, p, func() bool {
			pic = target(t, p, opener)
			return pic.W == wantWidth && pic.H >= wantWidth*.4-1 && pic.H <= wantWidth*.4+1
		})
		desc = target(t, p, caption)
		prose := target(t, p, "Review the latest results.")
		if pic.X != prose.X || pic.X != 37 {
			t.Fatalf("figure doesn't follow the prose column/source aspect at %g: prose=%v image=%v", w, prose, pic)
		}
		if desc.X != pic.X || desc.W != pic.W || desc.Y < pic.Y+pic.H || desc.H < 52 || desc.Y+desc.H >= target(t, p, empty).Y {
			t.Fatalf("full caption didn't wrap below the image at %g: image=%v caption=%v", w, pic, desc)
		}
		phoneFigurePixel(t, p, ui.Point{X: pic.X + 4, Y: pic.Y + 4}, figureCorner)
		phoneFigurePixel(t, p, ui.Point{X: pic.X + pic.W - 5, Y: pic.Y + pic.H - 5}, figureCorner)
		phoneFigurePixel(t, p, ui.Point{X: pic.X + .3*pic.W, Y: pic.Y + .45*pic.H}, figureMark)
		snapshot(t, p, fmt.Sprintf("%g-decision-inline", w))
	}
	if _, ok := p.AccessByRole(ui.RoleButton, opener); !ok {
		t.Fatal("inline pixels lost their named action")
	}
	if _, ok := p.Find("Published figure"); ok {
		t.Fatal("an empty alt invented a visible caption")
	}
	tallBox := target(t, p, empty)
	after := target(t, p, "End of report.")
	if tallBox.W != pic.W || tallBox.H != 4*pic.W || after.Y < tallBox.Y+tallBox.H {
		t.Fatalf("tall image was cropped or overlapped prose: image=%v after=%v", tallBox, after)
	}

	tapAt := func(at ui.Point) {
		p.FingerDown(at)
		p.FingerUp(at)
		p.Frame()
	}
	tapAt(desc.Center())
	if _, ok := p.Find("Close"); ok {
		t.Fatal("caption opened the viewer")
	}
	beforeFocus := p.Image()
	if err := p.Focus(opener); err != nil {
		t.Fatal(err)
	}
	focusedFrame := p.Image()
	// Sample the top border away from corners; focusing must change the
	// painted picture edge, not just the accessibility focus state.
	ring := false
	for y := int(pic.Y); y < int(pic.Y)+5 && !ring; y++ {
		for x := int(pic.X + pic.W/4); x < int(pic.X+3*pic.W/4); x++ {
			if beforeFocus.RGBAAt(x, y) != focusedFrame.RGBAAt(x, y) {
				ring = true
				break
			}
		}
	}
	if !ring {
		t.Fatal("keyboard focus did not paint a visible edge")
	}
	snapshot(t, p, "390-decision-inline-focus")
	p.Key(0, ui.KeySpace)
	waitPhoneFigure(t, p, caption)
	p.Key(0, ui.KeyBack)
	if got := target(t, p, opener); got != pic || !p.Focused(opener) {
		t.Fatalf("Back didn't restore the in-place target/focus: %v -> %v", pic, got)
	}
	at := pic.Center()
	p.FingerDown(at)
	p.FingerMove(ui.Point{X: at.X, Y: at.Y - 20})
	end := ui.Point{X: at.X, Y: at.Y - 65}
	p.FingerMove(end)
	p.Advance(140 * time.Millisecond)
	p.FingerUp(end)
	p.Frame()
	if now := target(t, p, opener); now.Y >= pic.Y || p.HasText("Close") {
		t.Fatalf("drag starting on a picture didn't scroll the reader: %v -> %v", pic, now)
	}
	tapAt(target(t, p, opener).Center())
	waitPhoneFigure(t, p, caption)
	p.Key(0, ui.KeyBack)
	tap(t, p, "Add note")
	tapAt(target(t, p, opener).Center())
	visible(t, p, "Note on block", "Note text")
	if p.HasText("Close") {
		t.Fatal("tap in note mode opened the viewer")
	}
	typePhoneNote(t, p, "Check the source identifier.")
	tap(t, p, "Save note")
	target(t, p, "Edit note on block 2")
	var stored struct{ PhoneDrafts []decisionDraft }
	if raw, err := o.Server.Read(local.Notes); err != nil || json.Unmarshal(raw, &stored) != nil || len(stored.PhoneDrafts) != 1 ||
		stored.PhoneDrafts[0].Target != (noteTarget{len(prefix), len(prefix) + len(passage)}) {
		t.Fatalf("note not anchored to the original reference paragraph: %s (%v)", raw, err)
	}
}

func TestPhoneDecisionFigures(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{247, 244, 239, 255}), image.Point{}, draw.Src)
	barColor := color.RGBA{44, 116, 121, 255}
	for i, height := range []int{42, 70, 88, 121, 148} {
		x := 34 + i*49
		draw.Draw(img, image.Rect(x, 176-height, x+29, 176), image.NewUniform(barColor), image.Point{}, draw.Src)
	}
	draw.Draw(img, image.Rect(22, 176, 277, 178), image.NewUniform(color.RGBA{60, 73, 71, 255}), image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("%x.png", sha256.Sum256(encoded.Bytes()))
	img.Set(15, 10, color.RGBA{40, 220, 50, 255})
	var foreignPNG bytes.Buffer
	if err := png.Encode(&foreignPNG, img); err != nil {
		t.Fatal(err)
	}
	foreign := fmt.Sprintf("%x.png", sha256.Sum256(foreignPNG.Bytes()))
	body := fmt.Sprintf("Inspect the proposed chart.\n\n![Retention chart][chart]\n\n[Other project chart](attachment:%s)\n\n![External image](https://example.test/remote.png)\n\n[External link](https://example.test/remote.png)\n\n[Device file](file:///tmp/local.png)\n\n[Malformed](attachment:../../secret.png)\n\n![Foreign preview](attachment:%s)\n\n[chart]: attachment:%s", foreign, foreign, id)
	o := decisionRecording(t, cleanDecisionDemo(t), "Published figures", body, 34, func(root map[string]any) {
		caps := root["server"].(map[string]any)["discovery"].(map[string]any)["reply"].(map[string]any)["refused"].(map[string]any)
		caps["calls"] = append(caps["calls"].([]any), "getAttachment")
		calls := root["calls"].(map[string]any)
		record := func(project, id string, data []byte) any {
			return map[string]any{"request": map[string]any{"project": project, "id": id}, "result": map[string]any{
				"mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(data),
			}}
		}
		calls["getAttachment chart"] = record("render-core", id, encoded.Bytes())
		calls["getAttachment elsewhere"] = record("notes-cli", foreign, foreignPNG.Bytes())
	})
	p := mountPhone(t, o, 390, 780)
	defer p.Close()
	openPhoneDecision(t, p)
	for _, s := range []string{"External image", "External link", "Device file", "Malformed"} {
		if _, ok := p.Find("Inspect figure: " + s); ok {
			t.Fatalf("offered inspection for untrusted source: %s", s)
		}
	}
	pressLink := func(name string) {
		r := target(t, p, name)
		// mygo labels the full paragraph; its link starts at the left.
		at := ui.Point{X: r.X + 16, Y: r.Y + r.H/2}
		p.FingerDown(at)
		p.FingerUp(at)
		p.Frame()
	}
	for _, s := range []string{"External link", "Device file", "Malformed"} {
		pressLink(s)
	}
	awaitPhone(t, p, func() bool { _, ok := p.Find("Retry figure: Foreign preview"); return ok })
	if urls := p.OpenedURLs(); len(urls) != 0 {
		t.Fatalf("untrusted Markdown opened system URLs: %v", urls)
	}
	tap(t, p, "Inspect figure: Retention chart")
	p.Advance(60 * time.Millisecond)
	frame := waitPhoneFigure(t, p, "Retention chart")
	if frame.W != 300 || frame.H != 200 {
		t.Fatalf("a small picture should fit without upscaling: %v", frame)
	}
	p.Pinch(ui.Point{X: frame.X + frame.W/2, Y: frame.Y - 8}, 2)
	if got := target(t, p, "Published image: Retention chart"); got != frame {
		t.Fatalf("pinch outside the small picture changed its bounds: %v -> %v", frame, got)
	}
	p.Pinch(frame.Center(), 1.25)
	visible(t, p, "125%")
	tap(t, p, "Fit")
	if got := target(t, p, "Published image: Retention chart"); got != frame {
		t.Fatalf("Fit didn't restore the small picture: %v -> %v", frame, got)
	}
	pixels := p.Image()
	found := false
	for y := int(frame.Y); y < int(frame.Y+frame.H) && !found; y += 5 {
		for x := int(frame.X); x < int(frame.X+frame.W); x += 5 {
			if pixels.RGBAAt(x, y) == barColor {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatal("validated figure pixels aren't painted")
	}
	snapshot(t, p, "390-decision-figure")
	p.Key(0, ui.KeyBack)
	visible(t, p, "Inspect the proposed chart.")
	pressLink("Other project chart")
	p.Advance(60 * time.Millisecond)
	visible(t, p, "Couldn't load this figure from render-core")
}
