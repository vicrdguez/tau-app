package app

import (
	"fmt"
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

func TestSidebarActionAndGroupPaint(t *testing.T) {
	for _, width := range []float32{1280, 999, 720} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			server := workspaceServer(t, `{"sidebarVisible":true,"groups":[{"project":"alpha","items":[{"kind":"project"}]},{"project":"beta","items":[{"kind":"project"}]}]}`)
			tt, _, _ := workspaceTest(t, width, server, Route{Kind: RouteHome}, ui.NewStore(client.Model{}), WorkspaceOptions{}, nil, func(o *ShellOptions) { o.Variant = Ember })
			name := "Hide sidebar"
			if width < 1000 {
				name = "Show sidebar"
			}
			toggle := catalogueRect(convBounds(t, tt, name))
			if !sidebarInk(tt.Image(), toggle.Inset(5)) {
				t.Errorf("%s shows an empty frame instead of the panel arrow", name)
			}
			if width < 1000 {
				if _, ok := tt.AccessByRole(ui.RoleGroup, "Sidebar"); ok {
					t.Fatal("narrow Sidebar should be hidden until focused")
				}
				tt.Key(ui.Ctrl, ui.KeyH)
			}
			home, ok := tt.AccessByRole(ui.RoleButton, "Home")
			if !ok {
				t.Fatal("missing Sidebar Home button")
			}
			place, find := home.Bounds, convBounds(t, tt, "Find")
			if gap := place.Y - (find.Y + find.H); gap != 12 {
				t.Errorf("Find %v to Home %v: gap %g DIP, want 12", find, place, gap)
			}
			if !tt.HasExactText("New") || tt.HasExactText("+ New") {
				t.Error("want the New caption, not a plus in the text")
			}
			right := float32(223) // 248 DIP minus 14 padding, 10 row padding, 1 hairline
			img := tt.Image()
			for _, a := range []struct {
				row ui.Rect
				key string
			}{{ui.Rect{Y: find.Y - 28, H: find.H}, "␣cn"}, {find, "␣."}} {
				y := int(a.row.Center().Y)
				if !sidebarInk(img, image.Rect(24, y-8, 40, y+8)) {
					t.Errorf("%s has no icon ink in its 16 DIP leading slot", a.key)
				}
				if !sidebarInk(img, image.Rect(50, y-8, 61, y+8)) || sidebarInk(img, image.Rect(40, y-8, 50, y+8)) {
					t.Errorf("%s caption does not start after the 10 DIP icon gap", a.key)
				}
				chip := convBounds(t, tt, a.key)
				if chip.X+chip.W != right || chip.H != 18 || chip.Center().Y != a.row.Center().Y {
					t.Errorf("%s chip %v: want right edge %g, height 18, centered on action", a.key, chip, right)
				}
				// The design's 9-DIP Space glyph and 1-DIP gap leave 20 DIP
				// in the pill before measuring the trailing key run.
				letters := convBounds(t, tt, a.key[len("␣"):])
				if letters.X != chip.X+15 || chip.W-letters.W != 20 {
					t.Errorf("%s chip %v: want 5 DIP padding, native Space glyph, 1 DIP gap, then %v and 5 DIP padding", a.key, chip, letters)
				}
			}
			open := convBounds(t, tt, "Open")
			alpha := sidebarOpenButton(t, tt, "alpha").Bounds
			beta := sidebarOpenButton(t, tt, "beta").Bounds
			for _, project := range []string{"alpha", "beta"} {
				if _, ok := tt.AccessByRole(ui.RoleButton, "Open items for "+project); ok {
					t.Fatalf("project-only %q has an empty disclosure", project)
				}
			}
			// Real project-only groups have one heading and no duplicate item.
			if gap := alpha.Y - open.Y - open.H; gap < 9.99 || gap > 10.01 || beta.Y-alpha.Y != 32 || alpha.H != 22 || beta.H != 22 {
				t.Errorf("Open %v, alpha %v, beta %v: want 22-DIP headers with 10 DIP before each", open, alpha, beta)
			}
			for _, heading := range []ui.Rect{alpha, beta} {
				y := int(math.Round(float64(heading.Center().Y)))
				if sidebarInk(img, image.Rect(24, y-8, 38, y+8)) ||
					!sidebarInk(img, image.Rect(44, y-8, 85, y+8)) ||
					sidebarInk(img, image.Rect(24, y-11, 85, y-8)) ||
					sidebarInk(img, image.Rect(24, y+8, 85, y+11)) {
					t.Errorf("want centered title ink and no chevron in %v", heading)
				}
			}
		})
	}
}

// The test windows use Ember. Every one of its text colors is brighter
// than the Sidebar surface or cursor fill, including when antialiased.
func sidebarInk(img *image.RGBA, slot image.Rectangle) bool {
	for pt := slot.Min; pt.Y < slot.Max.Y; pt.Y++ {
		for pt.X = slot.Min.X; pt.X < slot.Max.X; pt.X++ {
			if img.RGBAAt(pt.X, pt.Y).R > 80 {
				return true
			}
		}
	}
	return false
}

func TestSidebarActionsUseOneBoundButton(t *testing.T) {
	profile := local.Memory()
	if err := profile.EditSetting([]string{"motion"}, false); err != nil {
		t.Fatal(err)
	}
	blocked := ui.NewSignal(false)
	starts := 0
	server := workspaceServer(t, `{"sidebarVisible":true,"groups":[]}`)
	store := ui.NewStore(client.Model{Projects: []client.Project{{ID: "findable"}}})
	tt, a, _ := workspaceTest(t, 1280, server, Route{Kind: RouteHome}, store, WorkspaceOptions{}, nil, func(o *ShellOptions) {
		InstallCommands(o, profile)
		o.Global["conv.new"] = func(a *App, _ Run) { starts++; a.Show(Route{Kind: RouteStart}) }
		o.Pages.Home.Why = func(_ *App, r Run) string {
			if r.Command == "find.object" && blocked.Get() {
				return "waiting for local Find data"
			}
			return ""
		}
	})
	button := func(name, description string, disabled bool) ui.Rect {
		t.Helper()
		n := 0
		for _, a := range tt.AccessAll() {
			if a.Role == ui.RoleButton && a.Name == name {
				n++
			}
		}
		b, _ := tt.AccessByRole(ui.RoleButton, name)
		if n != 1 || b.Disabled != disabled || b.Description != description {
			t.Errorf("%s: %d buttons, disabled=%t, description=%q; want one, %t and %q", name, n, b.Disabled, b.Description, disabled, description)
		}
		return b.Bounds
	}
	newBox := button("New", "Space c n", false)
	findBox := button("Find", "Space Period", false)
	if !tt.HasExactText("␣cn") || !tt.HasExactText("␣.") {
		t.Errorf("Sidebar did not advertise the default bindings: %q", tt.Texts())
	}
	// The leading icon and trailing chip aren't separate controls. A click
	// on the leading glyph and on the trailing key must run the row action.
	tt.ClickAt(ui.Point{X: 32, Y: newBox.Center().Y})
	if a.Route().Kind != RouteStart || starts != 1 {
		t.Fatal("clicking the New icon did not open Start once")
	}
	a.Show(Route{Kind: RouteHome})
	tt.Frame()
	workspaceKeys(tt, ui.KeySpace, ui.KeyC, ui.KeyN)
	if a.Route().Kind != RouteStart || starts != 2 {
		t.Fatal("Default New did not open Start once")
	}
	a.Show(Route{Kind: RouteHome})
	tt.Frame()
	blocked.Set(true)
	tt.Frame()
	button("Find", "waiting for local Find data", true)
	tt.ClickAt(findBox.Center())
	const search = "Search projects, conversations, decisions and events"
	if tt.Focused(search) || !tt.HasExactText("Find · off") {
		t.Fatal("disabled Find opened a picker or did not show its off state")
	}
	blocked.Set(false)
	tt.Frame()
	chip := convBounds(t, tt, "␣.")
	tt.ClickAt(chip.Center())
	if !tt.Focused(search) || !tt.HasExactText("findable") {
		t.Fatal("clicking the bound chip did not open and focus the real Find picker")
	}
	workspaceKeys(tt, ui.KeyEscape)
	workspaceKeys(tt, ui.KeySpace, ui.KeyPeriod)
	if !tt.Focused(search) {
		t.Fatal("Default Find did not focus the picker")
	}
}
