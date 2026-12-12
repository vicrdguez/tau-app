package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/keys"
)

type panelContent struct {
	modal *modal
	which *keys.WhichKey
	owner *regionState // resolver scope for which-key
	page  *regionState // reveal is only valid on the page it opened on
	keep  Target
}

func (a *App) stopWhichTimer() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
}

func (a *App) refreshWhich(owner *regionState) {
	a.stopWhichTimer()
	now := a.ctx.Now()
	if table := a.resolver.WhichKey(now); table != nil && a.top.Peek() == nil {
		a.panel.Set(panelContent{which: table, owner: owner, page: a.page.Peek(), keep: a.pin})
		a.which.Set(true)
	} else {
		a.which.Set(false)
	}
	if at, ok := a.resolver.WhichKeyDeadline(); ok && at.After(now) {
		a.cancel = a.ctx.After(at.Sub(now), func() { a.refreshWhich(owner) })
	}
}

func (a *App) whichTitle(w *keys.WhichKey) {
	ui.Row().Style(style.Align(style.Center), style.Gap(10), style.Height(24)).Children(func() {
		label := keys.Display(w.Prefix) + " " + w.Label
		if strings.HasPrefix(w.Label, "◇ ") {
			label = strings.TrimPrefix(w.Label, "◇ ")
		}
		a.text(label, "float.title", "fg.default")
		if strings.HasPrefix(w.Label, "◇ ") {
			a.text("every command reads back what it sends before y", "ui.small", "fg.muted")
		}
	})
}

func (a *App) whichBody(p panelContent) {
	const column = 200
	ui.DynamicOn(func() int {
		return min(4, max(1, int((a.StageWidth()-2*floatSide-48)/column)))
	}, func(cols int) {
		entries := p.which.Entries // sorted by keys: groups first
		split := 0
		for split < len(entries) && entries[split].Group {
			split++
		}
		ui.Column().Style(style.PaddingX(24), style.PaddingY(4)).Children(func() {
			a.whichGrid(p, entries[:split], cols)
			if split > 0 && split < len(entries) {
				a.rule().Style(style.MarginY(6))
			}
			a.whichGrid(p, entries[split:], cols)
		})
	})
}

func (a *App) whichGrid(p panelContent, entries []keys.WhichEntry, cols int) {
	for i := 0; i < len(entries); i += cols {
		ui.Row().Children(func() {
			for _, e := range entries[i:min(i+cols, len(entries))] {
				why := ui.NewMemo(func() string {
					if e.Group {
						return ""
					}
					seq := append(append([]keys.Key(nil), p.which.Prefix...), e.Key)
					scope := p.owner.scope.Get()
					for _, b := range a.Keymap().ActiveBindings(scope.ctx, scope.mode) {
						if b.Command == e.Command && slices.Equal(b.Sequence, seq) {
							seq = b.Design
							break
						}
					}
					_, why := a.available(p.owner, Run{
						Run: keys.Run{Command: e.Command, Keys: seq}, Route: p.page.route, Target: p.keep,
					})
					return why
				})
				ui.Row().Style(style.Width(200), style.MinWidth(0), style.Height(26), style.Align(style.Center),
					style.PaddingRight(12), style.Gap(8)).Children(func() {
					ui.Text(keys.Display([]keys.Key{e.Key})).Style(Type("mono.small").Style(), style.Width(14),
						style.TextColor(func() style.Color {
							if e.Applies && why.Get() == "" {
								return a.Color("kind.literal")
							}
							return a.Color("fg.muted")
						}))
					role := "ui"
					if e.Group {
						role = "ui.strong"
					}
					ui.Text(func() string {
						if reason := why.Get(); reason != "" {
							return e.Desc + " · " + reason
						}
						return e.Desc
					}).Style(Type(role).Style(), style.SingleLine(true), style.MinWidth(0), style.TextColor(func() style.Color {
						switch {
						case !e.Applies || why.Get() != "":
							return a.Color("fg.muted")
						case e.Group:
							return a.Color("fg.default")
						default:
							return a.Color("fg.alt")
						}
					}))
				})
			}
		})
	}
}
