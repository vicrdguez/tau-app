package app

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/content"
)

// attachFilesBody fills a bounded zone supplied by the shell. Mount it once per
// review. Submit hands off just the selected candidates, in listing order; the
// shell owns cancellation, the capture job and its result. This view does no IO.
func attachFilesBody(rows []attachCandidate, submit func([]attachCandidate), cancel func()) {
	mountAttachFilesBody(rows, submit, cancel, func() bool { return false }, true)
}

func mountAttachFilesBody(rows []attachCandidate, submit func([]attachCandidate), cancel func(), locked func() bool, autofocus bool) {
	keys := make([]string, 0, len(rows))
	sizes := make(map[string]int64, len(rows))
	for _, row := range rows {
		keys = append(keys, row.name)
		sizes[row.name] = row.size
	}
	chosen := ui.NewSet[string]()
	if len(rows) <= attachMaxFiles {
		chosen.Replace(keys...)
	}

	type selection struct {
		count int
		bytes int64
	}
	total := ui.NewMemo(func() selection {
		keys := chosen.Keys()
		var size int64
		for _, key := range keys {
			size += min(sizes[key], math.MaxInt64-size)
		}
		return selection{count: len(keys), bytes: size}
	})
	overLimit := func() bool {
		s := total.Get()
		return s.count > attachMaxFiles || s.bytes > attachMaxBytes
	}
	canAttach := func() bool { return !locked() && total.Get().count > 0 && !overLimit() }

	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Gap(8)).
		OnShortcut(0, ui.KeyEscape, cancel).Children(func() {
		ui.Text(func() string {
			s := total.Get()
			return fmt.Sprintf("Selected %d of %d files · %s", s.count, len(rows), attachSizeText(s.bytes))
		})
		list := ui.List(rows, func(row attachCandidate) string { return row.name }, func(row attachCandidate, r ui.ListRow) {
			ui.Text(func() string {
				if r.Selected() {
					return "✓"
				}
				return ""
			}).Style(style.Width(16))
			ui.Text(attachDisplayName(row.name)).
				Style(style.Grow(1), style.MinWidth(0), style.NoWrap(true), style.Ellipsis("…"))
			ui.Text(attachSizeText(row.size)).Style(style.Shrink(0))
		}).SelectMany(chosen).RowLabel(func(row attachCandidate) string { return attachDisplayName(row.name) }).
			RowHeight(28).RowStyle(style.Of(style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(8), style.Padding(0, 8)))
		list.Label("Files to attach").Style(style.Grow(1), style.Basis(0), style.MinHeight(0))
		if autofocus {
			list.AutoFocus()
		}

		ui.Show(overLimit, func() {
			ui.Text("Select up to 128 files and 16 MiB.")
		})
		ui.Row().Style(style.Gap(8)).Children(func() {
			ui.Button("Select all").OnClick(func() { chosen.Replace(keys...) })
			ui.Button("Clear selection").OnClick(func() { chosen.Clear() })
			ui.Button("Attach selected").KeepFocus().Disabled(func() bool { return !canAttach() }).OnClick(func() {
				if !canAttach() {
					return
				}
				selected := make([]attachCandidate, 0, chosen.PeekLen())
				for _, row := range rows {
					if chosen.PeekHas(row.name) {
						selected = append(selected, row)
					}
				}
				submit(selected)
			})
			ui.Button("Cancel").OnClick(cancel)
		})
	})
}

func attachSizeText(bytes int64) string {
	switch {
	case bytes >= 1<<20:
		return fmt.Sprintf("%.2f MiB", float64(bytes)/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.2f KiB", float64(bytes)/(1<<10))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

// attachDisplayName is for presentation only. Selection and capture keep the
// original relative name.
func attachDisplayName(name string) string { return content.Escape(name) }
