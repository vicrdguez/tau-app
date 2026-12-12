package app

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"tau/go/internal/client"
)

func TestFM12RunningToolClockNeverBecomesAFinishedFigure(t *testing.T) {
	fixture := catalogueFixture(t, func(f map[string]any) {
		stream := f["streams"].(map[string]any)["open notes-cli #4"].(map[string]any)
		root := stream["first"].(map[string]any)["ops"].([]any)[0].([]any)[1].(map[string]any)
		entries := root["entries"].([]any)
		// Move the last call's containing message to precisely ten seconds
		// before the initial fixture clock. Its recorded result arrives later.
		entries[len(entries)-1].(map[string]any)["model"].([]any)[0].(map[string]any)["timestamp"] = f["now"].(float64) - 10000
	})
	m := mountConversationFixture(t, fixture, client.DemoNormal, convFixtureRunning, 1280, 1300)
	if box := convBounds(t, m.Tester, "10 s"); box.W <= 0 || box.H <= 0 {
		t.Fatal("running tool had no elapsed time provable from its message")
	}
	m.Advance(time.Second)
	convBounds(t, m.Tester, "11 s")
	m.Advance(2050 * time.Millisecond)
	if m.HasExactText("10 s") || m.HasExactText("11 s") || m.HasExactText("13 s") {
		t.Fatal("completed tool kept a time instead of just the outcome")
	}
	figure := regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)? (?:s|m|h|d)(?: |$)`)
	for _, s := range m.Texts() {
		if !strings.Contains(s, "tool calls · ") {
			continue
		}
		fold := convBounds(t, m.Tester, s)
		for _, candidate := range m.Texts() {
			if !figure.MatchString(candidate) {
				continue
			}
			if b, ok := m.Find(candidate); ok && b.Y < fold.Y+fold.H && b.Y+b.H > fold.Y {
				t.Errorf("finished fold shows a duration %q: %q", candidate, s)
			}
		}
		return
	}
	t.Fatal("no completed tool fold was rendered; absence of its figure is untested")
}
