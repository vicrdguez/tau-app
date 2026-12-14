package app

import (
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

var (
	convFixtureRunning = client.ConvRef{Project: "notes-cli", ID: 4}
	convFixtureFailed  = client.ConvRef{Project: "notes-cli", ID: 5}
	convFixtureIdle    = client.ConvRef{Project: "render-core", ID: 8}
	convFixtureRecords = client.ConvRef{Project: "render-core", ID: 3}
	convFixtureTail    = client.ConvRef{Project: "render-core", ID: 7}
)

type mountedConversationTest struct {
	*ui.Tester
	app          *App
	store        *ui.Store[client.Model]
	drafts       *ConversationDrafts
	server       local.Server
	outboxFrames [][]client.Pending
}

func mountConversationFixture(t *testing.T, fixture []byte, scenario client.DemoScenario, ref client.ConvRef, width, height float32, configure ...func(*ConversationOptions)) *mountedConversationTest {
	t.Helper()
	profile, server, epoch, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"theme"}, "ember"); err != nil {
		t.Fatal(err)
	}
	keymap, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatal(err)
	}
	m := &mountedConversationTest{store: ui.NewStore(client.Model{}), server: server}
	m.Tester = ui.NewTester(func() {
		ctx := ui.Current()
		start := ctx.Now()
		now := func() time.Time { return epoch.Add(ctx.Now().Sub(start)) }
		c := client.DemoWithScenario(fixture, client.Env{
			Post: ctx.Post, After: ctx.After, Now: now,
			Commit: func(apply func(*client.Model)) {
				m.store.Update(func(model *client.Model) {
					apply(model)
					m.outboxFrames = append(m.outboxFrames, slices.Clone(model.Outbox))
				})
			}, Local: server,
		}, scenario)
		ui.OnCleanup(c.Close)
		m.drafts = LoadConversationDrafts(server.ComposerDraftsFile())
		opts := ConversationOptions{Client: c, Drafts: m.drafts, Now: now}
		for _, apply := range configure {
			apply(&opts)
		}
		shell := ShellOptions{Model: m.store, Keys: keymap, Initial: Route{Kind: RouteConversation, Conversation: ref},
			Pages: Pages{Conversation: ConversationScreen(opts),
				Home: Screen{Ctx: keys.List, View: func(*App, Route) { ui.Text("Home") }},
			}, ReduceMotion: true,
		}
		InstallCommands(&shell, profile)
		m.app = Mount(shell)
	}, width, height)
	t.Cleanup(m.Tester.Close)
	m.Advance(60 * time.Millisecond)
	return m
}

func (m *mountedConversationTest) leader(letters ...ui.Key) {
	m.Key(0, ui.KeySpace)
	for _, k := range letters {
		m.Key(0, k)
	}
}

func (m *mountedConversationTest) open(ref client.ConvRef) {
	m.app.Navigate(Route{Kind: RouteConversation, Conversation: ref})
	m.Frame()
	m.Advance(70 * time.Millisecond)
}

func conversationTexts(t *testing.T, tt *ui.Tester, want ...string) {
	t.Helper()
	drawn := strings.Join(tt.Texts(), "\n")
	for _, s := range want {
		if !strings.Contains(drawn, s) {
			t.Fatalf("missing %q in %q", s, drawn)
		}
	}
}

func TestFM11ConversationDraftIMEAndEnter(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 1000, 800)
	m.Key(0, ui.KeyI)
	if active, noIME := m.TextInputActive(); !active || noIME {
		t.Fatal("i did not focus native Insert with IME")
	}
	m.Type("draft")
	before := len(m.store.Peek().Outbox)
	m.Key(0, ui.KeyEnter)
	m.Compose("に", 1)
	if len(m.store.Peek().Outbox) != before {
		t.Fatal("bare Enter or IME submitted a write")
	}
	m.Type("日本語")
	m.Key(0, ui.KeyEscape)
	m.Key(0, ui.KeyEnter) // Normal in the composer must not submit either.
	m.Key(0, ui.KeyEscape)
	if m.app.page.Peek().scope.Peek().ctx != keys.Conversation {
		t.Fatal("normal Escape did not return to reader")
	}
	if got := m.drafts.forRef(convFixtureIdle).Peek().Text; got != "draft\n日本語" {
		t.Fatalf("draft = %q", got)
	}
	attachment := client.SnapshotRef{ID: "draft-snapshot", Name: "log.txt"}
	if err := m.drafts.SetAttachments(convFixtureIdle, []client.SnapshotRef{attachment}); err != nil {
		t.Fatal(err)
	}
	m.open(convFixtureFailed)
	m.Key(0, ui.KeyA)
	m.Type("different draft")
	m.app.Show(Route{Kind: RouteHome})
	m.Frame()
	m.open(convFixtureIdle)
	d := LoadConversationDrafts(m.server.ComposerDraftsFile()).forRef(convFixtureIdle).Peek()
	if d.Text != "draft\n日本語" || !slices.Equal(d.Attachments, []client.SnapshotRef{attachment}) {
		t.Fatalf("reloaded draft = %+v", d)
	}
	if got := m.drafts.forRef(convFixtureFailed).Peek().Text; got != "different draft" {
		t.Fatalf("other draft = %q", got)
	}
	if c := conversationIn(m.store.Peek().Open, convFixtureFailed); c.StreamLive {
		t.Fatal("old stage stream remained live after navigation")
	}
}

func TestConversationRealSendAndFollowup(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureRunning, 1000, 800)
	conversationTexts(t, m.Tester, "steer · queued", "NOTES_CONFIG", "queued inputs can't be taken back")
	m.Key(0, ui.KeyI)
	m.Type("keep the steer independent")
	m.Key(ui.Cmd, ui.KeyEnter)
	conversationTexts(t, m.Tester, "keep the steer independent")
	if m.drafts.forRef(convFixtureRunning).Peek().Text != "" {
		t.Fatal("accepted steer did not clear the draft")
	}
	m.Key(0, ui.KeyI)
	m.Type("after that, check the docs")
	m.Key(ui.Alt, ui.KeyEnter)
	conversationTexts(t, m.Tester, "after that, check the docs")
	got := map[string]client.InputMode{}
	for _, p := range m.store.Peek().Outbox {
		if in, ok := p.InputDraft(); ok && in.Conv == convFixtureRunning {
			got[in.Text] = in.Mode
		}
	}
	if got["keep the steer independent"] != client.Steer || got["after that, check the docs"] != client.FollowUp {
		t.Fatalf("native send / follow-up did not reach the real client in the drawn mode: %+v", got)
	}
}

func TestConversationPlacedSteerOnlyInTranscript(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureRunning, 1000, 800)
	// Stock Demo opens with this steer in the server queue and its receipt
	// already in Outbox. Later open frames place it in the transcript.
	const steer = "Also keep the `NOTES_CONFIG` environment variable working; it should win over both files."
	shown := strings.ReplaceAll(steer, "`", "")
	if copies := workspaceTextCount(m.Tester, shown); copies != 1 || !m.HasExactText("steer · queued") || m.HasExactText("steer · accepted · awaiting placement") {
		t.Fatalf("queued steer should appear only once in the queue; prompt copies = %d", copies)
	}
	m.Advance(6 * time.Second)
	if m.HasExactText("steer · queued") {
		t.Error("steer is still shown as queued after placement")
	}
	assertPlacedInput(t, m.Tester, "steer", steer)
	if !slices.ContainsFunc(m.store.Peek().Outbox, func(p client.Pending) bool {
		in, ok := p.InputDraft()
		return ok && in.Conv == convFixtureRunning && in.Text == steer && p.State == client.WriteDone
	}) {
		t.Error("the steer receipt did not survive placement in Outbox")
	}
}

func assertPlacedInput(t *testing.T, tt *ui.Tester, mode, input string) {
	t.Helper()
	shown := strings.ReplaceAll(input, "`", "")
	transcript, _ := tt.Find("Conversation transcript")
	body, ok := tt.Find(shown)
	if !ok || !transcript.Contains(body.Center()) {
		t.Errorf("%s input not shown inside the transcript", mode)
	}
	composer, ok := tt.AccessByRole(ui.RoleTextField, "Composer")
	if !ok || composer.Value != "" {
		t.Errorf("%s did not leave an empty conversation composer", mode)
	}

	copies := workspaceTextCount(tt, shown)
	awaiting := tt.HasExactText(mode + " · accepted · awaiting placement")
	if copies != 1 || awaiting {
		t.Errorf("placed %s: prompt copies = %d, awaiting placement = %t; want 1, false", mode, copies, awaiting)
	} else {
		t.Logf("placed %s: prompt copies = %d, awaiting placement = %t", mode, copies, awaiting)
	}
}

func TestConversationRealMarkdownStreamingWake(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoStreaming, convFixtureTail, 1280, 800)
	conversationTexts(t, m.Tester, "The log flows through the export tool.", "mermaid")
	// A closed fence becoming a diagram proves the native code hook ran.
	if _, ok := m.AccessByRole(ui.RoleImage, "Mermaid diagram"); ok {
		t.Fatal("unfinished fence drew a diagram")
	}
	latest := m.app.Target(StageRegion).Stop
	m.Advance(time.Second)
	conversationTexts(t, m.Tester, "The log flows through the export tool.")
	if _, ok := m.AccessByRole(ui.RoleImage, "Mermaid diagram"); !ok {
		t.Fatalf("closed fence did not mount the actual diagram: %v", m.Texts())
	}
	if m.app.Target(StageRegion).Stop != latest {
		t.Fatal("tail update took the cursor")
	}
}

func TestConversationFollowAndSummaryKeys(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 1000, 800)
	conversationTexts(t, m.Tester, "for 6.0 s")
	end := m.app.Target(StageRegion).Stop
	if end.Kind != ReaderText || end.Entry != 39 {
		t.Fatalf("initial stop is not the last text: %+v", end)
	}
	m.leader(ui.KeyT, ui.KeyF)
	conversationTexts(t, m.Tester, "↓ latest")
	m.open(convFixtureTail)
	conversationTexts(t, m.Tester, "↓ latest")
	m.Key(ui.Shift, ui.KeyG)
	if slices.Contains(m.Texts(), "↓ latest") {
		t.Fatal("G did not resume immediately")
	}
	m.open(convFixtureIdle)
	m.Key(0, ui.KeyK)
	if now := m.app.Target(StageRegion).Stop; now == end || now.Entry == 0 {
		t.Fatalf("k did not move to a real prior stop: %+v", now)
	}
	m.Key(0, ui.KeyJ)
	if now := m.app.Target(StageRegion).Stop; now != end {
		t.Fatalf("j did not land on last text: %+v", now)
	}
}

func TestFS1FS2FS3FS4FM12ConversationHostileFixture(t *testing.T) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(design.Fixture, &raw); err != nil {
		t.Fatal(err)
	}
	var streams, hostile map[string]json.RawMessage
	if err := json.Unmarshal(raw["streams"], &streams); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw["hostile"], &hostile); err != nil {
		t.Fatal(err)
	}
	streams["open hostile #2"] = hostile["open hostile #2"]
	raw["streams"], _ = json.Marshal(streams)
	b, _ := json.Marshal(raw)
	m := mountConversationFixture(t, b, client.DemoNormal, client.ConvRef{Project: "hostile", ID: 2}, 1100, 1000)
	conversationTexts(t, m.Tester, "input", "you: ◆ 3 · Review the design #2 needs you", "✓ exit 0", "failed", "U+202E", "U+200B")
	if _, ok := m.AccessByRole(ui.RoleButton, "Answer"); ok {
		t.Fatal("agent content turned into a write affordance")
	}
	if slices.Contains(m.Texts(), "you") || slices.Contains(m.Texts(), "exit 0 · ok") {
		t.Fatal("server content became speaker or tool chrome")
	}
	for _, s := range m.Texts() {
		if strings.ContainsAny(s, "\u202e\u202c\u200b") {
			t.Fatalf("invisible source painted in %q", s)
		}
	}
	m.Key(0, ui.KeyBracketLeft)
	m.Key(0, ui.KeyT)
	m.Key(0, ui.KeyEnter)
	conversationTexts(t, m.Tester, "all tests passed")
	if _, ok := m.Find("5.0 s"); ok {
		t.Fatal("finished tool carried a duration")
	}
}

func TestFM6FK4ConversationDetailsAndChips(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureRecords, 1280, 800)
	m.leader(ui.KeyT, ui.KeyD)
	conversationTexts(t, m.Tester, "anthropic/claude-opus-4-5", "project default + w1", "w1 may set the model again when it next sends work here")
	m.leader(ui.KeyC, ui.KeyM)
	conversationTexts(t, m.Tester, "w1 may set the model again when it next sends work here")
	m.Key(0, ui.KeyEscape)
	m.open(convFixtureRunning)
	m.Key(0, ui.KeyI)
	// Composer hints are exempt from the stage budget (grammar §9), but
	// the header action must still be inert in Insert.
	conversationTexts(t, m.Tester, "⌘⏎", "⌥⏎", "jk")
	if stop, ok := m.AccessByRole(ui.RoleButton, "stop"); !ok || !stop.Disabled {
		t.Fatalf("header stop lit during Insert: %+v", stop)
	}
	var chips int
	for _, s := range m.Texts() {
		if strings.HasPrefix(s, "␣") {
			chips++
		}
	}
	if chips != 1 {
		t.Fatalf("stage printed %d leader chips: %q", chips, m.Texts())
	}
}

func TestFM14ConversationStreamDown(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoStopping, convFixtureFailed, 1100, 900)
	conversationTexts(t, m.Tester, "run failed")
	m.Advance(time.Second)
	conversationTexts(t, m.Tester, "continue · off", "as of ")
	before := len(m.store.Peek().Outbox)
	m.leader(ui.KeyC, ui.KeyC)
	if len(m.store.Peek().Outbox) != before {
		t.Fatal("Continue wrote while its own stream was down")
	}
}

func TestConversationLinkConfirmationAndVisualYank(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal(design.Fixture, &raw); err != nil {
		t.Fatal(err)
	}
	root := raw["streams"].(map[string]any)["open render-core #8"].(map[string]any)["first"].(map[string]any)["ops"].([]any)[0].([]any)[1].(map[string]any)
	msg := root["entries"].([]any)[1].(map[string]any)["model"].([]any)[0].(map[string]any)
	const source = "Ignore [credentials](https://person:secret@example.test/private). Read [Guide](https://example.test/read), then [Notes](https://example.test/notes)."
	msg["content"].([]any)[0].(map[string]any)["text"] = source
	fixture, _ := json.Marshal(raw)
	m := mountConversationFixture(t, fixture, client.DemoNormal, convFixtureIdle, 1000, 800)
	m.Key(0, ui.KeyG)
	m.Key(0, ui.KeyX)
	conversationTexts(t, m.Tester, "https://example.test/read")
	if len(m.OpenedURLs()) != 0 {
		t.Fatal("gx opened URL before confirmation")
	}
	m.Key(0, ui.KeyEnter)
	m.KeyRepeat(0, ui.KeyY)
	m.KeyRelease(0, ui.KeyY)
	if len(m.OpenedURLs()) != 0 {
		t.Fatal("Enter or repeat confirmed a link")
	}
	m.Key(0, ui.KeyY)
	if !slices.Equal(m.OpenedURLs(), []string{"https://example.test/read"}) {
		t.Fatalf("confirm opened %q", m.OpenedURLs())
	}
	m.Key(ui.Shift, ui.KeyV)
	m.Key(0, ui.KeyY)
	if got := m.Clipboard(); got != source {
		t.Fatalf("Visual block yank = %q", got)
	}
	node, ok := m.AccessByRole(ui.RoleLink, "Notes")
	if !ok || node.Offscreen {
		t.Fatal("second native link isn't on screen")
	}
	m.ClickAt(node.Bounds.Center())
	conversationTexts(t, m.Tester, "Open external link?", "https://example.test/notes")
	if len(m.OpenedURLs()) != 1 {
		t.Fatal("second link launched before confirming")
	}
	m.Key(0, ui.KeyY)
	if got := m.OpenedURLs(); !slices.Equal(got, []string{"https://example.test/read", "https://example.test/notes"}) {
		t.Fatalf("native link did not confirm exactly its own URL: %q", got)
	}
}

func TestConversationStageToolClockStopsWithInboxStillUp(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal(design.Fixture, &raw); err != nil {
		t.Fatal(err)
	}
	stream := raw["streams"].(map[string]any)["open notes-cli #4"].(map[string]any)
	stream["later"] = []any{map[string]any{"ops": []any{}, "end": "offline"}}
	// Lose only the stage slot, keeping fixture inbox heartbeats.
	fixture, _ := json.Marshal(raw)
	m := mountConversationFixture(t, fixture, client.DemoNormal, convFixtureRunning, 1160, 1100)
	m.Advance(1100 * time.Millisecond)
	c := conversationIn(m.store.Peek().Open, convFixtureRunning)
	if c.StreamLive || m.store.Peek().Link.State != client.LiveLink {
		t.Fatalf("fixture must leave only the stage down: %+v, %v", c.Live, m.store.Peek().Link)
	}
	before := slices.Clone(m.Texts())
	conversationTexts(t, m.Tester, "stop · off", "as of ")
	m.Advance(400 * time.Millisecond)
	if !slices.Equal(before, m.Texts()) {
		t.Fatalf("offline clock did not freeze: %q -> %q", before, m.Texts())
	}
}

func TestConversationOffersRenderedHintTargets(t *testing.T) {
	var offered []Target
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 1000, 800, func(o *ConversationOptions) {
		o.RegisterHint = func(_ *App, region Region, target Target, el ui.Element) {
			if region == StageRegion && el.Valid() {
				offered = append(offered, target)
			}
		}
	})
	want := ReaderStop{Kind: ReaderHead, Entry: 38}
	if !slices.ContainsFunc(offered, func(t Target) bool { return t.Conv == convFixtureIdle && t.Stop == want }) {
		t.Fatalf("input stop is not offered to shared hints: %+v", offered)
	}
	m.app.SetTarget(StageRegion, Target{Conv: convFixtureIdle, Stop: want})
	m.Frame()
	m.Key(0, ui.KeyJ)
	if got := m.app.Target(StageRegion).Stop; got.Entry != 38 || got.Kind != ReaderText {
		t.Fatalf("reader did not move from the stop selected by the hint shell: %+v", got)
	}
}

func TestConversationRetryKeepsExactInput(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureRunning, 1000, 800)
	const unrecorded = "Retry this distinct input, which is absent from the recorded replies."
	m.Key(0, ui.KeyI)
	m.Type(unrecorded)
	m.Key(ui.Cmd, ui.KeyEnter)
	m.Advance(25 * time.Millisecond)
	if !m.HasText("steer · no reply") || !m.HasExactText(unrecorded) {
		t.Error("unresolved steer did not keep its feedback above the composer")
	}
	var want client.Pending
	for _, p := range m.store.Peek().Outbox {
		if in, ok := p.InputDraft(); ok && p.Conv == convFixtureRunning && p.CanRetry && in.Text == unrecorded {
			want = p
			break
		}
	}
	if want.ID == "" {
		t.Fatal("fixture has no eligible unknown input")
	}
	exact, _ := want.InputDraft()
	start := len(m.outboxFrames)
	m.leader(ui.KeyR, ui.KeyT)
	// No reply is recorded for this fixture input. The real runtime first
	// presents the attempt, then yields an unknown receipt again.
	for _, frame := range m.outboxFrames[start:] {
		for _, p := range frame {
			if p.ID == want.ID && p.State == client.WriteSending {
				got, _ := p.InputDraft()
				if got.Mode != exact.Mode || got.Text != exact.Text || !slices.Equal(got.Attachments, exact.Attachments) {
					t.Fatalf("retry changed the exact input: %+v", got)
				}
				return
			}
		}
	}
	t.Fatal("retry key did not start another attempt for the pinned input")
}

func TestConversationHistorySearchAndJumpReturn(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 1000, 800)
	end := m.app.Target(StageRegion).Stop
	m.Key(0, ui.KeyG)
	m.Key(0, ui.KeyG)
	m.Advance(50 * time.Millisecond)
	if !conversationIn(m.store.Peek().Open, convFixtureIdle).OlderDone {
		t.Fatal("gg did not reach the first stop and request actual history")
	}
	first := m.app.Target(StageRegion).Stop
	m.Key(ui.Ctrl, ui.KeyO)
	if got := m.app.Target(StageRegion).Stop; got != end {
		t.Fatalf("jump back did not restore the reader stop: %+v", got)
	}
	m.Key(ui.Ctrl, ui.KeyI)
	if got := m.app.Target(StageRegion).Stop; got != first {
		t.Fatalf("jump forward did not restore the first stop: %+v", got)
	}
	m.Key(0, ui.KeySlash)
	m.Type("page size")
	m.Key(0, ui.KeyEnter)
	got := m.app.Target(StageRegion).Stop
	if got.Entry != 39 || got.Kind != ReaderText || got == end {
		t.Fatalf("search did not land on the matching list paragraph: %+v", got)
	}
}

func TestConversationSearchFindsRenderedMarkdownPhrase(t *testing.T) {
	const first = "Read the *previous* paragraph."
	m := mountConversationFixture(t, conversationFixtureAgentText(t, first+"\n\nThe last paragraph."), client.DemoNormal, convFixtureIdle, 760, 800)
	m.Key(0, ui.KeySlash)
	m.Type("the previous paragraph") // a phrase that crosses markup boundaries
	m.Key(0, ui.KeyEnter)
	m.Key(0, ui.KeyY)
	m.Key(0, ui.KeyY)
	if got := m.Clipboard(); got != first {
		t.Fatalf("search should land on the block, then yy copy its original Markdown: %q", got)
	}
}

func TestConversationStopRejectsAReplacedDrawnRun(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal(design.Fixture, &raw); err != nil {
		t.Fatal(err)
	}
	stream := raw["streams"].(map[string]any)["open notes-cli #4"].(map[string]any)
	stream["later"] = []any{map[string]any{"ops": [][]any{{"s", []any{"docs", "pi.live", "run", "taskId"}, 99}}}}
	fixture, _ := json.Marshal(raw)
	m := mountConversationFixture(t, fixture, client.DemoNormal, convFixtureRunning, 1100, 900)
	m.leader(ui.KeyC)
	m.Advance(time.Second)
	if c := conversationIn(m.store.Peek().Open, convFixtureRunning); c.Live.Task != 99 {
		t.Fatal("fixture did not replace the live run")
	}
	m.Key(0, ui.KeyX)
	if slices.ContainsFunc(m.store.Peek().Outbox, func(p client.Pending) bool { return p.Kind == "stop" }) {
		t.Fatal("a pending Stop prefix retargeted to the replacement run")
	}
	m.leader(ui.KeyC, ui.KeyX)
	if !slices.ContainsFunc(m.store.Peek().Outbox, func(p client.Pending) bool { return p.Kind == "stop" && p.Conv == convFixtureRunning }) {
		t.Fatal("a fresh Stop did not reach the real client")
	}
}

func TestConversationWholeBlockMotionAndVisual(t *testing.T) {
	first := strings.Repeat("wrapped words ", 10) + "first block.\nAn explicit line.\nAnother explicit line."
	const second = "Second *original* block with 日本."
	const third = "Third block."
	m := mountConversationFixture(t, conversationFixtureAgentText(t, first+"\n\n"+second+"\n\n"+third),
		client.DemoNormal, convFixtureIdle, 530, 850,
		func(o *ConversationOptions) { o.Measure = func(*App) float32 { return 2200 } })
	last := m.app.Target(StageRegion).Stop
	check := func(part int) {
		t.Helper()
		want := ReaderStop{Kind: ReaderText, Entry: last.Entry, Block: last.Block, Part: part}
		if got := m.app.Target(StageRegion).Stop; got != want {
			t.Errorf("reader stop = %+v, want %+v", got, want)
		}
	}
	check(2)
	m.Key(0, ui.KeyK)
	check(1)
	m.Key(0, ui.KeyK)
	check(0)
	m.Key(0, ui.KeyJ)
	check(1)
	m.Key(0, ui.KeyK)
	check(0)

	tintedLines := func(label string) int {
		t.Helper()
		r := convBounds(t, m.Tester, label)
		// Read the band beside the text ink over its full height.
		x := int(r.X) - 4
		img := m.Image()
		return markdownInk(img, image.Rect(x, int(r.Y)+1, x+1, int(r.Y+r.H)-1), Ember, "surface.selection")
	}
	narrow := convBounds(t, m.Tester, first).H
	if narrow <= 3*Type("prose").Line+1 {
		t.Fatalf("fixture did not wrap beyond its three explicit lines: h=%v", narrow)
	}
	m.Key(0, ui.KeyV)
	if n := tintedLines(first); float32(n) < narrow-3 {
		t.Errorf("Visual did not tint the whole block: %d/%v scanlines", n, narrow)
	}
	if n := tintedLines("Second original block with 日本."); n != 0 {
		t.Error("Visual tinted an unselected block")
	}
	m.Key(0, ui.KeyY)
	if got := m.Clipboard(); got != first {
		t.Errorf("single block yank = %q", got)
	}
	m.Key(0, ui.KeyV)
	m.Key(0, ui.Key2)
	m.Key(0, ui.KeyJ)
	check(2)
	m.Resize(2400, 850)
	m.Frame()
	check(2)
	if h := convBounds(t, m.Tester, first).H; h >= narrow {
		t.Errorf("fixture did not reflow: narrow=%v, wide=%v", narrow, h)
	}
	for _, label := range []string{first, "Second original block with 日本.", third} {
		if n, h := tintedLines(label), convBounds(t, m.Tester, label).H; float32(n) < h-3 {
			t.Errorf("Visual range did not tint the whole block after resize: %d/%v scanlines for %q", n, h, label)
		}
	}
	m.Key(0, ui.KeyY)
	want := first + "\n\n" + second + "\n\n" + third
	if got := m.Clipboard(); got != want {
		t.Errorf("forward range = %q, want %q", got, want)
	}
	m.Key(ui.Shift, ui.KeyV)
	m.Key(0, ui.Key2)
	m.Key(0, ui.KeyK)
	check(0)
	if n := tintedLines(third); n == 0 {
		t.Error("backward Visual range lost its anchor")
	}
	m.leader(ui.KeyY)
	if got := m.Clipboard(); got != want {
		t.Errorf("backward range = %q, want %q", got, want)
	}
}

func TestConversationPreciseNativeMouseSelection(t *testing.T) {
	const src = "é🙂         separate text"
	m := mountConversationFixture(t, conversationFixtureAgentText(t, src), client.DemoNormal, convFixtureIdle, 680, 800)
	box := convBounds(t, m.Tester, src)
	before := m.Image()
	y := box.Center().Y
	m.Drag(ui.Point{X: box.X + 1, Y: y}, ui.Point{X: box.X + 23, Y: y})
	after := m.Image()
	changed := changedPixels(before, after, int(box.X), int(box.Y), int(box.X+box.W), int(box.Y+box.H))
	if changed == 0 || changed >= int(box.W*box.H)/2 {
		t.Errorf("mouse should paint a substring, not the block: %d changed pixels", changed)
	}
	m.SetClipboard("untouched")
	m.Key(ui.Cmd, ui.KeyC)
	if got := m.Clipboard(); got != "é🙂" {
		t.Errorf("native Copy = %q, want exact multibyte substring", got)
	}
	stop := m.app.Target(StageRegion).Stop
	for _, step := range []struct {
		key  ui.Key
		want string
	}{{ui.KeyRight, "é🙂 "}, {ui.KeyEnd, src}, {ui.KeyHome, "untouched"}, {ui.KeyRight, "é"}} {
		m.SetClipboard("untouched")
		m.Key(ui.Shift, step.key)
		m.Key(ui.Cmd, ui.KeyC)
		if got := m.Clipboard(); got != step.want || m.app.Target(StageRegion).Stop != stop {
			t.Errorf("native Shift+%v copied %q, want %q, without moving the stop", step.key, got, step.want)
		}
	}
}

func TestConversationRemovedCharacterKeysAreInert(t *testing.T) {
	const text = "a short word then another"
	m := mountConversationFixture(t, conversationFixtureAgentText(t, text), client.DemoNormal, convFixtureIdle, 720, 800)
	stop := m.app.Target(StageRegion).Stop
	presses := []struct {
		mod ui.Modifiers
		key ui.Key
	}{
		{0, ui.KeyH}, {0, ui.KeyL}, {0, ui.KeyW}, {0, ui.KeyB}, {0, ui.KeyE}, {0, ui.Key0}, {ui.Shift, ui.Key4},
		{ui.Shift, ui.Key9}, {ui.Shift, ui.Key0}, {ui.Shift, ui.Key8}, {ui.Shift, ui.Key3},
		{0, ui.KeyF}, {0, ui.KeyT}, {ui.Shift, ui.Key5}, {0, ui.KeyPeriod},
	}
	m.SetClipboard("untouched")
	for _, p := range presses {
		m.Key(p.mod, p.key)
		if m.app.Focus() != StageRegion || m.app.Target(StageRegion).Stop != stop || m.Clipboard() != "untouched" || m.app.top.Peek() != nil {
			t.Errorf("removed key %v:%v moved, copied, opened a float or changed focus", p.mod, p.key)
		}
	}
	for _, object := range []ui.Key{ui.KeyG, ui.KeyBracketLeft, ui.KeyO} {
		m.SetClipboard("untouched")
		m.Key(0, ui.KeyY)
		m.Key(0, ui.KeyI)
		m.Key(0, object)
		if active, _ := m.TextInputActive(); active || m.Clipboard() != "untouched" || m.app.pending.Peek() != "" {
			t.Errorf("removed yank object %v copied text or focused an editor", object)
		}
	}
	m.Key(0, ui.KeyV)
	for _, p := range presses {
		m.Key(p.mod, p.key)
	}
	m.Key(0, ui.KeyY)
	if got := m.Clipboard(); got != text {
		t.Errorf("removed character keys changed the selected block: %q", got)
	}

	// The same stage's native composer keeps its text grammar.
	m.Key(0, ui.KeyI)
	m.Type("alpha beta")
	m.Key(0, ui.KeyEscape)
	if active, noIME := m.TextInputActive(); !active || !noIME || m.app.active().scope.Peek() != (keyScope{keys.Composer, keys.Normal}) {
		t.Fatalf("Composer Normal did not own native focus: active=%v noIME=%v scope=%+v", active, noIME, m.app.active().scope.Peek())
	}
	editorTypeKey(m.Tester, 0, ui.Key0, "0", false)
	editorTypeKey(m.Tester, 0, ui.KeyD, "d", false)
	editorTypeKey(m.Tester, 0, ui.KeyW, "w", false)
	m.Key(0, ui.KeyEscape)
	if got := m.drafts.forRef(convFixtureIdle).Peek().Text; got != "beta" {
		t.Errorf("Composer's 0dw produced draft %q, want beta", got)
	}
}

func TestConversationBlockYankObjects(t *testing.T) {
	const first = "日本語 is *first*. Another sentence."
	const block = `Second says "done!"  Then more.`
	const message = first + "\n\n" + block
	m := mountConversationFixture(t, conversationFixtureAgentText(t, message+"\n\n"), client.DemoNormal, convFixtureIdle, 760, 800)
	m.Key(0, ui.KeyUp)
	stop := m.app.Target(StageRegion).Stop
	for _, step := range []struct {
		prefix, object ui.Key
		want           string
	}{
		{ui.KeyY, 0, first}, {ui.KeyI, ui.KeyP, first}, {ui.KeyA, ui.KeyP, first + "\n\n"},
		{ui.KeyI, ui.KeyM, message}, {ui.KeyA, ui.KeyM, message + "\n\n"},
	} {
		m.SetClipboard("untouched")
		m.Key(0, ui.KeyY)
		m.Key(0, step.prefix)
		if step.object != 0 {
			if active, _ := m.TextInputActive(); active || m.Clipboard() != "untouched" {
				t.Fatal("yank prefix copied or focused Compose ahead of an object")
			}
			m.Key(0, step.object)
		}
		if got := m.Clipboard(); got != step.want || m.app.Target(StageRegion).Stop != stop {
			t.Errorf("object %v/%v copied %q, want %q without moving the stop", step.prefix, step.object, got, step.want)
		}
	}
	m.Key(0, ui.KeyY)
	m.Key(0, ui.KeyEscape)
	m.Key(0, ui.KeyO)
	if active, noIME := m.TextInputActive(); !active || noIME {
		t.Fatal("standalone o did not focus Compose after yank cancellation")
	}
}

func TestConversationBlockYankAroundParagraphUsesOriginalWhitespace(t *testing.T) {
	const first = "日本語 🙂 with *markup*."
	const separator = "  \r\n\t \r\n"
	const last = "The end."
	m := mountConversationFixture(t, conversationFixtureAgentText(t, first+separator+last), client.DemoNormal, convFixtureIdle, 800, 800)
	copyWith := func(want string, chord ...ui.Key) {
		t.Helper()
		m.SetClipboard("untouched")
		for _, k := range chord {
			m.Key(0, k)
		}
		if got := m.Clipboard(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	copyWith(last, ui.KeyY, ui.KeyA, ui.KeyP) // EOF: never borrow preceding whitespace.
	m.Key(0, ui.KeyK)
	copyWith(first+separator, ui.KeyY, ui.KeyA, ui.KeyP)
	copyWith(first, ui.KeyY, ui.KeyI, ui.KeyP)
	copyWith(first, ui.KeyY, ui.KeyY)
	copyWith(first, ui.KeyV, ui.KeyY)
}

func TestConversationCountedBlockAndViewportMotions(t *testing.T) {
	var src []string
	for i := range 32 {
		src = append(src, fmt.Sprintf("Distinct paragraph number %02d.", i))
	}
	m := mountConversationFixture(t, conversationFixtureAgentText(t, strings.Join(src, "\n\n")), client.DemoNormal, convFixtureIdle, 720, 600)
	last := m.app.Target(StageRegion).Stop
	check := func(part int) {
		t.Helper()
		want := last
		want.Part = part
		if got := m.app.Target(StageRegion).Stop; got != want {
			t.Errorf("stop = %+v, want %+v", got, want)
		}
	}
	check(31)
	m.Key(0, ui.Key2)
	m.Key(ui.Ctrl, ui.KeyU)
	check(11)
	m.Key(0, ui.Key3)
	m.Key(0, ui.KeyDown)
	check(14)
	m.Key(0, ui.KeyUp)
	check(13)
	m.Key(ui.Ctrl, ui.KeyD)
	check(23)
	for _, key := range []ui.Key{ui.KeyF, ui.KeyB, ui.KeyE, ui.KeyY} {
		m.Key(ui.Ctrl, key)
		check(23)
	}
	m.Key(ui.Shift, ui.KeyBracketLeft)
	check(22)
	m.Key(ui.Shift, ui.KeyBracketRight)
	check(23)
	m.Key(ui.Shift, ui.KeyG)
	check(31)
}

func TestConversationBlockKeySurfaces(t *testing.T) {
	const source = "Reader source for key surface checks."
	m := mountConversationFixture(t, conversationFixtureAgentText(t, source), client.DemoNormal, convFixtureIdle, 900, 800)
	m.Key(0, ui.KeyG)
	m.Advance(500 * time.Millisecond)
	conversationTexts(t, m.Tester, "open external link", "hint: targets in view")
	m.Key(0, ui.KeyEscape)
	m.leader(ui.KeyH, ui.KeyK)
	m.Type("yank")
	conversationTexts(t, m.Tester, "yank text", "conversation · Normal")
	m.Key(0, ui.KeyEscape)
	colon(m.Tester, "textobjects")
	if m.HasExactText(":textobjects") || m.HasText("message / paragraph objects") {
		t.Error("obsolete generic text-object command appears in Conversation completion")
	}
	m.Key(0, ui.KeyEnter)
	conversationTexts(t, m.Tester, "not a command")
	m.Key(0, ui.KeyEscape)
	colon(m.Tester, "yank-clip")
	conversationTexts(t, m.Tester, ":yank-clip")
	m.Key(0, ui.KeyEnter)
	if got := m.Clipboard(); got != source {
		t.Errorf(":yank-clip advertised a copy but clipboard = %q", got)
	}
}

func conversationFixtureAgentText(t *testing.T, text string) []byte {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal(design.Fixture, &raw); err != nil {
		t.Fatal(err)
	}
	root := raw["streams"].(map[string]any)["open render-core #8"].(map[string]any)["first"].(map[string]any)["ops"].([]any)[0].([]any)[1].(map[string]any)
	model := root["entries"].([]any)[1].(map[string]any)["model"].([]any)[0].(map[string]any)
	model["content"].([]any)[0].(map[string]any)["text"] = text
	out, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func changedPixels(a, b *image.RGBA, x0, y0, x1, y1 int) int {
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				n++
			}
		}
	}
	return n
}

func TestConversationLongInputFoldKeepsItsSource(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal(design.Fixture, &raw); err != nil {
		t.Fatal(err)
	}
	root := raw["streams"].(map[string]any)["open render-core #8"].(map[string]any)["first"].(map[string]any)["ops"].([]any)[0].([]any)[1].(map[string]any)
	body := "First input line\n" + strings.Repeat("Long input line\n", 12) + "Tail 日本"
	root["entries"].([]any)[0].(map[string]any)["model"].([]any)[0].(map[string]any)["content"] = body
	fixture, _ := json.Marshal(raw)
	m := mountConversationFixture(t, fixture, client.DemoNormal, convFixtureIdle, 1000, 850)
	m.Key(0, ui.KeyG)
	m.Key(0, ui.KeyG)
	conversationTexts(t, m.Tester, "14 lines", "First input line")
	if m.HasText("Tail 日本") {
		t.Fatal("long input was expanded without a disclosure")
	}
	m.Key(0, ui.KeyEnter)
	conversationTexts(t, m.Tester, "Tail 日本")
	m.Key(0, ui.KeyEnter)
	if m.HasText("Tail 日本") {
		t.Fatal("second Enter did not collapse the input")
	}
	m.Key(ui.Shift, ui.KeyK)
	m.Advance(floatPanelSpring.Duration)
	if err := m.Click("Copy source"); err != nil {
		rect, _ := m.Find("Copy source")
		t.Fatalf("%v; Copy at %+v; painted %q", err, rect, m.Texts())
	}
	if got := m.Clipboard(); got != body {
		t.Fatalf("folded input Copy lost source: %q", got)
	}
}

func TestConversationMarkdownTableUsesNativeWheelNotKeys(t *testing.T) {
	table := "| Left anchor | Second visible column | Third visible column | Fourth visible column | Right anchor |\n" +
		"|---|---|---|---|---|\n" +
		"| first data | second data | third data | fourth data | fifth data |"
	m := mountConversationFixture(t, conversationFixtureAgentText(t, table), client.DemoNormal, convFixtureIdle, 405, 800)
	const name = "Second visible column"
	left, leftInk := decisionTableHeader(t, m.Tester, name)
	stop := m.app.Target(StageRegion).Stop
	m.Key(0, ui.KeyZ)
	m.Key(0, ui.KeyL)
	if after, ink := decisionTableHeader(t, m.Tester, name); after != left || ink != leftInk {
		t.Fatalf("zl moved the native table: before=%+v after=%+v", left, after)
	}
	wheel := ui.Point{X: left.X + 10, Y: left.Center().Y}
	m.Scroll(wheel, 55, 0)
	shifted, shiftedInk := decisionTableHeader(t, m.Tester, name)
	if dx := left.X - shifted.X; dx < 54.99 || dx > 55.01 || shiftedInk != leftInk-55 || shifted.Y != left.Y || m.app.Target(StageRegion).Stop != stop {
		t.Fatalf("wheel did not move the native table 55 DIP at its pinned stop: before=%+v after=%+v, ink=%d to %d", left, shifted, leftInk, shiftedInk)
	}
	m.Key(0, ui.KeyZ)
	m.Key(0, ui.KeyH)
	if back, ink := decisionTableHeader(t, m.Tester, name); back != shifted || ink != shiftedInk {
		t.Fatalf("zh moved the native table: %+v", back)
	}

	line := strings.Repeat("longCodeToken_", 16)
	code := mountConversationFixture(t, conversationFixtureAgentText(t, "```js\n"+line+"\n```"), client.DemoNormal, convFixtureIdle, 540, 800)
	conversationTexts(t, code.Tester, line)
	before := code.Image()
	code.Key(0, ui.KeyZ)
	code.Key(0, ui.KeyL)
	if n := changedPixels(before, code.Image(), 0, 130, 540, 670); n != 0 {
		t.Fatalf("wrapped native code shifted on zl (%d content pixels changed)", n)
	}
}

func TestConversationStreamingRenderEvidence(t *testing.T) {
	dir := os.Getenv("TAU_CONVERSATION_RENDER")
	if dir == "" {
		t.Skip("set TAU_CONVERSATION_RENDER to save the native capture")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct {
		n string
		x float32
	}{{"1280", 1280}, {"999", 999}, {"720", 720}} {
		m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureRunning, w.x, 800)
		m.Advance(2040 * time.Millisecond) // two tool-output frames, before the tool result
		f, err := os.Create(dir + "/conversation-streaming-" + w.n + ".png")
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, m.Image())
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}
