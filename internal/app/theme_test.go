package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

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
		if th.Font != "Iosevka Etoile" || th.FontSize != 13 {
			t.Errorf("%s: native UI doesn't use the shared type scale: %s %g", tc.variant, th.Font, th.FontSize)
		}
		if got := tc.variant.Color("tint.input"); got != style.Hex(tc.inputTint) {
			t.Errorf("%s: tint.input = %v", tc.variant, got)
		}
		if got := tc.variant.Color("syntax.comment"); got != style.Hex(tc.comment) {
			t.Errorf("%s: syntax.comment = %v", tc.variant, got)
		}
	}
	if th := Variant("").UITheme(); th.Background != style.Hex("#151412") || !th.Dark {
		t.Errorf("zero variant should use Ember: %+v", th)
	}
	for _, tc := range []struct {
		role string
		want TypeStyle
	}{
		{"title.page", TypeStyle{"Iosevka Etoile", 24, 30, 700}},
		{"prose", TypeStyle{"Iosevka Etoile", 14, 21, 400}},
		{"key", TypeStyle{"Iosevka", 11.5, 16, 500}},
		{"peek.h1", TypeStyle{"Iosevka Etoile", 14, 20, 700}},
	} {
		if got := Type(tc.role); got != tc.want {
			t.Errorf("%s = %+v, want %+v", tc.role, got, tc.want)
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
	for _, family := range []string{"Iosevka Etoile", "Iosevka"} {
		if !families[family] {
			t.Errorf("%s was not registered from TAU_ASSETS", family)
		}
	}
}
