package app

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
)

func updateConversationFrame(t *testing.T, m *mountedConversationTest, apply func(*client.Conv)) {
	t.Helper()
	m.store.Update(func(model *client.Model) {
		for i := range model.Open {
			if model.Open[i].Ref == convFixtureIdle {
				apply(&model.Open[i])
				return
			}
		}
		t.Fatal("the Demo stage did not open the conversation")
	})
	m.Frame()
}

func TestConversationPausedViewportThroughPeerTurn(t *testing.T) {
	const prior = "echo: Read this conversation in the real window."
	const newest = "The bottom of the uninterrupted reply."
	const input = "A new turn while follow is paused."
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 1250, 780)
	update := func(apply func(*client.Conv)) { updateConversationFrame(t, m, apply) }
	update(func(c *client.Conv) {
		c.Entries = []client.Entry{entry(1, client.Input), entry(2, client.Agent)}
		c.Blocks = []client.Block{textBlock(1, 0, "Read this conversation in the real window."), textBlock(2, 0, prior)}
		c.Live = client.Live{State: client.Idle}
	})
	m.Key(ui.Shift, ui.KeyG)
	m.leader(ui.KeyT, ui.KeyF)

	// Find returns boxes for overscan rows too. Require the actual paragraph
	// to be inside the viewport, not just present in the native tree.
	visible := func(text string, view ui.Rect) (ui.Rect, bool) {
		b, found := m.Find(text)
		return b, found && b.W > 0 && b.H > 0 && b.Y >= view.Y && b.Y+b.H <= view.Y+view.H
	}
	initialView := pageScrollViewport(t, m.Tester)
	initial, ok := visible(prior, initialView)
	if !ok {
		t.Fatalf("prior reply not painted before the peer turn: row=%+v viewport=%+v", initial, initialView)
	}
	checkHeld := func(phase string) {
		t.Helper()
		view := pageScrollViewport(t, m.Tester)
		before, painted := visible(prior, view)
		after, newestPainted := visible(newest, view)
		_, pause := m.AccessByRole(ui.RoleButton, "Follow latest")
		t.Logf("%s: viewport=%+v prior=%+v painted=%t newest=%+v painted=%t pause affordance=%t", phase, view, before, painted, after, newestPainted, pause)
		if !pause || !painted || newestPainted || math.Abs(float64((before.Y-view.Y)-(initial.Y-initialView.Y))) > 0.5 {
			t.Errorf("%s: paused viewport did not hold the prior reply at %.1f DIP", phase, initial.Y-initialView.Y)
		}
	}
	checkHeld("paused at end")
	update(func(c *client.Conv) {
		c.Entries = append(c.Entries, entry(3, client.Input))
		c.Blocks = append(c.Blocks, textBlock(3, 0, input))
		c.Live = client.Live{State: client.Running, Task: 7}
	})
	checkHeld("peer input and working line")
	update(func(c *client.Conv) {
		c.Live.Writing = true
		c.Tail = []client.Block{textBlock(0, 0, "Above.")}
	})
	checkHeld("streaming row starts")
	reply := strings.Repeat("Above.\n\n", 28) + newest
	update(func(c *client.Conv) { c.Tail = []client.Block{textBlock(0, 0, reply)} })
	checkHeld("same streaming row grows beyond the viewport")
	update(func(c *client.Conv) {
		c.Entries = append(c.Entries, entry(4, client.Agent))
		c.Blocks = append(c.Blocks, textBlock(4, 0, reply))
		c.Tail = nil
		c.Live = client.Live{State: client.Idle}
	})
	checkHeld("streaming row replaced with committed paragraphs")

	m.Key(ui.Shift, ui.KeyG)
	view := pageScrollViewport(t, m.Tester)
	if b, ok := visible(newest, view); !ok {
		t.Errorf("G did not paint the final paragraph on its key frame: row=%+v viewport=%+v", b, view)
	}
	if _, pause := m.AccessByRole(ui.RoleButton, "Follow latest"); pause {
		t.Error("G did not clear the pause affordance")
	}
}

func TestConversationPausedViewportThroughHeightChanges(t *testing.T) {
	for _, resize := range []struct {
		name   string
		shrink func(*mountedConversationTest)
	}{
		{"window", func(m *mountedConversationTest) { m.Resize(1280, 620) }},
		{"composer", func(m *mountedConversationTest) {
			m.Key(0, ui.KeyI)
			m.Type("A draft that takes\nthree lines\nin the composer.")
		}},
	} {
		t.Run(resize.name, func(t *testing.T) {
			m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureIdle, 1280, 680)
			var paragraphs []string
			for i := range 30 {
				paragraphs = append(paragraphs, fmt.Sprintf("A paragraph to anchor the viewport (%d).", i+1))
			}
			updateConversationFrame(t, m, func(c *client.Conv) {
				c.Entries = []client.Entry{entry(1, client.Agent)}
				c.Blocks = []client.Block{textBlock(1, 0, strings.Join(paragraphs, "\n\n"))}
				c.Live = client.Live{State: client.Idle}
			})
			m.Key(ui.Shift, ui.KeyG)
			m.leader(ui.KeyT, ui.KeyF)
			from := pageScrollViewport(t, m.Tester)
			// The pause badge can shrink the viewport. Wheel back to the actual
			// end, which must not clear the explicit pause.
			m.Scroll(from.Center(), 0, 10000)
			paint := pageScrollPaint(t, m.Tester, paragraphs)
			if len(paint) < 2 || paint[len(paint)-1].text != paragraphs[len(paragraphs)-1] {
				t.Fatalf("need two visible rows at the end, got %v in %+v", paint, from)
			}
			prior := paint[0]
			resize.shrink(m)
			view := pageScrollViewport(t, m.Tester)
			if view.H >= from.H || view.W != from.W {
				t.Fatalf("expected only the viewport height to shrink: %+v → %+v", from, view)
			}
			_, pause := m.AccessByRole(ui.RoleButton, "Follow latest")
			got := pageScrollPaint(t, m.Tester, []string{prior.text})
			t.Logf("viewport %+v → %+v; prior %v → %v, pause affordance=%t", from, view, prior, got, pause)
			if !pause || len(got) != 1 || math.Abs(float64(got[0].y-prior.y)) > .5 {
				t.Error("shrinking the paused transcript moved the prior row")
			}
		})
	}
}
