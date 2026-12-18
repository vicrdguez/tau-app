package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/attachfiles"
	"tau/internal/client"
	"tau/internal/content"
)

func attachmentButtons(enabled func() bool, pick func(attachfiles.Kind)) {
	for _, option := range []struct {
		kind attachfiles.Kind
		text string
	}{{attachfiles.File, "Attach file"}, {attachfiles.Folder, "Attach folder"}} {
		ui.Button(option.text).KeepFocus().Disabled(func() bool { return !enabled() }).OnClick(func() {
			if enabled() {
				pick(option.kind)
			}
		})
	}
}

// Start shares the picker/review with Conversation, not its composer layout.
func startAttachmentButtons(a *App, enabled func() bool, pick func(attachfiles.Kind)) {
	ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		for _, option := range []struct {
			kind attachfiles.Kind
			text string
		}{{attachfiles.File, "Attach file…"}, {attachfiles.Folder, "Attach folder…"}} {
			startButton(option.text, func() bool { return !enabled() }, func() { pick(option.kind) }).
				Style(style.Padding(3, 5)).Children(func() {
				ui.Text(option.text).Style(Type("ui.small").Style(), style.TextColor(func() style.Color {
					if enabled() {
						return a.Color("fg.default")
					}
					return a.Color("fg.muted")
				})).AccessHidden(true)
			})
		}
	})
}

func (u *AttachmentUI) draftRows(a *App, project func() client.ProjectID, refs func() []client.SnapshotRef,
	read func() ([]client.AttachmentSnapshot, error), enabled func() bool, remove func(int)) {
	rows := ui.NewMemoFunc(func() []client.SnapshotRef { return refs() }, nil)
	ui.Show(func() bool { return len(rows.Get()) != 0 }, func() {
		ui.Column().Style(style.MaxHeight(178), style.Overflow(style.Scroll), style.Gap(4), style.Shrink(0)).Children(func() {
			ui.Dynamic(func() {
				refs := rows.Get()
				p := ui.Untrack(project)
				files, _ := read()
				u.remember(files)
				for i, ref := range refs {
					m := u.medium(p, ref.ID)
					label := content.Escape(ref.Name)
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.MinWidth(0)).Children(func() {
						ui.DynamicOn(m.thumb.Get, func(b *ui.Bitmap) {
							if b != nil {
								ui.Image(b).Fit(ui.ScaleDown).Label(label).
									Style(style.Width(56), style.Height(36), style.Shrink(0))
							}
						})
						ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
							a.text(label, "ui.small", "fg.default").Style(style.NoWrap(true), style.Ellipsis("…"))
							if m.kind != 0 {
								a.text(attachSizeText(int64(len(m.data))), "mono.small", "fg.muted")
							}
						})
						ui.Button("Inspect").Label("Inspect " + label).OnClick(func() { u.open(p, ref, false) })
						ui.Button("Remove").Label("Remove " + label).KeepFocus().Disabled(func() bool { return !enabled() }).OnClick(func() {
							if enabled() {
								remove(i)
							}
						})
					})
				}
			})
		})
	})
}
