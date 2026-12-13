package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

// A scene must reach its distinctive user-visible state before it can become a
// golden. The ordinary test run checks behavior and geometry without rastering.
// Neither -visual nor -update bypasses the scene assertions.
func TestNativeScenes(t *testing.T) {
	if os.Getenv("TAU_ASSETS") == "" && !*nativeVisual && !*nativeUpdate && *nativeEvidence == "" {
		t.Skip("native scenes require the packaged TAU_ASSETS (provided by .#go-test)")
	}
	if err := validateNativeOutput(); err != nil {
		t.Fatal(err)
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	for _, entry := range nativeScenes {
		t.Run(entry.name, func(t *testing.T) {
			for _, width := range []int{1280, 999, 720} {
				t.Run(fmt.Sprintf("%dx800", width), func(t *testing.T) {
					s := newNativeScene(t, width, entry)
					s.frameGeometry()
					entry.play(s)
					if entry.name != "attach-review" { // native dialog takes accessibility focus from the window
						s.frameGeometry()
					}
					s.golden(entry.name)
				})
			}
		})
	}
}

type nativeSceneSpec struct {
	name    string
	variant Variant
	play    func(*nativeScene)
}

var nativeScenes = []nativeSceneSpec{
	{"home", Ember, (*nativeScene).home},
	{"home-light", EmberLight, (*nativeScene).home},
	{"home-soft", EmberSoft, (*nativeScene).home},
	{"start", Ember, (*nativeScene).start},
	{"which-key-root", Ember, (*nativeScene).which},
	{"palette", Ember, (*nativeScene).palette},
	{"conversations", Ember, (*nativeScene).conversations},
	{"project", Ember, (*nativeScene).project},
	{"settings", Ember, (*nativeScene).settings},
	{"peek", Ember, (*nativeScene).peek},
	{"sidebar-focus", Ember, (*nativeScene).sidebarFocus},
	{"change-waiting", Ember, (*nativeScene).waitingChange},
	{"conversation-streaming", Ember, (*nativeScene).streaming},
	{"conversation-owned", Ember, (*nativeScene).owned},
	{"conversation-records", Ember, (*nativeScene).records},
	{"conversation-hostile", Ember, (*nativeScene).hostile},
	{"finished-turn", EmberSoft, (*nativeScene).finishedTurn},
	{"decision-long", Ember, (*nativeScene).longDecision},
	{"decision-note-insert", Ember, (*nativeScene).noteInsert},
	{"decision-light", EmberLight, (*nativeScene).noteInsert},
	{"decision-diagrams", Ember, (*nativeScene).diagrams},
	{"readback-answer", Ember, (*nativeScene).readback},
	{"offline", Ember, (*nativeScene).offline},
	{"revoked", Ember, (*nativeScene).revoked},
	{"unknown-outcome", Ember, (*nativeScene).outbox},
	{"unsent-stack", EmberSoft, (*nativeScene).unsent},
	{"metrics-chart-histogram", Ember, (*nativeScene).histogram},
	{"metrics-gap", EmberSoft, (*nativeScene).histogramGap},
	{"attach-review", Ember, (*nativeScene).attachmentReview},
}

type nativeScene struct {
	t                    *testing.T
	tt                   *ui.Tester
	width                int
	variant              Variant
	now                  func() time.Time
	epoch                time.Time
	openAttachmentReview func()
	sidebarFocused       bool
}

func newNativeScene(t *testing.T, width int, spec nativeSceneSpec) *nativeScene {
	t.Helper()
	fixture, scenario := nativeSceneFixture(t, spec.name)
	profile, _, epoch, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	// Change the real settings as well as the startup appearance; the paired
	// command installer reads the profile again on mount.
	if err := profile.EditSetting([]string{"theme"}, string(spec.variant)); err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"motion"}, false); err != nil {
		t.Fatal(err)
	}
	// The Rust headless reference uses UTC. Some copy uses time.Local even
	// when the context clock is pinned. Do not inherit the machine zone.
	previous := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = previous })
	// Launch anchors only the Demo session to its recording. Keep the native
	// wall clock distinct so code that uses it for fixture facts fails (#122).
	wall := time.Date(2026, time.December, 12, 12, 0, 0, 0, time.UTC)
	s := &nativeScene{t: t, width: width, variant: spec.variant}
	var attachmentPath string
	if spec.name == "attach-review" {
		attachmentPath = nativeAttachmentFolder(t)
	}
	s.tt = ui.NewTesterWith(func() {
		s.now = ui.Current().Now
		MountRoot(RootOptions{
			Profile: profile, Paired: workspaceMount, Variant: spec.variant, ReduceMotion: true, demoEpoch: epoch.UTC(),
			Dial: func(env client.Env) *client.Client {
				s.epoch = s.now()
				if scenario != client.DemoNormal {
					return client.DemoWithScenario(fixture, env, scenario)
				}
				return client.Demo(fixture, env)
			},
		})
		if attachmentPath != "" {
			s.mountAttachmentCapture(attachmentPath)
		}
	}, float32(width), 800, ui.TesterOptions{Now: wall, Dark: spec.variant != EmberLight, ReduceMotion: true})
	t.Cleanup(s.tt.Close)
	if scenario == client.DemoUnknownOutcome {
		s.tt.Advance(55 * time.Millisecond) // read first frames before the 1 s cut
	} else {
		s.tt.Advance(140 * time.Millisecond) // handshake, first frames, full first poll
	}
	return s
}

func (s *nativeScene) keys(seq string) {
	s.t.Helper()
	for _, ch := range seq {
		switch {
		case ch == ' ':
			s.tt.Key(0, ui.KeySpace)
		case ch == '\n':
			s.tt.Key(0, ui.KeyEnter)
		case ch == '\x1b':
			s.tt.Key(0, ui.KeyEscape)
		case ch == ';':
			s.tt.Key(0, ui.KeySemicolon)
		case ch == '.':
			s.tt.Key(0, ui.KeyPeriod)
		case ch == '[':
			s.tt.Key(0, ui.KeyBracketLeft)
		case ch == ']':
			s.tt.Key(0, ui.KeyBracketRight)
		case ch == '/':
			s.tt.Key(0, ui.KeySlash)
		case ch >= 'a' && ch <= 'z':
			s.tt.Key(0, ui.KeyA+ui.Key(ch-'a'))
		case ch >= 'A' && ch <= 'Z':
			s.tt.Key(ui.Shift, ui.KeyA+ui.Key(ch-'A'))
		case ch >= '0' && ch <= '9':
			s.tt.Key(0, ui.Key0+ui.Key(ch-'0'))
		default:
			s.t.Fatalf("unsupported scene key %q", ch)
		}
	}
}

func (s *nativeScene) texts(want ...string) {
	s.t.Helper()
	var missing []string
	for _, text := range want {
		if !s.tt.HasText(text) {
			missing = append(missing, text)
		}
	}
	if len(missing) != 0 {
		s.t.Errorf("scene missing %q; drawn: %q", missing, s.tt.Texts())
	}
}

func (s *nativeScene) bounds(label string) ui.Rect {
	s.t.Helper()
	r, ok := s.tt.Find(label)
	if !ok || r.W <= 0 || r.H <= 0 {
		s.t.Fatalf("no mounted bounds for %q; drawn: %q", label, s.tt.Texts())
	}
	return r
}

func (s *nativeScene) frameGeometry() {
	s.t.Helper()
	stage, bottom := s.bounds("Stage"), s.bounds("Bottom bar")
	var inset float32
	if s.width >= 1000 {
		inset = 248
	}
	side, shown := s.tt.AccessByRole(ui.RoleGroup, "Sidebar")
	wantSide := inset > 0 || s.sidebarFocused
	if shown != wantSide {
		s.t.Errorf("sidebar present=%v, want %v (node: %+v)", shown, wantSide, side)
	}
	if shown {
		r := s.bounds("Sidebar")
		if r.X != 0 || r.Y != 0 || r.W != 248 || r.H != bottom.Y {
			s.t.Errorf("sidebar does not fill the left column: %+v", r)
		}
	}
	if stage.X != inset || stage.W != float32(s.width)-inset || stage.Y < 44 || stage.Y+stage.H != bottom.Y || bottom.Y+bottom.H != 800 {
		s.t.Errorf("window/stage/footer do not fit %dx800: stage=%+v bottom=%+v", s.width, stage, bottom)
	}
}

func (s *nativeScene) float(label string) ui.Rect {
	s.t.Helper()
	stage, r := s.bounds("Stage"), s.bounds(label)
	bottom := stage.Y + stage.H
	// The float's title/body starts within the capped 320 DIP panel above
	// the footer. Check its Y against the footer, not just its own height.
	if r.X <= stage.X || r.X+r.W >= stage.X+stage.W || r.Y <= stage.Y || r.Y+r.H > bottom || bottom-r.Y > 332 {
		s.t.Errorf("%s is not a stage-local float below the page: float=%+v stage=%+v", label, r, stage)
	}
	return r
}

func (s *nativeScene) start() {
	s.t.Helper()
	s.texts("render-core", "w1", "What do you want to work on?", "Attach file", "Attach folder")
	if !s.tt.Focused("What do you want to work on?") || !s.tt.HasExactText("INSERT") {
		s.t.Errorf("Start did not put the native input in Insert: %q", s.tt.Texts())
	}
}

func (s *nativeScene) goHome() {
	s.keys("\x1b\x1b")
	s.tt.Key(ui.Ctrl, ui.KeyH)
	s.keys("gg2j\n") // sidebar: New, Find, then Home
	s.tt.Advance(80 * time.Millisecond)
}

func (s *nativeScene) home() {
	s.goHome()
	s.texts("Needs you", "Failed 4", "Running 2 · in 2 changes", "Review the design")
	if s.width < 1000 {
		var badges int
		for _, text := range s.tt.Texts() {
			if text == "◆ 3" {
				badges++
			}
		}
		if badges != 1 {
			s.t.Errorf("FM9: hidden sidebar yielded %d filled decision count tags; want exactly 1", badges)
		}
	}
	if s.width >= 1280 {
		s.tt.Advance(340 * time.Millisecond)      // 300 ms cursor settle, then the recorded decision read
		s.texts("NDJSON export of the event log") // wide Home must not leave a blank Peek panel
	}
}

// TestNativeHomeCache produces a matched cache control, not a 30th golden.
// No model or route is injected: the same six normal Peek visits drive the
// difference, and the Go cold and warm frames both end on Home with stage focus.
func TestNativeHomeCache(t *testing.T) {
	if *nativeEvidence == "" {
		t.Skip("Home cache controls require -visual-out")
	}
	if err := validateNativeOutput(); err != nil {
		t.Fatal(err)
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{1280, 999, 720} {
		size := fmt.Sprintf("%dx800", width)
		t.Run(size, func(t *testing.T) {
			s := newNativeScene(t, width, nativeSceneSpec{name: "home", variant: Ember})
			capture := func(name string) {
				s.frameGeometry()
				// Keep all painted strings, not just the expected subset: a
				// comparison of the grids must also account for elisions.
				t.Logf("%s painted: %q", name, s.tt.Texts())
				out := *nativeEvidence
				if t.Failed() {
					out = filepath.Join(out, "rejected")
				}
				if err := writeNativePNG(filepath.Join(out, "controls", size, name+".png"), s.tt.Image()); err != nil {
					t.Fatal(err)
				}
			}
			const sonnet, opus = "claude-sonnet-4-5", "claude-opus-4-5"
			s.home()
			if s.tt.HasExactText(sonnet) || s.tt.HasExactText(opus) {
				t.Error("cold Home guessed an unvisited model")
			}
			capture("home-cold")
			s.keys(" oc")
			s.tt.Advance(360 * time.Millisecond)
			s.warmConversationsPeek()
			s.goHome()
			// The visits really advance Demo, so the second inbox frame has
			// retired the cold frame's decision #2. Don't pin its Peek here.
			if width >= 1280 {
				s.tt.Advance(340 * time.Millisecond)
				s.texts("pi-durable publishes version 2.0.0")
			}
			s.texts("Home list", "Needs you", "Failed 4", "Running 2 · in 2 changes", "Export the event log", "· whole change", "1 of 3 running", "Event log retention", "after w1:6:design#1")
			for _, fact := range []string{sonnet, opus, "task faulted", "run failed", "14:10", "Nov 12 08:03"} {
				if !s.tt.HasExactText(fact) {
					t.Errorf("warm Home dropped received fact %q", fact)
				}
			}
			capture("home-warm")
		})
	}
}

func (s *nativeScene) which() {
	s.goHome()
	s.keys(" ")
	if _, ok := s.tt.AccessByRole(ui.RoleGroup, "Which-key"); ok {
		s.t.Error("which-key was already open before its delay")
	}
	s.tt.Advance(360 * time.Millisecond) // settle Peek and which-key together, before the later inbox frame
	s.float("Which-key")
	s.texts("Needs you", "1 of 3", "open", "find anything")
	if s.width >= 1280 {
		s.texts("NDJSON export of the event log")
	}
}

func (s *nativeScene) palette() {
	s.home()
	s.keys(" ;")
	s.tt.Advance(80 * time.Millisecond)
	s.float("Commands")
	s.texts("Filter commands", ":commands", "COMMAND", "yank to clipboard", "not in this view")
	if !s.tt.Focused("Filter commands") {
		s.t.Error("command palette query did not take the keys")
	}
}

func (s *nativeScene) conversations() {
	s.goHome()
	s.keys(" oc")
	s.tt.Advance(360 * time.Millisecond)
	s.texts("3 changes in flight", "· whole change", "1 of 3 running", "Export the event log", "Event log retention")
	if s.width >= 1280 {
		s.texts("Two facts shape the policy.") // actual stream content of the restored #7 cursor's Peek
	}
	// #150: the Rust scene opens the recorded streams in Peek before capture.
	// In the cold Go view, #7 may already have loaded (docked Peek), but
	// none of the unvisited Sonnet rows may guess a model from the poll.
	const sonnet = "claude-sonnet-4-5"
	if s.tt.HasExactText(sonnet) {
		s.t.Error("cold Conversations guessed a model for an unvisited row")
	}
	s.frameGeometry()
	s.coldConversationsEvidence()
	s.warmConversationsPeek()
	s.texts("3 changes in flight", "1 of 3 running", "Event log retention")
	if !s.tt.HasExactText(sonnet) {
		s.t.Error("Conversations did not show the received models after visiting Peek")
	}
	if s.width >= 1280 {
		s.texts("Two facts shape the policy.")
	}
}

func (s *nativeScene) warmConversationsPeek() {
	s.t.Helper()
	// Same six exact fixture-recorded conversations as Rust prepare_scene;
	// never Enter a row (which would add an opened item to the sidebar).
	// Finish on the restored #7 (Opus) so Sonnet must be in the list, not Peek.
	for _, row := range []struct{ search, facts string }{
		{"Port the config loader", "notes-cli · #4 · claude-sonnet-4-5"},
		{"Write a migration test", "notes-cli · #5 · claude-sonnet-4-5"},
		{"Export the event log", "render-core · #3 · claude-opus-4-5"},
		{"The owner approved", "render-core · #5 · claude-sonnet-4-5"},
		{"Summarise the open points", "render-core · #8 · claude-sonnet-4-5"},
		{"Event log retention", "render-core · #7 · claude-opus-4-5"},
	} {
		s.searchReader(row.search)
		if s.width < 1280 {
			s.keys("K")
		}
		s.tt.Advance(360 * time.Millisecond) // 300 ms cursor settle, then the Demo first frame
		s.texts(row.facts)                   // only Peek presents the project, number and model together
		if s.width < 1280 {
			s.keys("\x1b")
			s.tt.Advance(80 * time.Millisecond)
		}
	}
}

func (s *nativeScene) waitingChange() {
	s.goHome()
	s.keys(" oc")
	s.tt.Advance(360 * time.Millisecond)
	s.texts("· whole change", "Export the event log", "Event log retention")
	if s.width >= 1280 {
		s.texts("First I want to know what SQLite costs", "idle")
	}
	// #72: a waiting head must use the spec's exact standalone status.
	for _, text := range s.tt.Texts() {
		if strings.Contains(text, "waits on you ·") {
			s.t.Errorf("#72 change-head status = %q; want exactly %q", text, "waits on you")
			return
		}
	}
	if !s.tt.HasExactText("waits on you") {
		s.t.Errorf("#72: no visible waiting change head: %q", s.tt.Texts())
	}
}

func (s *nativeScene) find(query string) {
	s.keys(" .")
	s.tt.Type(query)
	s.keys("\n")
	s.tt.Advance(100 * time.Millisecond)
}

func (s *nativeScene) project() {
	s.goHome()
	s.find("p: render-core")
	s.texts("working directory", "/home/vrod/src/render", "Options · w1", "reviewer", "designer", "implementer", "set · hidden")
}

func (s *nativeScene) settings() {
	s.home()
	s.keys(" hs")
	s.tt.Advance(80 * time.Millisecond)
	s.float("Settings")
	s.texts("settings.toml", "Filter settings", "theme", "motion")
}

func (s *nativeScene) sidebarFocus() {
	s.home()
	s.tt.Key(ui.Ctrl, ui.KeyH)
	s.tt.Advance(100 * time.Millisecond)
	s.sidebarFocused = true
	s.texts("Projects", "3 open decisions", "4 failures")
	if _, ok := s.tt.AccessByRole(ui.RoleButton, "New"); !ok {
		s.t.Error("sidebar did not expose the button named exactly New")
	}
	if _, ok := s.tt.AccessByRole(ui.RoleGroup, "Sidebar"); !ok {
		s.t.Error("Ctrl-h did not reveal the sidebar over the existing stage")
	}
}

func (s *nativeScene) peek() {
	s.home()
	if s.width >= 1280 {
		r := s.bounds("Peek")
		stage := s.bounds("Stage")
		if r.X <= stage.X || r.X+r.W != stage.X+stage.W || r.Y != stage.Y {
			s.t.Errorf("wide peek is not docked in the right of the stage: %+v vs %+v", r, stage)
		}
	} else {
		s.keys("K")
		s.tt.Advance(360 * time.Millisecond)
		s.texts("PEEK")
		s.float("Peek")
	}
	s.texts("Review the design", "NDJSON export of the event log")
}
