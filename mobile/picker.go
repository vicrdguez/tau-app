package main

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

type pickerKind uint8

const (
	noPicker pickerKind = iota
	themePicker
	projectPicker
)

const (
	pickerRowHeight    = 52
	pickerChromeHeight = 76 // heading, padding and border outside the scroller
)

func (a *app) showPicker(kind pickerKind) {
	a.pickerError.Set("")
	a.picker.Set(kind)
}

func (a *app) pickers() {
	c := ui.Current()
	safe, size := c.SafeArea(), c.Size()
	projects := ui.NewMemoFunc(func() []client.ProjectID {
		var ids []client.ProjectID
		for _, p := range a.model.Get().Projects {
			ids = append(ids, p.ID)
		}
		return ids
	}, slices.Equal)
	projectStatus := a.model.Select(projectPickerStatus)
	ui.DialogFor(a.picker, func(kind pickerKind, panel ui.Element) {
		name := "Theme"
		if kind == projectPicker {
			name = "Choose project"
		}
		panel.Label(name).OverlayShortcut(0, ui.KeyBack, func() { a.picker.Set(noPicker) }).Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0),
			style.MinWidth(0), style.MaxWidth(style.Fill), style.Gap(0), style.Radius(18, 18, 0, 0),
			style.Dynamic(func() style.Attr {
				in := safe.Get()
				n := len(themeChoices)
				if kind == projectPicker {
					n = len(projects.Get())
					if projectStatus.Get() != "" {
						n++
					}
				}
				room := max(0, size.Get().Height-in.Top-10)
				return style.Of(style.Height(min(room, pickerChromeHeight+float32(min(n, 6))*pickerRowHeight+in.Bottom)),
					style.Padding(6, gutter+in.Right, 10+in.Bottom, gutter+in.Left))
			})).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.MinHeight(56), style.NoShrink(true), style.Align(style.Center)).Children(func() {
				titleText(name)
				spacer()
				phoneButton("Close", func() { a.picker.Set(noPicker) }).Children(func() { ui.Text("Close").Style(metaText) })
			})
			ui.DynamicOn(a.pickerError.Get, func(msg string) {
				if msg != "" {
					errorLine(msg)
				}
			})
			ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Width(style.Fill)).Children(func() {
					if kind == themePicker {
						for i, id := range themeChoices {
							t := phoneThemes[id]
							pickerRow(i, string(id), func() bool { return a.theme.Get() == id }, func() { a.chooseTheme(id) }, func() {
								ui.Box().Style(style.Width(26), style.Height(26), style.NoShrink(true), style.Radius(13),
									style.Background(t.Background), style.BorderWidth(1), style.BorderColor(style.Palette.BorderStrong),
									style.Align(style.Center), style.Justify(style.Center)).Children(func() {
									ui.Box().Style(style.Width(10), style.Height(10), style.Radius(5), style.Background(t.Accent))
								})
							})
						}
					} else {
						ui.DynamicOn(projectStatus.Get, projectPickerNotice)
						ui.Dynamic(func() {
							for i, id := range projects.Get() {
								pickerRow(i, string(id), func() bool { return a.project.Get() == id }, func() { a.chooseProject(id) }, nil)
							}
						})
					}
				})
			})
		})
	})
}

func projectPickerStatus(m *client.Model) string {
	return projectListStatus(m, "No projects available.")
}

func projectPickerNotice(status string) {
	if status != "" {
		noticeText(status)
	}
}

func pickerRow(index int, label string, active func() bool, choose, swatch func()) {
	if index != 0 {
		ui.Box().Style(line)
	}
	phoneButton(label, choose).AccessSelected(active).Style(style.Width(style.Fill), style.MinHeight(pickerRowHeight-1),
		style.Gap(12), style.Padding(0, 6), style.Justify(style.Start)).Children(func() {
		if swatch != nil {
			swatch()
		}
		ui.Text(label).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		ui.Text("✓").Style(metaText, style.FontSize(17), style.Opacity(func() float32 {
			if active() {
				return 1
			}
			return 0
		})).AccessHidden(true)
	})
}
