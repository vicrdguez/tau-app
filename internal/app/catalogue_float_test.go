package app

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
)

func TestMountedServerFloatLayout(t *testing.T) {
	for _, tc := range []struct {
		name        string
		width       float32
		sidebarLine string
	}{
		{"640x800-shortcut", 640, ""},
		{"1280x800-sidebar", 1280, "laptop → tau.tail4e2f.ts.net ⌄"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := catalogueMount(t, design.Fixture, client.DemoNormal, tc.width, func(o *ShellOptions) {
				o.Initial = Route{Kind: RouteHome}
			})
			tt.Advance(160 * time.Millisecond)
			if tc.sidebarLine != "" {
				workspaceClick(t, tt, tc.sidebarLine)
			} else {
				workspacePress(tt, ui.KeySpace, ui.KeyO, ui.KeyS)
			}
			tt.Advance(80 * time.Millisecond)
			workspaceText(t, tt, "SERVER")

			const forget = "Type :forget-server after closing this float."
			title := convBounds(t, tt, "Server")
			device := convBounds(t, tt, "Device")
			last := convBounds(t, tt, forget)
			for _, label := range []string{"Device", "Protocol", "Inbox",
				"Devices are listed and revoked on the server: tau device list, tau device revoke <name>.", forget} {
				if x := convBounds(t, tt, label).X; x != title.X {
					t.Errorf("%q starts at x=%g, want title's x=%g", label, x, title.X)
				}
			}
			if gap := device.Y - (title.Y + title.H); gap != 8 {
				t.Errorf("title-to-body gap = %g, want 8", gap)
			}
			if at, ok := tt.Find("Connected at"); !ok || at.H != device.H || at.X != title.X {
				t.Errorf("want a single-line Connected at under the title: found=%t, bounds=%+v, single-line height=%g", ok, at, device.H)
			}
			valueX := convBounds(t, tt, "laptop").X
			for _, value := range []string{"protocol 1", "live"} {
				if x := convBounds(t, tt, value).X; x != valueX {
					t.Errorf("%q starts at x=%g, want value column x=%g", value, x, valueX)
				}
			}

			b := convBounds(t, tt, "closes")
			// The 8px body inset precedes the divider (6px above, 1px rule, 8px below).
			if gap := b.Y - (last.Y + last.H); gap != 8+6+1+8 {
				t.Errorf("last instruction to close button gap = %g, want 23", gap)
			}
			// Body text and the footer divider share the right inset: 12px to the frame, then 24px in.
			stage := convBounds(t, tt, "Stage")
			right := stage.X + stage.W - 12 - 24
			if x := last.X + last.W; x != right {
				t.Errorf("instruction box ends at x=%g, want inset x=%g", x, right)
			}
			if b.W > 96 || b.X+b.W != right {
				t.Errorf("want compact close button ending at x=%g, got %+v", right, b)
			}
		})
	}
}

func TestFK5FK13FM14UnknownOutcomeLiftsComposerAndKeepsStaleStage(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoUnknownOutcome, 1280, func(o *ShellOptions) {
		o.Initial = Route{Kind: RouteConversation, Conversation: convFixtureRunning}
	})
	tt.Advance(160 * time.Millisecond)
	tt.Key(0, ui.KeyI)
	const queued = "Use node:test's snapshot support for the TOML fixtures."
	tt.Type(queued)
	tt.Key(ui.Alt, ui.KeyEnter)
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	// The real Demo cut loses the follow-up reply. The conversation
	// is still showing the last live frame rather than a new poll.
	tt.Advance(4 * time.Second)
	workspaceText(t, tt, "stop · off")
	workspaceText(t, tt, "as of ")
	workspaceText(t, tt, "1 write without a reply")
	before := convBounds(t, tt, "Composer")
	workspacePress(tt, ui.KeySpace, ui.KeyR, ui.KeyU)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "OUTBOX")
	workspaceText(t, tt, "1 without a reply")
	outbox := catalogueRect(convBounds(t, tt, "Outbox"))
	after := convBounds(t, tt, "Composer")
	if after.Y >= before.Y || after.Y+after.H+12 > float32(outbox.Min.Y-14) || after.H < before.H-0.01 {
		t.Errorf("Outbox must lift the fully visible composer above the float: before=%+v after=%+v header=%+v", before, after, outbox)
	}
	for _, line := range tt.Texts() {
		if strings.Contains(line, "stop · off") {
			ink := matchingPixels(tt.Image(), catalogueRect(convBounds(t, tt, line)), catalogueRGBA(Ember.Color("state.attn")))
			if ink != 0 {
				t.Error("inactive stop acquired coral ink under Outbox")
			}
		}
	}
	workspacePress(tt, ui.KeySpace, ui.KeyC, ui.KeyN, ui.KeySpace, ui.KeyPeriod, ui.KeySpace, ui.KeyC, ui.KeyX)
	workspaceText(t, tt, "OUTBOX")
	tt.Key(0, ui.KeyEscape)
	workspaceText(t, tt, "stop · off")
	workspaceText(t, tt, "as of ")
}

func TestFA4FK9FK13ConflictPaintsAuthoritativeAnswerWithoutAnActiveCursor(t *testing.T) {
	fixture := catalogueFixture(t, func(f map[string]any) {
		call := f["calls"].(map[string]any)["answer render-core/w1:3:design#2"].(map[string]any)
		refused := f["refusals"].(map[string]any)["conflict (answer w1:3:design#2 after the phone answered approve)"].(map[string]any)
		delete(call, "result")
		call["refused"] = refused["reply"].(map[string]any)["refused"]
	})
	tt := catalogueMount(t, fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = authorityRoute })
	tt.Advance(160 * time.Millisecond)
	const item = "Review the design #2"
	side := catalogueRect(convBounds(t, tt, item))
	coral := catalogueRGBA(Ember.Color("state.attn"))
	if n := matchingPixels(tt.Image(), side, coral); n == 0 {
		t.Fatal("open decision did not paint its initial mark")
	}
	tt.Key(ui.Shift, ui.KeyG)
	workspacePress(tt, ui.KeyK, ui.KeySpace, ui.KeyA, ui.KeyD)
	workspacePress(tt, ui.Key2)
	tt.Advance(500 * time.Millisecond)
	tt.Key(0, ui.KeyY)
	tt.Advance(100 * time.Millisecond)
	workspaceText(t, tt, "phone answered approve")
	workspaceText(t, tt, "NOT RECORDED")
	workspaceText(t, tt, "answered approve")
	if _, ok := tt.AccessByRole(ui.RoleButton, "Answer"); ok {
		t.Error("answered decision still presents Answer under the conflict reply")
	}
	if n := matchingPixels(tt.Image(), side, coral); n != 0 {
		t.Errorf("authoritative answer didn't clear the item's diamond: %d coral pixels", n)
	}
	catalogueNoCoralBar(t, tt, "conflict reply")
	workspacePress(tt, ui.KeySpace, ui.KeyC, ui.KeyN, ui.KeySpace, ui.KeyPeriod, ui.KeySpace, ui.KeyA, ui.KeyD, ui.KeyY)
	workspaceText(t, tt, "NOT RECORDED")
	tt.Key(0, ui.KeyEscape)
	workspaceText(t, tt, "answered approve")
	workspaceText(t, tt, "Drafts kept on this device · not sent")
	for _, note := range []string{"Reported where? Say what the command prints.", "Measure it on the render-core store before you build.", "Close. Answer the two notes and I'll approve."} {
		workspaceText(t, tt, note)
	}
}

func TestFK9SendAgainHasNoSelectionBar(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) {
		o.Initial = Route{Kind: RouteDecision, Decision: authorityFault}
	})
	tt.Advance(160 * time.Millisecond)
	workspacePress(tt, ui.KeySpace, ui.KeyA, ui.KeyR)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "◆ SEND AGAIN")
	catalogueNoCoralBar(t, tt, "send-again readback")
}

func catalogueNoCoralBar(t *testing.T, tt *ui.Tester, scene string) {
	t.Helper()
	// A focus bar is a solid vertical stroke, not the float's
	// horizontal rule, badge lettering, title or other static marks.
	stage := catalogueRect(convBounds(t, tt, "Stage"))
	stage.Max.Y = int(convBounds(t, tt, "Bottom bar").Y)
	coral, img := catalogueRGBA(Ember.Color("state.attn")), tt.Image()
	var badge image.Rectangle
	if b, ok := tt.Find("◆ SEND AGAIN"); ok {
		badge = catalogueRect(b) // solid answer badge, not a selection
	}
	for x := stage.Min.X; x < stage.Max.X; x++ {
		run := 0
		for y := stage.Min.Y; y < stage.Max.Y; y++ {
			if image.Pt(x, y).In(badge) || img.RGBAAt(x, y) != coral {
				run = 0
				continue
			}
			run++
			if run >= 20 {
				t.Fatalf("%s with no selection painted a coral cursor at (%d,%d)", scene, x, y)
			}
		}
	}
}

func TestFK9DecisionNoteInsertPaintsCaretInsteadOfStageCursor(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = authorityRoute })
	tt.Advance(160 * time.Millisecond)
	decisionKeys(tt, " mw")
	tt.Type("typed note")
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "INSERT")
	var field ui.AccessInfo
	for _, el := range tt.AccessAll() {
		if el.Role == ui.RoleTextField && el.Focused && strings.Contains(el.Value, "typed note") {
			field = el
			break
		}
	}
	if !field.Focused {
		t.Fatalf("note didn't keep the native Insert focus: %+v", tt.Texts())
	}
	b := catalogueRect(field.Bounds)
	coral := catalogueRGBA(Ember.Color("state.attn"))
	ink := 0
	img := tt.Image()
	// The focused editor border can be coral. The caret must paint
	// inside that border, on the text row.
	for x := b.Min.X + 3; x < b.Max.X-3; x++ {
		r := image.Rect(x, b.Min.Y+3, x+1, b.Max.Y-3)
		ink = max(ink, matchingPixels(img, r, coral))
	}
	if ink < 8 {
		t.Errorf("focused note has no coral caret inside %+v (max vertical ink = %d)", field.Bounds, ink)
	}
	if answer, ok := tt.AccessByRole(ui.RoleButton, "Answer"); !ok || !answer.Disabled {
		t.Fatal("note's Insert left the stage's Answer live")
	}
}
