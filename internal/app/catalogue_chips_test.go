package app

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
)

func TestFK4ProjectDraftSaveHasOneBottomInvitationAndOneGroupInvitation(t *testing.T) {
	var a *App
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) {
		o.Initial = Route{Kind: RouteProject, Project: "render-core"}
		bottom := o.BottomRight
		o.BottomRight = func(app *App) { a = app; bottom(app) }
	})
	tt.Advance(160 * time.Millisecond)
	convBounds(t, tt, "base")
	a.SetTarget(StageRegion, Target{Project: "render-core", Option: client.OptionKey{Extension: "w1", Name: "base"}})
	tt.Frame()
	tt.Key(0, ui.KeyI)
	tt.Type("catalogue-branch")
	tt.Key(0, ui.KeyEnter)
	workspaceText(t, tt, "1 not saved")
	bottom := catalogueRect(convBounds(t, tt, "Bottom bar"))
	stage := catalogueRect(convBounds(t, tt, "Stage"))
	sidebar := catalogueRect(convBounds(t, tt, "Sidebar"))
	var inStage, inBottom, inSidebar int
	for _, n := range tt.AccessAll() {
		box := catalogueRect(n.Bounds)
		if n.Role != ui.RoleButton || box.Empty() {
			continue
		}
		switch {
		case n.Name == ":w save" && !n.Disabled && box.In(stage):
			inStage++
		case n.KeyShortcuts != "" && box.In(bottom):
			inBottom++
		case n.Name == ":w save" && !n.Disabled && box.In(bottom):
			inBottom++
		case (n.Name == "Tau Assistant" || n.Name == "New" || n.Name == "Find") && box.In(sidebar):
			inSidebar++
		}
	}
	if inStage != 1 || inBottom != 1 || inSidebar != 3 {
		t.Fatalf("with a real option draft: want one stage save, one bottom chip, three sidebar chips; got %d/%d/%d", inStage, inBottom, inSidebar)
	}
}

func TestFK3FK4MountedResolveAndChipBudget(t *testing.T) {
	km, err := keys.Load(design.Keymap)
	if err != nil {
		t.Fatalf("parse production keymap: %v", err)
	}
	for _, tc := range []struct {
		name     string
		route    Route
		context  keys.Context
		positive string
		chord    string
		command  keys.CommandID
	}{
		{"home", Route{Kind: RouteHome}, keys.List, "⏎", "<CR>", "list.open"},
		{"running conversation", Route{Kind: RouteConversation, Conversation: convFixtureRunning}, keys.Conversation, "␣cx", "<leader>cx", "conv.stop"},
		{"open decision", authorityRoute, keys.Decision, "␣ad", "<leader>ad", "auth.answer"},
		{"changed chart", Route{Kind: RouteMetrics}, keys.Chart, "␣mp", "<leader>mp", "chart.pin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = tc.route })
			tt.Advance(160 * time.Millisecond)
			if tc.context == keys.Chart {
				workspacePress(tt, ui.KeyJ, ui.KeyEnter)
				tt.Advance(80 * time.Millisecond)
				workspacePress(tt, ui.KeySpace, ui.KeyM, ui.KeyR)
				tt.Type("last hour")
				tt.Key(0, ui.KeyEnter)
				tt.Advance(80 * time.Millisecond)
				workspaceText(t, tt, "range last hour")
				workspaceText(t, tt, "update pin")
			}
			sidebar := catalogueRect(convBounds(t, tt, "Sidebar"))
			bottom := catalogueRect(convBounds(t, tt, "Bottom bar"))
			var stageKeys, bottomKeys, sideKeys []string
			for _, s := range tt.Texts() {
				// Count the invitations used by these normal-mode pages.
				// Composer footers and content text are not stage chips.
				if !strings.HasPrefix(s, "␣") && s != "⏎" && s != ":w" && s != "c" {
					continue
				}
				r := catalogueRect(convBounds(t, tt, s))
				if r.Empty() || !r.In(image.Rect(0, 0, 1280, 800)) {
					continue
				}
				switch {
				case r.In(sidebar):
					sideKeys = append(sideKeys, s)
				case r.In(bottom):
					bottomKeys = append(bottomKeys, s)
				default:
					stageKeys = append(stageKeys, s)
				}
			}
			wantSideKeys := []string{"␣oa", "␣cn", "␣."} // Tau Assistant, New, Find
			if !slices.Equal(sideKeys, wantSideKeys) || len(stageKeys) > 3 || len(bottomKeys) > 1 || !slices.Contains(stageKeys, tc.positive) {
				t.Fatalf("chip budgets (stage <= 3 incl %q, bottom <= 1, sidebar exactly %q in order): stage %q, bottom %q, sidebar %q; UI %q", tc.positive, wantSideKeys, stageKeys, bottomKeys, sideKeys, tt.Texts())
			}
			if !tt.HasExactText("NORMAL") || !catalogueRect(convBounds(t, tt, "NORMAL")).In(bottom) {
				t.Fatal("the bottom bar did not establish the painted Normal mode")
			}
			assertCatalogueKey(t, km, tc.context, keys.Normal, tc.chord, tc.command)
			tt.Key(ui.Ctrl, ui.KeyH)
			assertCatalogueKey(t, km, keys.Sidebar, keys.Normal, "<leader>oa", "open.assistant")
			assertCatalogueKey(t, km, keys.Sidebar, keys.Normal, "<leader>cn", "conv.new")
			assertCatalogueKey(t, km, keys.Sidebar, keys.Normal, "<leader>.", "find.object")
			for _, name := range []string{"Tau Assistant", "New", "Find"} {
				n, ok := tt.AccessByRole(ui.RoleButton, name)
				if !ok || n.Disabled || !catalogueRect(n.Bounds).In(sidebar) {
					t.Errorf("sidebar keys need a live invitation for %q on the sidebar: %+v", name, n)
				}
			}
		})
	}
}
