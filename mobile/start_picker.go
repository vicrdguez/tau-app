package main

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

type startPick uint8

const (
	startPickNone startPick = iota
	startPickProject
	startPickChoice
)

func (a *app) startPicker(pick *ui.Signal[startPick], project client.ProjectID, current func() startChoice,
	selectProject func(client.ProjectID), selectChoice func(startChoice)) {
	ctx := ui.Current()
	safe, size := ctx.SafeArea(), ctx.Size()
	owner := a.page.Peek()
	close := func() { pick.Set(startPickNone) }
	ids := a.model.SelectFunc(func(m *client.Model) []client.ProjectID {
		var ids []client.ProjectID
		for _, p := range m.Projects {
			ids = append(ids, p.ID)
		}
		return ids
	}, slices.Equal)
	projectStatus := a.model.Select(projectPickerStatus)
	choices := a.model.SelectFunc(func(m *client.Model) []startChoice {
		return startChoices(m, startProject(m, project))
	}, slices.Equal)
	ui.DialogFor(pick, func(kind startPick, panel ui.Element) {
		name := "Start with"
		if kind == startPickProject {
			name = "Choose project"
		}
		panel.Label(name).OverlayShortcut(0, ui.KeyBack, close).Style(
			style.Position(style.Absolute), style.Radius(18, 18, 0, 0), style.MinWidth(0), style.Padding(6, gutter, 10),
			style.Dynamic(func() style.Attr {
				in := safe.Get()
				n := len(choices.Get())
				if kind == startPickProject {
					n = len(ids.Get())
					if projectStatus.Get() != "" {
						n++
					}
				}
				return style.Of(style.Left(in.Left), style.Right(in.Right), style.Bottom(in.Bottom),
					style.Height(min(max(0, size.Get().Height-in.Top-in.Bottom), pickerChromeHeight+float32(max(1, min(n, 6)))*pickerRowHeight)))
			})).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.MinHeight(56), style.NoShrink(true)).Children(func() {
				titleText(name)
				spacer()
				workLink("Close", close)
			})
			ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Width(style.Fill)).Children(func() {
					if kind == startPickProject {
						ui.DynamicOn(projectStatus.Get, projectPickerNotice)
					}
					ui.Dynamic(func() {
						if kind == startPickProject {
							for i, id := range ids.Get() {
								pickerRow(i, string(id), func() bool { return id == project }, func() {
									if a.page.Peek() == owner && slices.Contains(ids.Peek(), id) {
										close()
										selectProject(id)
									}
								}, nil)
							}
							return
						}
						for i, c := range choices.Get() {
							pickerRow(i, c.label(), func() bool { return c == current() }, func() {
								if a.page.Peek() == owner && slices.Contains(choices.Peek(), c) {
									close()
									selectChoice(c)
								}
							}, nil)
						}
						if len(choices.Get()) == 0 {
							noticeText("No workflows or models available yet.")
						}
					})
				})
			})
		})
	})
}
