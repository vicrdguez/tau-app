package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/content"
)

func chooseAttachmentPath(kind attachFileKind) (string, error) {
	title := "Choose a file"
	if kind == attachFolder {
		title = "Choose a folder"
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title: title, Directory: kind == attachFolder, ButtonLabel: "Review", ShowHiddenFiles: true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

type attachmentPick struct {
	kind   attachFileKind
	accept func([]attachSnapshot) error
}

// The review opens on the initiating click. Chooser, scan and copy results
// fill that same panel; none opens a new panel or takes the keyboard.
func mountAttachmentReview(choose func(attachFileKind) (string, error)) func(attachFileKind, func([]attachSnapshot) error) {
	ctx := ui.Current()
	open := ui.NewSignal(false)
	var pick attachmentPick
	ui.DialogBase(open, func(back, panel ui.Element) {
		job := pick
		live := true
		ui.OnCleanup(func() { live = false })
		post := func(f func()) {
			ctx.Post(func() {
				if live && open.Peek() {
					f()
				}
			})
		}
		close := func() { open.Set(false) }
		rows := ui.NewSignalFunc[[]attachCandidate](nil, nil)
		status := ui.NewSignal("Choose a path on this device…")
		locked := ui.NewSignal(false)
		go func() {
			path, err := choose(job.kind)
			var found []attachCandidate
			if err == nil && path != "" {
				found, err = scanAttachFiles(path, job.kind)
			}
			post(func() {
				switch {
				case err != nil:
					status.Set(content.Escape(err.Error()))
				case path == "":
					status.Set("No file selected.")
				default:
					status.Set("")
					rows.Set(found)
				}
			})
		}()
		back.Style(style.Padding(16), style.Background(style.RGBA(0, 0, 0, .5)))
		panel.Label("Review attachments").Style(
			style.Width(style.Percent(100)), style.MaxWidth(880), style.Height(style.Percent(100)),
			style.Padding(16), style.Gap(8), style.Background(style.Palette.Background)).
			Children(func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Text("Review attachments").Style(Type("ui").Style(), style.Grow(1))
					ui.Button("Close attachment review").OnClick(close).AutoFocus()
				})
				ui.Show(func() bool { return status.Get() != "" }, func() { ui.Text(status.Get) })
				ui.Show(func() bool { return len(rows.Get()) != 0 }, func() {
					mountAttachFilesBody(rows.Peek(), func(chosen []attachCandidate) {
						locked.Set(true)
						status.Set("Copying selected files…")
						go func() {
							files, err := captureAttachFiles(chosen)
							post(func() {
								if err == nil {
									err = job.accept(files)
								}
								if err != nil {
									locked.Set(false)
									status.Set(content.Escape(err.Error()))
									return
								}
								status.Set("Copied to this draft.")
							})
						}()
					}, close, locked.Get, false)
				})
			})
	})
	return func(kind attachFileKind, accept func([]attachSnapshot) error) {
		if !open.Peek() {
			pick = attachmentPick{kind, accept}
			open.Set(true)
		}
	}
}
