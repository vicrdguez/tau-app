package app

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

func catalogueHostileFixture(t *testing.T) []byte {
	t.Helper()
	return catalogueFixture(t, func(f map[string]any) {
		hostile := f["hostile"].(map[string]any)
		f["streams"].(map[string]any)["open hostile #2"] = hostile["open hostile #2"]
		f["calls"].(map[string]any)["decision"].(map[string]any)["hostile/w1:4:design#1"] = hostile["decision hostile/w1:4:design#1"]
		f["local"].(map[string]any)["firstInput"].(map[string]any)["hostile"] = hostile["firstInput"]
		projects := f["calls"].(map[string]any)["projects"].(map[string]any)["result"].(map[string]any)
		projects["items"] = append(projects["items"].([]any), hostile["project"])
		calls := f["calls"].(map[string]any)
		calls["conversations hostile"] = hostile["conversations"]
		f["streams"].(map[string]any)["inbox"].(map[string]any)["first"].(map[string]any)["ops"].([]any)[0].([]any)[1] = hostile["inbox"]
		local := f["local"].(map[string]any)
		local["detailsVisible"] = false
		open := local["openItems"].(map[string]any)
		open["groups"] = append(open["groups"].([]any), map[string]any{
			"project": "hostile", "items": []any{map[string]any{"kind": "decision", "id": "w1:4:design#1"}},
		})
	})
}

func TestFS6HostileTitleAndHeadingPaintDifferentRoles(t *testing.T) {
	fixture := catalogueHostileFixture(t)
	for _, tc := range []struct {
		route        Route
		title, facts string
	}{
		{Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "hostile", ID: 2}}, "# Needs you", "idle · claude-sonnet-4-5"},
		{Route{Kind: RouteDecision, Decision: client.DecisionRef{Project: "hostile", ID: "w1:4:design#1"}}, "◆ Needs you · ok", "open · requested "},
	} {
		t.Run(tc.title, func(t *testing.T) {
			tt := catalogueMount(t, fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = tc.route })
			tt.Advance(160 * time.Millisecond)
			title := convBounds(t, tt, tc.title)
			factsText := tc.facts
			for _, s := range tt.Texts() {
				if strings.HasPrefix(s, tc.facts) {
					factsText = s
					break
				}
			}
			facts := convBounds(t, tt, factsText)
			h := convBounds(t, tt, "Review the design")
			img := tt.Image()
			ink := func(b image.Rectangle, token string) int {
				return matchingPixels(img, b, catalogueRGBA(Ember.Color(token)))
			}
			if title.H < 29.99 || title.H > 30.01 || h.H < 27.99 || h.H > 28.01 || facts.Y < title.Y+title.H-0.01 || h.Y < max(title.Y+24, facts.Y+facts.H) {
				t.Errorf("want 30 px page title, facts, then 28 px prose heading; got %+v, %+v, %+v", title, facts, h)
			}
			hText := catalogueRect(h)
			hText.Min.X += 2 // the selection bar can start on the heading's left edge
			titleInk, h1Ink, spoofInk := ink(catalogueRect(title), "state.attn"), ink(hText, "content.h1"), ink(hText, "state.attn")
			if titleInk == 0 || h1Ink == 0 || spoofInk != 0 {
				t.Errorf("want coral page title, rose H1, no coral H1: got %d, %d, %d at %+v and %+v", titleInk, h1Ink, spoofInk, title, h)
			}
			rule := func(b ui.Rect) int {
				r := catalogueRect(b)
				return ink(image.Rect(r.Min.X, r.Max.Y, r.Max.X, r.Max.Y+7), "border.strong")
			}
			if rule(h) < 100 || rule(title) >= 100 {
				t.Error("expected a rule only under the prose H1")
			}
		})
	}
}

func TestFM2CalmHomeAndStartHaveNoCoralFill(t *testing.T) {
	fixture := catalogueFixture(t, func(f map[string]any) {
		inbox := f["streams"].(map[string]any)["inbox"].(map[string]any)
		inbox["first"].(map[string]any)["ops"].([]any)[0].([]any)[1] = map[string]any{}
		for name, c := range f["calls"].(map[string]any) {
			if strings.HasPrefix(name, "faults ") {
				c.(map[string]any)["result"].(map[string]any)["items"] = []any{}
			}
			if strings.HasPrefix(name, "conversations ") {
				clearFailed := func(page any) {
					for _, x := range page.(map[string]any)["result"].(map[string]any)["items"].([]any) {
						row := x.(map[string]any)
						if row["state"] == "failed" {
							row["state"] = "idle"
						}
					}
				}
				page := c.(map[string]any)
				if pages, ok := page["pages"].([]any); ok {
					for _, p := range pages {
						clearFailed(p)
					}
				} else {
					clearFailed(page)
				}
			}
		}
	})
	tt := catalogueMount(t, fixture, client.DemoNormal, 1280, nil)
	tt.Advance(160 * time.Millisecond)
	check := func() {
		t.Helper()
		for _, s := range tt.Texts() {
			if strings.HasPrefix(s, "◆ ") || strings.HasPrefix(s, "× ") || strings.HasPrefix(s, "? ") {
				t.Errorf("calm screen painted a tag: %q", s)
			}
		}
		img := tt.Image()
		stage := catalogueRect(convBounds(t, tt, "Stage"))
		brand, _ := tt.Find("tau")
		title, _ := tt.Find("Nothing needs you")
		coral := catalogueRGBA(Ember.Color("state.attn"))
		// Thin focus edges and the glyph strokes are not fills. A solid
		// square of coral four pixels on a side is neither.
		for y := stage.Min.Y; y+4 <= stage.Max.Y; y++ {
			for x := stage.Min.X; x+4 <= stage.Max.X; x++ {
				box := image.Rect(x, y, x+4, y+4)
				if box.Overlaps(catalogueRect(brand)) || box.Overlaps(catalogueRect(title)) || img.RGBAAt(x, y) != coral {
					continue
				}
				if matchingPixels(img, box, coral) == 16 {
					t.Fatalf("coral fill outside the brand at %v", box)
				}
			}
		}
	}
	workspaceText(t, tt, "What do you want to work on?")
	check()
	workspaceClick(t, tt, "Home")
	workspaceText(t, tt, "Nothing needs you")
	check()
}
