package app

import (
	"net/url"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/content"
	"tau/internal/keys"
)

const assistantTitle = "Tau Assistant"

func (a *App) assistantHeader(s *regionState) {
	assistantButton("Back", func() bool { return a.top.Get() != nil || a.hints.Get() != nil || a.pending.Get() != "" },
		func() { a.jump(Run{}, true) }).
		Description("Return to the previous workspace view").
		Style(style.Align(style.Center), style.Gap(8), style.Height(26), style.Shrink(0)).Children(func() {
		sidebarIcon(a, "back", 16)
		a.text("Back", "ui", "fg.alt").AccessHidden(true)
	})
	a.assistantHeaderDivider()
	ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Shrink(0)).Children(func() {
		ui.Icon(sidebarGlyph()).Style(style.Size(18), style.TextColor(a.paint("fg.default"))).AccessHidden(true)
		a.text(assistantTitle, "sidebar.brand", "fg.default").Style(style.SingleLine(true))
	})
	ui.Box().Style(style.Grow(1), style.MinWidth(0))
	if s.screen.Header != nil {
		s.screen.Header(a, s.route)
	}
	label := "Shared chat"
	if a.workspace != nil {
		if address, err := url.Parse(a.workspace.opts.ServerURL); err == nil && address.Host != "" {
			label += " · " + content.Escape(address.Host)
		}
	}
	ui.Row().Style(style.Align(style.Center), style.Gap(7), style.MinWidth(0)).Children(func() {
		sidebarIcon(a, "shared-chat", 16)
		a.text(label, "ui.small", "fg.muted").Style(style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
		const info = "About this shared chat"
		assistantButton(info, func() bool { return a.top.Get() != nil || a.hints.Get() != nil },
			func() { a.openAssistantInfo(label) }).Tooltip(info).
			Style(style.Size(24), style.Shrink(0), style.Align(style.Center), style.Justify(style.Center)).
			Children(func() { sidebarIcon(a, "info", 16) })
	})
	if a.commands.settings != nil {
		a.appearanceToggle()
	}
}

func (a *App) assistantHeaderDivider() {
	ui.Box().Style(style.Width(1), style.Height(16), style.Shrink(0), style.Background(a.paint("border.hairline")))
}

func (a *App) openAssistantInfo(server string) {
	a.Float(Float{Ctx: keys.Server, Title: server, Keep: a.Target(StageRegion),
		Body: func() {
			ui.Column().Style(style.PaddingX(24), style.PaddingY(8), style.Gap(8)).Children(func() {
				a.text("All paired devices share this chat and its model. The transcript is stored on the server; unsent drafts stay on this device.", "ui", "fg.default")
				a.text("Tau can edit files and run commands with the permissions of the server account.", "ui", "fg.default")
				a.text("The model provider receives messages and context needed to answer, subject to its own data policies.", "ui", "fg.default")
			})
		},
		Foot: func() {
			a.Chip("server.keys", ChipOptions{Region: FloatRegion, Design: "<Esc>", Label: "closes"}).Style(style.AlignSelf(style.End))
		},
	})
}
