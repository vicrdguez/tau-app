package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/keys"
)

func TestNativePickerFreezesOrderAndKeepsSearchFocus(t *testing.T) {
	km, _, err := keys.Load(design.Keymap, nil)
	if err != nil {
		t.Fatal(err)
	}
	var chosen string
	rows := ui.NewSignal(&[]PickerRow{{ID: "a", Label: "Alpha"}, {ID: "b", Label: "Beta"}, {ID: "c", Label: "Gamma"}})
	tt := ui.NewTester(func() {
		Mount(ShellOptions{Keys: km, ReduceMotion: true, Initial: Route{Kind: RouteHome}, Pages: Pages{Home: Screen{Ctx: keys.List, View: func(a *App, _ Route) {
			f := ui.TextInput(ui.NewSignal("")).Label("Previous input")
			a.FocusInput(StageRegion, f)
			ui.Button("Pick a row").OnClick(func() {
				a.Pick(PickerOptions{Title: "Example picker", Label: "Filter rows", Noun: "row",
					Rows: func(q string) []PickerRow {
						return slices.DeleteFunc(slices.Clone(*rows.Get()), func(r PickerRow) bool { return !r.Matches(q) })
					},
					Choose: func(r PickerRow) { chosen = r.ID },
				})
			})
		}}}})
	}, 1000, 800)
	if err := tt.Focus("Previous input"); err != nil {
		t.Fatal(err)
	}
	clickShell(t, tt, "Pick a row")
	tt.Key(ui.Ctrl, ui.KeyJ)
	rows.Set(&[]PickerRow{{ID: "c", Label: "Gamma"}, {ID: "b", Label: "Beta"}, {ID: "a", Label: "Alpha"}})
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyJ)
	tt.Key(0, ui.KeyEnter)
	if chosen != "c" || !tt.Focused("Previous input") {
		t.Fatalf("selection or focus lost: %q %q", chosen, tt.Texts())
	}
	clickShell(t, tt, "Pick a row")
	tt.Type("Alp")
	clickShell(t, tt, "Alpha")
	if chosen != "a" {
		t.Fatalf("native row click chose %q", chosen)
	}
}
