package app

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

// Keep existing projects, changes and members in their drawn order while the
// list owns the cursor. New siblings go after the old ones; fresh labels and
// counts still show. If ownership becomes known, its group moves as a block
// with a head above its members, and the cursor stays on the same ref.
func freezeConvOrder(old, fresh []convItem) []convItem {
	if len(old) == 0 || slices.Equal(old, fresh) {
		return fresh
	}
	const unseen = 0
	rank := make(map[client.ConvRef]int, len(old))
	projects := make(map[client.ProjectID]int)
	for i, item := range old {
		rank[item.Ref] = i + 1
		if projects[item.Ref.Project] == unseen {
			projects[item.Ref.Project] = i + 1
		}
	}
	groups := make(map[client.ConvRef]int)
	for _, item := range fresh {
		r := rank[item.Ref]
		if item.Kind != projectHead && r != unseen && (groups[item.Root] == unseen || r < groups[item.Root]) {
			groups[item.Root] = r
		}
	}
	order := func(a, b int) int {
		if a == unseen {
			a = len(old) + 1
		}
		if b == unseen {
			b = len(old) + 1
		}
		return cmp.Compare(a, b)
	}
	next := slices.Clone(fresh)
	slices.SortStableFunc(next, func(a, b convItem) int {
		if a.Ref.Project != b.Ref.Project {
			if d := order(projects[a.Ref.Project], projects[b.Ref.Project]); d != 0 {
				return d
			}
			return cmp.Compare(a.Ref.Project, b.Ref.Project)
		}
		if a.Kind == projectHead || b.Kind == projectHead {
			return cmp.Compare(a.Kind, b.Kind)
		}
		if a.Root != b.Root {
			if d := order(groups[a.Root], groups[b.Root]); d != 0 {
				return d
			}
			return cmp.Compare(b.Root.ID, a.Root.ID)
		}
		if a.Kind != b.Kind {
			return cmp.Compare(a.Kind, b.Kind) // put the root ahead of its members
		}
		return order(rank[a.Ref], rank[b.Ref])
	})
	return next
}

func listCount(l convListing, mode convListMode) string {
	if !l.CountsReady {
		return "counting…"
	}
	if mode == homeRunning {
		return fmt.Sprintf("Running %d · in %s", l.Running, counted(l.RunningChanges, "change"))
	}
	return counted(l.InFlight, "change") + " in flight"
}

// conversationRow is the native row shared by Conversations and Home's
// Running group. Their suffix slots differ; hierarchy, marks and indentation
// do not. The shell owns the stop, surfaces and pointer/keyboard activation.
func conversationRow(a *App, item convItem, hidden bool, suffix func()) {
	inset := 12
	if item.Kind == member {
		inset += conversationIndent
	}
	fg := "fg.default"
	if item.Label.Muted || hidden {
		fg = "fg.muted"
	}
	state := item.State
	if item.Kind == changeHead {
		state = client.Idle
		if item.Counts.Running > 0 {
			state = client.Running
		} else if item.Counts.Failed > 0 {
			state = client.Failed
		}
	}
	mark, ink := "", "state.stale"
	switch {
	case hidden:
		mark, ink = "−", "fg.muted"
	case state == client.Running:
		mark = "▸"
	case state == client.Failed:
		mark, ink = "×", "state.blocked"
	}
	ui.Row().Style(style.Height(28), style.Align(style.Center), style.PaddingLeft(inset), style.PaddingRight(12), style.Gap(conversationGap)).Children(func() {
		placeSlot(a, mark, "ui.small", ink, conversationMark, false)
		ui.Row().Style(style.Align(style.Center), style.Grow(1), style.MinWidth(0), style.Gap(6), style.Overflow(style.Clip)).Children(func() {
			role := "ui"
			if item.Kind == changeHead {
				role = "ui.strong"
			}
			placeTextLine(a, item.Label.Text, role, fg)
			if item.Kind == changeHead {
				placeFixed(a, "· whole change", "ui.small", "fg.alt")
			}
		})
		if item.Kind == changeHead {
			placeFixed(a, changeCountText(item.Counts), "ui.small", "fg.alt")
		}
		suffix()
	})
}

func changeCountText(c changeCounts) string {
	switch {
	case c.Running > 0:
		return fmt.Sprintf("%d of %d running", c.Running, c.Total)
	case c.Waiting:
		return "waits on you"
	default:
		return counted(c.Total, "conversation")
	}
}

// changePeek adds context to the root's ordinary conversation peek.
func changePeek(a *App, item convItem) {
	if item.Kind == changeHead {
		c := item.Counts
		a.text(fmt.Sprintf("whole change · %s · %d running · %d failed", counted(c.Total, "conversation"), c.Running, c.Failed), "ui.small", "fg.alt")
	}
}

func counted(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}
