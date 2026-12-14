package app

import (
	"context"
	"maps"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

// RootOptions supplies the profile and the real paired pages. Dial and Pair
// default to the live client; startup can inject a fixture-backed constructor.
type RootOptions struct {
	Profile        local.Profile
	Keys           *keys.Map
	Variant        Variant
	ReduceMotion   bool
	Paired         func(PairedSession) ShellOptions
	Dial           func(client.Env) *client.Client
	Pair           func(context.Context, local.Profile, string, string, bool) (local.Server, error)
	Platform       PlatformHooks
	demoEpoch      time.Time
	desktopUpdates desktopUpdateOptions
}

// PairedSession is the authority and read model for exactly one shell mount.
// The client is the store's only writer.
type PairedSession struct {
	Client  *client.Client
	Model   *ui.Store[client.Model]
	Server  local.Server
	Profile local.Profile
	now     func() time.Time
}

type session struct {
	PairedSession
	forget *ui.Signal[forgetState]
}

type root struct {
	RootOptions
	ui      *ui.Context
	ctx     context.Context
	session *ui.Signal[*session]
	focused bool
	address string
	bootErr string
}

// MountRoot draws the session root in the current native content scope.
// A paired-shell builder supplies pages; the root supplies their client,
// store, keymap, theme and session commands.
func MountRoot(o RootOptions) {
	if o.Paired == nil {
		panic("app.MountRoot requires a paired-shell builder")
	}
	profileAppearance := o.Keys == nil
	if profileAppearance {
		o.Keys = defaultEditorKeys()
	}
	if o.Dial == nil {
		o.Dial = client.Dial
	}
	now := ui.Current().Now
	if !o.demoEpoch.IsZero() {
		begin, epoch, dial := now(), o.demoEpoch, o.Dial
		wall := now
		now = func() time.Time { return epoch.Add(wall().Sub(begin)) }
		o.Dial = func(env client.Env) *client.Client {
			env.Now = now
			return dial(env)
		}
	}
	if o.Pair == nil {
		o.Pair = client.Pair
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &root{
		RootOptions: o, ui: ui.Current(), ctx: ctx, focused: true,
		address: "http://127.0.0.1:6283", session: ui.NewSignal[*session](nil),
	}
	ui.OnCleanup(func() {
		cancel()
		if s := r.session.Peek(); s != nil {
			s.Client.Close()
		}
	})
	r.holdPlatform()
	updater := mountDesktopUpdates(ctx, o.Profile, o.desktopUpdates)
	// Current reads the selection file only. Dial loads its token off-thread.
	server, booting, err := o.Profile.Current()
	if err != nil {
		r.bootErr = "Cannot read this device’s server selection. Check client.toml and reopen tau."
		booting = false
	}
	if booting {
		// Dial publishes to the client store; do that after this component's
		// initial evaluation, just like a successful asynchronous Pair.
		r.ui.Post(func() {
			if ctx.Err() == nil {
				booting = false
				r.start(server)
			}
		})
	}

	quit := func(*App, Run) { o.Platform.requestQuit() }
	ui.DynamicOn(r.session.Get, func(s *session) {
		if s == nil {
			if booting {
				return
			}
			connect := ShellOptions{
				Keys: o.Keys, Variant: o.Variant, ReduceMotion: o.ReduceMotion,
				Initial: Route{Kind: RouteConnect}, Pages: Pages{Connect: r.connect()}, updates: updater,
			}
			if profileAppearance {
				// Preferences may have changed while the paired shell was open.
				settings := loadCommandSettings(o.Profile)
				connect.settings = &settings
				connect.Global = map[keys.CommandID]Handler{"help.settings": (*App).openSettings}
			}
			Mount(connect)
			return
		}
		ui.DynamicOn(s.forget.Get, func(state forgetState) {
			if state != forgetIdle {
				r.forgetView(s, state)
				return
			}
			ps := s.PairedSession
			ps.now = now
			paired := o.Paired(ps)
			paired.updates = updater
			paired.Keys, paired.Model, paired.Variant, paired.ReduceMotion = o.Keys, s.Model, o.Variant, o.ReduceMotion
			paired.Global = maps.Clone(paired.Global)
			if paired.Global == nil {
				paired.Global = make(map[keys.CommandID]Handler)
			}
			paired.Global["app.quit"] = quit
			paired.Global["server.forget"] = func(a *App, _ Run) { r.confirmForget(a, s) }
			paired.Global["recover.pair"] = func(a *App, _ Run) {
				if s.Model.Peek().Link.State == client.Revoked {
					r.forget(s)
				} else {
					a.Say("This device is paired; :forget-server pairs it anew")
				}
			}
			Mount(paired)
		})
	})
	updater.checker.SetActive(true)
}
