package app

import (
	"slices"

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
	var design []keys.Key
	if o.Design != "" {
		var err error
		design, err = keys.Parse(o.Design)
		if err != nil {
			panic(err)
		}
	}
	owner := ui.Untrack(func() *regionState {
		if o.Region == FloatRegion {
			// A leaving panel still paints, but will no longer own the keys.
			if m := a.panel.Peek().modal; m != nil {
				return m.region
			}
		}
		return a.region(o.Region)
	})
	resolve := func(drawn bool) (*regionState, Run, chipState) {
		catalog := a.catalog
		e := catalog.entries[id]
		c := chipState{label: e.Desc}
		if o.Label != "" {
			c.label = o.Label
		}
		if owner == nil {
			return nil, Run{}, c
		}
		s, active := owner, a.active()
		// Sidebar's + New and Find advertise global keys even while the
		// stage owns them. They never advertise another region's local keys.
		if s.region == SidebarRegion && active.region == StageRegion && slices.Contains(e.Contexts, keys.Global) {
			s = active
		}
		scope := s.scope.Get()
		activeBindings := catalog.keymap.ActiveBindings(scope.ctx, scope.mode)
		binding, live := chipBinding(e, activeBindings, scope, design)
		target := s.target.Get()
		if drawn {
			target = s.drawn
		}
		r := Run{Run: keys.Run{Command: id, Keys: binding.Design}, Route: a.page.Get().route, Target: target}
		h, why := a.available(s, r)
		c.key, c.spoken, c.why = keys.Display(binding.Sequence), keys.Spoken(binding.Sequence), why
		c.off = h != nil && why != ""
		c.onlyKey = keyboardOnly(r)
		c.lit = s == active && live && a.pending.Get() == "" && h != nil && why == ""
		c.solid = id == "auth.answer" && c.lit && scope.mode == keys.Normal
		return s, r, c
	}
	state := ui.NewMemo(func() chipState {
		_, _, c := resolve(false)
		return c
	})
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
			}).OnClick(func() {
			s, r, c := resolve(true)
			if !c.lit || c.onlyKey {
				return
			}
			r.Click = true
			a.dispatch(s, r)
		})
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
			sidebarIcon(a, sidebar.icon, sidebarIconSize).Style(style.TextColor(func() style.Color {
				if state.Get().lit && sidebarOn(a, sidebar.target) {
					return a.Color("fg.alt")
				}
				return a.Color("fg.muted")
			}))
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

func chipBinding(e keys.Entry, active []keys.Binding, scope keyScope, design []keys.Key) (keys.Binding, bool) {
	matches := func(b keys.Binding) bool {
		return b.Command == e.ID && (len(design) == 0 || slices.Equal(b.Design, design))
	}
	for _, b := range active {
		if matches(b) {
			return b, true
		}
	}
	for _, b := range e.Bindings {
		if b.Mode == scope.mode && matches(b) {
			return b, false
		}
	}
	for _, b := range e.Bindings {
		if matches(b) {
			return b, false
		}
	}
	return keys.Binding{}, false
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
