package app

import (
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/conversations"
)

func (r placeRow) homeModelSlot() bool {
	return r.key.group == runningSection && r.kind == placeConversation &&
		r.state == client.Running && r.change.Kind != conversations.ChangeHead
}

// Follow the native viewport, not the cursor or the rows mounted for overscan.
// TrackScroll observes wheel, scrollbar and programmatic scroll alike without
// replacing the list's scrolling behavior.
func (v *placeView) watchHomeModels(a *App, grid func() placeGrid) {
	c, list, items := v.owner.Client, v.list, v.items
	scroll := ui.NewScrollState()
	list.TrackScroll(scroll)
	size, window := list.Size(), a.ctx.WindowActive()
	available := a.Model.Select((*client.Model).HomeModelProbesAvailable)
	active := func() bool {
		return available.Get() && window.Get() && size.Get().Height > 0 && grid().model
	}
	changed := true
	check := ui.OnFrame(func(ui.Frame) bool {
		// Frame callbacks run before layout. Let a newly dirtied viewport
		// finish that frame, then read its half-open range on the next one.
		if changed {
			changed = false
			return true
		}
		var refs []client.ConvRef
		if active() {
			rows := items.Peek()
			first, last := list.Visible()
			for i := first; i < min(last, len(rows)); i++ {
				r := rows[i]
				if r.homeModelSlot() {
					refs = append(refs, r.conv)
				}
			}
		}
		c.WatchHomeModels(refs)
		return false
	})
	ui.Effect(func() {
		if active() {
			items.Get()
			scroll.Y()
			changed = true
			check.Start()
		}
	})
	ui.Watch(active, func(on, _ bool) {
		if !on {
			// An inactive window may not paint another frame.
			a.ctx.Post(func() {
				if !active() {
					c.WatchHomeModels(nil)
				}
			})
		}
	})
	ui.OnCleanup(func() { a.ctx.Post(func() { c.WatchHomeModels(nil) }) })
}
