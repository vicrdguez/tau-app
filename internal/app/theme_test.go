package app

import (
	"errors"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

func TestDefaultThemeAndSavedNames(t *testing.T) {
	if th := Variant("").UITheme(); !th.Dark || th.Background != style.Hex("#1e2829") || th.Font != "Iosevka Aile" {
		t.Errorf("zero variant should use tau-ink: %+v", th)
	}
	for _, tc := range []struct {
		value   any
		want    Variant
		invalid bool
	}{
		{nil, "tau-ink", false},
		{"tau-ink", "tau-ink", false},
		{"tau-paper", "tau-paper", false},
		{"ember", "ember", false},
		{"ink", "tau-ink", false},
		{"paper", "tau-paper", false},
		{"unknown", "tau-ink", true},
		{false, "tau-ink", true},
	} {
		values := map[string]any{}
		if tc.value != nil {
			values["theme"] = tc.value
		}
		prefs, problems := parsePreferences(values)
		if prefs.variant != tc.want || (len(problems) != 0) != tc.invalid {
			t.Errorf("theme %v loaded as %q with problems %v, want %q (invalid %v)", tc.value, prefs.variant, problems, tc.want, tc.invalid)
		}
	}
}

func TestInkAndPaper(t *testing.T) {
	for _, tc := range []struct {
		variant                  Variant
		dark                     bool
		page, ink, rule, current string
	}{
		{"tau-ink", true, "#1e2829", "#e6e2dc", "#3a4748", "#273233"},
		{"tau-paper", false, "#edeae6", "#293b3c", "#cac6bf", "#e3dfda"},
	} {
		th := tc.variant.UITheme()
		if th.Dark != tc.dark || th.Background != style.Hex(tc.page) || th.Text != style.Hex(tc.ink) ||
			th.Border != style.Hex(tc.rule) || th.SurfaceHover != style.Hex(tc.current) ||
			th.Font != "Iosevka Aile" {
			t.Errorf("%s window theme = %+v", tc.variant, th)
		}
		if tc.variant.Color("content.h1") == th.Accent || tc.variant.Color("text.failed") == tc.variant.Color("text.ok") {
			t.Errorf("%s lost the distinction between content and attention or failure and success", tc.variant)
		}
	}
}

func TestInkPaperSwitchPreservesDraftAndSavesAppearance(t *testing.T) {
	p, _, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EditSetting([]string{"theme"}, "ember-light"); err != nil {
		t.Fatal(err)
	}
	tt := startTester(t, p, func(e client.Env) *client.Client { return client.Demo(design.Fixture, e) })
	tt.Advance(150 * time.Millisecond)
	tt.Type("Unsent draft")
	tt.Key(0, ui.KeyEscape)
	cycle := func() {
		editorTypeKey(tt, 0, ui.KeySpace, " ", false)
		editorTypeKey(tt, 0, ui.KeyH, "h", false)
		editorTypeKey(tt, 0, ui.KeyT, "t", false)
	}
	check := func(want Variant) {
		t.Helper()
		tt.Frame()
		if got := loadCommandSettings(p); got.prefs.variant != want || len(got.problems) != 0 {
			t.Fatalf("reloaded %q (%v), want %s", got.prefs.variant, got.problems, want)
		}
		saved, err := p.Settings()
		if err != nil || saved.Values["theme"] != string(want) {
			t.Fatalf("saved theme = %v (%v), want %q", saved.Values["theme"], err, want)
		}
		img := tt.Image()
		if markdownInk(img, image.Rect(480, 180, 1040, 252), want, "fg.default") < 150 {
			t.Errorf("%s missing monochrome wordmark", want)
		}
		assertStartField(t, tt, "Unsent draft")
		field := convBounds(t, tt, startPlaceholder)
		if markdownInk(img, markdownPixelRect(field), want, "surface.raised") < 1000 {
			t.Errorf("%s did not repaint and preserve the mounted draft", want)
		}
	}
	cycle()
	check("tau-ink")
	clickShell(t, tt, "Switch to tau-paper")
	check("tau-paper")
	clickShell(t, tt, "Switch to tau-ink")
	check("tau-ink")
	cycle()
	check("tau-paper")
	for _, want := range []Variant{Ember, EmberSoft, EmberLight} {
		cycle()
		assertSavedAppearance(t, p, want)
	}
	cycle()
	check(Ink)
}

func assertSavedAppearance(t *testing.T, p local.Profile, want Variant) {
	t.Helper()
	got, err := p.Settings()
	if err != nil || got.Values["theme"] != string(want) {
		t.Fatalf("saved theme = %v (%v), want %q", got.Values["theme"], err, want)
	}
}

func TestAppearanceButtonKeepsInsertFocusAndIsInertUnderSettings(t *testing.T) {
	p, _, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	tt := startTester(t, p, func(e client.Env) *client.Client { return client.Demo(design.Fixture, e) })
	tt.Advance(150 * time.Millisecond)
	tt.Type("draft")
	tt.Key(0, ui.KeyLeft)
	clickShell(t, tt, "Switch to tau-paper")
	if !tt.Focused(startPrompt) || !tt.HasExactText("INSERT") {
		t.Fatal("appearance switch stole the editor's focus or mode")
	}
	tt.Type("!")
	assertStartField(t, tt, "draf!t")
	assertSavedAppearance(t, p, Paper)

	slot := convBounds(t, tt, "Switch to tau-ink")
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Cmd, ui.KeyComma)
	if !tt.Focused("Filter settings") {
		t.Fatal("Settings did not open from Normal")
	}
	tt.ClickAt(slot.Center())
	if !tt.Focused("Filter settings") {
		t.Fatal("header took focus from the open Settings modal")
	}
	assertSavedAppearance(t, p, Paper)
	tt.Type("theme")
	assertSettingsText(t, tt, "tau-paper")
}

func TestAppearanceButtonAppliesTargetWhenSettingsCannotBeSaved(t *testing.T) {
	p, file := diskCommandProfile(t)
	const valid = "theme = \"ember-soft\"\nmotion = false\n"
	writeSettingsSource(t, file, valid)
	tt, _, _ := workspaceTest(t, 1280, workspaceServer(t, foldWorkspace), workD, foldModel(), WorkspaceOptions{}, nil,
		func(o *ShellOptions) { InstallCommands(o, p) })
	const invalid = valid + "reading_width 760 # private\n"
	writeSettingsSource(t, file, invalid)
	clickShell(t, tt, "Switch to ember-light")
	assertSettingsText(t, tt, "line 3: invalid settings TOML · not saved, so this lasts until you quit")
	if _, ok := tt.AccessByRole(ui.RoleButton, "Switch to ember"); !ok {
		t.Fatal("failed save did not apply the new appearance for the session")
	}
	assertSettingsSource(t, file, invalid)
}

func TestEmberVariantsShareTypeAndUseTheirOwnTokens(t *testing.T) {
	for _, tc := range []struct {
		variant                                    Variant
		background, foreground, inputTint, comment string
		dark                                       bool
	}{
		{Ember, "#151412", "#d8d0c0", "#1d1e1d", "#999489", true},
		{EmberSoft, "#1c1b19", "#d8d0c0", "#232424", "#a19c92", true},
		{EmberLight, "#f0e8d8", "#282418", "#e1ddd1", "#5e5646", false},
	} {
		th := tc.variant.UITheme()
		if th.Background != style.Hex(tc.background) || th.Text != style.Hex(tc.foreground) || th.Dark != tc.dark {
			t.Errorf("%s: wrong native window palette: %+v", tc.variant, th)
		}
		if th.Font != "Iosevka Aile" || th.FontSize != 13 {
			t.Errorf("%s: native UI doesn't use the shared type scale: %s %g", tc.variant, th.Font, th.FontSize)
		}
		if got := tc.variant.Color("tint.input"); got != style.Hex(tc.inputTint) {
			t.Errorf("%s: tint.input = %v", tc.variant, got)
		}
		if got := tc.variant.Color("syntax.comment"); got != style.Hex(tc.comment) {
			t.Errorf("%s: syntax.comment = %v", tc.variant, got)
		}
	}
	for _, tc := range []struct {
		role string
		want TypeStyle
	}{
		{"title.page", TypeStyle{"Iosevka Aile", 24, 30, 300}},
		{"prose", TypeStyle{"Iosevka Aile", 14, 21, 400}},
		{"key", TypeStyle{"Iosevka", 11.5, 16, 500}},
		{"peek.h1", TypeStyle{"Iosevka Aile", 14, 20, 700}},
	} {
		if got := Type(tc.role); got != tc.want {
			t.Errorf("%s = %+v, want %+v", tc.role, got, tc.want)
		}
	}
}

func TestDesktopControlMetricsDoNotFollowPalette(t *testing.T) {
	for _, v := range append([]Variant{""}, settingsVariants...) {
		th := v.UITheme()
		if th.Radius != 4 || th.Space(1) != 4 || th.Font != "Iosevka Aile" || th.FontSize != 13 || th.FocusRingWidth != 1 {
			t.Errorf("%s: control metrics = radius %g, spacing %g, font %s %g, focus %g; want Ink's 4, 4, Iosevka Aile 13, 1",
				v, th.Radius, th.Space(1), th.Font, th.FontSize, th.FocusRingWidth)
		}
	}
}

func TestMotionHonorsAppAndDesktopSettings(t *testing.T) {
	for _, user := range []bool{false, true} {
		for _, desktop := range []bool{false, true} {
			if got := MotionEnabled(user, ui.Preferences{ReduceMotion: desktop}); got != (user && !desktop) {
				t.Errorf("app motion %t, Reduce Motion %t: motion %t", user, desktop, got)
			}
		}
	}
}

func TestRegisterFontsReportsAbsentAssets(t *testing.T) {
	t.Setenv("TAU_ASSETS", "")
	if err := RegisterFonts(); err == nil || !strings.Contains(err.Error(), "TAU_ASSETS") {
		t.Fatalf("missing TAU_ASSETS: %v", err)
	}
	dir := t.TempDir()
	t.Setenv("TAU_ASSETS", dir)
	if err := RegisterFonts(); !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), filepath.Join(dir, "fonts")+string(filepath.Separator)) {
		t.Fatalf("missing face: %v", err)
	}
}

func TestRegisterExternalFontFamilies(t *testing.T) {
	if os.Getenv("TAU_ASSETS") == "" {
		t.Skip("set TAU_ASSETS to the runtime asset bundle to check font registration")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	families := map[string]bool{}
	for _, f := range ui.FontFamilies() {
		families[f.Name] = f.Registered
	}
	for _, family := range []string{"Iosevka Aile", "Iosevka"} {
		if !families[family] {
			t.Errorf("%s was not registered from TAU_ASSETS", family)
		}
	}
}
