package main

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
)

const gutter = 16

var (
	metaText           = style.Of(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
	line               = style.Of(style.Width(style.Fill), style.Height(1), style.NoShrink(true), style.Background(style.Palette.Border))
	wordmark           = loadWordmark("tau-wordmark.svg")
	wordmarkCoralDark  = loadWordmark("tau-wordmark-on-dark-coral.svg")
	wordmarkCoralLight = loadWordmark("tau-wordmark-on-light-coral.svg")
	sun                = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5"/><circle cx="12" cy="12" r="4" fill="none" stroke="currentColor" stroke-width="1.5"/></svg>`))
	moon               = ui.MustParseSVG([]byte(`<svg viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" d="M20.9 14.5A9 9 0 0 1 9.5 3.1a9 9 0 1 0 11.4 11.4Z"/></svg>`))
)

func loadWordmark(file string) *ui.SVG {
	data, err := design.Brand.ReadFile("brand/" + file)
	if err != nil {
		panic(err) // embedded build asset, not a device file
	}
	return ui.MustParseSVG(data)
}

// The mygo window root already lays ordinary content out inside the safe area
// (including the keyboard). Only overlays, such as the picker, inset manually.
// Put a keyboard-adjacent action in footer, not in the scrolling body.
func phoneScreen(header, body, footer func()) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		header()
		ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(12, gutter, 16), style.Gap(10)).Children(body)
		})
		if footer != nil {
			ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(12, gutter), style.Background(style.Palette.Background)).Children(footer)
		}
	})
}

func phoneBar(children func()) {
	ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.MinHeight(60),
		style.Padding(4, gutter), style.Gap(8), style.Align(style.Center)).Children(children)
}

func phoneButton(label string, action func()) ui.Element {
	return ui.ButtonBase().Label(label).Style(style.MinHeight(48), style.MinWidth(48), style.Radius(6),
		style.Gap(8), style.Hover(style.Background(style.Palette.SurfaceHover)),
		style.Pressed(style.Background(style.Palette.SurfacePressed))).OnClick(action)
}

func titleText(title string) {
	ui.Text(title).Role(ui.RoleHeading).Style(style.FontSize(24), style.FontWeight(style.Light))
}

func errorLine(text string) {
	ui.Text(text).Role(ui.RoleAlert).Style(style.FontSize(14), style.TextColor(style.Palette.Danger))
}

func noticeText(text string) {
	ui.Text(text).Style(metaText, style.Padding(0, 0, 8))
}

func spacer() { ui.Box().Style(style.Grow(1)) }
