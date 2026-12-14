package app

import (
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/edit"
	"tau/internal/local"
)

func requireAppearanceFonts(t *testing.T) {
	t.Helper()
	if os.Getenv("TAU_ASSETS") == "" {
		t.Skip("requires the runtime bundle for actual Aile geometry")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
}

func mountEditorFloatAppearance(t *testing.T, v Variant, width float32, route Route) (*ui.Tester, *App, local.Profile) {
	t.Helper()
	p, _, epoch, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EditSetting([]string{"theme"}, string(v)); err != nil {
		t.Fatal(err)
	}
	if err := p.EditSetting([]string{"motion"}, false); err != nil {
		t.Fatal(err)
	}
	var app *App
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: p, demoEpoch: epoch, Dial: func(e client.Env) *client.Client {
			return client.Demo(design.Fixture, e)
		}, Paired: func(s PairedSession) ShellOptions {
			o := workspaceMount(s)
			o.Initial = route
			bottom := o.BottomRight
			o.BottomRight = func(a *App) {
				app = a
				bottom(a)
			}
			return o
		}})
	}, width, 800)
	t.Cleanup(tt.Close)
	tt.Advance(160 * time.Millisecond)
	return tt, app, p
}

func TestMountedComposerAppearanceKeepsWrappedDraft(t *testing.T) {
	requireAppearanceFonts(t)
	// One long logical line of uneven glyph widths, followed by enough text
	// to overflow the actual Composer viewport. Offsets below are ASCII.
	const paragraph = "Wide letters and thin punctuation: which window will fit all the words? " +
		"A second clause with wildly different widths, from WWW to lil, carries the same draft forward. " +
		"This last phrase is still on the original logical line."
	const clickAt = 130
	draft := paragraph + strings.Repeat("\nAnother line below the fold.", 12)
	mount := func(t *testing.T, v Variant) (*ui.Tester, *App, local.Profile) {
		t.Helper()
		tt, app, p := mountEditorFloatAppearance(t, v, 720, Route{Kind: RouteConversation, Conversation: convFixtureRunning})
		tt.Key(0, ui.KeyI)
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(draft)
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Key(0, ui.KeyLeft)
		return tt, app, p
	}
	layout := func(t *testing.T, tt *ui.Tester) []ui.Rect {
		t.Helper()
		field := focusedAppearanceField(t, tt, "Composer", draft)
		boxes := []ui.Rect{field.Bounds}
		// Read the native glyph geometry at each word start, so a shifted
		// wrap boundary can't pass on the strength of the outer box alone.
		for i := range paragraph {
			if i == 0 || paragraph[i-1] == ' ' {
				boxes = append(boxes, composerGlyph(t, tt, i))
			}
		}
		return boxes
	}
	live, app, p := mount(t, Ink)
	ink := layout(t, live)
	if ink[1].Y >= ink[len(ink)-1].Y {
		t.Fatal("the first logical line did not wrap")
	}
	glyph := composerGlyph(t, live, clickAt)
	live.ClickAt(ui.Point{X: glyph.X + 1, Y: glyph.Center().Y})
	for range 4 {
		live.Key(ui.Shift, ui.KeyLeft)
	}
	wantSelection := ui.TextInputSelection{Range: ui.TextInputRange{Start: clickAt - 4, End: clickAt}, Reversed: true}
	if got := live.TextInputState().Client.Selection(); got != wantSelection {
		t.Fatalf("mouse placement and keyboard extension = %+v, want %+v", got, wantSelection)
	}
	live.Scroll(ink[0].Center(), 0, 24)
	scrolled := layout(t, live)
	if scrolled[len(scrolled)-1].Y >= ink[len(ink)-1].Y {
		t.Fatal("wheel did not move the wrapped draft")
	}
	caret := live.TextInputState().Caret
	for _, v := range []Variant{Ink, Ember, Ink, Paper, EmberSoft, EmberLight} {
		// Drive the same live palette boundary as Settings without moving
		// focus out of Insert to operate that surface.
		app.SetVariant(v)
		live.Frame()
		compareAppearanceBoxes(t, v, layout(t, live), scrolled)
		input := live.TextInputState()
		if input.NoInputMethod || input.Client.Selection() != wantSelection || input.Caret != caret {
			t.Fatalf("%s changed the native Insert selection/caret: %+v at %v, want %+v at %v", v, input.Client.Selection(), input.Caret, wantSelection, caret)
		}
		field := catalogueRect(scrolled[0]).Inset(2)
		paint := live.Image()
		assertAppearancePaint(t, paint, field, v, "surface.raised", 100)
		assertAppearancePaint(t, paint, field, v, "fg.default", 20)
		assertAppearancePaint(t, paint, field, v, "surface.selection", 10)
		assertAppearancePaint(t, paint, image.Rect(int(caret.X)-1, int(caret.Y), int(caret.X)+2, int(caret.Y+caret.H)), v, "state.attn", 6)
	}
	server, paired, err := p.Current()
	if err != nil || !paired {
		t.Fatalf("reload paired profile: paired=%t, err=%v", paired, err)
	}
	saved := LoadConversationDrafts(server.ComposerDraftsFile()).forRef(convFixtureRunning).Peek()
	if want := (edit.Selection{Anchor: clickAt, Head: clickAt - 4}); saved.Text != draft || saved.Selection != want {
		t.Fatalf("saved draft or selection changed: %+v, want original draft with selection %+v", saved, want)
	}
	live.Type("!")
	focusedAppearanceField(t, live, "Composer", draft[:clickAt-4]+"!"+draft[clickAt:])
	live.Close()

	for _, v := range []Variant{Paper, Ember, EmberSoft, EmberLight} {
		t.Run("cold/"+string(v), func(t *testing.T) {
			tt, _, _ := mount(t, v)
			boxes := layout(t, tt)
			compareAppearanceBoxes(t, v, boxes, ink)
			assertAppearancePaint(t, tt.Image(), catalogueRect(boxes[0]).Inset(2), v, "surface.raised", 100)
		})
	}
}

func TestMountedSettingsAppearanceKeepsFloatAndFilter(t *testing.T) {
	requireAppearanceFonts(t)
	mount := func(t *testing.T, v Variant) (*ui.Tester, local.Profile) {
		t.Helper()
		tt, app, p := mountEditorFloatAppearance(t, v, 1280, Route{Kind: RouteHome})
		if app.StageWidth() >= 1280 {
			t.Fatal("this probe requires the docked stage inset")
		}
		tt.Key(ui.Cmd, ui.KeyComma)
		tt.Type("theme")
		tt.Key(ui.Shift, ui.KeyLeft)
		return tt, p
	}
	layout := func(t *testing.T, tt *ui.Tester) []ui.Rect {
		t.Helper()
		row, ok := tt.AccessByRole(ui.RoleButton, "theme")
		if !ok || row.Disabled || row.Bounds.H < 1 {
			t.Fatalf("theme row is not actionable: %+v", row)
		}
		return []ui.Rect{convBounds(t, tt, "Settings"), row.Bounds,
			focusedAppearanceField(t, tt, "Filter settings", "theme").Bounds, convBounds(t, tt, "back")}
	}
	live, p := mount(t, Ink)
	ink := layout(t, live)
	caret := live.TextInputState().Caret
	check := func(t *testing.T, tt *ui.Tester, v Variant) {
		t.Helper()
		boxes := layout(t, tt)
		compareAppearanceBoxes(t, v, boxes, ink)
		input := tt.TextInputState()
		if input.Start != 4 || input.End != 5 || input.Caret != caret {
			t.Fatalf("%s changed the filter selection/caret: %d..%d at %v, want 4..5 at %v", v, input.Start, input.End, input.Caret, caret)
		}
		paint := tt.Image()
		// Use the divider at the full content inset, not the float corners.
		title, row, filter := boxes[0], boxes[1], boxes[2]
		x, y := int(filter.X)+5, int(filter.Y)-9
		assertAppearancePaint(t, paint, image.Rect(x, y, x+60, y+1), v, "border.hairline", 60)
		assertAppearancePaint(t, paint, image.Rect(x, y-3, x+60, y-2), v, "surface.raised", 60)
		assertAppearancePaint(t, paint, catalogueRect(title), v, "fg.default", 10)
		assertAppearancePaint(t, paint, catalogueRect(row), v, "surface.cursor.side", 100)
		assertAppearancePaint(t, paint, catalogueRect(filter), v, "surface.selection", 10)
		if !tt.HasExactText(string(v)) {
			t.Errorf("theme row did not display %s", v)
		}
	}
	check(t, live, Ink)
	for _, v := range []Variant{Paper, Ember, EmberSoft, EmberLight, Ink} {
		if v == Ember {
			// Keep the pointer in the row's right padding. The action must
			// still hit the row, and not steal the filter's text selection.
			row := ink[1]
			live.ClickAt(ui.Point{X: row.X + row.W - 8, Y: row.Center().Y})
		} else {
			live.Key(0, ui.KeyRight)
		}
		assertSavedAppearance(t, p, v)
		check(t, live, v)
	}
	live.Type("x")
	focusedAppearanceField(t, live, "Filter settings", "themx")
	live.Key(0, ui.KeyEscape)
	if _, ok := live.AccessByRole(ui.RoleTextField, "Filter settings"); ok {
		t.Fatal("Escape left the Settings float open")
	}
	live.Close()

	for _, v := range []Variant{Paper, Ember, EmberSoft, EmberLight} {
		t.Run("cold/"+string(v), func(t *testing.T) {
			tt, _ := mount(t, v)
			check(t, tt, v)
		})
	}
}

func focusedAppearanceField(t *testing.T, tt *ui.Tester, name, value string) ui.AccessInfo {
	t.Helper()
	field, ok := tt.AccessByRole(ui.RoleTextField, name)
	if !ok || !field.Focused || field.Offscreen || field.Value != value || !tt.TextInputState().Active {
		t.Fatalf("want focused %s with draft %q, got %+v", name, value, field)
	}
	return field
}

func composerGlyph(t *testing.T, tt *ui.Tester, at int) ui.Rect {
	t.Helper()
	span := ui.TextInputRange{Start: at, End: at + 1}
	r, got, ok := tt.TextInputState().Client.BoundsForRange(span)
	if !ok || got != span || r.H <= 0 {
		t.Fatalf("missing native geometry at %d: %v (%v, %t)", at, r, got, ok)
	}
	return ui.Rect{X: float32(r.X), Y: float32(r.Y), W: float32(r.W), H: float32(r.H)}
}

func compareAppearanceBoxes(t *testing.T, v Variant, got, want []ui.Rect) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s got %d geometry checkpoints, want %d", v, len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s geometry at checkpoint %d = %v, want Ink %v", v, i, got[i], want[i])
		}
	}
}

func assertAppearancePaint(t *testing.T, img *image.RGBA, area image.Rectangle, v Variant, token string, minPixels int) {
	t.Helper()
	if n := matchingPixels(img, area, catalogueRGBA(v.Color(token))); n < minPixels {
		t.Errorf("%s paint in %v: %d %s pixels, want at least %d", v, area, n, token, minPixels)
	}
}
