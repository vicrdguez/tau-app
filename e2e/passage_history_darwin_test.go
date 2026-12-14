//go:build e2e && darwin

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"tau/internal/client"
	"tau/internal/local"
)

// Blocking failure cases on the real host: absent/incorrect publication
// links, ordinary legacy text treated as history, lost context or folds,
// identical wording offered as a step, stale pixels from another revision,
// late replies advancing the reader or losing its draft, writes from preview,
// any answer other than one fresh confirmation with the exact range, and
// failure to recover that answer by reading after a lost reply.
func TestNativeKeelPassageHistory(t *testing.T) {
	const (
		project   = "live-passage-history"
		title     = "Review the sidebar layout"
		device    = "passage-reader"
		red       = "Keep a red switch."
		blue      = "Keep a blue switch."
		green     = "Keep a green switch."
		note      = "Keep this label visible — café."
		priorNote = "Earlier owner checked the switch."
		folded    = "Test the switch with the keyboard."
	)
	// Never infer legacy mode from missing evidence: that would make a
	// broken pinned host pass. An explicit legacy run must lack publication.
	mode := os.Getenv("TAU_E2E_LEGACY_PUBLICATIONS")
	if mode != "" && mode != "1" {
		t.Fatal("TAU_E2E_LEGACY_PUBLICATIONS must be unset or 1")
	}
	legacy := mode == "1"
	s := newServer(t)
	peer := dial(t, s, s.URL, "passage-owner")
	peer.until("paired Keel owner", func(m *client.Model) bool { return m.InboxLive() && m.WriteReady() })
	work := filepath.Join(s.Home, "work")
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	peer.write(client.Bind{Project: project, Workdir: work, Extensions: []client.ExtensionID{"keel"}})
	bound := func(m *client.Model) *client.Project {
		for i := range m.Projects {
			if m.Projects[i].ID == project {
				return &m.Projects[i]
			}
		}
		return nil
	}
	// Bind's automatic options read can arrive before the project row.
	peer.until("bound Keel project", func(m *client.Model) bool { return bound(m) != nil })
	peer.ReadOptions(project)
	peer.until("initial Keel options with unset required models", func(m *client.Model) bool {
		p := bound(m)
		return p != nil && p.OptionsAt.Present && len(p.OptionErrors) != 0
	})
	patch := make(map[string]client.Scalar)
	for _, name := range []string{"designer", "challenger", "coordinator", "worker", "verifier"} {
		patch[name] = client.Scalar{Kind: client.StringScalar, Text: fauxModel}
	}
	peer.write(client.SetOptions{Project: project, Extension: "keel", Patch: patch})
	// The write receipt can update values, but only the refreshed read clears the errors.
	peer.until("refreshed Keel options accept the faux models", func(m *client.Model) bool {
		p := bound(m)
		if p == nil || !p.OptionsAt.Present || p.OptionsRefusal.Code != "" || len(p.OptionErrors) != 0 {
			return false
		}
		accepted := 0
		for _, option := range p.Options {
			if want, ok := patch[option.Key.Name]; ok && option.Key.Extension == "keel" && option.Value == want {
				accepted++
			}
		}
		return accepted == len(patch)
	})

	// The same workspace path is overwritten between revisions and removed
	// before launching the reader. Only the server's captured PNGs remain.
	propose := func(words, alt string, fill color.NRGBA) map[string]any {
		attachmentWrite(t, filepath.Join(work, "sidebar.png"), attachmentPNG(t, 160, 64, fill, fill, false))
		return keelModelTool("propose", map[string]any{
			"document": "## Layout\n\nTree marker: 🌳.\n\n" + words + "\n\n## Diagram\n\n{{figure:1}}\n\n## Verification\n\n" + folded,
			"details":  "Preserve keyboard access.",
			"figures":  []map[string]string{{"path": "sidebar.png", "alt": alt}},
		})
	}
	bluePNG := color.NRGBA{0, 0, 255, 255}
	pinkPNG := color.NRGBA{255, 0, 255, 255}
	s.Script(t, keelModelTool("ground", map[string]any{"name": title, "playbook": "feature", "route": "precedent"}),
		propose(red, "Old sidebar capture", bluePNG))
	conv := peer.write(client.Start{Project: project, Workflow: "keel", Text: "Review the sidebar layout before implementation."}).Started
	first := waitKeelReview(peer, conv, client.Decision{}, red)
	checkKeelPublication(t, legacy, first, client.Decision{}, 1)

	second := reviseKeelReview(t, s, peer, conv, first, blue, propose(blue, "Older sidebar capture", bluePNG))
	checkKeelPublication(t, legacy, second, first, 2)
	if legacy {
		wire := observe(t, s.URL)
		w := openKeelWindow(t, s, wire, device, second)
		w.Visible(blue)
		w.noVisible("Show full text")
		w.noVisible("changes since review")
		w.noVisible("Earlier: Layout")
		t.Logf("legacy revised review %s basis %d: ordinary text, no comparison", second.Ref.ID, second.Basis)
		openKeelReadback(w)
		w.Wait(keelBasisLine(second))
		if strings.Contains(w.Run("snapshot", "--full"), "unchanged text folded") {
			t.Fatal("legacy readback reported folded text")
		}
		w.screenshot("keel-legacy-readback")
		wire.assertNoAnswer(t)
		return
	}

	// A real recorded note supplies an arrival signal independent of the
	// comparison. It is context in #3; #2 and #3 still have identical bodies.
	third := reviseKeelReview(t, s, peer, conv, second, blue, propose(blue, "Older sidebar capture", bluePNG), client.Note{Text: priorNote})
	checkKeelPublication(t, false, third, second, 3)
	current := reviseKeelReview(t, s, peer, conv, third, green, propose(green, "Current sidebar capture", pinkPNG))
	checkKeelPublication(t, false, current, third, 4)
	if err := os.Remove(filepath.Join(work, "sidebar.png")); err != nil {
		t.Fatal(err)
	}

	hold := newDecisionHold(second.Ref)
	wire := observeWithDecisionHold(t, s.URL, hold)
	w := openKeelWindow(t, s, wire, device, current)
	w.Visible("changes since review 3")
	w.Visible("Guidance: playbook feature")
	w.Visible("Builder details")
	if strings.Contains(w.Run("snapshot", "--full"), folded) {
		t.Fatal("unchanged section was not initially folded")
	}
	keelClick(w, `[button] "Verification"`)
	keelShow(w, folded)
	keelClick(w, `[button] "Show full text"`)
	w.noVisible("Earlier: Layout")
	keelClick(w, `[button] "Show changes"`)
	keelShow(w, folded) // explicit folds survive switching views

	// Search lands on a current whole block. Its single note must survive
	// the preview, a real delayed read and return, with its original range.
	draftKeelPassage(t, w, green, note)
	keelShow(w, "Current sidebar capture")
	attachmentPixels(w, "keel-current", "#ff00ff")

	keelClick(w, `[button] "Earlier: Layout"`)
	w.Visible("Read-only preview")
	w.Visible("Earlier wording")
	w.Visible(blue)
	w.Visible(`[text] "#3"`)
	w.Key("Space", "m", "n", "Space", "a", "d")
	w.noVisible(`[textField] "Note"`)
	w.noVisible("◆ ANSWER")
	wire.assertNoAnswer(t)

	const earlierReceipt = "Earlier: #2 revise · 1 notes"
	select {
	case <-hold.arrived:
	case <-time.After(6 * time.Second):
		t.Fatal("relay did not hold the successful #2 decision detail")
	}
	w.noVisible(earlierReceipt)
	keelClick(w, `[button] "Earlier: Layout"`) // #2 is unavailable: do not queue a step
	before := w.paintRow("text", blue, "keel-held")
	close(hold.release)
	w.Wait(earlierReceipt) // the desktop applied the delayed detail, not just received bytes
	w.Visible(blue)
	w.Visible(`[text] "#3"`)
	before.mustMatch(t, w.paintRow("text", blue, "keel-released"), "late predecessor reply changed the preview or its reading position")
	keelClick(w, `[button] "Earlier: Layout"`)
	w.Visible(red) // one explicit step skips identical #2 and reaches #1
	w.Visible(`[text] "#1"`)
	keelClick(w, `[button] "Later: Layout"`)
	w.Visible(blue)
	w.Visible(`[text] "#3"`)
	w.Key("Escape")
	w.Visible(green)
	w.Visible(note)

	keelClick(w, `[button] "Earlier: Diagram"`)
	keelShow(w, "Older sidebar capture")
	attachmentPixels(w, "keel-earlier", "#0000ff")
	w.noVisible("Current sidebar capture")
	w.Key("Escape")
	keelShow(w, "Current sidebar capture")
	attachmentPixels(w, "keel-restored", "#ff00ff")
	keelShow(w, folded)
	keelClick(w, earlierReceipt)
	keelShow(w, priorNote)
	t.Log("paired reader: visible context and folds; delayed #2 left #3 in place; explicit #4 → #3 → #1 → #3; distinct current/earlier PNG pixels; current draft and earlier recorded note visible")

	// Return to the default folds in a fresh visit before readback. The
	// current draft still counts, and the readback describes the full basis.
	w.Run("press", w.Element(`[button] "Home"`), "--settle")
	openKeelDecision(w, current)
	w.Visible("changes since review 3")
	openKeelReadback(w)
	w.Wait(keelBasisLine(current) + " · unchanged text folded")
	w.Wait("1 sent with the answer")
	w.Key("Shift+k")
	w.Wait(note)
	w.Wait("on “" + green + "”") // the note inside the readback, not behind it
	beforePick := keelReadbackChoices(w, "keel-readback-notes")
	w.Key("3") // decline; do not start a build or ask the designer to revise
	w.Wait("send this answer")
	beforePick.mustChange(t, keelReadbackChoices(w, "keel-readback-decline"), "readback pick did not repaint")
	w.Key("Enter") // never confirms
	// Let the actual readback confirm arm elapse before the fresh y.
	time.Sleep(500 * time.Millisecond)
	wire.assertNoAnswer(t)
	wire.dropAnswerReply.Store(true)
	w.Key("y")
	w.Wait("Answered decline · the reply was lost, but it was recorded")
	w.screenshot("keel-answer-recovered")
	t.Log("paired reader recovered the answer after the relay cut its reply")
	peer.until("Keel records the window's decline", func(m *client.Model) bool {
		for _, d := range m.Decisions {
			if d.Ref == current.Ref && d.Status == "answered" && d.Basis == current.Basis && d.By == device && d.Choice == "decline" {
				return true
			}
		}
		return false
	})
	assertKeelRecordedNote(t, s, current, device, green, note)
	verifyKeelSupersession(t, s, peer, w, project)
	wire.assertAnswer(t, current, "decline")
}

// Blocking failure cases: normal designer input fails to replace the open
// review; replacement leaves the old preview, loses its draft, or still lets
// it open Answer; a genuine open detail delivered after replacement revives
// the request or makes it reviewable. Do not answer any of these reviews.
func verifyKeelSupersession(t *testing.T, s *server, peer *liveClient, w *window, project client.ProjectID) {
	t.Helper()
	const (
		title  = "Review the toolbar layout"
		early  = "Put the tools at the top."
		before = "Put the tools on the left."
		after  = "Put the tools on the right."
		draft  = "Keep the tool labels visible."
	)
	proposal := func(line string) map[string]any {
		return keelModelTool("propose", map[string]any{"document": "## Layout\n\n" + line + "\n\n## Verification\n\nTest with the keyboard."})
	}
	s.Script(t, keelModelTool("ground", map[string]any{"name": title, "playbook": "feature", "route": "precedent"}), proposal(early))
	conv := peer.write(client.Start{Project: project, Workflow: "keel", Text: "Review the toolbar before implementation."}).Started
	first := waitKeelReview(peer, conv, client.Decision{}, early)
	checkKeelPublication(t, false, first, client.Decision{}, 1)
	current := reviseKeelReview(t, s, peer, conv, first, before, proposal(before))
	checkKeelPublication(t, false, current, first, 2)

	w.Run("press", w.Element(`[button] "Home"`), "--settle")
	openKeelDecision(w, current)
	w.Visible("1 change since review 1")
	draftKeelPassage(t, w, before, draft)
	keelClick(w, `[button] "Earlier: Layout"`)
	w.Visible("Read-only preview")
	w.Visible(early)
	w.screenshot("keel-before-supersession")

	// A second paired reader sees the same live inbox, but its first detail
	// for #2 is still in flight when the server publishes the replacement.
	hold := newDecisionHold(current.Ref)
	lateWire := observeWithDecisionHold(t, s.URL, hold)
	late := dial(t, s, lateWire.URL, "passage-late-reader")
	late.until("old review open in the second reader's inbox", func(m *client.Model) bool {
		for _, d := range m.Inbox {
			if d.Ref == current.Ref && d.Status == "open" {
				return m.InboxLive() && m.WriteReady()
			}
		}
		return false
	})
	late.Watch(current.Ref)
	select {
	case <-hold.arrived:
	case <-time.After(6 * time.Second):
		t.Fatal("relay did not hold the original open decision detail")
	}

	s.Script(t, proposal(after))
	input := peer.write(client.InputWrite{Conv: conv, Text: "Update the open proposal: move the tools to the right."})
	t.Logf("peer input accepted in conversation %d as submission %d while %s was open", conv.ID, input.Submission, current.Ref.ID)
	replacement := waitKeelReview(peer, conv, current, after)
	checkKeelPublication(t, false, replacement, current, 3)

	w.Wait("Superseded by #3 · this request can no longer be answered")
	w.Visible(before)
	w.Visible(draft)
	if strings.Contains(w.Run("snapshot", "--full"), "Read-only preview") {
		t.Fatal("replacement left the old preview active")
	}
	w.noVisible(early)
	w.Key("Space", "a", "d")
	w.Wait("this request is no longer open")
	if strings.Contains(w.Run("snapshot", "--full"), "◆ ANSWER") {
		t.Fatal("superseded review opened Answer")
	}
	w.screenshot("keel-after-supersession")

	superseded := func(d client.Decision) bool {
		return d.Ref == current.Ref && d.Status == "superseded" && d.ReplacedBy == replacement.Ref
	}
	late.until("superseded inbox projection before releasing the old detail", func(m *client.Model) bool {
		for _, d := range m.Decisions {
			if superseded(d) && !d.HasText {
				return true
			}
		}
		return false
	})
	close(hold.release)
	late.until("stale detail text applied without reopening the old review", func(m *client.Model) bool {
		for _, d := range m.Decisions {
			if d.Ref == current.Ref && d.HasText {
				if !superseded(d) || d.Basis != current.Basis || d.Text != current.Text {
					t.Fatal("late open detail changed the superseded review's status, replacement, or basis")
				}
				return true
			}
		}
		return false
	})
	if _, ok := late.model.Review(current.Ref, "decline", nil); ok {
		t.Fatal("stale detail restored write authority to a superseded review")
	}
	lateWire.mu.Lock()
	reads := 0
	for _, c := range lateWire.calls {
		if c.name == "decision" && c.Project == current.Ref.Project && c.Decision == current.Ref.ID {
			reads++
		}
	}
	lateWire.mu.Unlock()
	if reads != 1 {
		t.Fatalf("second reader made %d detail requests for %s; cannot attribute its text to the held reply alone", reads, current.Ref.ID)
	}
	lateWire.assertNoAnswer(t)
	t.Logf("desktop returned from preview to %s basis %d with draft intact and Answer refused; the second reader applied its only (held) detail, stayed superseded by %s and could not review the old basis", current.Ref.ID, current.Basis, replacement.Ref.ID)
}

func keelModelTool(name string, args map[string]any) map[string]any {
	return map[string]any{"tool": name, "arguments": args}
}

func reviseKeelReview(t *testing.T, s *server, peer *liveClient, conv client.ConvRef, previous client.Decision, words string, proposal map[string]any, notes ...client.Note) client.Decision {
	t.Helper()
	r, ok := peer.model.Review(previous.Ref, "revise", notes)
	if !ok {
		t.Fatalf("peer could not review %s at basis %d", previous.Ref.ID, previous.Basis)
	}
	s.Script(t, proposal)
	if id := peer.Answer(r); id == "" {
		t.Fatal("peer could not send revise")
	}
	return waitKeelReview(peer, conv, previous, words)
}

func waitKeelReview(peer *liveClient, conv client.ConvRef, previous client.Decision, words string) client.Decision {
	peer.t.Helper()
	var ref client.DecisionRef
	peer.until("new Keel review in the real inbox", func(m *client.Model) bool {
		for _, d := range m.Inbox {
			if d.Conv == conv && d.Ref != previous.Ref && d.Status == "open" {
				ref = d.Ref
				return true
			}
		}
		return false
	})
	peer.Watch(ref)
	var found client.Decision
	peer.until("real Keel decision detail with the proposed wording", func(m *client.Model) bool {
		for _, d := range m.Decisions {
			if d.Ref == ref && d.HasText && d.Basis != 0 && strings.Contains(d.Text, words) {
				found = d
				return true
			}
		}
		return false
	})
	return found
}

func checkKeelPublication(t *testing.T, legacy bool, d, previous client.Decision, n int64) {
	t.Helper()
	p, ok := d.Publication()
	if legacy {
		if ok {
			t.Fatalf("legacy mode received publication evidence for %s", d.Ref.ID)
		}
		return
	}
	if !ok || p.Number != n || p.Previous != previous.Ref || p.PreviousBasis != previous.Basis {
		t.Fatalf("real decision %s basis %d: publication %v (present=%t), want review %d linked to %s basis %d", d.Ref.ID, d.Basis, p, ok, n, previous.Ref.ID, previous.Basis)
	}
	if old, ok := previous.Publication(); ok && p.Document != old.Document {
		t.Fatalf("real decision %s changed publication document", d.Ref.ID)
	}
	t.Logf("Keel publication %d: %s basis %d -> %s basis %d", n, d.Ref.ID, d.Basis, p.Previous.ID, p.PreviousBasis)
}

func openKeelWindow(t *testing.T, s *server, wire *observer, device string, d client.Decision) *window {
	t.Helper()
	w := launchPairedWindow(t, s, wire.URL, device, local.SettingEdit{Path: []string{"motion"}, Value: false})
	w.Run("press", w.Element(`[button] "Home"`), "--settle")
	openKeelDecision(w, d)
	return w
}

func openKeelDecision(w *window, d client.Decision) {
	w.t.Helper()
	row := `[listItem] "` + d.Title + ` ·`
	w.Visible(row)
	w.Run("click", w.Element(row), "--settle")
}

func openKeelReadback(w *window) {
	w.t.Helper()
	w.Key("Space", "a", "d")
	w.Wait("◆ ANSWER")
}

func keelBasisLine(d client.Decision) string {
	return fmt.Sprintf("entry %d · %d characters", d.Basis, utf8.RuneCountInString(d.Text))
}

func draftKeelPassage(t *testing.T, w *window, passage, note string) {
	t.Helper()
	w.Key("/")
	w.Run("type", passage, "--settle")
	w.Key("Enter", "Space", "m", "n")
	assertField(t, w, `[textField] "Note"`, "", true)
	w.Run("type", note, "--settle")
	w.Key("Escape", "Escape")
	w.Visible(note)
	w.Visible(passage)
}

// The float's accessibility geometry can be stale (#319). Check that the
// choice change painted in the actual frame, in the left column of the float
// on the default native test window. Keep the full PNG for visual inspection.
func keelReadbackChoices(w *window, scene string) rowPaint {
	w.t.Helper()
	f, err := os.Open(w.screenshot(scene))
	if err != nil {
		w.t.Fatal(err)
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		w.t.Fatal(err)
	}
	b := im.Bounds()
	choices := image.Rect(b.Dx()/5, b.Dy()/2, 2*b.Dx()/5, 9*b.Dy()/10).Add(b.Min)
	return rowPaint{im, choices}
}

func keelShow(w *window, label string) {
	w.t.Helper()
	w.Run("act", w.Element(label), "scrollIntoView", "--settle")
	w.Visible(label)
}

func keelClick(w *window, label string) {
	w.t.Helper()
	keelShow(w, label)
	w.Run("click", w.Element(label), "--settle")
}

// Read the answer from the real host with an independent paired device and
// decode the raw range, not the desktop/client's inverse range conversion.
func assertKeelRecordedNote(t *testing.T, s *server, d client.Decision, device, passage, note string) {
	t.Helper()
	checker := pair(t, s, local.Memory(), s.URL, "passage-checker")
	token, err := checker.Token()
	if err != nil {
		t.Fatal("no credential for paired verifier")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]string{"project": string(d.Ref.Project), "decision": string(d.Ref.ID)})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/v1/decision", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal("independent paired read of recorded answer failed")
	}
	defer resp.Body.Close()
	var got struct {
		Result struct {
			Text     string
			Decision struct {
				ID                 client.DecisionID
				Basis              client.EntryID
				Status, Choice, By string
				Annotations        []struct {
					Text  string
					Range *struct{ Start, End int }
				}
			}
		}
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&got) != nil {
		t.Fatalf("could not decode recorded decision detail (HTTP %d)", resp.StatusCode)
	}
	r := got.Result.Decision
	if r.ID != d.Ref.ID || r.Basis != d.Basis || r.Status != "answered" || r.Choice != "decline" || r.By != device || got.Result.Text != d.Text {
		t.Fatalf("wrong independent receipt: %s basis %d status %s choice %s device %s (same source %t)", r.ID, r.Basis, r.Status, r.Choice, r.By, got.Result.Text == d.Text)
	}
	prefix, _, ok := strings.Cut(got.Result.Text, passage)
	if !ok || strings.Count(got.Result.Text, passage) != 1 || !strings.Contains(prefix, "🌳") {
		t.Fatal("range oracle requires a unique passage after a non-BMP character")
	}
	start := len(utf16.Encode([]rune(prefix)))
	end := start + len(utf16.Encode([]rune(passage)))
	if start == len(prefix) || len(r.Annotations) != 1 || r.Annotations[0].Text != note || r.Annotations[0].Range == nil {
		t.Fatalf("expected exactly one recorded passage annotation with text %q, got %+v", note, r.Annotations)
	}
	if span := r.Annotations[0].Range; span.Start != start || span.End != end {
		t.Fatalf("recorded range [%d,%d), want whole-source UTF-16 [%d,%d)", span.Start, span.End, start, end)
	}
	t.Logf("independent paired detail: device=%s decision=%s basis=%d choice=%s note=%q UTF-16=[%d,%d) (UTF-8 start=%d)", r.By, r.ID, r.Basis, r.Choice, note, start, end, len(prefix))
}
