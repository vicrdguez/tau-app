package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
)

const (
	pageScrollOpening = "I'll read how the log is stored first."
	pageScrollEnding  = "Version 2 is published as w1:3:design#2, with a reply to each of your two notes."
)

var pageScrollProbes = []string{
	"Add an export of the event log: tau export --events should write every event of a project to a file.",
	pageScrollOpening,
	"Event log export",
	"tau export --events <project> writes every event of one project to a file as one JSON array, oldest first.",
	"Transcripts and decisions.",
	"The design is published as w1:3:design#1. I'll wait for your review.",
	"Two changes: one object per line, and a section on partial writes.",
	pageScrollEnding,
}

func pageScrollViewport(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	view, ok := tt.Find("Conversation transcript")
	if !ok || view.H <= 0 {
		t.Fatalf("no laid-out transcript viewport: %+v", view)
	}
	return view
}

type pageScrollText struct {
	text string
	y    float32 // DIPs below the viewport's top
}

// Find also reports materialized offscreen rows, so require the text to be
// inside the visible transcript. The headings/bodies here are unique there.
func pageScrollPaint(t *testing.T, tt *ui.Tester, labels []string) []pageScrollText {
	t.Helper()
	view := pageScrollViewport(t, tt)
	var visible []pageScrollText
	for _, label := range labels {
		if b, ok := tt.Find(label); ok && b.H > 0 && b.Y >= view.Y && b.Y+b.H <= view.Y+view.H {
			visible = append(visible, pageScrollText{label, b.Y - view.Y})
		}
	}
	return visible
}

func TestConversationPageScrollKeys(t *testing.T) {
	for _, motion := range []struct {
		name string
		key  ui.Key
		page float32
		up   bool
	}{
		{"Ctrl-F", ui.KeyF, 1, false},
		{"Ctrl-B", ui.KeyB, 1, true},
		{"Ctrl-E", ui.KeyE, 0, false},
		{"Ctrl-Y", ui.KeyY, 0, true},
	} {
		t.Run(motion.name, func(t *testing.T) {
			m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureRecords, 1280, 480)
			wheel := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureRecords, 1280, 480)
			for _, tt := range []*ui.Tester{m.Tester, wheel.Tester} {
				tt.Key(0, ui.KeyG)
				tt.Key(0, ui.KeyG)
			}
			view := pageScrollViewport(t, m.Tester)
			for i, name := range []string{"first press", "count after resize"} {
				t.Run(name, func(t *testing.T) {
					if i == 1 {
						for _, tt := range []*ui.Tester{m.Tester, wheel.Tester} {
							tt.Scroll(view.Center(), 0, -10000)
							tt.Resize(1280, 520)
						}
						resized := pageScrollViewport(t, m.Tester)
						if resized.H <= view.H {
							t.Fatalf("resize did not enlarge the transcript: %g → %g", view.H, resized.H)
						}
						view = resized
					}
					step := motion.page * view.H
					if step == 0 {
						step = Type("prose").Line
					}
					distance := float32(i+1) * step
					if motion.up {
						// Set up reverse independently of the down key, and stay
						// short of the top so overshooting also fails the check.
						m.Scroll(view.Center(), 0, distance+48)
						wheel.Scroll(view.Center(), 0, distance+48)
						distance = -distance
					}
					from := pageScrollPaint(t, m.Tester, pageScrollProbes)
					wheelFrom := pageScrollPaint(t, wheel.Tester, pageScrollProbes)
					if !slices.Equal(from, wheelFrom) {
						t.Fatalf("key and wheel controls did not start at the same text: %v ≠ %v", from, wheelFrom)
					}
					target, focus := m.app.Target(StageRegion), m.app.Focus()
					if i == 1 {
						m.Key(0, ui.Key2)
					}
					m.Key(ui.Ctrl, motion.key)
					got := pageScrollPaint(t, m.Tester, pageScrollProbes)
					if m.app.Target(StageRegion) != target || m.app.Focus() != focus {
						t.Error("viewport motion moved the reader cursor or changed focus")
					}
					// Compare two real inputs from the same painted starting point.
					// Separate lists keep virtual row measurement history independent.
					wheel.Scroll(view.Center(), 0, distance)
					want := pageScrollPaint(t, wheel.Tester, pageScrollProbes)
					if len(from) == 0 || len(want) == 0 || slices.Equal(from, want) {
						t.Fatalf("wheel control did not distinguish a %g DIP move: %v → %v", distance, from, want)
					}
					t.Logf("viewport %.2f DIP; want %+.2f DIP: %v → %v; key painted %v", view.H, distance, from, want, got)
					if !slices.Equal(got, want) {
						t.Error("key did not land on the same painted transcript as the wheel")
					}
				})
			}
		})
	}
}

func TestConversationPageScrollLimits(t *testing.T) {
	t.Run("clamps at both ends", func(t *testing.T) {
		m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureRecords, 1280, 480)
		m.Key(0, ui.KeyG)
		m.Key(0, ui.KeyG)
		view := pageScrollViewport(t, m.Tester)
		paint := func() []pageScrollText { return pageScrollPaint(t, m.Tester, pageScrollProbes) }
		top := paint()
		m.Scroll(view.Center(), 0, 10000)
		end := paint()
		if !slices.ContainsFunc(end, func(p pageScrollText) bool { return p.text == pageScrollEnding }) || slices.Equal(top, end) {
			t.Fatalf("wheel did not reach the end of the overflowing transcript: %v → %v", top, end)
		}
		m.Scroll(view.Center(), 0, -10000)
		m.Key(0, ui.Key9)
		m.Key(0, ui.Key9)
		m.Key(ui.Ctrl, ui.KeyF)
		if got := paint(); !slices.Equal(got, end) {
			t.Errorf("99 Ctrl-F: painted %v, want end %v", got, end)
		}
		m.Key(ui.Ctrl, ui.KeyE)
		if got := paint(); !slices.Equal(got, end) {
			t.Errorf("Ctrl-E at end: painted %v, want end %v", got, end)
		}
		m.Key(0, ui.Key9)
		m.Key(0, ui.Key9)
		m.Key(ui.Ctrl, ui.KeyB)
		if got := paint(); !slices.Equal(got, top) {
			t.Errorf("99 Ctrl-B: painted %v, want top %v", got, top)
		}
		m.Key(ui.Ctrl, ui.KeyY)
		if got := paint(); !slices.Equal(got, top) {
			t.Errorf("Ctrl-Y at top: painted %v, want top %v", got, top)
		}
	})
	t.Run("short transcript stays put", func(t *testing.T) {
		m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 1280, 800)
		view := pageScrollViewport(t, m.Tester)
		labels := []string{
			"Summarise the open points of the export design in three lines for the hand-over note.",
			"How the 1 MiB line limit is reported.",
		}
		paint := func() []pageScrollText { return pageScrollPaint(t, m.Tester, labels) }
		start := paint()
		if len(start) != len(labels) {
			t.Fatalf("short transcript must show its first and last paragraphs together: %v", start)
		}
		for _, dy := range []float32{10000, -10000} {
			m.Scroll(view.Center(), 0, dy)
			if got := paint(); !slices.Equal(got, start) {
				t.Fatalf("fixture has wheel overflow: %v → %v", start, got)
			}
		}
		for _, key := range []ui.Key{ui.KeyE, ui.KeyY, ui.KeyF, ui.KeyB} {
			m.Key(ui.Ctrl, key)
			if got := paint(); !slices.Equal(got, start) {
				t.Errorf("Ctrl-%v moved the fitting transcript: %v → %v", key, start, got)
			}
		}
	})
}
