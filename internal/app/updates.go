package app

import (
	"context"
	"errors"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"tau/internal/content"
	"tau/internal/local"
	"tau/internal/updates"
)

type desktopUpdateOptions struct {
	version, unavailable string
	check                func(context.Context, bool) (*mygo.Update, error)
	install              func(context.Context, *mygo.Update) error
	relaunch             func()
}

func desktopUpdatesForBuild(demo, dev bool, release, nix string, enabled func() bool) desktopUpdateOptions {
	o := desktopUpdateOptions{version: release}
	if release == "" {
		o.version = nix
	}
	switch {
	case nix != "":
		o.unavailable = "Managed by Nix · Update through Nix"
	case demo:
		o.unavailable = "Update checks are off in Demo"
	case dev || release == "":
		o.unavailable = "Update checks are off in development builds"
	case !enabled():
		o.unavailable = "This installation cannot update itself"
	default:
		o.check = checkMyGoUpdate
		o.install = func(ctx context.Context, offer *mygo.Update) error { return offer.Install(ctx, nil) }
		o.relaunch = func() { mygo.App.Relaunch() }
	}
	return o
}

var checkMyGoUpdate = desktopChannelCheck(mygo.Updater.SetPrereleases, mygo.Updater.Check)

// MyGo reads its process-wide prerelease flag inside Check. A cancelled
// check can still be unwinding when the next channel starts a worker.
func desktopChannelCheck(setPrereleases func(bool), check func(context.Context) (*mygo.Update, error)) func(context.Context, bool) (*mygo.Update, error) {
	var mu sync.Mutex
	return func(ctx context.Context, beta bool) (*mygo.Update, error) {
		mu.Lock()
		defer mu.Unlock()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		setPrereleases(beta)
		return check(ctx)
	}
}

type desktopUpdates struct {
	desktopUpdateOptions
	checker      *updates.Checker[mygo.Update]
	changed      *ui.Signal[int]
	ctx          context.Context
	ui           *ui.Context
	installation *ui.Signal[updateInstallation]
}

type installPhase uint8

const (
	installIdle installPhase = iota
	installing
	installFailed
	installed
)

type updateInstallation struct {
	phase   installPhase
	version string
}

func mountDesktopUpdates(ctx context.Context, profile local.Profile, o desktopUpdateOptions) *desktopUpdates {
	u := &desktopUpdates{desktopUpdateOptions: o, ctx: ctx, ui: ui.Current(), changed: ui.NewSignal(0), installation: ui.NewSignal(updateInstallation{})}
	u.checker = updates.New(u.ui, profile, o.check, func() { u.changed.Set(u.changed.Peek() + 1) })
	ui.OnCleanup(u.checker.Close)
	return u
}

func (u *desktopUpdates) state() updates.State[mygo.Update] {
	_ = u.changed.Get()
	return u.checker.State()
}

func (u *desktopUpdates) installOffer(offer *mygo.Update) {
	u.installation.Set(updateInstallation{installing, offer.Version})
	go func() {
		err := u.install(u.ctx, offer)
		u.ui.Post(func() {
			if u.ctx.Err() != nil {
				return
			}
			phase := installed
			if err != nil {
				phase = installFailed
			}
			u.installation.Set(updateInstallation{phase, offer.Version})
		})
	}()
}

func (u *desktopUpdates) notice() string {
	switch u.installation.Get().phase {
	case installed:
		return "Relaunch to finish updating · Settings"
	case installing:
		return ""
	}
	if offer := u.state().Offer; offer != nil {
		return "Update available · " + content.Plain(offer.Version) + " · Settings"
	}
	return ""
}

func (u *desktopUpdates) feedback() string {
	var text string
	if u.state().SettingsError != nil {
		text = "Check [updates] in settings.toml · Unsaved preferences last until quit"
	}
	if u.installation.Get().phase == installFailed {
		if text != "" {
			text += " · "
		}
		text += "Could not install the update · Try Install update again"
	}
	return text
}

func (u *desktopUpdates) rows() []PickerRow {
	version := u.version
	if version == "" {
		version = "Development build"
	}
	out := []PickerRow{{ID: "update.version", Label: "Installed version", Meta: version, Why: "Running version"}}
	s := u.state()
	if s.Status == updates.Unavailable {
		reason := u.unavailable
		if reason == "" {
			reason = "Update checks are off in this preview"
		}
		out = append(out, PickerRow{ID: "update.unavailable", Label: "Update checks", Why: reason})
	} else {
		i := u.installation.Get()
		outcome, locked := desktopCheckOutcome(s), ""
		if i.phase == installing || i.phase == installed {
			outcome, locked = "", "Finish the update first"
		}
		channel := "Stable"
		if s.Preferences.Channel == updates.Beta {
			channel = "Beta"
		}
		automatic := "Off"
		if s.Preferences.Automatic {
			automatic = "On"
		}
		out = append(out,
			PickerRow{ID: "update.channel", Label: "Channel", Meta: channel, Why: locked},
			PickerRow{ID: "update.automatic", Label: "Automatic checks", Meta: automatic, Why: locked},
			PickerRow{ID: "update.manual", Label: "Check now", Meta: outcome, Why: locked},
			PickerRow{ID: "update.auto-install", Label: "Automatic installation", Why: "Off"},
		)
		switch i.phase {
		case installed:
			out = append(out, PickerRow{ID: "update.relaunch", Label: "Relaunch", Meta: "Installed " + content.Plain(i.version)})
		case installing:
			out = append(out, PickerRow{ID: "update.install:" + i.version, Label: "Install update", Meta: content.Plain(i.version), Why: "Installing…"})
		default:
			if s.Offer != nil {
				out = append(out, PickerRow{ID: "update.install:" + s.Offer.Version, Label: "Install update", Meta: content.Plain(s.Offer.Version)})
			}
		}
	}
	for i := range out {
		out[i].Group = "Updates"
	}
	return out
}

func desktopCheckOutcome(s updates.State[mygo.Update]) string {
	switch s.Status {
	case updates.Checking:
		return "Checking…"
	case updates.Failed:
		if errors.Is(s.Err, mygo.ErrUpdatesDisabled) {
			return "This installation cannot update itself"
		}
		return "Could not check for updates · Try again"
	case updates.UpToDate:
		return "Up to date"
	case updates.OfferAvailable:
		return "Update available · " + content.Plain(s.Offer.Version)
	default:
		return "Not checked"
	}
}

// Setting adjustments (arrows and Ctrl-h/l) never invoke update actions.
// Revalidate against the current offer rather than trusting a drawn row.
func (u *desktopUpdates) choose(id string, activate bool) {
	i := u.installation.Peek()
	if i.phase == installed {
		if id == "update.relaunch" && activate {
			u.relaunch()
		}
		return
	}
	s := u.checker.State()
	if i.phase == installing || s.Status == updates.Unavailable {
		return
	}
	p := s.Preferences
	switch id {
	case "update.channel":
		if p.Channel == updates.Stable {
			p.Channel = updates.Beta
		} else {
			p.Channel = updates.Stable
		}
	case "update.automatic":
		p.Automatic = !p.Automatic
	case "update.manual":
		if activate {
			u.installation.Set(updateInstallation{})
			u.checker.CheckNow()
		}
		return
	default:
		if activate && s.Offer != nil && id == "update.install:"+s.Offer.Version {
			u.installOffer(s.Offer)
		}
		return
	}
	u.installation.Set(updateInstallation{})
	u.checker.SetPreferences(p)
}
