package app

import (
	"fmt"
	"image"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMountedSidebarAppearanceGeometry(t *testing.T) {
	if os.Getenv("TAU_ASSETS") == "" {
		t.Skip("requires the runtime bundle to compare actual Aile geometry")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	// Keep target names independent of the app's cycling order and palette rules.
	cases := []struct {
		from, to Variant
		sun      bool
	}{
		{Ember, EmberLight, true}, {Ink, Paper, true}, {Paper, Ink, false},
		{EmberLight, Ember, false}, {EmberSoft, EmberLight, true},
	}
	for _, width := range []float32{1280, 720} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			p, _ := diskCommandProfile(t)
			if err := p.EditSetting([]string{"motion"}, false); err != nil {
				t.Fatal(err)
			}
			mount := func(v Variant) (*ui.Tester, *App) {
				t.Helper()
				if err := p.EditSetting([]string{"theme"}, string(v)); err != nil {
					t.Fatal(err)
				}
				tt, a, _ := workspaceTest(t, width, workspaceServer(t, foldWorkspace), workD, foldModel(), WorkspaceOptions{}, nil,
					func(o *ShellOptions) { InstallCommands(o, p) })
				return tt, a
			}
			show := func(tt *ui.Tester) {
				if width == 720 {
					tt.Key(ui.Ctrl, ui.KeyH)
				}
			}
			live, a := mount(Ink)
			slot := appearanceButton(t, live, Paper).Bounds
			wantX := float32(290)
			if width == 720 {
				wantX = 114
			}
			if want := (ui.Rect{X: wantX, Y: 9.5, W: 24, H: 24}); slot != want {
				t.Errorf("Ink appearance slot = %v, want %v", slot, want)
			}
			show(live)
			wantExpanded := sidebarLayout(t, live, Ink, true)
			if want := (ui.Rect{X: 14, Y: 329, W: 219, H: 16.545454}); wantExpanded["Open"] != want {
				t.Errorf("Ink section label = %v, want %v", wantExpanded["Open"], want)
			}
			live.ClickAt(foldHeading(t, live, "alpha", true).Center())
			wantFolded := sidebarLayout(t, live, Ink, false)
			// Switch both directions without crossing a dark/light boundary. Leave
			// the current group folded at each transition, including the overlay.
			for _, tc := range cases {
				t.Run("live/"+string(tc.from), func(t *testing.T) {
					a.SetVariant(tc.from)
					live.Frame()
					compareSidebarLayout(t, sidebarLayout(t, live, tc.from, false), wantFolded)
					live.ClickAt(foldHeading(t, live, "alpha", false).Center())
					compareSidebarLayout(t, sidebarLayout(t, live, tc.from, true), wantExpanded)
					live.ClickAt(foldHeading(t, live, "alpha", true).Center())
					if button := appearanceButton(t, live, tc.to); button.Bounds != slot {
						t.Errorf("appearance slot = %v, want %v", button.Bounds, slot)
					}
				})
			}
			live.Close()

			for _, tc := range cases {
				t.Run("cold/"+string(tc.from), func(t *testing.T) {
					tt, a := mount(tc.from)
					defer tt.Close()
					button := appearanceButton(t, tt, tc.to)
					if button.Bounds != slot {
						t.Errorf("appearance slot = %v, want %v", button.Bounds, slot)
					}
					// The sun's top ray touches the top of the glyph's slot; the
					// crescent is inset. Check the painted target, not the source SVG.
					x, y := int(slot.Center().X), int(slot.Y)
					img := tt.Image()
					painted := func(r image.Rectangle) int {
						return r.Dx()*r.Dy() - markdownInk(img, r, tc.from, "surface.read")
					}
					if ray := painted(image.Rect(x-2, y+5, x+2, y+7)) > 0; ray != tc.sun ||
						painted(image.Rect(x-7, y+7, x+7, y+19)) < 14 {
						t.Error("appearance icon does not depict the target appearance")
					}
					show(tt)
					compareSidebarLayout(t, sidebarLayout(t, tt, tc.from, true), wantExpanded)
					tt.ClickAt(foldHeading(t, tt, "alpha", true).Center())
					compareSidebarLayout(t, sidebarLayout(t, tt, tc.from, false), wantFolded)
					if width == 720 {
						tt.Key(ui.Ctrl, ui.KeyL) // expose the header behind the overlay
					}
					// Click the padding rather than the glyph to exercise the full slot.
					hit := ui.Point{X: slot.X + 2, Y: slot.Center().Y}
					tt.MoveTo(hit)
					tt.Advance(time.Second)
					if want := "Switch to " + string(tc.to); !tt.HasExactText(want) {
						t.Errorf("hover did not show %q", want)
					}
					tt.ClickAt(hit)
					assertSavedAppearance(t, p, tc.to)
					if a.Route() != workD || a.Focus() != StageRegion {
						t.Fatal("header click changed the active route or stole focus")
					}
					show(tt)
					compareSidebarLayout(t, sidebarLayout(t, tt, tc.to, false), wantFolded)
				})
			}
		})
	}
}

func appearanceButton(t *testing.T, tt *ui.Tester, target Variant) ui.AccessInfo {
	t.Helper()
	name := "Switch to " + string(target)
	button, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok || button.Disabled || !button.Focusable {
		t.Fatalf("want enabled, focusable %q, got %+v (present=%t)", name, button, ok)
	}
	return button
}

func sidebarLayout(t *testing.T, tt *ui.Tester, v Variant, expanded bool) map[string]ui.Rect {
	t.Helper()
	alpha := foldHeading(t, tt, "alpha", expanded)
	layout := map[string]ui.Rect{"alpha heading": alpha, "beta heading": foldHeading(t, tt, "beta", true)}
	for _, name := range []string{"tau", "New", "Find", "␣cn", "␣.", "Home", "Open", "alpha", "beta", "Server", "w1:7:design#2"} {
		if bounds, ok := tt.Find(name); ok && bounds.W > 0 && bounds.H > 0 {
			layout[name] = bounds
		} else {
			t.Errorf("missing visible bounds for %q", name)
		}
	}
	for _, name := range []string{"Sidebar", "Stage header"} {
		if group, ok := tt.AccessByRole(ui.RoleGroup, name); ok {
			layout[name] = group.Bounds
		} else {
			t.Fatalf("missing %q", name)
		}
	}
	current := alpha
	const item = "Confirm the compatibility decision with a very long label #2"
	if child, ok := tt.AccessByRole(ui.RoleButton, item); ok != expanded {
		t.Fatalf("current child present=%t with expanded=%t", ok, expanded)
	} else if expanded {
		layout["current child"] = child.Bounds
		current = child.Bounds
		if child.Bounds.X-alpha.X != 34 || child.Bounds.H != 28 {
			t.Errorf("indented child %v below heading %v does not have the Ink inset and height", child.Bounds, alpha)
		}
	}
	img := tt.Image()
	side := layout["Sidebar"]
	x, y := int(alpha.X)+17, int(alpha.Y+alpha.H)+4
	guide := "surface.side"
	if expanded {
		guide = "border.hairline"
	}
	for _, s := range []struct {
		point image.Point
		token string
	}{
		{image.Pt(x, y), guide}, // guide beneath the disclosure, absent when folded
		{image.Pt(int(side.W)-1, 60), "border.hairline"},
		{image.Pt(int(current.X+current.W)-8, int(current.Y)+3), "surface.current"},
	} {
		if got := markdownInk(img, image.Rectangle{Min: s.point, Max: s.point.Add(image.Pt(1, 1))}, v, s.token); got != 1 {
			t.Errorf("%s expanded=%t: pixel at %v = %v, want %s (%v)", v, expanded, s.point, img.RGBAAt(s.point.X, s.point.Y), s.token, v.Color(s.token))
		}
	}
	return layout
}

func compareSidebarLayout(t *testing.T, got, ink map[string]ui.Rect) {
	t.Helper()
	for name, want := range ink {
		if got[name] != want {
			t.Errorf("%s = %v, want Ink bounds %v", name, got[name], want)
		}
	}
}
