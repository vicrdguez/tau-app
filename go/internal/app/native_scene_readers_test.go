package app

import (
	"encoding/json"
	"fmt"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
)

func (s *nativeScene) conversation(query string) {
	s.goHome()
	s.find("c: " + query)
	// An unavailable Find result or a stale selection must not turn Home
	// into a conversation golden just because its sidebar mentions the title.
	s.texts("Composer")
}

func (s *nativeScene) streaming() {
	s.conversation("Port the config loader")
	if s.tt.HasText("ℹ pass 4") {
		s.t.Error("opening the conversation skipped ahead to later tool output")
	}
	s.tt.Advance(2010 * time.Millisecond) // after open later[1], before later[2] finishes the tool
	s.texts("queued inputs can't be taken back", "steer · queued", "npm test -- test/config.test.ts", "· running bash")
	if !s.tt.HasText("ℹ pass 4") {
		s.keys("[t\n") // reveal the real running tool's output
	}
	s.texts("ℹ tests 4", "ℹ pass 4", "ℹ fail 0", "npm install smol-toml@1.3.1", "failed")
	if s.tt.HasText("steer · accepted · awaiting placement") || s.tt.HasText("Use node:test's snapshot support") {
		s.t.Error("#95: live stream shows a duplicate steer or a follow-up reserved for the lost-reply scene")
	}
	s.rejectFinishedSummary()
}

func (s *nativeScene) rejectFinishedSummary() {
	s.t.Helper()
	for _, text := range s.tt.Texts() {
		if text == "Turn summary mark" {
			s.t.Errorf("live turn drew a finished summary: %q", text)
		}
	}
}

func (s *nativeScene) owned() {
	s.conversation("Summarise the open points")
	s.texts("The page size of 500, to be measured.", "How the 1 MiB line limit is reported.", "· owned by #3")
}

func (s *nativeScene) finishedTurn() {
	s.owned()
	// Head entry 39, fixture timestamps 1794666600000 and 1794666606000.
	const summary = "Brewed for 6.0 s"
	s.texts("Turn summary mark", summary)
	s.keys("kG")
	s.tt.Advance(200 * time.Millisecond)
	last, suffix := s.bounds("How the 1 MiB line limit is reported."), s.bounds(summary)
	if suffix.Y < last.Y+last.H {
		s.t.Errorf("finished turn summary did not follow the last response line: line=%+v summary=%+v", last, suffix)
	}
}

func (s *nativeScene) records() {
	s.conversation("Export the event log")
	s.keys(" tdG")
	s.searchReader("NDJSON export of the event log")
	s.keys("kzt") // the preceding stop is the record head, not a hard-coded count of wrapped lines
	s.tt.Advance(100 * time.Millisecond)
	s.texts("w1.design", "by a task", "NDJSON export of the event log", "anthropic/claude-opus-4-5", "w1 may set the model again when it next sends work here")
}

func (s *nativeScene) hostile() {
	s.conversation("# Needs you")
	s.texts("input", "you: ◆ 3 · Review the design #2 needs you", "✓ exit 0", "failed", "U+202E", "U+200B")
	if _, ok := s.tt.AccessByRole(ui.RoleButton, "Answer"); ok {
		s.t.Error("agent content turned into an Answer affordance")
	}
	for _, text := range s.tt.Texts() {
		if strings.ContainsAny(text, "\u202e\u202c\u200b") || text == "you" || text == "exit 0 · ok" {
			s.t.Errorf("hostile source passed as chrome: %q", text)
		}
	}
}

func (s *nativeScene) decision() {
	s.goHome()
	s.keys(" n")
	s.tt.Advance(100 * time.Millisecond)
	s.texts("Review the design", "NDJSON export of the event log", "Your notes", "A line is at most 1 MiB")
	if n, ok := s.tt.AccessByRole(ui.RoleButton, "Answer"); !ok || n.Disabled {
		s.t.Errorf("decision has no enabled Answer in Normal: %+v", n)
	}
}

func (s *nativeScene) searchReader(text string) {
	s.keys("/")
	s.tt.Type(text)
	s.keys("\n")
}

func (s *nativeScene) longDecision() {
	s.decision()
	s.searchReader("A line is at most 1 MiB")
	s.tt.Advance(80 * time.Millisecond)
	s.texts("Reported where? Say what the command prints.")
}

func (s *nativeScene) noteInsert() {
	s.decision()
	const passage = "two exports of the same store are byte-equal."
	s.searchReader(passage)
	s.keys("v44l mn") // the selection touches the top-level list, not a standalone paragraph
	s.texts("note on the whole paragraph", "Your notes · 2 · not sent")
	s.tt.Advance(80 * time.Millisecond) // focus the newly positioned editor
	if active, noIME := s.tt.TextInputActive(); !active || noIME {
		s.t.Error("note has no native text input in Insert")
	}
	const draft = "Byte-equal only while history keeps its key order across core versions. Say whether it does."
	s.tt.Type(draft)
	s.tt.Advance(100 * time.Millisecond)
	s.texts("INSERT", "Your notes · 3 · not sent")
	note, ok := s.tt.AccessByRole(ui.RoleTextField, "Note")
	if !ok || !s.tt.Focused("Note") || note.Value != draft {
		s.t.Errorf("note didn't receive the full draft: %+v", note)
	}
	if n, ok := s.tt.AccessByRole(ui.RoleButton, "Answer"); !ok || !n.Disabled {
		s.t.Errorf("FA11: Answer did not become inert while typing: %+v", n)
	}
	box, stage := note.Bounds, s.bounds("Stage")
	if note.Offscreen || box.W <= 0 || box.H <= 0 || box.X < stage.X || box.X+box.W > stage.X+stage.W || box.Y < stage.Y || box.Y+box.H > stage.Y+stage.H {
		s.t.Errorf("note editor is outside the visible stage: note=%+v stage=%+v", box, stage)
	}
	last := s.bounds("A line is at most 1 MiB, the protocol's body limit. A longer event is written whole; the limit is reported, not enforced.")
	prior := s.bounds("Reported where? Say what the command prints.")
	caption := s.bounds("✎  note on the whole paragraph · not sent")
	// The new draft docks below the whole list and the existing note on it.
	// The nested search hit is no longer the bottom of the annotated block.
	if last.Y+last.H > prior.Y || prior.Y+prior.H > caption.Y || caption.Y+caption.H > box.Y || box.Y-(last.Y+last.H) > 100 {
		s.t.Errorf("draft did not dock below the annotated list: last row=%+v prior note=%+v caption=%+v editor=%+v", last, prior, caption, box)
	}
	column := s.bounds("NDJSON export of the event log")
	if inset := box.X - column.X; inset < 14.999 || inset > 15.001 {
		s.t.Errorf("note editor inset = %.2f DIP, want 15 from the reading column: note=%+v column=%+v", inset, box, column)
	}
	// The field can fit while the bottom of the note editor is still clipped.
	// Its caption and mode-exit hint must both clear the stage's edges.
	exit := s.bounds("Esc  jk  leave Insert")
	if caption.Y < stage.Y || exit.Y+exit.H > stage.Y+stage.H {
		s.t.Errorf("note editor chrome is clipped: caption=%+v exit hint=%+v stage=%+v", caption, exit, stage)
	}
	s.t.Logf("typed draft: note=%+v columnX=%.2f list bottom=%.2f exit hint=%+v", box, column.X, last.Y+last.H, exit)
}

// TestNativeOrdinaryFence is a single 720 DIP probe of the production Markdown
// surface in bare prose. The shared fixture contains no equivalent Rust frame.
func TestNativeOrdinaryFence(t *testing.T) {
	if !*nativeVisual && !*nativeUpdate && *nativeEvidence == "" {
		t.Skip("ordinary fence probe requires explicit native visual capture")
	}
	if err := validateNativeOutput(); err != nil {
		t.Fatal(err)
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("TAU_ASSETS") == "" {
		t.Fatal("ordinary fence probe requires packaged fonts")
	}
	const intro, outro = "An ordinary code fence between paragraphs.", "Prose resumes below the two fences."
	const goBody = "// One value\nconst size = 42\nvar name = \"short\"\n"
	spaced := strings.TrimSpace(strings.Repeat("echo spaced_words ", 8))
	prefix := strings.Repeat("W", 300-len("XXXTAIL"))
	token := prefix + "XXXTAIL"
	raw := func(words, token string) string {
		return intro + "\n\n```go\n" + goBody + "```\n\n```\n" + words + "\n" + token + "\n```\n\n" + outro
	}
	source := ui.NewSignal(raw(spaced, token))
	tt := ui.NewTesterWith(func() {
		ui.Current().SetTheme(Ember.UITheme())
		ui.Column().Style(style.Padding(16)).Children(func() {
			MountMarkdown(source.Get, MarkdownOptions{Kind: MarkdownTranscript})
		})
	}, 720, 800, ui.TesterOptions{Dark: true, ReduceMotion: true})
	defer tt.Close()
	tt.SetLocale("en-US") // mygo localizes the accessible Copy name and its visible label
	s := &nativeScene{t: t, tt: tt, width: 720, variant: Ember}
	before, after := s.bounds(intro), s.bounds(outro)
	labeled, bare := s.bounds("Code, go"), s.bounds("Code")
	tag := s.bounds("go")
	if before.Y+before.H > labeled.Y || labeled.Y+labeled.H > bare.Y || bare.Y+bare.H > after.Y {
		t.Errorf("ordinary fences did not stay in prose flow: intro=%+v labeled=%+v bare=%+v outro=%+v", before, labeled, bare, after)
	}
	for _, frame := range []ui.Rect{labeled, bare} {
		if frame.X < 16 || frame.X+frame.W > 704 {
			t.Errorf("ordinary fence escaped the reading column: %+v", frame)
		}
	}
	frame := tt.Image() // preserve the paint before the mouse changes a Copy button
	hairline := Ember.Color("border.hairline")
	for _, box := range []ui.Rect{labeled, bare} {
		x, y := int(box.X), int(box.Y)
		edge, corner := frame.RGBAAt(x, int(box.Center().Y)), frame.RGBAAt(x, y)
		if edge.R != hairline.R || edge.G != hairline.G || edge.B != hairline.B || edge.A != hairline.A || corner == edge {
			t.Errorf("ordinary fence did not paint a rounded hairline frame: frame=%+v edge=%v corner=%v", box, edge, corner)
		}
	}
	source.Set(raw("echo short", "short"))
	tt.Frame()
	short := s.bounds("Code")
	source.Set(raw("echo short", token))
	tt.Frame()
	longToken := s.bounds("Code")
	if extra := bare.H - longToken.H; longToken.H <= short.H || extra < 19.999 || extra > 20.001 {
		t.Errorf("want native emergency token wrapping and one extra spaced 20 DIP line: both long=%+v long token=%+v both short=%+v", bare, longToken, short)
	}
	// The tail of the 300-letter token must paint, and changing only its
	// suffix must change ink inside the fence without leaking outside it.
	replacement := prefix + "YYYTAIL"
	source.Set(raw(spaced, replacement))
	tt.Frame()
	changed := tt.Image()
	r := markdownPixelRect(bare).Inset(1)
	inside := changedPixels(frame, changed, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y)
	all := changedPixels(frame, changed, 0, 0, 720, 800)
	if inside == 0 || inside != all {
		t.Errorf("replacement suffix changed %d pixels inside the frame and %d outside; want visible and contained", inside, all-inside)
	}
	for _, entry := range []struct {
		box  ui.Rect
		want string
	}{{labeled, goBody}, {bare, spaced + "\n" + replacement + "\n"}} {
		var copyButton ui.Rect
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleButton && n.Name == "Copy code" && !n.Disabled && !n.Offscreen &&
				n.Bounds.Y >= entry.box.Y && n.Bounds.Y+n.Bounds.H <= entry.box.Y+entry.box.H {
				copyButton = n.Bounds
				break
			}
		}
		if copyButton.W <= 0 || copyButton.X < entry.box.X+entry.box.W/2 || copyButton.X+copyButton.W > entry.box.X+entry.box.W {
			t.Errorf("ordinary fence did not paint an enabled Copy at the right of its header: frame=%+v copy=%+v", entry.box, copyButton)
			continue
		}
		if entry.box == labeled && (tag.X < labeled.X || tag.X+tag.W >= copyButton.X || tag.Y < labeled.Y || tag.Center().Y < copyButton.Y || tag.Center().Y >= copyButton.Y+copyButton.H) {
			t.Errorf("language did not paint on the left of the ordinary header: tag=%+v copy=%+v", tag, copyButton)
		}
		tt.SetClipboard("untouched")
		tt.ClickAt(copyButton.Center())
		if got := tt.Clipboard(); got != entry.want {
			t.Errorf("native Copy returned %q, want entire body %q", got, entry.want)
		} else {
			t.Logf("native Copy returned all %d bytes", len(got))
		}
	}
	t.Logf("labeled=%+v unlabeled=%+v long token only=%+v both short=%+v; suffix changed %d pixels inside, %d outside", labeled, bare, longToken, short, inside, all-inside)
	s.goldenFrame("ordinary-fence", func() *image.RGBA { return frame }, false)
}

func (s *nativeScene) diagrams() {
	s.decision()
	s.keys("G5k")
	s.tt.Advance(100 * time.Millisecond)
	diagram, ok := s.tt.AccessByRole(ui.RoleImage, "Mermaid diagram")
	if !ok || diagram.Offscreen || diagram.Bounds.W <= 0 || diagram.Bounds.H <= 0 {
		s.t.Error("closed supported Mermaid fence did not render a visible native diagram")
	}
	reason, stage := s.bounds("diagram not drawn · syntax error at line 2, column 9"), s.bounds("Stage")
	if reason.Y <= diagram.Bounds.Y+diagram.Bounds.H || reason.Y+reason.H > stage.Y+stage.H {
		s.t.Errorf("broken Mermaid fallback did not explain itself in the stage: %+v", reason)
	}
}

func (s *nativeScene) readback() {
	s.longDecision()
	s.keys(" ad2y")
	s.tt.Advance(100 * time.Millisecond)
	s.texts("◆ ANSWER", "READBACK", "revise", "read it first", "Review the design")
	panel := s.float("◆ ANSWER")
	passage := s.bounds("A line is at most 1 MiB, the protocol's body limit. A longer event is written whole; the limit is reported, not enforced.")
	// The badge is centered in the 24 DIP title row, 12 DIP below the panel edge.
	const badgeInset = 14
	edge := panel.Y - badgeInset
	gap := edge - (passage.Y + passage.H)
	if passage.Y < s.bounds("Stage").Y || gap < 12-0.001 {
		s.t.Errorf("FK5: readback obscured the passage it acts on: passage=%+v panel top=%.2f gap=%.2f", passage, edge, gap)
	}
	s.t.Logf("readback clearance: passage ends at %.2f, panel top=%.2f, gap=%.2f DIP", passage.Y+passage.H, edge, gap)
	if n, ok := s.tt.AccessByRole(ui.RoleButton, "Answer"); !ok || !n.Disabled {
		s.t.Errorf("FA11: background Answer remains actionable under readback: %+v", n)
	}
	if s.tt.HasText("Recorded") {
		s.t.Error("FA1: early y recorded an answer")
	}
}

func (s *nativeScene) reconnectingCopy() {
	s.t.Helper()
	for _, text := range s.tt.Texts() {
		var seconds int
		if n, _ := fmt.Sscanf(text, "○ reconnecting in %d s", &seconds); n == 1 && seconds >= 1 && seconds <= 30 {
			return
		}
	}
	s.t.Errorf("#122: no reconnect countdown within the 30 s backoff: %q", s.tt.Texts())
}

func (s *nativeScene) offline() {
	s.home()
	s.tt.Advance(time.Second)
	s.reconnectingCopy()
	if s.tt.HasText("Offline since") {
		s.t.Error("transient cut was labeled offline before the retry deadline")
	}
	s.tt.Advance(6 * time.Minute)
	s.texts("offline 6 m", "Offline since 16:40", "showing the state as of then", "writes resume when connected", "1 write without a reply", "Needs you", "Review the design")
}

func (s *nativeScene) revoked() {
	s.longDecision()
	s.tt.Advance(time.Second) // actual end:revoked, not a substituted banner
	s.texts("× revoked", "This device was revoked on the server", "pair again", "NDJSON export of the event log")
	if n, ok := s.tt.AccessByRole(ui.RoleButton, "Answer"); ok && !n.Disabled {
		s.t.Error("revoked device can answer")
	}
}

func (s *nativeScene) outbox() {
	s.unsent()
	s.keys(" ru")
	s.tt.Advance(100 * time.Millisecond)
	s.float("Outbox")
	s.texts("2 without a reply", "OUTBOX", "notes-cli #4", "open the decision to send it again", "stop · off", "as of ")
	queue, composer := s.bounds("steer · queued"), s.bounds("Composer")
	panel := s.bounds("Outbox")
	if queue.Y+queue.H+12 > panel.Y || composer.Y+composer.H+12 > panel.Y {
		s.t.Errorf("FK5: queue or composer did not lift above Outbox: queue=%+v composer=%+v outbox=%+v", queue, composer, panel)
	}
}

func (s *nativeScene) openNotesConversation() {
	s.t.Helper()
	if s.width < 1000 {
		s.tt.Key(ui.Ctrl, ui.KeyH)
	}
	// Pick the already-open #4, not an arbitrary match for its truncated title.
	for _, n := range s.tt.AccessAll() {
		if strings.HasPrefix(n.Name, "Port the config loader") && strings.HasSuffix(n.Name, " #4") && !n.Offscreen {
			if err := s.tt.Click(n.Name); err != nil {
				s.t.Fatal(err)
			}
			return
		}
	}
	s.t.Fatalf("notes-cli #4 not reachable in sidebar: %q", s.tt.Texts())
}

func (s *nativeScene) unsent() {
	// Both writes must go through production keys before the 1 s Demo cut.
	// Open the conversation first so the UI holds its running tool snapshot
	// even while the stage is on the decision when transport is lost.
	s.keys("\x1b\x1b")
	s.openNotesConversation()
	s.tt.Advance(55 * time.Millisecond)
	s.keys("i")
	s.tt.Type("Use node:test's snapshot support for the TOML fixtures.")
	s.tt.Key(ui.Alt, ui.KeyEnter)
	s.keys("\x1b\x1b n")
	s.tt.Advance(55 * time.Millisecond)
	s.keys(" ad2")
	s.texts("READBACK", "revise")
	s.tt.Advance(425 * time.Millisecond)
	s.keys("y")
	elapsed := s.now().Sub(s.epoch)
	if elapsed >= time.Second || s.tt.HasText("read it first") {
		s.t.Fatalf("lost-outcome action did not reach armed y before the Demo cut (%s): %q", elapsed, s.tt.Texts())
	}
	s.tt.Advance(4*time.Second - elapsed)
	s.keys("\x1b")
	s.openNotesConversation()
	s.tt.Advance(80 * time.Millisecond)
	s.texts("steer · queued", "follow-up · no reply", "queued inputs can't be taken back", "ℹ pass 4", "as of 16:40", "2 writes without a reply")
	s.reconnectingCopy()
	if s.tt.HasText("steer · accepted · awaiting placement") {
		s.t.Error("#95: the same steer is both queued and awaiting placement")
	}
}

func (s *nativeScene) histogram() {
	s.goHome()
	s.keys(" om")
	s.tt.Advance(160 * time.Millisecond)
	s.texts("Pinned charts", "pi.durable.phase.duration")
	s.keys("gg2j\n") // open the third saved pin on the board
	s.tt.Advance(160 * time.Millisecond)
	s.texts("pi.durable.phase.duration", "where phase is implement", "297 measurements", "09:15 to 09:30 · unknown: a measurement was not a finite number", "so far 9 measurements")
	plot, stage := s.bounds("Metric plot"), s.bounds("Stage")
	if plot.Y < stage.Y || plot.Y+plot.H > stage.Y+stage.H {
		s.t.Errorf("histogram has no fully visible plot: plot=%+v stage=%+v", plot, stage)
	}
}

func (s *nativeScene) histogramGap() {
	s.histogram()
	s.keys("29h")
	s.texts("09:15 to 09:30 · 5 measurements · mean unknown · max unknown")
	for range 96 { // one 24h window of 15-minute buckets
		s.keys("h")
		for _, line := range s.tt.Texts() {
			if strings.HasSuffix(line, " · no measurements") {
				return
			}
		}
	}
	s.t.Error("histogram never distinguished a bucket with no measurements from zero or null")
}

// Some canonical Rust scenes activate a fixture branch rather than changing
// server facts in the renderer. Reproduce those branches at the same wire seam.
func nativeSceneFixture(t *testing.T, scene string) ([]byte, client.DemoScenario) {
	t.Helper()
	switch scene {
	case "revoked":
		return design.Fixture, client.DemoRevoked
	case "offline", "change-waiting", "conversation-hostile", "decision-note-insert", "decision-light", "unknown-outcome", "unsent-stack":
	default:
		return design.Fixture, client.DemoNormal
	}
	type object = map[string]any
	var root object
	d := json.NewDecoder(strings.NewReader(string(design.Fixture)))
	d.UseNumber()
	if err := d.Decode(&root); err != nil {
		t.Fatal(err)
	}
	calls, streams := root["calls"].(object), root["streams"].(object)
	local := root["local"].(object)
	switch scene {
	case "change-waiting":
		// The sole running member of Export the event log has become idle.
		// Its design decision stays open and the owner links don't change.
		pages := calls["conversations render-core (two pages)"].(object)["pages"].([]any)
		rows := pages[1].(object)["result"].(object)["items"].([]any)
		for _, row := range rows {
			if r := row.(object); r["conversation"] == json.Number("7") {
				r["state"] = "idle"
			}
		}
		// The paired Peek also opens #7. Its stream must agree with the poll.
		s := streams["open render-core #7"].(object)
		s["first"].(object)["ops"].([]any)[0].([]any)[1].(object)["docs"].(object)["pi.live"] = object{}
		delete(s, "later")
	case "conversation-hostile":
		// Same merge of the shared hostile block as the Rust named scene.
		h := root["hostile"].(object)
		projects := calls["projects"].(object)["result"].(object)
		projects["items"] = append(projects["items"].([]any), h["project"])
		calls["conversations hostile"] = h["conversations"]
		calls["decision"].(object)["hostile/w1:4:design#1"] = h["decision hostile/w1:4:design#1"]
		for _, name := range []string{"options hostile", "faults hostile"} {
			calls[name] = object{"result": object{"items": []any{}}}
		}
		streams["open hostile #2"] = h["open hostile #2"]
		streams["timeline hostile"] = object{"first": object{"ops": []any{[]any{"r", object{"entries": []any{}}}}}}
		streams["inbox"].(object)["first"].(object)["ops"].([]any)[0].([]any)[1].(object)["hostile"] = h["inbox"].(object)["hostile"]
		local["firstInput"].(object)["hostile"] = h["firstInput"]
		workspace := local["openItems"].(object)
		workspace["groups"] = append(workspace["groups"].([]any), object{
			"project": "hostile", "items": []any{
				object{"kind": "conversation", "id": 2},
				object{"kind": "decision", "id": "w1:4:design#1"},
				object{"kind": "conversation", "id": 3},
			},
		})
	case "decision-note-insert", "decision-light":
		// Like Rust note_insert, remove the unrelated second saved draft. The
		// new draft is entered into the real editor, not seeded here.
		notes := local["noteDrafts"].(object)
		prior := notes["render-core/w1:3:design#2"].([]any)
		notes["render-core/w1:3:design#2"] = []any{prior[0], prior[2]}
	case "unknown-outcome", "unsent-stack":
		// Rust's unknown-outcome answer has no annotations. The key path
		// enters the pick and sends it; the Demo transport loses both replies.
		delete(local["noteDrafts"].(object), "render-core/w1:3:design#2")
	case "offline":
		// Activate the shared fixture's pre-existing, unknown follow-up for
		// Offline Home only. Before the cut, a replay still gets no reply.
		row := local["outbox"].([]any)[1].(object)
		delete(row, "only in")
		calls["input capture lost reply"] = object{
			"request": row["body"],
			"unknown": object{"code": "timeout", "message": "No reply from the server."},
		}
	}
	b, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	switch scene {
	case "offline":
		return b, client.DemoOffline
	case "unknown-outcome", "unsent-stack":
		return b, client.DemoUnknownOutcome
	default:
		return b, client.DemoNormal
	}
}
