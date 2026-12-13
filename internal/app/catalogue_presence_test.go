package app

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
)

// Change the recording at the wire or profile boundary, not the store. Root
// and the paired shell are the same ones used by Launch.
func catalogueFixture(t *testing.T, edit func(map[string]any)) []byte {
	t.Helper()
	var fixture map[string]any
	if err := json.Unmarshal(design.Fixture, &fixture); err != nil {
		t.Fatal(err)
	}
	edit(fixture)
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func catalogueMount(t *testing.T, fixture []byte, scenario client.DemoScenario, width float32, edit func(*ShellOptions)) *ui.Tester {
	t.Helper()
	profile, _, epoch, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"theme"}, "ember"); err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"motion"}, false); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: profile, Paired: func(s PairedSession) ShellOptions {
			o := workspaceMount(s)
			if edit != nil {
				edit(&o)
			}
			return o
		}, demoEpoch: epoch, Dial: func(env client.Env) *client.Client {
			return client.DemoWithScenario(fixture, env, scenario)
		}})
	}, width, 800)
	t.Cleanup(tt.Close)
	return tt
}

func catalogueRect(box ui.Rect) image.Rectangle {
	return image.Rect(int(box.X), int(box.Y), int(box.X+box.W), int(box.Y+box.H))
}

func catalogueRGBA(c style.Color) color.RGBA { return color.RGBA{R: c.R, G: c.G, B: c.B, A: 255} }

// Use both the visible line geometry and its foreground/fill. A node with a
// label alone, a fully clipped line, or a duplicate cannot satisfy PRESENCE.
func cataloguePresence(tt *ui.Tester, text, label string, region ui.Rect, ink style.Color) error {
	count := 0
	for _, got := range tt.Texts() {
		if got == text {
			count++
		}
	}
	if count != 1 {
		return fmt.Errorf("%q: want one line, got %d", text, count)
	}
	b, ok := tt.Find(label)
	r := catalogueRect(b)
	if !ok || r.Empty() || !r.In(catalogueRect(region)) || matchingPixels(tt.Image(), r, catalogueRGBA(ink)) == 0 {
		return fmt.Errorf("%q: no visible ink in region %+v (found %v, box %+v)", text, region, ok, b)
	}
	return nil
}

func TestFC15FM9HiddenSidebarPresence(t *testing.T) {
	fixture := catalogueFixture(t, func(f map[string]any) {
		local := f["local"].(map[string]any)
		local["sidebarVisible"] = false
		for _, value := range local["outbox"].([]any) {
			row := value.(map[string]any)
			if row["state"] == "unknown" {
				// Keep the recorded unknown input past the automatic retry
				// window so its tag can be checked before and after a cut.
				row["sentAt"] = f["now"].(float64) - float64((11 * time.Minute).Milliseconds())
				// This variant represents a device with an already-unknown
				// write, not the stock Demo (which skips scene-only seeds).
				delete(row, "only in")
			}
		}
	})
	for _, tc := range []struct {
		name  string
		width float32
		cut   bool
	}{
		{"server stopped, hidden preference", 1280, false},
		{"server stopped, narrow", 800, false},
		{"quiet cut, narrow", 800, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenario := client.DemoStopping
			if tc.cut {
				scenario = client.DemoOffline
			}
			for _, broken := range []bool{false, true} {
				tt := catalogueMount(t, fixture, scenario, tc.width, func(o *ShellOptions) {
					o.Initial = Route{Kind: RouteHome}
					if broken {
						// Seed the historic regression: the collapsed sidebar loses
						// its status cluster instead of moving it to the bottom bar.
						o.HiddenStatus = nil
					}
				})
				if _, ok := tt.AccessByRole(ui.RoleGroup, "Sidebar"); ok {
					t.Fatal("the recording did not hide the sidebar")
				}
				bar := convBounds(t, tt, "Bottom bar")
				bar.W /= 2
				bar.X += bar.W
				check := func(text, label, token string) {
					t.Helper()
					err := cataloguePresence(tt, text, label, bar, Ember.Color(token))
					if !broken && err != nil {
						t.Errorf("%v; scene %q", err, tt.Texts())
					}
					if broken && err == nil {
						t.Errorf("PRESENCE missed the seeded omission of %q", text)
					}
				}
				check("○ connecting", "○ connecting", "fg.default")
				tt.Advance(160 * time.Millisecond)
				if !tt.HasText("Needs you") || tt.HasExactText("○ connecting") {
					t.Fatalf("first inbox frame did not arrive: %q", tt.Texts())
				}
				tt.Advance(time.Second)
				if tc.cut {
					tt.Advance(62 * time.Second)
					notice := ""
					for _, s := range tt.Texts() {
						if strings.HasPrefix(s, "Offline since ") && strings.Contains(s, "showing the state as of then") {
							notice = s
							break
						}
					}
					stage := convBounds(t, tt, "Stage")
					stage.H += stage.Y
					stage.Y = 0
					if notice == "" {
						t.Errorf("cached state lacks its offline notice: %q", tt.Texts())
					} else if err := cataloguePresence(tt, notice, notice, stage, Ember.Color("state.blocked")); err != nil {
						t.Error(err)
					}
					check("○ offline 1 m", "○ offline 1 m", "fg.default")
				} else {
					check("◷ server stopped · retrying", "◷ server stopped · retrying", "fg.default")
				}
				check("◆ 3", "3 open decisions", "state.attn")
				check("× 4", "4 failures", "state.blocked")
				check("? 1", "1 write without a reply", "state.unknown")
			}
		})
	}
}

func TestFM10SidebarMarkFollowsInboxReplacement(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, nil)
	tt.Advance(160 * time.Millisecond)
	// The fixture seeds the open item for v2, then inbox.later[2] replaces
	// its subject with v3. The old row remains so the user can read it.
	const item = "Review the design #2"
	workspaceClick(t, tt, item)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "Earlier: #1 revise · 2 notes")
	row := convBounds(t, tt, item)
	ink := func() int {
		return matchingPixels(tt.Image(), catalogueRect(row), catalogueRGBA(Ember.Color("state.attn")))
	}
	if n := ink(); n == 0 {
		t.Fatal("the open item never painted its diamond")
	}
	tt.Advance(3100 * time.Millisecond)
	if _, ok := tt.Find(item); !ok || ink() != 0 {
		t.Fatalf("old open item vanished or kept its diamond: %q", tt.Texts())
	}
	// The replacement should be actionable in the same recording.
	workspaceClick(t, tt, "Home")
	if !slices.Contains(tt.Texts(), "#3") {
		t.Fatalf("inbox replacement never reached Home: %q", tt.Texts())
	}
}

func TestFM10MissingProjectKeepsItsOpenItemWithGoneState(t *testing.T) {
	fixture := catalogueFixture(t, func(f map[string]any) {
		projects := f["calls"].(map[string]any)["projects"].(map[string]any)["result"].(map[string]any)
		projects["items"] = slices.DeleteFunc(projects["items"].([]any), func(item any) bool {
			return item.(map[string]any)["project"] == "render-core"
		})
	})
	tt := catalogueMount(t, fixture, client.DemoNormal, 1280, nil)
	tt.Advance(160 * time.Millisecond)
	row, found := tt.AccessByRole(ui.RoleButton, "render-core")
	if !found || row.Description != "gone from the server" {
		t.Fatalf("open item no longer on the server did not say so: %+v (found=%v)", row, found)
	}
	// The open item and its project group share the same text. Act on the
	// measured open item, not a name lookup that can hit the group heading.
	tt.ClickAt(row.Bounds.Center())
	workspaceText(t, tt, "Gone from the server. Drafts stay on this device.")
}
