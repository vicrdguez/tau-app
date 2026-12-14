package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/keys"
)

// ChipOptions selects a region, an optional shorter action label and, for a
// command with several meanings, the specific key to show.
// By default a chip belongs to the stage and uses the first active binding.
type ChipOptions struct {
	Region Region
	Label  string
	Design string
}

type chipState struct {
	label, key, spoken, why  string
	lit, off, solid, onlyKey bool
}

// Chip renders and clicks a command from keys.Entries. A click uses the same
// target, applicability, handler and availability as the effective key.
func (a *App) Chip(id keys.CommandID, options ...ChipOptions) ui.Element {
	var o ChipOptions
	if len(options) != 0 {
		o = options[0]
	}
	return a.chip(id, o, nil)
}

// The sidebar uses the same command button with icon, caption, then key.
func (a *App) chip(id keys.CommandID, o ChipOptions, sidebar *sidebarAction) ui.Element {
	read, click := a.chipCommand(id, o)
	state := ui.NewMemo(read)
	block := ui.Row().Style(style.Align(style.Center), style.Gap(7), style.Shrink(0), style.Height(26),
		style.Radius(themeTokens.pillRadius),
		style.Dynamic(func() style.Attr {
			c := state.Get()
			switch {
			case c.solid:
				return style.Of(style.PaddingLeft(9), style.PaddingRight(10), style.Background(a.Color("state.attn")))
			case c.off:
				return style.Of(style.PaddingX(10), style.BorderWidth(1), style.BorderStyle(style.Dashed), style.BorderColor(a.Color("border.hairline")))
			case id == "auth.answer":
				return style.Of(style.PaddingLeft(8), style.PaddingRight(9), style.BorderWidth(1), style.BorderColor(a.Color("border.hairline")))
			}
			return style.Attr{}
		}))
	// A confirmation hint is text, not an accessible or pointer button.
	if !ui.Untrack(func() bool { return state.Get().onlyKey }) {
		block.Role(ui.RoleButton).Label(func() string { return state.Get().label }).Focusable().
			Disabled(func() bool { c := state.Get(); return !c.lit || c.onlyKey }).DimDisabled(false).
			Description(func() string {
				c := state.Get()
				if c.why != "" {
					return c.why
				}
				return c.spoken
			}).OnClick(click)
	}
	fg := func() style.Color {
		switch c := state.Get(); {
		case c.solid:
			return a.Color("surface.read")
		case c.lit:
			if sidebar != nil && sidebarOn(a, sidebar.target) {
				return a.Color("fg.default")
			}
			return a.Color("fg.alt")
		default:
			return a.Color("fg.muted")
		}
	}
	caption := func() ui.Element {
		role := "ui"
		if sidebar != nil {
			role = "sidebar.caption"
		} else if id == "readback.details" {
			role = "ui.small"
		}
		return ui.Text(func() string {
			c := state.Get()
			if c.off {
				return c.label + " · off"
			}
			return c.label
		}).Style(Type(role).Style(), style.TextColor(fg))
	}
	return block.Children(func() {
		ui.Show(func() bool { return id == "auth.answer" && !state.Get().off }, func() {
			ui.Text(func() string {
				if state.Get().solid {
					return "◆"
				}
				return "◇"
			}).Style(Type("ui.small").Style(), style.TextColor(fg)).AccessHidden(true)
		})
		if sidebar != nil {
			if sidebar.target.Place == RouteAssistant {
				ui.Box().Style(style.Size(sidebarIconSize), style.Shrink(0)).AccessHidden(true).Children(func() {
					assistantMark(a.theme.Get, sidebarIconSize, func() bool { return false })
				})
			} else {
				sidebarIcon(a, sidebar.icon, sidebarIconSize).Style(style.TextColor(func() style.Color {
					if state.Get().lit && sidebarOn(a, sidebar.target) {
						return a.Color("fg.alt")
					}
					return a.Color("fg.muted")
				}))
			}
			caption().Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).AccessHidden(true)
		}
		ui.Show(func() bool { c := state.Get(); return c.key != "" && !c.off }, func() {
			label := func() string { return state.Get().key }
			keyInk := func() style.Color {
				if state.Get().solid {
					return a.Color("surface.read")
				}
				if state.Get().lit {
					return a.Color("kind.literal")
				}
				return a.Color("fg.muted")
			}
			keyFill := func() style.Color {
				if o.Region == FloatRegion {
					return a.Color("surface.cursor.side")
				}
				if state.Get().solid {
					return style.RGBA(0, 0, 0, 0.16)
				}
				return a.Color("surface.bar")
			}
			keyCapsule(label, keyInk, keyFill).AccessHidden(func() bool { return !state.Get().onlyKey })
		})
		if sidebar == nil {
			caption()
		}
	})
}

func keyCapsule(label func() string, fg, bg func() style.Color) ui.Element {
	return ui.Row().Label(label).Style(style.Shrink(0), style.Align(style.Center), style.Gap(1),
		style.Height(18), style.PaddingX(5), style.Radius(themeTokens.pillRadius), style.Background(bg)).Children(func() {
		ui.DynamicOn(label, func(s string) {
			text := func(s string) {
				if s != "" {
					ui.Text(s).Style(Type("key").Style(), style.SingleLine(true), style.TextColor(fg))
				}
			}
			start := 0
			for i, key := range s {
				if key == '␣' || key == '⏎' {
					text(s[start:i])
					mark := string(key)
					ui.Icon(sidebarIcons()[mark]).Style(style.Size(9), style.Shrink(0), style.TextColor(fg))
					start = i + len(mark)
				}
			}
			text(s[start:])
		})
	})
}
