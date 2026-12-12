package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
)

func TestFA11MountedAnswerHasCoralOnlyWithDecisionKeys(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = authorityRoute })
	tt.Advance(160 * time.Millisecond)
	check := func(want bool) {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleButton, "Answer")
		if !ok || n.Disabled == want {
			t.Errorf("Answer enabled=%v (present=%v), want %v", !n.Disabled, ok, want)
		}
		b := catalogueRect(convBounds(t, tt, "Answer"))
		coral := matchingPixels(tt.Image(), b, catalogueRGBA(Ember.Color("state.attn")))
		if want && coral < 100 || !want && coral != 0 {
			t.Errorf("Answer with decision keys=%v has %d solid coral pixels", want, coral)
		}
	}
	check(true)
	tt.Key(ui.Ctrl, ui.KeyH)
	check(false)
	decisionKeys(tt, " ad")
	if tt.HasExactText("READBACK") {
		t.Fatal("sidebar opened the readback")
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	check(true)
	decisionKeys(tt, " mw")
	workspaceText(t, tt, "INSERT")
	check(false)
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	check(true)
	tt.Key(ui.Shift, ui.KeyG)
	workspacePress(tt, ui.KeyK, ui.KeySpace, ui.KeyA, ui.KeyD)
	workspaceText(t, tt, "READBACK")
	check(false)
}

func TestFK5MountedReadbackLiftsItsDecisionChoice(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 999, func(o *ShellOptions) { o.Initial = authorityRoute })
	tt.Advance(160 * time.Millisecond)
	tt.Key(ui.Shift, ui.KeyG)
	tt.Key(0, ui.KeyK)
	before, ok := tt.AccessByRole(ui.RoleButton, "revise")
	if !ok || before.Bounds.H == 0 {
		t.Fatalf("choice was not visible before readback: %+v", before)
	}
	workspacePress(tt, ui.KeySpace, ui.KeyA, ui.KeyD)
	workspaceText(t, tt, "READBACK")
	tt.Advance(80 * time.Millisecond)
	readback := catalogueRect(convBounds(t, tt, "◆ ANSWER"))
	img := tt.Image()
	coral := catalogueRGBA(Ember.Color("state.attn"))
	edge := -1
	for y := readback.Min.Y - 24; y < readback.Min.Y; y++ {
		if matchingPixels(img, image.Rect(readback.Min.X, y, readback.Min.X+240, y+1), coral) >= 200 {
			edge = y
			break
		}
	}
	after, ok := tt.AccessByRole(ui.RoleButton, "revise")
	if edge < 0 || !ok || after.Bounds.H < before.Bounds.H-0.01 || after.Bounds.Y+after.Bounds.H > float32(edge)-12 {
		t.Fatalf("choice not kept whole and 12 DIPs above the visible edge: before %+v, after %+v, edge %d", before.Bounds, after.Bounds, edge)
	}
}
