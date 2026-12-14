package main

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
)

func TestPhoneConversationLive(t *testing.T) {
	for _, w := range []float32{320, 390} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			p := mountPhone(t, demoOptions(t), w, 700)
			defer p.Close()
			tap(t, p, "Switch project")
			tap(t, p, "notes-cli")
			tap(t, p, "Conversation notes-cli #4")
			p.Advance(40 * time.Millisecond)
			visible(t, p, "notes-cli · #4", "Running")
			if p.HasText("falls back to notes.json") {
				t.Fatal("collapsed activity showed tool output")
			}
			tap(t, p, "Tool: bash, Running")
			visible(t, p, "falls back to notes.json")
			p.Advance(time.Second)
			visible(t, p, "rejects a table nested twice")
			snapshot(t, p, fmt.Sprintf("%g-conversation-tool", w))
			tap(t, p, "Tool: bash, Running")
			if p.HasText("rejects a table nested twice") {
				t.Fatal("collapsed activity still showed live output")
			}

			// Resize at the live edge, then hold an older line while replay
			// commits new entries and begins a partial agent reply.
			p.SetInsets(26, 8, 250, 10)
			conversationInReader(t, p, "Tool: bash, Running", w, 450)
			snapshot(t, p, fmt.Sprintf("%g-conversation-keyboard", w))
			conversationSwipe(p, w, 165, 341)
			snapshot(t, p, fmt.Sprintf("%g-conversation-detached", w))
			before := conversationInReader(t, p, "The network is closed here", w, 400)
			conversationInReader(t, p, "Tool: bash, Failed", w, 400)
			p.Advance(4 * time.Second)
			after := conversationInReader(t, p, "The network is closed here", w, 400)
			if math.Abs(float64(after.Y-before.Y)) > 1 {
				t.Fatalf("live output moved the reading position: %v → %v", before, after)
			}
			tap(t, p, "Jump to latest")
			visible(t, p, "You", "Tau", "Also keep the", "All four config tests pass. Now")
			conversationInReader(t, p, "All four config tests pass. Now", w, 450)
			p.Advance(time.Second)
			conversationInReader(t, p, "it should win over both files, so I'll read it first", w, 450)
			p.SetInsets(26, 8, 24, 10)
			conversationInReader(t, p, "it should win over both files, so I'll read it first", w, 676)
			snapshot(t, p, fmt.Sprintf("%g-conversation-live", w))
		})
	}
}

func TestPhoneConversationHistoryAndRequest(t *testing.T) {
	o := demoOptions(t)
	ref := client.ConvRef{Project: "render-core", ID: 3}
	var open bool
	o.Dial = func(env client.Env) *client.Client {
		commit := env.Commit
		env.Commit = func(update func(*client.Model)) {
			commit(func(m *client.Model) {
				update(m)
				open = false
				for _, c := range m.Open {
					open = open || c.Ref == ref && c.StreamLive
				}
			})
		}
		return client.DemoWithScenario(design.Fixture, env, client.DemoGap)
	}
	const w = 390
	p := mountPhone(t, o, w, 780)
	defer p.Close()
	conversationSwipe(p, w, 680, 365) // #3 starts below Home's fixed action.
	tap(t, p, "Conversation render-core #3")
	p.Advance(40 * time.Millisecond)
	const last = "Version 2 is published as w1:3:design#2, with a reply to each of your two notes."
	const initial = "Add an export of the event log:"
	if !open || p.HasText(initial) || p.HasText("Resolve forecast") {
		t.Fatalf("expected only the open conversation window and its own request: %v", p.Texts())
	}
	// Anchor in the long record, above the live edge. The tool result
	// below the record may move to its call once that call is loaded.
	const record = "w1.design"
	for i := 0; i < 8; i++ {
		if _, ok := conversationTextBox(p, record, w, 707); ok {
			break
		}
		conversationSwipe(p, w, 160, 620)
	}
	before := conversationInReader(t, p, record, w, 707)
	tap(t, p, "Older messages")
	p.Advance(40 * time.Millisecond)
	if after := conversationInReader(t, p, record, w, 707); math.Abs(float64(after.Y-before.Y)) > 1 {
		t.Fatalf("loading older messages displaced the old window: %v → %v", before, after)
	}
	tap(t, p, "Jump to latest")
	snapshot(t, p, "390-conversation-request")
	// Leave the live edge by a little, with the request link still tappable.
	conversationSwipe(p, w, 320, 352)
	if !p.HasText("Jump to latest") {
		t.Fatal("expected to be reading above the live edge")
	}
	before = conversationInReader(t, p, last, w, 707)
	tap(t, p, "Review the design")
	visible(t, p, "render-core · w1:3:design#2")
	if open {
		t.Fatal("the conversation kept its live Stage slot after departure")
	}
	p.Key(0, ui.KeyBack)
	p.Advance(40 * time.Millisecond)
	if !open {
		t.Fatal("returning to the conversation did not reopen Stage")
	}
	if after := conversationInReader(t, p, last, w, 707); math.Abs(float64(after.Y-before.Y)) > 1 {
		t.Fatalf("returning from the request displaced the reading position: %v → %v", before, after)
	}
	tap(t, p, "Jump to latest")
	p.SetInsets(26, 8, 250, 10)
	conversationInReader(t, p, last, w, 481)
	// The request is revised while the conversation is open: following the
	// link again must navigate to the new typed ID, not the old title's ID.
	p.Advance(3200 * time.Millisecond)
	tap(t, p, "Review the design")
	visible(t, p, "render-core · w1:3:design#3")
	p.Key(0, ui.KeyBack)
	p.SetInsets(26, 8, 24, 10)
	for i := 0; i < 22; i++ {
		if _, ok := conversationTextBox(p, initial, w, 707); ok {
			break
		}
		conversationSwipe(p, w, 165, 670)
	}
	conversationInReader(t, p, initial, w, 707)
	if p.HasText("Older messages") {
		t.Fatal("still offers to load older messages after history was exhausted")
	}
	snapshot(t, p, "390-conversation-history")
}

func TestPhoneConversationFailureAndStaleRun(t *testing.T) {
	for _, tc := range []struct {
		name, route, want, unwanted string
		scenario                    client.DemoScenario
	}{
		{"failed", "Conversation notes-cli #5", "529 overloaded_error", "Running", client.DemoNormal},
		{"stale", "Conversation notes-cli #4", "Showing last received output", "Running", client.DemoStopping},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := demoOptions(t)
			o.Dial = func(env client.Env) *client.Client { return client.DemoWithScenario(design.Fixture, env, tc.scenario) }
			p := mountPhone(t, o, 390, 780)
			defer p.Close()
			tap(t, p, "Switch project")
			tap(t, p, "notes-cli")
			tap(t, p, tc.route)
			p.Advance(40 * time.Millisecond)
			if tc.name == "stale" {
				visible(t, p, "Running")
				p.Advance(time.Second)
			}
			visible(t, p, tc.want)
			if p.HasExactText(tc.unwanted) {
				t.Fatalf("showed %q as the current run state: %v", tc.unwanted, p.Texts())
			}
		})
	}
}

// HasText also sees labels in overscan. Check the actual element box when
// testing scrolling to distinguish a built row from text within the viewport.
func conversationInReader(t *testing.T, p *ui.Tester, text string, width, bottom float32) ui.Rect {
	t.Helper()
	if r, ok := conversationTextBox(p, text, width, bottom); ok {
		return r
	}
	t.Fatalf("%q not in the visible reader (%g × %g): %v", text, width, bottom, p.Texts())
	return ui.Rect{}
}

func conversationTextBox(p *ui.Tester, text string, width, bottom float32) (ui.Rect, bool) {
	if reader, ok := p.Find("Conversation transcript"); ok {
		bottom = min(bottom, reader.Y+reader.H)
	}
	for _, s := range p.Texts() {
		if !strings.Contains(s, text) {
			continue
		}
		if r, ok := p.Find(s); ok && r.Y >= 87 && r.Y+r.H <= bottom && r.X >= 10 && r.X+r.W <= width-8 {
			return r, true
		}
	}
	return ui.Rect{}, false
}

func conversationSwipe(p *ui.Tester, width, from, to float32) {
	x := width / 2
	p.FingerDown(ui.Point{X: x, Y: from})
	p.FingerMove(ui.Point{X: x, Y: from + (to-from)/4}) // start panning past touch slop
	p.FingerMove(ui.Point{X: x, Y: to})
	// Pause before lifting; the gesture chooses a reading position, not a fling.
	p.Advance(120 * time.Millisecond)
	p.FingerUp(ui.Point{X: x, Y: to})
	p.Frame()
}
