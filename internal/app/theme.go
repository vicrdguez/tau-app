package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
)

// Variant is the name persisted in settings.toml. The zero value uses tau-ink.
type Variant string

const (
	Ink        Variant = "tau-ink"
	Paper      Variant = "tau-paper"
	Ember      Variant = "ember"
	EmberSoft  Variant = "ember-soft"
	EmberLight Variant = "ember-light"

	defaultVariant = Ink
)

var settingsVariants = []Variant{Ink, Paper, Ember, EmberSoft, EmberLight}

func (v Variant) dark() bool     { return v != EmberLight && v != Paper }
func (v Variant) inkPaper() bool { return v == "" || v == Ink || v == Paper }

func (v Variant) font() string {
	if v.inkPaper() {
		return "Iosevka Aile"
	}
	return Type("ui").Family
}

func (v Variant) radius() float32 {
	if v.inkPaper() {
		return themeTokens.pillRadius
	}
	return themeTokens.surfaceRadius
}

func (a *App) inkPaper() bool         { return a.theme.Get().inkPaper() }
func (a *App) surfaceRadius() float32 { return a.theme.Get().radius() }

func (a *App) inkPaperStyle(attrs ...style.Attr) style.Attr {
	overrides := style.Of(attrs...)
	return style.Dynamic(func() style.Attr {
		if a.inkPaper() {
			return overrides
		}
		return style.Attr{}
	})
}

func (v Variant) titleWeight() style.Weight {
	if v.inkPaper() {
		return 300
	}
	return Type("title.page").Weight
}

func textStyle(role string, variant func() Variant) style.Attr {
	face := Type(role).Style()
	if role == "title.page" {
		return style.Of(face, style.FontWeight(func() style.Weight { return variant().titleWeight() }))
	}
	return face
}

// Color returns a named theme token, including tau aliases and syntax colours.
func (v Variant) Color(token string) style.Color {
	p := themeTokens.palettes[v]
	if p == nil {
		p = themeTokens.palettes[defaultVariant]
	}
	c, ok := p[token]
	if !ok {
		panic("unknown theme color: " + token)
	}
	return c
}

// UITheme supplies mygo's palette and control defaults. Install it with
// Context.SetTheme.
func (v Variant) UITheme() *ui.Theme {
	c := v.Color

	return &ui.Theme{
		Dark:           v.dark(),
		Background:     c("surface.read"),
		Surface:        c("surface.bar"),
		SurfaceHover:   c("surface.cursor.side"),
		SurfacePressed: c("surface.selection"),
		Border:         c("border.hairline"),
		BorderStrong:   c("border.strong"),
		Text:           c("fg.default"),
		TextMuted:      c("fg.muted"),
		Accent:         c("state.attn"),
		AccentHover:    c("state.attn"),
		AccentPressed:  c("state.attn"),
		AccentText:     c("surface.read"),
		InactiveAccent: c("fg.muted"),
		Danger:         c("state.blocked"),
		Warning:        c("kind.code"),
		Success:        c("state.ok"),
		Selection:      c("surface.selection"),
		Focus:          c("rule.focus"),
		FocusRingWidth: 1,
		Scrollbar:      c("rule.note_leader"),
		Radius:         v.radius(),
		Spacing:        themeTokens.spacing,
		Font:           v.font(),
		FontSize:       Type("ui").Size,
	}
}

// TypeStyle holds one role from the shared type scale. Size and Line are DIPs.
type TypeStyle struct {
	Family     string
	Size, Line float32
	Weight     style.Weight
}

func (t TypeStyle) Style() style.Attr {
	// Proportional text inherits the native theme's family, including when
	// measuring a row with Context.ShapeText. Fixed columns keep Iosevka.
	attrs := style.Of(style.FontSize(t.Size), style.LineHeight(t.Line/t.Size), style.FontWeight(t.Weight))
	if t.Family == Type("mono").Family {
		return style.Of(style.Font(t.Family), attrs)
	}
	return attrs
}

// Type returns the typography for a role such as "prose", "ui.small" or "peek.h1".
func Type(role string) TypeStyle {
	t, ok := themeTokens.types[role]
	if !ok {
		panic("unknown theme type role: " + role)
	}
	return t
}

// MotionEnabled applies the app's motion preference and the desktop's
// Reduce Motion setting to app-owned animations and timers.
func MotionEnabled(enabled bool, prefs ui.Preferences) bool {
	return enabled && !prefs.ReduceMotion
}

type tokenTable struct {
	palettes                           map[Variant]map[string]style.Color
	types                              map[string]TypeStyle
	surfaceRadius, pillRadius, spacing float32
}

var themeTokens = loadThemeTokens()

func loadThemeTokens() tokenTable {
	var raw struct {
		Variants map[Variant]map[string]json.RawMessage
		Type     map[string][4]json.RawMessage
		Space    map[string]float32
		Radius   struct{ Surface, Pill float32 }
		Tau      struct {
			Aliases map[string]string
			Type    map[string][4]json.RawMessage
		}
	}
	decodeToken(design.Tokens, &raw)

	palettes := make(map[Variant]map[string]style.Color, len(settingsVariants))
	for _, variant := range settingsVariants {
		colors := make(map[string]style.Color)
		for group, data := range raw.Variants[variant] {
			if group == "syntax" {
				var syntax map[string]struct{ Color string }
				decodeToken(data, &syntax)
				for name, token := range syntax {
					colors[group+"."+name] = style.Hex(token.Color)
				}
			} else {
				var entries map[string]string
				decodeToken(data, &entries)
				for name, hex := range entries {
					colors[group+"."+name] = style.Hex(hex)
				}
			}
		}
		for alias, token := range raw.Tau.Aliases {
			color, ok := colors[token]
			if !ok {
				panic("unknown theme alias target: " + token)
			}
			colors[alias] = color
		}
		palettes[variant] = colors
	}

	types := make(map[string]TypeStyle)
	for _, entries := range []map[string][4]json.RawMessage{raw.Type, raw.Tau.Type} {
		for name, fields := range entries {
			var t TypeStyle
			for i, field := range []any{&t.Family, &t.Size, &t.Line, &t.Weight} {
				decodeToken(fields[i], field)
			}
			types[name] = t
		}
	}
	return tokenTable{
		palettes: palettes, types: types, spacing: raw.Space["2"],
		surfaceRadius: raw.Radius.Surface, pillRadius: raw.Radius.Pill,
	}
}

func decodeToken(data []byte, dst any) {
	if err := json.Unmarshal(data, dst); err != nil {
		panic(fmt.Errorf("design/tokens.json: %w", err))
	}
}

// tau-ink and tau-paper use the single-colour versions of tau's existing marks.
func brandSVG(name string) func() *ui.SVG {
	return sync.OnceValue(func() *ui.SVG {
		raw, err := design.Brand.ReadFile("brand/" + name + ".svg")
		if err != nil {
			panic(err)
		}
		return ui.MustParseSVG(raw)
	})
}

var (
	sidebarAvatar = brandSVG("tau-icon-small-coral")
	sidebarGlyph  = brandSVG("tau-mark-small")
	wordmark      = brandSVG("tau-wordmark")
	wordmarkDark  = brandSVG("tau-wordmark-on-dark-coral")
	wordmarkLight = brandSVG("tau-wordmark-on-light-coral")
)

func (a *App) wordmark() ui.Element {
	w, h := wordmark().Size()
	return ui.Box().Style(style.Size(44*w/h, 44)).Role(ui.RoleImage).Label("tau").Children(func() {
		ui.DynamicOn(a.theme.Get, func(v Variant) {
			switch {
			case v.inkPaper():
				ui.Icon(wordmark()).Style(style.Size(style.Percent(100)), style.TextColor(v.Color("fg.default")))
			case v.dark():
				ui.Image(wordmarkDark()).Style(style.Size(style.Percent(100)))
			default:
				ui.Image(wordmarkLight()).Style(style.Size(style.Percent(100)))
			}
		})
	})
}

// RegisterFonts loads the Nix-packaged faces from $TAU_ASSETS/fonts.
// Call it before mounting a window. Missing or unreadable faces are errors;
// mygo keeps the registered bytes for the life of the process.
func RegisterFonts() error {
	dir := os.Getenv("TAU_ASSETS")
	if dir == "" {
		return fmt.Errorf("TAU_ASSETS is not set; it must name the tau runtime asset directory")
	}
	for _, group := range []struct {
		family, prefix string
		faces          []string
	}{
		{Type("prose").Family, "IosevkaEtoile", []string{"Regular", "Italic", "SemiBold", "SemiBoldItalic", "Bold", "BoldItalic"}},
		{Ink.font(), "IosevkaAile", []string{"Light", "Regular", "Italic", "SemiBold", "SemiBoldItalic", "Bold", "BoldItalic"}},
		{Type("mono").Family, "Iosevka", []string{"Regular", "Italic", "Medium", "SemiBold", "Bold"}},
	} {
		for _, face := range group.faces {
			path := filepath.Join(dir, "fonts", group.prefix+"-"+face+".ttf")
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if err := ui.RegisterFont(data, group.family); err != nil {
				return fmt.Errorf("register %s: %w", path, err)
			}
		}
	}
	return nil
}
