//go:build darwin && e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tau/internal/client"
	"tau/internal/local"
)

// Use the shared pinned-host and real-window harness. Optional native
// System Events automation requires accessibility permission on the Mac.
func TestNativeAttachmentJourney(t *testing.T) {
	s := newServer(t)
	wire := observe(t, s.URL)
	a := dial(t, s, s.URL, "attachment-observer")
	a.until("paired attachment host", func(m *client.Model) bool {
		return m.WriteReady() && m.Capabilities.PutAttachment && m.Capabilities.GetAttachment
	})
	motion := local.SettingEdit{Path: []string{"motion"}, Value: false}
	work := t.TempDir()
	const chatProject client.ProjectID = "attachment-chat"
	a.write(client.Bind{Project: chatProject, Workdir: work})
	left := launchPairedWindow(t, s, wire.URL, "attachment-writer", motion)
	left.Wait("bare agent")
	const prompt = "Attachment journey prompt"
	left.Run("type", prompt)
	large := attachmentPNG(t, 960, 720, color.NRGBA{255, 0, 255, 255}, color.NRGBA{0, 255, 0, 255}, true)
	if len(large) <= 1<<20 {
		t.Fatal("PNG fixture should exceed the ordinary call limit")
	}
	largePath := filepath.Join(work, "large.png")
	attachmentWrite(t, largePath, large)
	setPNGClipboard(t, largePath)
	left.Key("CmdOrCtrl+v")
	left.Wait("Screenshot.png")
	if attachmentCalls(wire, "putAttachment") != 0 {
		t.Fatal("paste uploaded before confirmation")
	}
	if err := os.Remove(largePath); err != nil {
		t.Fatal("could not delete the clipboard source")
	}
	left.Key("CmdOrCtrl+Enter")
	left.Wait("First input acknowledged.")
	var chat client.ConvRef
	a.RefreshCatalogue()
	a.until("the created bare chat", func(m *client.Model) bool {
		for _, row := range m.Conversations {
			if row.Ref.Project == chatProject {
				chat = row.Ref
				return true
			}
		}
		return false
	})
	a.Show(client.Stage, chat)
	digest := "image digest " + attachmentID(large, ".png")[:16]
	a.until("real provider saw the pasted image", replied(chat, digest))
	c := conversation(&a.model, chat)
	var exact bool
	for _, block := range c.Blocks {
		exact = exact || block.ImageBytes == string(large)
	}
	if !exact {
		t.Fatal("independent reader did not receive the exact input pixels")
	}
	attachmentBytes(a, chatProject, large, ".png")

	right := launchAttachmentReader(t, s, wire.URL, chat, prompt, motion)
	attachmentClick(right, prompt)
	right.Wait(digest)
	attachmentPixels(right, "reader-conversation", "#ff00ff", "#00ff00")

	t.Run("folder review", func(t *testing.T) {
		if os.Getenv("TAU_NATIVE_PICKER") != "1" {
			t.Skip("enable TAU_NATIVE_PICKER=1 on a Mac with System Events accessibility permission")
		}
		root := filepath.Join(t.TempDir(), ".hidden", "pick")
		if err := os.MkdirAll(filepath.Join(root, "nested"), 0700); err != nil {
			t.Fatal("could not make the selection fixture")
		}
		selected := []byte("immutable relative file")
		omitted := []byte("not selected")
		attachmentWrite(t, filepath.Join(root, "nested", "keep.txt"), selected)
		attachmentWrite(t, filepath.Join(root, "omit.txt"), omitted)
		right.Key("i")
		right.Run("type", "Check the selected file.")
		before := attachmentCalls(wire, "putAttachment")
		attachmentClick(right, "Attach folder")
		chooseNativeAttachmentFolder(t, root)
		right.Wait("Selected 2 of 2 files")
		attachmentClick(right, "nested/keep.txt")
		right.Wait("Selected 1 of 2 files")
		attachmentClick(right, "Attach selected")
		right.Wait("Copied to this draft.")
		if before != attachmentCalls(wire, "putAttachment") {
			t.Fatal("file review uploaded before submission")
		}
		attachmentWrite(t, filepath.Join(root, "nested", "keep.txt"), []byte("changed"))
		if err := os.RemoveAll(root); err != nil {
			t.Fatal("could not remove the source folder")
		}
		attachmentClick(right, "Close attachment review")
		right.Key("CmdOrCtrl+Enter")
		right.Wait("nested/keep.txt")
		attachmentBytes(a, chatProject, selected, ".txt")
		a.until("model received the relative name and original selected bytes", func(m *client.Model) bool {
			for _, b := range conversation(m, chat).Blocks {
				if b.Kind == client.TextBlock && strings.Contains(b.Text, "nested/keep.txt") && strings.Contains(b.Text, string(selected)) {
					return true
				}
			}
			return false
		})
		if before+1 != attachmentCalls(wire, "putAttachment") {
			t.Fatal("expected exactly one upload for the selected file")
		}
	})

	const project client.ProjectID = "attachment-review"
	a.write(client.Bind{Project: project, Workdir: work, Extensions: []client.ExtensionID{"w1"}})
	figurePath := filepath.Join(work, "mockup.png")
	original := attachmentPNG(t, 96, 48, color.NRGBA{255, 0, 255, 255}, color.NRGBA{0, 255, 0, 255}, false)
	revision := attachmentPNG(t, 96, 48, color.NRGBA{255, 0, 255, 255}, color.NRGBA{0, 0, 255, 255}, false)
	observation := attachmentPNG(t, 96, 48, color.NRGBA{0, 255, 255, 255}, color.NRGBA{255, 0, 0, 255}, false)
	const passage = "Compare the proposed toolbar."
	const note = "The toolbar clips at the right edge."
	publish := func(body string, extras map[string]any) map[string]any {
		args := map[string]any{"text": body, "figures": []map[string]any{{"path": "mockup.png", "alt": "Toolbar mockup"}}}
		for k, v := range extras {
			args[k] = v
		}
		return map[string]any{"tool": "publish_design", "arguments": args}
	}

	var ordinaryFetch atomic.Int32
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ordinaryFetch.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer trap.Close()
	attachmentWrite(t, figurePath, original)
	s.Script(t, publish(passage+"\n\n{{figure:1}}\n\n![ordinary remote]("+trap.URL+"/png)\n\n![ordinary local]("+figurePath+")", nil))
	setAttachmentW1Options(a, project)
	ref := a.write(client.Start{Project: project, Workflow: "w1", Text: "Propose a toolbar."}).Started
	first := attachmentDecision(a, ref, 1, passage)
	if !first.AnnotationImages || !strings.Contains(first.Text, "attachment:"+attachmentID(original, ".png")) {
		t.Fatal("host did not publish a captured figure or support annotation screenshots")
	}

	left.Key("Escape", "Space", "n")
	left.Wait(passage)
	opener := left.Element(`[button] "Inspect Toolbar mockup"`)
	left.Run("focus", opener, "--settle")
	focus := attachmentFocus(left, "Inspect Toolbar mockup")
	attachmentClick(left, "Inspect Toolbar mockup")
	left.Wait("96 × 48 pixels")
	attachmentPixels(left, "writer-original-figure", "#ff00ff", "#00ff00")
	left.Key("Escape")
	if attachmentFocus(left, "Inspect Toolbar mockup") != focus {
		t.Fatal("inspect did not return to the figure's original focus")
	}
	cachedGets := attachmentCalls(wire, "getAttachment")
	attachmentClick(left, "Inspect Toolbar mockup")
	left.Wait("96 × 48 pixels")
	left.Key("Escape")
	if attachmentFocus(left, "Inspect Toolbar mockup") != focus || cachedGets != attachmentCalls(wire, "getAttachment") {
		t.Fatal("cached inspect moved the passage or fetched again")
	}
	left.Key("g", "g", "Space", "m", "n")
	left.Run("type", note)
	before := attachmentCalls(wire, "putAttachment")
	notePath := filepath.Join(work, "note.png")
	attachmentWrite(t, notePath, observation)
	setPNGClipboard(t, notePath)
	left.Key("CmdOrCtrl+v")
	left.Wait("Screenshot.png")
	if err := os.Remove(notePath); err != nil {
		t.Fatal("could not delete the note screenshot source")
	}
	left.Key("Escape", "Escape", "Space", "a", "d")
	left.Wait("1 sent with the answer")
	left.Key("Enter", "Escape")
	wire.assertNoAnswer(t)
	if before != attachmentCalls(wire, "putAttachment") {
		t.Fatal("pasting, opening or cancelling readback uploaded the note screenshot")
	}

	attachmentWrite(t, figurePath, revision)
	step := publish("Compare the revised toolbar.\n\n{{figure:1}}", map[string]any{
		"replies": []map[string]any{{"annotation": 0, "text": "Fixed."}},
	})
	step["expectImage"] = attachmentID(observation, ".png")[:64]
	s.Script(t, step)
	left.Key("Space", "a", "d")
	left.Wait("1 sent with the answer")
	left.Key("2")
	left.Visible(`[text] "send this answer"`)
	time.Sleep(450 * time.Millisecond)
	left.Key("y")
	second := attachmentDecision(a, ref, 2, "Compare the revised toolbar.")
	if !strings.Contains(second.Text, "attachment:"+attachmentID(revision, ".png")) {
		t.Fatal("revision two did not publish the new immutable image")
	}
	wire.assertAnswer(t, first, "revise")
	a.Show(client.Stage, ref)
	a.until("the image-conditioned publication tool succeeded twice", func(m *client.Model) bool {
		count := 0
		for _, e := range conversation(m, ref).Entries {
			if e.Kind == client.Result && e.Tool == "publish_design" && !e.IsError {
				count++
			}
		}
		return count >= 2
	})
	a.Watch(first.Ref)
	a.until("second device sees the recorded note and exact passage", func(m *client.Model) bool {
		for _, n := range m.Notes {
			if n.Decision == first.Ref && n.Text == note && n.Scope == client.PassageNote && n.Start == 0 && n.End == len(passage) {
				refs := m.NoteAttachments(first.Ref, n.Index)
				return len(refs) == 1 && refs[0].ID == client.SnapshotID(attachmentID(observation, ".png"))
			}
		}
		return false
	})
	if err := os.Remove(figurePath); err != nil {
		t.Fatal("could not delete the figure source")
	}
	uploads := attachmentCalls(wire, "putAttachment")
	right.Key("Escape", "Space", "n")
	right.Wait("Compare the revised toolbar.")
	attachmentClick(right, "Inspect Toolbar mockup")
	right.Wait("96 × 48 pixels")
	attachmentPixels(right, "reader-revised-figure", "#ff00ff", "#0000ff")
	right.Key("Escape")
	attachmentClick(right, "Earlier: #1")
	right.Visible(`[link] "Open #1"`)
	attachmentClick(right, "Open #1")
	right.Visible(`[text] "` + passage + `"`)
	right.Wait(note)
	right.Visible(`[text] "` + note + `"`)
	if dir := os.Getenv("TAU_ATTACHMENT_RECEIPTS"); dir != "" {
		right.Run("screenshot", filepath.Join(dir, "reader-historical-note.png"))
	}
	attachmentClick(right, "Inspect Screenshot.png")
	right.Wait("96 × 48 pixels")
	attachmentPixels(right, "reader-historical-note-snapshot", "#00ffff", "#ff0000")
	right.Key("Escape")
	// Focusing scrolls the figure past the full-width note into view for the click.
	right.Run("focus", right.Element(`[button] "Inspect Toolbar mockup"`), "--settle")
	attachmentClick(right, "Inspect Toolbar mockup")
	right.Wait("96 × 48 pixels")
	attachmentPixels(right, "reader-historical-figure", "#ff00ff", "#00ff00")
	for _, data := range [][]byte{original, revision, observation} {
		attachmentBytes(a, project, data, ".png")
	}
	if len(wire.answers()) != 1 || attachmentCalls(wire, "putAttachment") != uploads {
		t.Fatal("opening history or inspecting issued a new answer or upload")
	}
	if ordinaryFetch.Load() != 0 {
		t.Fatal("an ordinary Markdown URL caused a network request")
	}

	s.Script(t, publish("This revision has a missing source.\n\n{{figure:1}}", nil))
	missing := a.write(client.Start{Project: project, Workflow: "w1", Text: "Publish from an absent file."}).Started
	a.Show(client.Stage, missing)
	a.until("the real host rejects publication with a missing source", func(m *client.Model) bool {
		for _, e := range conversation(m, missing).Entries {
			if e.Kind == client.Result && e.Tool == "publish_design" && e.IsError {
				return true
			}
		}
		return false
	})
	for _, decision := range a.model.Inbox {
		if decision.Conv == missing {
			t.Fatal("missing source produced an approvable decision")
		}
	}
}

func setAttachmentW1Options(a *liveClient, project client.ProjectID) {
	a.t.Helper()
	const workflow client.ExtensionID = "w1"
	names := [...]string{"designer", "implementer", "reviewer"}
	want := client.Scalar{Kind: client.StringScalar, Text: fauxModel}
	all := [len(names)]bool{true, true, true}
	bound := func(m *client.Model) *client.Project {
		for i := range m.Projects {
			if m.Projects[i].ID == project {
				return &m.Projects[i]
			}
		}
		return nil
	}
	models := func(p *client.Project) (schema, accepted [len(names)]bool) {
		for _, o := range p.Options {
			for i, name := range names {
				if o.Key == (client.OptionKey{Extension: workflow, Name: name}) && o.Type == "string" {
					schema[i], accepted[i] = true, o.Value == want
				}
			}
		}
		return
	}
	defer func() {
		if p := bound(&a.model); a.t.Failed() && p != nil {
			schema, accepted := models(p)
			a.t.Logf("W1 options (%v): read=%t, fields present=%v, match %s=%v, validation errors=%d, read refusal=%q",
				names, p.OptionsAt.Present, schema, fauxModel, accepted, len(p.OptionErrors), p.OptionsRefusal.Code)
		}
	}()

	// Bind schedules both reads, but an options reply cannot populate a project
	// row that hasn't arrived yet. Ask again once the row exists.
	a.until("bound W1 project", func(m *client.Model) bool { return bound(m) != nil })
	a.ReadOptions(project)
	a.until("W1 schema with designer, implementer and reviewer", func(m *client.Model) bool {
		p := bound(m)
		if p == nil || !p.OptionsAt.Present || p.OptionsRefusal.Code != "" {
			return false
		}
		schema, _ := models(p)
		return schema == all
	})
	// On this fresh project the required model options are unset. A write
	// receipt can update values, but only the renewed read clears these errors.
	initialErrors := len(bound(&a.model).OptionErrors)
	if initialErrors == 0 {
		a.t.Fatal("expected validation errors before configuring the fresh W1 project")
	}
	patch := make(map[string]client.Scalar, len(names))
	for _, name := range names {
		patch[name] = want
	}
	a.write(client.SetOptions{Project: project, Extension: workflow, Patch: patch})
	a.until("refreshed W1 model values with no validation errors", func(m *client.Model) bool {
		p := bound(m)
		if p == nil || !p.OptionsAt.Present || p.OptionsRefusal.Code != "" || len(p.OptionErrors) != 0 {
			return false
		}
		_, accepted := models(p)
		return accepted == all
	})
	a.t.Logf("W1 before Start: refreshed designer=%s, implementer=%s, reviewer=%s; option errors %d -> 0", fauxModel, fauxModel, fauxModel, initialErrors)
}

// Reopen the known conversation from the reader's own saved sidebar. This
// doesn't seed any content: the actual Stage stream must show the input and
// picture. The catalogue's focus-driven polling is a separate boundary.
func launchAttachmentReader(t *testing.T, s *server, address string, chat client.ConvRef, label string, motion local.SettingEdit) *window {
	t.Helper()
	w := newWindow(t)
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(w.home, "tokens"))
	profile, err := local.Open(filepath.Join(w.home, "profile"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSettings([]local.SettingEdit{motion}, nil); err != nil {
		t.Fatal(err)
	}
	reader := pair(t, s, profile, address, "attachment-reader")
	data, err := json.Marshal(map[string]any{"groups": []map[string]any{
		{"project": chat.Project, "items": []map[string]any{{"kind": "conversation", "id": chat.ID, "label": label}}},
	}})
	if err != nil {
		t.Fatal("cannot encode the saved sidebar reference")
	}
	if err := reader.Write(local.Workspace, data); err != nil {
		t.Fatal("cannot save the sidebar reference on the reader")
	}
	w.start()
	return w
}

func attachmentDecision(a *liveClient, conv client.ConvRef, rev int, passage string) client.Decision {
	ref := client.DecisionRef{Project: conv.Project, ID: client.DecisionID(fmt.Sprintf("w1:%d:design#%d", conv.ID, rev))}
	a.until(fmt.Sprintf("workflow publishes revision %d", rev), func(m *client.Model) bool {
		for _, d := range m.Inbox {
			if d.Ref == ref {
				return true
			}
		}
		return false
	})
	a.Watch(ref)
	var result client.Decision
	a.until("published basis", func(m *client.Model) bool {
		for _, d := range m.Decisions {
			if d.Ref == ref && d.HasText && strings.Contains(d.Text, passage) {
				result = d
				return true
			}
		}
		return false
	})
	return result
}

func attachmentBytes(a *liveClient, project client.ProjectID, data []byte, suffix string) {
	a.t.Helper()
	var got client.AttachmentData
	var done bool
	_, err := a.GetAttachment(project, client.SnapshotID(attachmentID(data, suffix)), func(read client.AttachmentData, err error) {
		done, got = true, read
	})
	if err != nil {
		a.t.Fatal("paired attachment read did not start")
	}
	a.until("read snapshot from the real host", func(*client.Model) bool { return done })
	if !bytes.Equal([]byte(got.Bytes()), data) {
		a.t.Fatal("host returned different snapshot bytes")
	}
}

func attachmentCalls(o *observer, name string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	var count int
	for _, call := range o.calls {
		if call.name == name {
			count++
		}
	}
	return count
}

func attachmentFocus(w *window, label string) string {
	w.t.Helper()
	button := fmt.Sprintf("[button] %q ", label)
	for _, line := range strings.Split(w.Run("snapshot", "--full"), "\n") {
		_, node, _ := strings.Cut(strings.TrimSpace(line), " ")
		attrs, ok := strings.CutPrefix(node, button)
		if !ok {
			continue
		}
		fields := strings.Fields(attrs)
		if !slices.Contains(fields, "focused") {
			continue
		}
		for _, field := range fields {
			if id, ok := strings.CutPrefix(field, "id="); ok && id != "" {
				return id
			}
		}
	}
	w.t.Fatalf("native button %q did not hold focus", label)
	return ""
}

func attachmentClick(w *window, text string) {
	w.t.Helper()
	w.Wait(text)
	w.Run("click", w.Element(text), "--settle")
}

func attachmentID(data []byte, suffix string) string {
	return fmt.Sprintf("%x%s", sha256.Sum256(data), suffix)
}

func attachmentPNG(t *testing.T, w, h int, a, b color.NRGBA, noise bool) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	n := uint32(17)
	for y := range h {
		for x := range w {
			c := a
			if x >= w/2 {
				c = b
			}
			if noise && y > 95 {
				n ^= n << 13
				n ^= n >> 17
				n ^= n << 5
				c = color.NRGBA{uint8(n), uint8(n >> 8), uint8(n >> 16), 255}
			}
			im.SetNRGBA(x, y, c)
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, im); err != nil {
		t.Fatal("could not make PNG fixture")
	}
	return out.Bytes()
}

func attachmentWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal("could not save attachment fixture")
	}
}

func setPNGClipboard(t *testing.T, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "osascript", "-e", `on run args
set the clipboard to (read POSIX file (item 1 of args) as «class PNGf»)
end run`, path).Run(); err != nil {
		t.Fatal("could not put PNG on macOS clipboard")
	}
}

func chooseNativeAttachmentFolder(t *testing.T, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "osascript", "-e", `on run args
tell application "System Events"
keystroke "g" using {command down, shift down}
delay 0.25
keystroke (item 1 of args)
key code 36
delay 0.5
key code 36
end tell
end run`, path).Run(); err != nil {
		t.Fatal("could not operate the actual macOS file dialog")
	}
}

func attachmentPixels(w *window, scene string, want ...string) {
	w.t.Helper()
	dir := os.Getenv("TAU_ATTACHMENT_RECEIPTS")
	if dir == "" {
		dir = w.t.TempDir()
	}
	path := filepath.Join(dir, scene+".png")
	w.Run("screenshot", path)
	f, err := os.Open(path)
	if err != nil {
		w.t.Fatal("cannot open native screenshot")
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		w.t.Fatal("cannot read native screenshot")
	}
	count := make(map[string]int)
	for y := im.Bounds().Min.Y; y < im.Bounds().Max.Y; y++ {
		for x := im.Bounds().Min.X; x < im.Bounds().Max.X; x++ {
			c := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
			switch c {
			case color.NRGBA{255, 0, 255, 255}:
				count["#ff00ff"]++
			case color.NRGBA{0, 255, 0, 255}:
				count["#00ff00"]++
			case color.NRGBA{0, 0, 255, 255}:
				count["#0000ff"]++
			case color.NRGBA{0, 255, 255, 255}:
				count["#00ffff"]++
			case color.NRGBA{255, 0, 0, 255}:
				count["#ff0000"]++
			}
		}
	}
	for _, c := range want {
		if count[c] < 32 {
			w.t.Fatalf("expected rendered pixels %s", c)
		}
	}
}
