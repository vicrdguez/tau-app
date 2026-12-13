package main

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// All lifecycle callbacks and client methods run on the UI thread. Keep
// activity and window focus separate: either can be lost first on Android.
type phoneActivity struct {
	foreground, focused, suspended bool
	available                      *ui.Signal[bool]
}

func newPhoneActivity() *phoneActivity {
	return &phoneActivity{foreground: true, focused: true, available: ui.NewSignal(true)}
}

func (a *phoneActivity) publish() { a.available.Set(a.foreground && a.focused && !a.suspended) }

func (a *phoneActivity) setForeground(on bool) { a.foreground = on; a.publish() }
func (a *phoneActivity) setFocused(on bool)    { a.focused = on; a.publish() }
func (a *phoneActivity) setSuspended(on bool)  { a.suspended = on; a.publish() }

func (a *phoneActivity) bindApp() func() {
	offActive := mygo.App.OnDidBecomeActive(func() { a.setForeground(true) })
	offInactive := mygo.App.OnDidResignActive(func() { a.setForeground(false) })
	offSleep := mygo.Power.OnSuspend(func() { a.setSuspended(true) })
	offWake := mygo.Power.OnResume(func() { a.setSuspended(false) })
	return func() {
		offActive()
		offInactive()
		offSleep()
		offWake()
	}
}

func (a *phoneActivity) bindWindow(w *mygo.Window) {
	w.OnFocus(func() { a.setFocused(true) })
	w.OnBlur(func() { a.setFocused(false) })
	a.setFocused(w.IsFocused())
}

func (a *app) followActivity(activity *phoneActivity) {
	// foreground is held false through the Reconnect commit, so a cached
	// stream cannot re-arm controls for even one frame on wake.
	ui.Watch(activity.available.Get, func(on, _ bool) {
		if a.client != nil {
			if on {
				a.client.Reconnect()
			} else {
				a.foreground.Set(false)
			}
			a.client.SetFocused(on)
		}
		a.foreground.Set(on)
	})
	ui.Watch(func() bool {
		if !a.foreground.Get() {
			return false
		}
		m := a.model.Get()
		return m.WriteReady() && m.InboxLive()
	}, func(ready, _ bool) { a.active.Set(ready) })
}
