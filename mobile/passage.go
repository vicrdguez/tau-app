package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"tau/internal/client"
	"tau/internal/content"
)

func (p *decisionReader) passage(b *decisionBasis, block decisionPassage, number int, note *ui.Memo[string]) {
	selecting := func() bool { return p.choosing.Get() && p.canEdit() }
	quote := b.quote(block.target)
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0)).Children(func() {
		// Keep the geometry identical in and out of note mode. The hit layer
		// appears only in note mode; scrolling still belongs to phoneScreen.
		ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(48), style.Radius(6),
			style.Padding(8, 10), style.BorderWidth(1), style.BorderColor(func() style.Color {
				if selecting() {
					return style.Palette.BorderStrong
				}
				return style.Color{}
			}), style.Background(func() style.Color {
				if note.Get() != "" {
					return style.Palette.Selection
				}
				return style.Color{}
			})).Children(func() {
			// Do not clip a selectable block. Use the shared display preparation
			// for normal blocks; exceptionally long ones render as literal text.
			if block.inline.id != "" {
				p.inlineFigure(block.inline, selecting)
			} else if _, omitted := content.Clip(quote); omitted == 0 {
				markdown.View(content.Prepare(quote), &markdown.Options{
					Extensions: content.MarkdownExtensions, WrapCode: true, ShareSelection: true,
					// No automatic image loader. OnLink replaces mygo's URL
					// opener; only figures parsed from this block are actionable.
					OnLink: func(source string) {
						if id, ok := client.ParseAttachmentSource(source); ok {
							for _, f := range block.figures {
								if f.id == id {
									p.figure.Set(f)
									return
								}
							}
						}
					},
				}).Style(style.MinWidth(0))
			} else {
				ui.Text(noteProse(quote)).Style(style.FontSize(16), style.Width(style.Fill))
			}
			ui.Show(selecting, func() {
				phoneButton(fmt.Sprintf("Add note to block %d", number), func() { p.editNote(b, block.target, note.Peek()) }).
					Description(content.Plain(strings.Join(strings.Fields(quote), " "))).
					Style(style.Position(style.Absolute), style.Top(0), style.Right(0), style.Bottom(0), style.Left(0))
			})
		})
		p.savedNote(b, block.target, number, note)
		for _, f := range block.figures {
			if f.id == block.inline.id {
				continue // the picture itself is the action
			}
			phoneButton("Inspect figure: "+f.label, func() { p.figure.Set(f) }).Style(
				style.Width(style.Fill), style.Padding(4, 10), style.Justify(style.Start), style.Background(style.Palette.Surface),
			).Children(func() {
				ui.Text("Inspect figure: "+f.label).Style(style.FontSize(14), style.TextColor(style.Palette.Accent), style.MinWidth(0), style.MaxLines(2))
			})
		}
	})
}
