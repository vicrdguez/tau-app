package main

import (
	"context"

	"github.com/egoist/mygo/ui"

	"tau/internal/local"
)

// The shell owns profile selection. Every selected server gets a new mount
// (and thus a new client, model and route stack), not a mutation of an old app.
func mountPhoneSession(open func() (local.Profile, error), activity *phoneActivity, release phoneDistribution) {
	if themeErr != nil {
		errorLine("Couldn't load Tau's appearance.")
		return
	}
	c := ui.Current()
	c.SetTheme(phoneThemes["tau-ink"])
	s := &phoneSession{activity: activity, post: c.Post, screen: ui.NewSignal[*func()](nil)}
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	ui.OnCleanup(func() {
		cancel()
		if s.updates != nil {
			s.updates.checker.Close()
		}
	})
	if release.check != nil {
		ui.Watch(activity.available.Get, func(on, _ bool) {
			if s.updates != nil {
				s.updates.checker.SetActive(on)
			}
		})
	}
	go func() {
		profile, err := open()
		var server local.Server
		if err == nil {
			server, _, err = profile.Current()
		}
		s.deliver(func() {
			if err != nil {
				s.show(func() {
					sessionNotice("Couldn't open this phone's private profile. Close and reopen Tau before trying again.")
				})
				return
			}
			s.profile = profile
			if release.check != nil {
				s.updates = newPhoneUpdates(c, profile, release)
				s.updates.checker.SetActive(activity.available.Peek())
			}
			if server.URL() == "" {
				s.pair("")
			} else {
				s.home(server)
			}
		})
	}()
	ui.DynamicOn(s.screen.Get, func(view *func()) {
		if view == nil {
			sessionNotice("Opening this phone's profile…")
		} else {
			(*view)()
		}
	})
}

type phoneSession struct {
	ctx      context.Context
	post     func(func())
	activity *phoneActivity
	profile  local.Profile
	screen   *ui.Signal[*func()]
	updates  *phoneUpdates
}

func (s *phoneSession) deliver(fn func()) {
	s.post(func() {
		if s.ctx.Err() == nil {
			fn()
		}
	})
}

// A fresh view identity gives each transition its own cleanup scope.
func (s *phoneSession) show(view func()) { s.screen.Set(&view) }

func (s *phoneSession) pair(address string) {
	s.show(func() { s.pairForm(address) })
}

func (s *phoneSession) home(server local.Server) {
	s.show(func() {
		mountApp(appOptions{Profile: s.profile, Server: server}, s.activity, func() { s.forget(server) }, s.updates)
	})
}

func (s *phoneSession) forget(server local.Server) {
	s.show(func() { sessionNotice("Forgetting this phone's connection…") })
	go func() {
		err := server.Forget()
		s.deliver(func() {
			if err != nil {
				s.show(func() {
					sessionNotice("Couldn't forget this phone's connection. Close and reopen Tau before trying again.")
				})
				return
			}
			s.pair(server.URL())
		})
	}()
}

func sessionNotice(message string) {
	phoneScreen(func() { phoneBar(func() { titleText("Tau") }) }, func() { noticeText(message) }, nil)
}
