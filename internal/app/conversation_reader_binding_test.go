package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
)

func TestConversationCursorPublicationDoesNotReveal(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 900, 520)
	first := ReaderStop{Kind: ReaderText, Entry: 101}
	const tail = "Unmistakable last paragraph."
	// Use plenty of separate rows so the old cursor can leave the viewport.
	updateConversationFrame(t, m, func(c *client.Conv) {
		c.Entries = []client.Entry{entry(101, client.Input), entry(102, client.Agent)}
		c.Blocks = []client.Block{textBlock(101, 0, "First input."), textBlock(102, 0,
			strings.Repeat("A paragraph between the two stops.\n\n", 40)+tail)}
	})
	m.app.SetTarget(StageRegion, Target{Conv: convFixtureIdle, Stop: first})
	m.Frame()
	if got := m.app.Target(StageRegion).Stop; got != first || len(pageScrollPaint(t, m.Tester, []string{"First input."})) != 1 {
		t.Fatalf("external target did not land on the first input: %+v", got)
	}
	view := pageScrollViewport(t, m.Tester)
	m.Scroll(view.Center(), 0, 10000)
	paint := func() []pageScrollText { return pageScrollPaint(t, m.Tester, []string{"First input.", tail}) }
	before := paint()
	if len(before) != 1 || before[0].text != tail {
		t.Fatalf("wheel did not leave the cursor offscreen: %v", before)
	}
	updateConversationFrame(t, m, func(c *client.Conv) { c.Live.Task = 321 })
	if got := m.app.Target(StageRegion); got.Stop != first || got.Task != 321 {
		t.Fatalf("target metadata did not refresh around the same cursor: %+v", got)
	}
	if after := paint(); !slices.Equal(after, before) {
		t.Fatalf("publication echoed back as a reveal: painted %v, want %v", after, before)
	}
}

func TestConversationMissingStoredStopVersusExternalTarget(t *testing.T) {
	for _, restore := range []bool{true, false} {
		name := "external selection"
		if restore {
			name = "stored restore"
		}
		t.Run(name, func(t *testing.T) {
			m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 900, 700)
			missing := ReaderStop{Kind: ReaderText, Entry: 101}
			target := Target{Conv: convFixtureIdle, Stop: missing}
			if restore {
				route := m.app.Route()
				m.app.Show(Route{Kind: RouteHome})
				m.Frame()
				m.app.land(spot{Route: route, Target: target}, true)
				m.Frame()
				m.Advance(60 * time.Millisecond)
			} else {
				m.app.SetTarget(StageRegion, target)
				m.Frame()
			}
			updateConversationFrame(t, m, func(c *client.Conv) {
				c.Entries = []client.Entry{entry(101, client.Input), entry(102, client.Agent)}
				c.Blocks = []client.Block{textBlock(101, 0, "The restored input."), textBlock(102, 0, "Follow the end instead.")}
			})
			wantStop, wantCopy := missing, "The restored input."
			if !restore {
				wantStop, wantCopy = ReaderStop{Kind: ReaderText, Entry: 102}, "Follow the end instead."
			}
			if got := m.app.Target(StageRegion).Stop; got != wantStop {
				t.Fatalf("when the stop arrived: target %+v, want %+v", got, wantStop)
			}
			m.Key(0, ui.KeyY)
			m.Key(0, ui.KeyY)
			if got := m.Clipboard(); got != wantCopy {
				t.Fatalf("copy at landed stop = %q, want %q", got, wantCopy)
			}
		})
	}
}

func TestConversationPendingYankRejectsVanishedStop(t *testing.T) {
	m := mountConversationFixture(t, conversationFixtureAgentText(t, "Original neighbor.\n\nVanishing paragraph."), client.DemoNormal, convFixtureIdle, 900, 800)
	last := m.app.Target(StageRegion).Stop
	if last.Kind != ReaderText || last.Part != 1 {
		t.Fatalf("fixture did not land on the paragraph that will vanish: %+v", last)
	}
	m.SetClipboard("unchanged")
	m.Key(0, ui.KeyY)
	updateConversationFrame(t, m, func(c *client.Conv) {
		c.Entries = []client.Entry{entry(101, client.Agent)}
		c.Blocks = []client.Block{textBlock(101, 0, "New last paragraph.")}
	})
	m.Key(0, ui.KeyY)
	if got := m.Clipboard(); got != "unchanged" {
		t.Fatalf("pending yank substituted a new stop: %q", got)
	}
	m.Key(0, ui.KeyY)
	m.Key(0, ui.KeyY)
	if got := m.Clipboard(); got != "New last paragraph." {
		t.Fatalf("fresh yank did not copy from the new stop: %q", got)
	}
}

func TestConversationCountedMotionUsesFirstKeyStop(t *testing.T) {
	m := mountConversationFixture(t, conversationFixtureAgentText(t, "First.\n\nSecond.\n\nThird.\n\nFourth."), client.DemoNormal, convFixtureIdle, 900, 800)
	last := m.app.Target(StageRegion).Stop
	if last.Kind != ReaderText || last.Part != 3 {
		t.Fatalf("fixture did not land on the fourth paragraph: %+v", last)
	}
	m.Key(0, ui.Key2)
	updateConversationFrame(t, m, func(c *client.Conv) {
		c.Entries = append(slices.Clone(c.Entries), entry(101, client.Input))
		c.Blocks = append(slices.Clone(c.Blocks), textBlock(101, 0, "Newly followed input."))
	})
	if got := m.app.Target(StageRegion).Stop; got != (ReaderStop{Kind: ReaderText, Entry: 101}) {
		t.Fatalf("fixture did not advance the live cursor: %+v", got)
	}
	m.Key(0, ui.KeyK)
	if got := m.app.Target(StageRegion).Stop; got.Entry != last.Entry || got.Kind != ReaderText || got.Part != 1 {
		t.Fatalf("counted k did not start at the fourth paragraph: %+v", got)
	}
}

func TestConversationVisualEndpointStaysPinnedWhileFollowing(t *testing.T) {
	const first = "Visual *anchor*."
	const second = "Visual endpoint."
	m := mountConversationFixture(t, conversationFixtureAgentText(t, first+"\n\n"+second), client.DemoNormal, convFixtureIdle, 900, 800)
	end := m.app.Target(StageRegion).Stop
	m.Key(0, ui.KeyK)
	m.Key(0, ui.KeyV)
	m.Key(ui.Shift, ui.KeyG)
	if got := m.app.Target(StageRegion).Stop; got != end {
		t.Fatalf("Visual G did not land on the last committed stop: %+v", got)
	}
	updateConversationFrame(t, m, func(c *client.Conv) {
		c.Live = client.Live{State: client.Running, Task: 321, Writing: true}
		c.Tail = []client.Block{textBlock(0, 0, "New streaming reply.")}
	})
	conversationTexts(t, m.Tester, "New streaming reply.")
	updateConversationFrame(t, m, func(c *client.Conv) {
		c.Live.Writing = false
		c.Entries = append(slices.Clone(c.Entries), entry(101, client.Agent))
		c.Blocks = append(slices.Clone(c.Blocks), textBlock(101, 0, "New streaming reply."))
		c.Tail = nil
	})
	if got := m.app.Target(StageRegion); got.Stop != end || got.Task != 321 {
		t.Fatalf("commit displaced the Visual endpoint or lost its task: %+v", got)
	}
	m.Key(0, ui.KeyY)
	if got := m.Clipboard(); got != first+"\n\n"+second {
		t.Fatalf("Visual yank included newly arrived text or lost source: %q", got)
	}
}
