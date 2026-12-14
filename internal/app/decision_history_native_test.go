package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/passagehistory"
)

const (
	historySave    = "Save the draft %s after the last edit. Also save when you leave the conversation or close Tau."
	historyStorage = "Drafts stay on this device. Keep them separate for each server and project, even when two conversations have the same number."
	historyFiles   = "Keep the original files."
	historyDraft   = "Does forgetting a server also remove its drafts?"
	historyReopen  = "Restore the draft and put the cursor %s. Never replace text you’ve already started typing."
)

func nativeReviewText(review int) string {
	interval := []string{"thirty seconds", "thirty seconds", "ten seconds", "two seconds"}[review-1]
	cursor, after := "at the start", "## Draft expiry\n\nDrafts expire after seven days."
	if review == 4 {
		cursor, after = "where you left it", "## After sending\n\nClear the draft only after the server confirms receipt. If the connection drops, keep your message until Tau knows whether it was sent."
	}
	return "## What gets saved\n\nKeep the draft.\n\nKeep its cursor.\n\n## Saving a draft\n\n" + fmt.Sprintf(historySave, interval) + "\n\n## Storage\n\n" + historyStorage + "\n\n## Attachments\n\n" + historyFiles + "\n\nShow their names.\n\n## Reopening a conversation\n\n" + fmt.Sprintf(historyReopen, cursor) + "\n\n" + after + "\n\n## How to check recovery\n\nRestart Tau."
}

type nativeReview struct {
	*ui.Tester
	*App
	run       []Run
	info      []ReadbackOptions
	requested []client.DecisionRef
	rows      []client.Decision
	current   client.Decision
	notes     func() []byte
}

func mountNativeReview(t *testing.T, width int, variant Variant, motion bool, cached int) *nativeReview {
	t.Helper()
	return mountNativeReviewWith(t, width, variant, motion, !motion, cached, "Saving a draft")
}

func mountNativeReviewWith(t *testing.T, width int, variant Variant, motion, platformReduce bool, cached int, heading string, source ...func(string) string) *nativeReview {
	t.Helper()
	body := func(review int) string {
		body := strings.Replace(nativeReviewText(review), "## Saving a draft", "## "+heading, 1)
		for _, prepare := range source {
			body = prepare(body)
		}
		return body
	}
	h := &nativeReview{}
	publications := map[client.Decision]passagehistory.Publication{}
	var previous passagehistory.Revision
	for i, id := range []string{"first-publication", "previous-draft", "publication-c"} {
		d := client.Decision{Ref: client.DecisionRef{Project: decisionDemoRef.Project, ID: client.DecisionID(id)}, Basis: client.EntryID(1001 + i), HasText: true, Text: body(i + 1), Status: "answered", Choice: "revise", Title: "Recover unsent messages"}
		h.rows = append(h.rows, d)
		publications[d] = passagehistory.Publication{Row: d, Document: "recovery-design", Number: i + 1, Body: &content.ByteSpan{End: len(d.Text)}, Previous: previous}
		previous = passagehistory.Revision{Ref: d.Ref, Basis: d.Basis}
	}
	fixture := decisionTestFixture(t, body(4))
	h.Tester, h.App = mountNativeDecisionRootMotion(t, fixture, width, variant, motion, platformReduce, func(s PairedSession, o *ShellOptions) {
		r := NewRecovery(s.Client, s.Server.Device())
		file := s.Server.NotesFile()
		h.notes = func() []byte { b, _ := file.Read(); return b }
		opts := DecisionOptions{Client: s.Client, Model: s.Model, Notes: file, Device: s.Server.Device(), Now: s.now, Recovery: r, ReadEarlier: func(ref client.DecisionRef) { h.requested = append(h.requested, ref) }, Evidence: func(d client.Decision) (passagehistory.Publication, bool) { p, ok := publications[d]; return p, ok }, openReadback: func(a *App, run Run, info ReadbackOptions) {
			h.run = append(h.run, run)
			h.info = append(h.info, info)
			r.OpenReadback(a, run, info)
		}, RegisterHint: (*App).hintDecision}
		InstallAttachments(s.Client, s.Model).InstallDecision(&opts)
		o.Pages.Decision = DecisionScreen(opts)
	})
	for _, d := range h.Model.Peek().Decisions {
		if d.Ref == decisionDemoRef {
			h.current = d
			break
		}
	}
	if !h.current.HasText {
		t.Fatal("fixture did not load a current row")
	}
	// Publish the complete review fixture in-process, keeping the paired
	// shell, inbox, notes and authority of the existing demo decision.
	current := h.current
	current.Title = "Recover unsent messages · review 4"
	current.Text = body(4)
	publications[current] = passagehistory.Publication{Row: current, Document: "recovery-design", Number: 4, Body: &content.ByteSpan{End: len(current.Text)}, Previous: previous}
	h.current = current
	h.replace(current, h.rows[3-cached:]...)
	return h
}

func (h *nativeReview) replace(current client.Decision, rows ...client.Decision) {
	h.Model.Update(func(m *client.Model) {
		m.Decisions = slices.DeleteFunc(slices.Clone(m.Decisions), func(d client.Decision) bool {
			return d.Ref == current.Ref || slices.ContainsFunc(rows, func(r client.Decision) bool { return r.Ref == d.Ref })
		})
		m.Decisions = append(append(m.Decisions, current), rows...)
	})
	h.Advance(32 * time.Millisecond)
}

func historyClick(t *testing.T, h *nativeReview, label string) {
	t.Helper()
	b, ok := h.AccessByRole(ui.RoleButton, label)
	if !ok || b.Offscreen || b.Disabled {
		t.Fatalf("button %q is not clickable: %+v; %q", label, b, h.Texts())
	}
	h.ClickAt(b.Bounds.Center())
	h.Advance(32 * time.Millisecond)
}

func historyButton(t *testing.T, h *nativeReview, label string, disabled bool) ui.Rect {
	t.Helper()
	b, ok := h.AccessByRole(ui.RoleButton, label)
	if !ok || b.Disabled != disabled {
		t.Fatalf("button %q, want disabled=%t: %+v, found=%t", label, disabled, b, ok)
	}
	return b.Bounds
}

func TestDecisionHistoryNativeSteps(t *testing.T) {
	h := mountNativeReview(t, 1280, Ink, false, 3)
	const left = "Earlier: Saving a draft"
	const right = "Later: Saving a draft"
	decisionText(t, h.Tester, "4 changes since review 3")
	decisionText(t, h.Tester, "passage history")
	if at := h.Target(StageRegion).Basis.BlockStart; at != strings.Index(h.current.Text, "Save the draft two seconds") {
		t.Fatalf("fresh cursor landed at %d, not the first change", at)
	}
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "two seconds"))
	historyButton(t, h, right, true)
	route := h.Route()
	x := historyButton(t, h, left, false)
	historyClick(t, h, left)
	here := h.Target(StageRegion)
	decisionText(t, h.Tester, "Read-only preview")
	decisionText(t, h.Tester, "Earlier wording")
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "ten seconds"))
	decisionText(t, h.Tester, fmt.Sprintf(historyReopen, "where you left it"))
	decisionNativeCapture(t, h.Tester, "history-ink-1280-earlier")
	if got := historyButton(t, h, left, false); got != x {
		t.Errorf("fixed controls moved: %v -> %v", x, got)
	}
	h.Key(0, ui.KeyLeft)
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "thirty seconds"))
	historyButton(t, h, left, true)
	h.Key(0, ui.KeyLeft)
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "thirty seconds"))
	h.Key(0, ui.KeyRight)
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "ten seconds"))
	h.Key(0, ui.KeyEscape)
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "two seconds"))
	if h.Route() != route || h.Target(StageRegion) != here || h.App.Focus() != StageRegion {
		t.Fatal("return changed route, cursor or focus")
	}
	h.Key(0, ui.KeyLeft)
	historyClick(t, h, "Back to review 4")
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "two seconds"))
	historyClick(t, h, "Earlier: Draft expiry")
	decisionText(t, h.Tester, "Drafts expire after seven days.")
	h.Key(0, ui.KeyEscape)
	decisionText(t, h.Tester, "Removed")
	h.SetClipboard("untouched")
	decisionKeys(h.Tester, "yc mni")
	if h.Clipboard() != "untouched" || h.Focused("Note") {
		t.Fatal("deletion exposed an unrelated note/copy stop")
	}
}

func TestDecisionHistoryNativeFoldsNotesAndReadback(t *testing.T) {
	h := mountNativeReview(t, 1280, Ink, false, 3)
	historyClick(t, h, "Earlier: Saving a draft")
	historyClick(t, h, "Storage and attachments")
	decisionText(t, h.Tester, historyFiles)
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "ten seconds"))
	decisionNativeCapture(t, h.Tester, "history-1280-unfold")
	historyClick(t, h, "Show full text")
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "two seconds"))
	if _, ok := h.AccessByRole(ui.RoleButton, "Earlier: Saving a draft"); ok {
		t.Fatal("full text retained comparison controls")
	}
	decisionNativeCapture(t, h.Tester, "history-1280-full")
	historyClick(t, h, "Show changes")
	decisionText(t, h.Tester, historyFiles)
	nativeDecisionSearch(h.Tester, "Keep its cursor")
	decisionText(t, h.Tester, "Keep its cursor.")
	nativeDecisionSearch(h.Tester, "Drafts stay on this device")
	decisionNote(t, h.Tester, " mn", "note on the whole paragraph", historyDraft)
	draft := h.notes()
	historyClick(t, h, "Earlier: Saving a draft")
	decisionText(t, h.Tester, historyDraft)
	h.SetClipboard("untouched")
	for _, cmd := range []string{" ad", " ar", " mn", " mw", "c", "i", "dd", "u", "y"} {
		coveragePress(t, h.Tester, strings.ReplaceAll(cmd, " ", "<leader>"))
	}
	h.Key(ui.Ctrl, ui.KeyR)
	if len(h.run) != 0 || h.Focused("Note") || !bytes.Equal(draft, h.notes()) || h.Clipboard() != "untouched" {
		t.Fatal("preview allowed answer, draft mutation or source yank")
	}
	h.Key(0, ui.KeyEscape)
	decisionKeys(h.Tester, " ad")
	decisionText(t, h.Tester, "◆ ANSWER")
	if len(h.info) != 1 || h.info[0].Basis.Text != nativeReviewText(4) || len(h.info[0].Notes) != 1 || h.info[0].ShownPercent >= 100 {
		t.Fatalf("readback lost original source/draft or counted folds as shown: %+v", h.info)
	}
	decisionText(t, h.Tester, "unchanged text folded")
	h.Key(0, ui.KeyEscape)
	for _, label := range []string{"What gets saved", "How to check recovery"} {
		if r, ok := h.AccessByRole(ui.RoleButton, label); ok && r.Offscreen {
			h.Scroll(decisionNativeBounds(t, h.Tester, "Stage").Center(), 0, 240)
		}
		if _, ok := h.AccessByRole(ui.RoleButton, label); ok {
			historyClick(t, h, label)
		}
	}
	decisionKeys(h.Tester, " ad")
	decisionText(t, h.Tester, "not measured in changes view")
}

func TestDecisionHistoryNativeLateAndStale(t *testing.T) {
	h := mountNativeReview(t, 999, Ember, false, 0)
	if !slices.Contains(h.requested, h.rows[2].Ref) {
		t.Fatalf("reader did not request its certified predecessor: %v", h.requested)
	}
	nativeDecisionSearch(h.Tester, "Drafts stay on this device")
	target := h.Target(StageRegion)
	decisionNote(t, h.Tester, " mn", "note on the whole paragraph", historyDraft)
	drafts := h.notes()
	h.replace(h.current, h.rows[2])
	decisionText(t, h.Tester, "4 changes since review 3")
	decisionText(t, h.Tester, historyStorage)
	if h.Target(StageRegion) != target {
		t.Fatal("late comparison replaced current cursor")
	}
	decisionKeys(h.Tester, "G")
	h.Key(ui.Ctrl, ui.KeyO)
	if h.Target(StageRegion) != target {
		t.Fatal("jump back lost the restored current source stop")
	}
	decisionText(t, h.Tester, historyStorage)
	historyClick(t, h, "Earlier: Saving a draft")
	h.Key(0, ui.KeyLeft)
	if !slices.Contains(h.requested, h.rows[1].Ref) {
		t.Fatalf("missing exact predecessor was not requested: %v", h.requested)
	}
	h.replace(h.current, h.rows[1], h.rows[0])
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "ten seconds"))
	h.Key(0, ui.KeyLeft)
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "thirty seconds"))
	button := historyButton(t, h, "Later: Saving a draft", false)
	h.PressButton(button.Center(), 0, 1)
	next := h.current
	next.Status = "superseded"
	next.ReplacedBy = h.rows[2].Ref
	h.replace(next)
	h.ReleaseButton(button.Center(), 0)
	if h.HasText("Read-only preview") || h.HasExactText(fmt.Sprintf(historySave, "ten seconds")) {
		t.Fatal("stale painted control acted after replacement")
	}
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "two seconds"))
	if !bytes.Equal(h.notes(), drafts) {
		t.Fatal("supersession changed local drafts")
	}
}

func TestDecisionHistoryNativeInvalidatedChain(t *testing.T) {
	h := mountNativeReview(t, 1280, Ink, false, 3)
	const left = "Earlier: Saving a draft"
	button := historyButton(t, h, left, false)
	h.PressButton(button.Center(), 0, 1)
	// Replace a deeper publication but keep the immediate comparison and
	// all its wording and geometry. Old pressed controls must be rejected;
	// the newly painted arrow needs the mount's renewed target.
	replaced := h.rows[1]
	replaced.Basis++
	h.replace(h.current, replaced)
	h.ReleaseButton(button.Center(), 0)
	if h.HasText("Read-only preview") {
		t.Fatal("pressed arrow crossed a chain invalidation")
	}
	if got := historyButton(t, h, left, false); got != button {
		t.Fatalf("chain invalidation changed heading geometry: %v -> %v", button, got)
	}
	historyClick(t, h, left)
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "ten seconds"))
	historyButton(t, h, left, true)
}

func TestDecisionHistoryNativeSelection(t *testing.T) {
	h := mountNativeReview(t, 1280, Ember, false, 3)
	nativeDecisionSearch(h.Tester, "Save the draft two seconds")
	decisionKeys(h.Tester, "j\n")
	decisionText(t, h.Tester, historyFiles)
	// Use a new mount so the range spans a closed fold.
	h = mountNativeReview(t, 1280, Ember, false, 3)
	nativeDecisionSearch(h.Tester, "Save the draft two seconds")
	decisionKeys(h.Tester, "vjjy")
	if !strings.Contains(h.Clipboard(), historyStorage) || !strings.Contains(h.Clipboard(), historyFiles) {
		t.Fatalf("visual quote omitted folded text: %q", h.Clipboard())
	}
	decisionText(t, h.Tester, historyFiles)
	h = mountNativeReview(t, 1280, Ember, false, 3)
	first := decisionNativeBounds(t, h.Tester, fmt.Sprintf(historySave, "two seconds"))
	last := decisionNativeBounds(t, h.Tester, fmt.Sprintf(historyReopen, "where you left it"))
	h.Drag(ui.Point{X: first.X + 4, Y: first.Center().Y}, ui.Point{X: last.X + 64, Y: last.Center().Y})
	decisionText(t, h.Tester, historyFiles)
	h.Key(ui.Cmd, ui.KeyC)
	if clipboard := h.Clipboard(); !strings.Contains(clipboard, historyFiles) {
		t.Fatalf("native copy omitted revealed words: %q", clipboard)
	}
	decisionNote(t, h.Tester, " mn", "note on the whole paragraph", "Quote across the fold.")
	decisionKeys(h.Tester, " ad")
	if len(h.info) != 1 || len(h.info[0].Notes) != 1 {
		t.Fatal("did not freeze the selected current note")
	}
	n := h.info[0].Notes[0]
	if !strings.Contains(h.current.Text[n.Start:n.End], historyFiles) {
		t.Errorf("note skipped folded text: %+v", n)
	}
}

func TestDecisionHistoryNativeScopeAndUnrelatedUpdates(t *testing.T) {
	h := mountNativeReview(t, 1280, Ink, false, 3)
	historyClick(t, h, "Earlier: Saving a draft")
	const unaffected = "Restore the draft and put the cursor where you left it. Never replace text you’ve already started typing."
	box := decisionNativeBounds(t, h.Tester, unaffected)
	target := h.Target(StageRegion)
	h.Model.Update(func(m *client.Model) { m.Metrics = []client.Series{{}} })
	h.Frame()
	if h.Target(StageRegion) != target || decisionNativeBounds(t, h.Tester, unaffected) != box {
		t.Fatal("unrelated store update moved unaffected row or cursor")
	}
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "ten seconds"))
	nativeDecisionSearch(h.Tester, "Restore the draft and put the cursor")
	decisionKeys(h.Tester, "v")
	h.Key(0, ui.KeyLeft)
	h.Key(0, ui.KeyEscape)
	decisionText(t, h.Tester, "Read-only preview")
	h.Key(0, ui.KeyEscape)
	decisionText(t, h.Tester, fmt.Sprintf(historySave, "two seconds"))
	nativeDecisionSearch(h.Tester, "Save the draft two seconds")
	decisionKeys(h.Tester, " mn")
	h.Type("ab")
	h.Key(0, ui.KeyLeft)
	h.Type("+")
	if field, ok := h.AccessByRole(ui.RoleTextField, "Note"); !ok || field.Value != "a+b" {
		t.Fatalf("left arrow escaped the native editor: %+v", field)
	}
	for _, msg := range append(h.Untracked(), h.OwnedWrites()...) {
		if strings.Contains(msg, "/decision_history") {
			t.Errorf("mount diagnostic: %s", msg)
		}
	}
}

func TestDecisionHistoryNativeMotion(t *testing.T) {
	for _, mode := range []struct {
		name           string
		motion, reduce bool
	}{{"both-on", true, false}, {"motion-off", false, false}, {"platform-reduce", true, true}} {
		t.Run(mode.name, func(t *testing.T) {
			h := mountNativeReviewWith(t, 720, Paper, mode.motion, mode.reduce, 3, "Saving a draft")
			old, current := fmt.Sprintf(historySave, "ten seconds"), fmt.Sprintf(historySave, "two seconds")
			before := decisionNativeBounds(t, h.Tester, current)
			pair := historyButton(t, h, "Earlier: Saving a draft", false)
			h.ClickAt(pair.Center())
			early := decisionNativeBounds(t, h.Tester, old)
			decisionNativeCapture(t, h.Tester, "history-motion-"+mode.name+"-entrance")
			h.Advance(240 * time.Millisecond)
			settled := decisionNativeBounds(t, h.Tester, old)
			if pair != historyButton(t, h, "Earlier: Saving a draft", false) || before.Y != settled.Y || early.Y != settled.Y {
				t.Fatalf("passage top/controls shifted: before=%v early=%v settled=%v", before, early, settled)
			}
			if enabled := mode.motion && !mode.reduce; early.X > settled.X || (early.X < settled.X) != enabled {
				t.Fatalf("earlier entrance moved from the wrong side or ignored motion preference: %v -> %v", early, settled)
			}
			h.Key(0, ui.KeyRight)
			early = decisionNativeBounds(t, h.Tester, current)
			h.Advance(240 * time.Millisecond)
			settled = decisionNativeBounds(t, h.Tester, current)
			if enabled := mode.motion && !mode.reduce; early.X < settled.X || (early.X > settled.X) != enabled {
				t.Fatalf("later entrance moved from the wrong side or ignored motion preference: %v -> %v", early, settled)
			}
		})
	}
}

func TestDecisionHistoryNativeMultilineMarkAndFullText(t *testing.T) {
	h := mountNativeReviewWith(t, 1280, Ink, false, false, 3, "Saving a draft", func(src string) string { return strings.Replace(src, "Save the draft ", "Save the draft\n", 1) })
	words := fmt.Sprintf(strings.Replace(historySave, "Save the draft ", "Save the draft\n", 1), "two seconds")
	box := decisionNativeBounds(t, h.Tester, words)
	shot := h.Image()
	// Sample just below the top of each line, above its glyphs. Only
	// the second line's initial word receives the mark.
	x, y := int(box.X)+3, int(box.Y)+3
	line := int(Type("prose").Line)
	if mark, back := shot.At(x, y+line), shot.At(x+50, y+line); mark == back {
		t.Fatalf("mark did not follow the native line break (pixel %v)", mark)
	}
	decisionNativeCapture(t, h.Tester, "history-1280-multiline")
	historyClick(t, h, "Show full text")
	box = decisionNativeBounds(t, h.Tester, words)
	shot = h.Image()
	x, y = int(box.X), int(box.Y)
	if shot.At(x-8, y+3) == shot.At(x-9, y+3) || shot.At(x, y+3) != shot.At(x+2, y+3) {
		t.Fatal("full-text cursor did not stay in the gutter")
	}
	// No label or mask occupies the tail of the prose in full text.
	if shot.At(x+int(box.W)-96, y+3) != shot.At(x+int(box.W)-97, y+3) {
		t.Fatal("full text drew inline note help over the prose")
	}
	decisionNativeCapture(t, h.Tester, "history-1280-multiline-full")
}

func TestDecisionHistoryNativeLongHeading(t *testing.T) {
	const heading = "Saving a local draft whenever you leave this conversation or when you quit and later reopen the app"
	h := mountNativeReviewWith(t, 720, Paper, false, false, 3, heading)
	hd := decisionNativeBounds(t, h.Tester, heading)
	left := historyButton(t, h, "Earlier: "+heading, false)
	right := historyButton(t, h, "Later: "+heading, true)
	body := decisionNativeBounds(t, h.Tester, fmt.Sprintf(historySave, "two seconds"))
	if left.Y != right.Y || left.Y < hd.Y+hd.H || left.Y+left.H > body.Y {
		t.Fatalf("arrow pair did not move together below heading: heading=%+v left=%+v right=%+v body=%+v", hd, left, right, body)
	}
}

func TestDecisionHistoryNativeControlsStayWithPassage(t *testing.T) {
	h := mountNativeReviewWith(t, 1280, Ink, false, false, 3, "Saving a draft", func(src string) string {
		return strings.Replace(src, "## Saving a draft\n\n", "## Saving a draft\n\nThis preface does not change.\n\n", 1)
	})
	const left = "Earlier: Saving a draft"
	button := historyButton(t, h, left, false)
	fold := historyButton(t, h, "Saving a draft", false)
	if button.Y < fold.Y+fold.H {
		t.Fatalf("history controls are above their intervening fold: %v, %v", button, fold)
	}
	historyClick(t, h, left)
	decisionNativeCapture(t, h.Tester, "history-controls-after-fold")
	historyClick(t, h, "Saving a draft")
	preface := decisionNativeBounds(t, h.Tester, "This preface does not change.")
	button = historyButton(t, h, left, false)
	old := decisionNativeBounds(t, h.Tester, fmt.Sprintf(historySave, "ten seconds"))
	if preface.Y+preface.H > button.Y || button.Y+button.H > old.Y {
		t.Fatalf("history controls separated from their passage: %v, %v, %v", preface, button, old)
	}
	decisionNativeCapture(t, h.Tester, "history-controls-after-preface")
}

func TestDecisionHistoryNativeGallery(t *testing.T) {
	f := authorityFixture(t)
	obj := func(m map[string]any, k string) map[string]any { return m[k].(map[string]any) }
	calls := obj(f, "calls")
	discovery := obj(obj(obj(f, "server"), "discovery"), "reply")
	refused := obj(discovery, "refused")
	refused["calls"] = append(refused["calls"].([]any), "getAttachment")
	figure := func(ink color.NRGBA) string {
		pic := image.NewNRGBA(image.Rect(0, 0, 96, 48))
		for y := range 48 {
			for x := range 96 {
				pic.SetNRGBA(x, y, ink)
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, pic); err != nil {
			t.Fatal(err)
		}
		id := authorityPNGID(b.Bytes())
		calls["getAttachment "+string(id)] = map[string]any{"request": map[string]any{"project": "render-core", "id": id}, "result": map[string]any{"mimeType": "image/png", "data": b.Bytes()}}
		// Resolve the attachment via its own publication's reference definition.
		return "## Toolbar\n\n![Toolbar][sample]\n\n[sample]: attachment:" + string(id) + "\n\n## Storage\n\nKeep the original screenshot."
	}
	red, blue := color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}
	oldText, newText := figure(red), figure(blue)
	obj(obj(obj(calls, "decision"), decisionDemoPath), "result")["text"] = newText
	delete(obj(obj(f, "local"), "noteDrafts"), decisionDemoPath)
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	previous := client.Decision{Ref: client.DecisionRef{Project: decisionDemoRef.Project, ID: "opaque-previous"}, Basis: 99, HasText: true, Status: "answered", Text: oldText}
	publications := map[client.Decision]passagehistory.Publication{previous: {Row: previous, Number: 3, Document: "toolbar", Body: &content.ByteSpan{End: len(oldText)}}}
	tt, a, _ := mountDecisionTest(t, raw, decisionDemoRef, 999, func(o *DecisionOptions) {
		o.Evidence = func(d client.Decision) (passagehistory.Publication, bool) { p, ok := publications[d]; return p, ok }
		InstallAttachments(o.Client, o.Model).InstallDecision(o)
	})
	var current client.Decision
	for _, d := range a.Model.Peek().Decisions {
		if d.Ref == decisionDemoRef {
			current = d
		}
	}
	publications[current] = passagehistory.Publication{Row: current, Number: 4, Document: "toolbar", Body: &content.ByteSpan{End: len(newText)}, Previous: passagehistory.Revision{Ref: previous.Ref, Basis: previous.Basis}}
	a.Model.Update(func(m *client.Model) { m.Decisions = append(slices.Clone(m.Decisions), previous) })
	tt.Advance(80 * time.Millisecond)
	h := &nativeReview{Tester: tt, App: a}
	historyClick(t, h, "Earlier: Toolbar")
	check := func(want color.NRGBA) {
		t.Helper()
		historyClick(t, h, "Inspect Toolbar")
		waitRoot(t, tt, "snapshot did not decode", func() bool { return tt.HasText("96 × 48 pixels") })
		r := decisionNativeBounds(t, tt, "Full size: Toolbar")
		p := r.Center()
		if got := color.NRGBAModel.Convert(tt.Image().At(int(p.X), int(p.Y))); got != want {
			t.Fatalf("wrong version's figure: %v want %v", got, want)
		}
		tt.Key(0, ui.KeyEscape)
	}
	check(red)
	decisionText(t, tt, "Read-only preview")
	if !tt.Focused("Inspect Toolbar") {
		t.Fatal("gallery did not return to version's opener")
	}
	if tt.HasExactText("Keep the original screenshot.") {
		t.Fatal("unchanged Storage text was not folded")
	}
	decisionKeys(tt, "j\n")
	decisionText(t, tt, "Keep the original screenshot.")
	decisionText(t, tt, "Read-only preview")
	if tt.HasText("Close attachment preview") {
		t.Fatal("Enter on the comparison fold reopened the prior figure")
	}
	tt.Key(0, ui.KeyEscape)
	check(blue)
}

func TestDecisionHistoryNativeUnknownReceipt(t *testing.T) {
	prior := client.Decision{Ref: client.DecisionRef{Project: authorityRef.Project, ID: "previous-publication"}, Basis: 33, HasText: true, Status: "answered", Text: nativeReviewText(3)}
	publications := map[client.Decision]passagehistory.Publication{prior: {Row: prior, Document: "recovery-design", Number: 3, Body: &content.ByteSpan{End: len(prior.Text)}}}
	h := newAuthorityHarness(t, authorityRoute, 1280, nil, func(h *authorityHarness) Screen {
		var wire map[string]any
		if err := json.Unmarshal([]byte(h.detail.Load().(string)), &wire); err != nil {
			t.Fatal(err)
		}
		wire["result"].(map[string]any)["text"] = nativeReviewText(4)
		raw, err := json.Marshal(wire)
		if err != nil {
			t.Fatal(err)
		}
		h.detail.Store(string(raw))
		return DecisionScreen(DecisionOptions{Client: h.c, Model: h.model, Notes: h.server.NotesFile(), Device: h.server.Device(), Recovery: h.r, Evidence: func(d client.Decision) (passagehistory.Publication, bool) { p, ok := publications[d]; return p, ok }})
	})
	var current client.Decision
	for _, d := range h.model.Peek().Decisions {
		if d.Ref == authorityRef {
			current = d
		}
	}
	if current.Text != nativeReviewText(4) {
		t.Fatal("authority harness did not read exact complete fixture")
	}
	publications[current] = passagehistory.Publication{Row: current, Document: "recovery-design", Number: 4, Body: &content.ByteSpan{End: len(current.Text)}, Previous: passagehistory.Revision{Ref: prior.Ref, Basis: prior.Basis}}
	h.model.Update(func(m *client.Model) { m.Decisions = append(slices.Clone(m.Decisions), prior) })
	h.tt.Advance(48 * time.Millisecond)
	nativeDecisionSearch(h.tt, "Save the draft two seconds")
	decisionNote(t, h.tt, " mn", "note on the whole paragraph", "Keep this until the receipt.")
	x := h.revise()
	h.loseAnswer(x)
	// The client's inbox refresh replaces the fixture's in-process cached
	// predecessor; certify and publish the exact new client snapshot again.
	for _, d := range h.model.Peek().Decisions {
		if d.Ref == authorityRef && d.Basis == current.Basis && d.Text == current.Text && d.HasText {
			p := publications[current]
			p.Row = d
			publications[d] = p
		}
	}
	h.model.Update(func(m *client.Model) {
		if !slices.Contains(m.Decisions, prior) {
			m.Decisions = append(slices.Clone(m.Decisions), prior)
		}
	})
	h.tt.Advance(48 * time.Millisecond)
	reader := &nativeReview{Tester: h.tt, App: h.a}
	before := slices.Clone(h.model.Peek().Outbox)
	historyClick(t, reader, "Earlier: Saving a draft")
	decisionText(t, h.tt, "Read-only preview")
	decisionText(t, h.tt, "on current review 4")
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "send again"); ok {
		t.Fatal("preview retained resend control")
	}
	h.openAgain()
	decisionText(t, h.tt, "return to the current review first")
	h.press(ui.KeyY)
	if h.a.Focus() != StageRegion || !slices.Equal(h.model.Peek().Outbox, before) {
		t.Fatal("preview dispatched an unknown answer again")
	}
	h.noWrite()
	h.tt.Key(0, ui.KeyEscape)
	decisionText(t, h.tt, "no reply")
	h.first.Store(h.wire("streams", "inbox", "first"))
	h.c.Reconnect()
	h.wait(func() bool {
		m := h.model.Peek()
		return slices.ContainsFunc(m.Outbox, func(p client.Pending) bool { return p.State == client.WriteNotRecorded }) &&
			slices.ContainsFunc(m.Decisions, func(d client.Decision) bool { return d.Ref == authorityRef && d.Status == "open" })
	})
	h.noWrite()
	retry := h.revise()
	assertAuthorityBody(t, retry, x.body)
}

func TestDecisionHistoryNativeFaultedResend(t *testing.T) {
	route := Route{Kind: RouteDecision, Decision: authorityFault}
	prior := client.Decision{Ref: client.DecisionRef{Project: authorityFault.Project, ID: "published-before-fault"}, Basis: 17, HasText: true, Status: "answered", Text: nativeReviewText(3)}
	publications := map[client.Decision]passagehistory.Publication{prior: {Row: prior, Document: "recovery-design", Number: 3, Body: &content.ByteSpan{End: len(prior.Text)}}}
	h := newAuthorityHarness(t, route, 1280, nil, func(h *authorityHarness) Screen {
		var wire map[string]any
		if err := json.Unmarshal([]byte(h.detail.Load().(string)), &wire); err != nil {
			t.Fatal(err)
		}
		wire["result"].(map[string]any)["text"] = nativeReviewText(4)
		raw, err := json.Marshal(wire)
		if err != nil {
			t.Fatal(err)
		}
		h.detail.Store(string(raw))
		return DecisionScreen(DecisionOptions{Client: h.c, Model: h.model, Notes: h.server.NotesFile(), Device: h.server.Device(), Recovery: h.r, Evidence: func(d client.Decision) (passagehistory.Publication, bool) { p, ok := publications[d]; return p, ok }})
	})
	for _, d := range h.model.Peek().Decisions {
		if d.Ref == authorityFault && d.Text == nativeReviewText(4) {
			publications[d] = passagehistory.Publication{Row: d, Document: "recovery-design", Number: 4, Body: &content.ByteSpan{End: len(d.Text)}, Previous: passagehistory.Revision{Ref: prior.Ref, Basis: prior.Basis}}
		}
	}
	h.model.Update(func(m *client.Model) { m.Decisions = append(slices.Clone(m.Decisions), prior) })
	h.tt.Advance(48 * time.Millisecond)
	reader := &nativeReview{Tester: h.tt, App: h.a}
	historyButton(t, reader, "send again", false)
	historyClick(t, reader, "Earlier: Saving a draft")
	h.openAgain()
	decisionText(t, h.tt, "return to the current review first")
	h.noWrite()
	h.tt.Key(0, ui.KeyEscape)
	h.openAgain()
	decisionText(t, h.tt, "◆ SEND AGAIN")
	x := h.confirmAgain()
	assertAuthorityBody(t, x, h.faultRequest())
	x.reply <- h.faultWire(true, 33, "laptop", true)
	h.wait(func() bool { return h.tt.HasText("Sent again · w1.design_answer runs again in #6") })
}

func TestDecisionHistoryNativeCurrentNoteMarker(t *testing.T) {
	for _, width := range []int{720, 1504} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			h := mountNativeReview(t, width, Paper, false, 3)
			decisionNote(t, h.Tester, " mn", "note on the whole paragraph", historyDraft)
			historyClick(t, h, "Earlier: Saving a draft")
			old := decisionNativeBounds(t, h.Tester, fmt.Sprintf(historySave, "ten seconds"))
			marker := decisionNativeBounds(t, h.Tester, "Notes on current review 4")
			card := decisionNativeBounds(t, h.Tester, historyDraft)
			if marker.Y < old.Y+old.H || card.Y < marker.Y || (card.X > old.X+old.W) != (width == 1504) {
				t.Fatalf("note attributed to old words or wrong column: old=%v marker=%v card=%v", old, marker, card)
			}
			decisionText(t, h.Tester, "not sent · on current review 4")
			decisionNativeCapture(t, h.Tester, fmt.Sprintf("history-current-note-paper-%d", width))
		})
	}
}

func TestDecisionHistoryNativeCapture(t *testing.T) {
	for _, variant := range []Variant{Ink, Paper} {
		for _, width := range []int{720, 999, 1280, 1503, 1504} {
			for _, motion := range []bool{false, true} {
				name := fmt.Sprintf("history-%s-%d-motion=%t", variant, width, motion)
				t.Run(name, func(t *testing.T) {
					h := mountNativeReview(t, width, variant, motion, 3)
					decisionNativeCapture(t, h.Tester, name+"-current")
					nativeDecisionSearch(h.Tester, "Drafts stay on this device")
					h.Advance(300 * time.Millisecond)
					decisionNote(t, h.Tester, " mn", "note on the whole paragraph", historyDraft)
					_, margin := h.AccessByRole(ui.RoleGroup, "Decision notes margin")
					if want := float32(width); width >= 1000 {
						want -= 248
						if h.StageWidth() != want {
							t.Fatalf("sidebar not docked at expected measure: stage %v want %v", h.StageWidth(), want)
						}
					}
					if h.StageWidth() >= 872 {
						if body := decisionNativeBounds(t, h.Tester, historyStorage); body.W != 840 {
							t.Errorf("basis width %v, want 840", body.W)
						}
					}
					if margin != (h.StageWidth() >= 1256) {
						t.Fatalf("incorrect margin threshold at stage %.1f", h.StageWidth())
					}
					historyClick(t, h, "Earlier: Saving a draft")
					h.Advance(250 * time.Millisecond)
					decisionText(t, h.Tester, historyDraft)
					decisionNativeCapture(t, h.Tester, name+"-preview")
				})
			}
		}
	}
}
