package main

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type historyControl struct{ canLoad, pending, done bool }

func conversationHistory(state func() historyControl, requested *ui.Signal[bool], load func(), atEnd func() bool, latest func()) {
	// mygo lets a scroller flush with the root's bottom draw behind the
	// bottom inset. Leave a fixed edge even when there are no read controls,
	// so the reader's viewport itself ends before a bar or keyboard.
	ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.MinHeight(1)).Children(func() {
		ui.Dynamic(func() {
			h := state()
			showDone, showLatest := h.done && requested.Get(), !atEnd()
			if !h.canLoad && !h.pending && !showDone && !showLatest {
				return
			}
			ui.Box().Style(line)
			ui.Row().Style(style.Width(style.Fill), style.Padding(0, gutter), style.Gap(8), style.Align(style.Center), style.MinHeight(48)).Children(func() {
				if h.canLoad || h.pending {
					label := "Older messages"
					if h.pending {
						label = "Loading history…"
					}
					phoneButton(label, func() { requested.Set(true); load() }).Disabled(h.pending).
						Children(func() { ui.Text(label).Style(metaText) })
				} else if showDone {
					ui.Text("All messages loaded").Style(metaText)
				}
				spacer()
				if showLatest {
					phoneButton("Jump to latest", latest).Children(func() {
						ui.Text("Jump to latest ↓").Style(metaText, style.TextColor(style.Palette.Accent))
					})
				}
			})
		})
	})
}
