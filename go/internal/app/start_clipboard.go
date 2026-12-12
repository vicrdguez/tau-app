package app

import (
	"strings"

	"tau/go/internal/edit"
)

func (s *startPage) whyYankClipboard(a *App, r Run) string {
	if s.attempt.Get().id != "" {
		return "starting…"
	}
	f := s.field
	// The palette checks its saved origin while the float has focus. A
	// physical press, unlike that origin check, must belong to this editor.
	if r.Route.Kind != RouteStart || f == nil || f.mount == nil ||
		!r.Click && (a.Focus() != StageRegion || !f.mount.root.Focused()) {
		return "Start editor is not active"
	}
	v := f.Snapshot()
	if v.Mode == edit.Insert {
		return "return to Normal or Visual first"
	}
	if v.Text == "" {
		return "no Start text to yank"
	}
	return ""
}

func (s *startPage) yankClipboard(a *App, _ Run) {
	if a.Focus() != StageRegion {
		return
	}
	v := s.field.Snapshot()
	// The ModalField's range is already directed, half-open and in UTF-8
	// bytes. A linewise range excludes its final separator, just like yy.
	lo, hi := min(v.Selection.Anchor, v.Selection.Head), max(v.Selection.Anchor, v.Selection.Head)
	if v.Mode == edit.Normal {
		at := v.Selection.Head
		lo, hi = strings.LastIndexByte(v.Text[:at], '\n')+1, len(v.Text)
		if end := strings.IndexByte(v.Text[at:], '\n'); end >= 0 {
			hi = at + end
		}
	}
	text := v.Text[lo:hi]
	if v.Mode != edit.Visual {
		text += "\n"
	}
	if text != "" {
		a.ctx.WriteClipboard(text)
	}
}
