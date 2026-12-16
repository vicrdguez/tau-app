// Package updates owns the device's update preferences and check lifecycle.
// Clients provide the actual check and decide how to present or install offers.
package updates

import (
	"context"
	"errors"
	"fmt"
	"time"

	"tau/internal/local"
)

// Scheduler runs callbacks on the owning UI thread. Post may be called from a
// worker. After schedules one callback and returns a function to disarm it.
type Scheduler interface {
	Post(func())
	After(time.Duration, func()) func()
}

// Status describes the latest check for the selected channel.
type Status uint8

const (
	Unavailable Status = iota // no backend, or closed
	Idle                      // no result for this channel
	Checking
	Failed
	UpToDate
	OfferAvailable
)

// State is a snapshot for rendering. Offer is set only for OfferAvailable;
// Err is set only for Failed. SettingsError reports a separate local problem.
type State[T any] struct {
	Preferences   Preferences
	SettingsError error
	Status        Status
	Offer         *T
	Err           error
}

const checkInterval = 6 * time.Hour

// Checker belongs to one UI thread, above the lifetime of any paired session.
// Its methods and optional change callback run on that thread. The check
// function runs off-thread and returns nil, nil when already up to date.
type Checker[T any] struct {
	ui      Scheduler
	profile local.Profile
	check   func(context.Context, bool) (*T, error)
	changed func()
	state   State[T]

	active, closed bool
	stopTimer      func()
	pending        *attempt
}

type attempt struct {
	cancel context.CancelFunc
	manual bool
}

// New restores preferences before any check can run. Call SetActive after
// mounting to enable launch and periodic checks. A nil check means unavailable
// (ui may then be nil). Read State for the initial snapshot; changed is not
// called during construction. Unreadable or invalid preferences disable
// automatic checks until the user sets a valid policy.
func New[T any](ui Scheduler, profile local.Profile, check func(context.Context, bool) (*T, error), changed func()) *Checker[T] {
	p, err := loadPreferences(profile)
	c := &Checker[T]{ui: ui, profile: profile, check: check, changed: changed,
		state: State[T]{Preferences: p, SettingsError: err}}
	if check != nil {
		c.state.Status = Idle
	}
	return c
}

func (c *Checker[T]) State() State[T] { return c.state }

// SetPreferences applies valid choices immediately and tries to save them to
// the device profile. On a save failure they still apply until quit (including
// opting out); SettingsError tells the UI that they did not save.
func (c *Checker[T]) SetPreferences(p Preferences) {
	if c.closed {
		return
	}
	if p.Channel != Stable && p.Channel != Beta {
		c.state.SettingsError = errors.New("invalid update channel: select Stable or Beta")
		c.notify()
		return
	}
	previous := c.state.Preferences
	c.state.Preferences, c.state.SettingsError = p, nil
	if err := savePreferences(c.profile, p); err != nil {
		c.state.SettingsError = fmt.Errorf("could not save update preferences; changes last until quit: %w", err)
	}

	if previous.Channel != p.Channel || !p.Automatic {
		c.disarm()
	}
	if previous.Channel != p.Channel || !p.Automatic && c.pending != nil && !c.pending.manual {
		c.cancelCheck()
		if c.check != nil {
			c.result(Idle, nil, nil)
		}
	}
	if previous != p && c.canAuto() && c.pending == nil {
		c.start(false)
	}
	c.notify()
}

// SetActive starts automatic checks on launch/foreground and pauses them in
// the background. A manual request is independent of activity and auto opt-out.
func (c *Checker[T]) SetActive(active bool) {
	if c.closed || c.active == active {
		return
	}
	c.active = active
	if !active {
		c.disarm()
		if c.pending != nil && !c.pending.manual {
			c.cancelCheck()
			c.result(Idle, nil, nil)
			c.notify()
		}
	} else if c.canAuto() && c.pending == nil {
		c.start(false)
		c.notify()
	}
}

// CheckNow works even with automatic checks off. Repeated requests share the
// current check; an automatic check then counts as user-requested.
func (c *Checker[T]) CheckNow() {
	if c.closed || c.check == nil {
		return
	}
	if c.pending != nil {
		c.pending.manual = true
		return
	}
	c.start(true)
	c.notify()
}

// Close disarms timers and cancels checks without notifying the departing UI.
func (c *Checker[T]) Close() {
	c.closed = true
	c.disarm()
	c.cancelCheck()
	c.result(Unavailable, nil, nil)
}

func (c *Checker[T]) canAuto() bool {
	return c.active && c.check != nil && c.state.Preferences.Automatic
}

func (c *Checker[T]) start(manual bool) {
	c.disarm()
	ctx, cancel := context.WithCancel(context.Background())
	a := &attempt{cancel: cancel, manual: manual}
	c.pending = a
	c.result(Checking, nil, nil)
	beta := c.state.Preferences.Channel == Beta
	go func() {
		offer, err := c.check(ctx, beta)
		if ctx.Err() == nil {
			c.ui.Post(func() { c.finish(a, offer, err) })
		}
	}()
}

func (c *Checker[T]) finish(a *attempt, offer *T, err error) {
	if c.pending != a { // a queued completion can outlive cancellation
		return
	}
	c.cancelCheck()
	switch {
	case err != nil:
		c.result(Failed, nil, err)
	case offer != nil:
		c.result(OfferAvailable, offer, nil)
	default:
		c.result(UpToDate, nil, nil)
	}
	if c.canAuto() {
		c.stopTimer = c.ui.After(checkInterval, func() {
			c.stopTimer = nil
			c.start(false)
			c.notify()
		})
	}
	c.notify()
}

func (c *Checker[T]) disarm() {
	if c.stopTimer != nil {
		c.stopTimer()
		c.stopTimer = nil
	}
}

func (c *Checker[T]) cancelCheck() {
	if c.pending != nil {
		c.pending.cancel()
		c.pending = nil
	}
}

func (c *Checker[T]) result(status Status, offer *T, err error) {
	c.state.Status, c.state.Offer, c.state.Err = status, offer, err
}

func (c *Checker[T]) notify() {
	if c.changed != nil {
		c.changed()
	}
}
