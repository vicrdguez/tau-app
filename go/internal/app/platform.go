package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

// OpenLiveProfile selects the native profile, honoring local's directory
// overrides. It does not access the Keychain.
func OpenLiveProfile(dir string) (local.Profile, error) {
	return local.Open(dir, keychainTokens{})
}

// PlatformHooks are the window-lifetime subscriptions. WatchFocus reports the
// initial focus synchronously as well as subsequent changes. Subscriptions
// return an unsubscribe and deliver callbacks on the UI thread.
type PlatformHooks struct {
	OnResume   func(func()) func()
	WatchFocus func(func(bool)) func()
	Quit       func() // defaults to the native application quit lifecycle
}

// NativePlatform uses the actual window's focus (not a field's focus), and
// system wake notifications.
func NativePlatform(w *mygo.Window) PlatformHooks {
	return PlatformHooks{
		OnResume: mygo.Power.OnResume,
		WatchFocus: func(report func(bool)) func() {
			focus := w.OnFocus(func() { report(true) })
			blur := w.OnBlur(func() { report(false) })
			report(w.IsFocused())
			return func() { focus(); blur() }
		},
	}
}

func (h PlatformHooks) requestQuit() {
	if h.Quit != nil {
		h.Quit()
	} else {
		mygo.App.Quit()
	}
}

func (r *root) holdPlatform() {
	current := func() *client.Client {
		if r.ctx.Err() == nil {
			if s := r.session.Peek(); s != nil && s.forget.Peek() == forgetIdle {
				return s.Client
			}
		}
		return nil
	}
	if subscribe := r.Platform.OnResume; subscribe != nil {
		ui.OnCleanup(subscribe(func() {
			if c := current(); c != nil {
				c.Reconnect()
			}
		}))
	}
	if subscribe := r.Platform.WatchFocus; subscribe != nil {
		ui.OnCleanup(subscribe(func(focused bool) {
			r.focused = focused
			if c := current(); c != nil {
				c.SetFocused(focused)
			}
		}))
	}
}
