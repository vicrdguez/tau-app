package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

func mountUpdateSettings(t *testing.T, p local.Profile, config desktopUpdateOptions) *ui.Tester {
	t.Helper()
	if _, err := p.Remember("https://tau.example", "updates-test", "dummy-token"); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: p, desktopUpdates: config,
			Dial: func(e client.Env) *client.Client { return client.Demo(design.Fixture, e) },
			Paired: func(s PairedSession) ShellOptions {
				o := ShellOptions{Initial: Route{Kind: RouteHome}, Pages: Pages{Home: Screen{Ctx: keys.List, View: func(*App, Route) {
					ui.Text("Paired Home")
				}}}}
				InstallCommands(&o, s.Profile)
				return o
			},
		})
	}, 1000, 800)
	t.Cleanup(tt.Close)
	return tt
}

func openUpdateSettings(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Key(ui.Cmd, ui.KeyComma)
	if !tt.Focused("Filter settings") {
		t.Fatalf("could not open Settings: %q", tt.Texts())
	}
}

func filterUpdateSettings(tt *ui.Tester, text string) {
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(text)
	tt.Advance(300 * time.Millisecond)
}

func receiveUpdateCall[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("expected an update operation")
		var zero T
		return zero
	}
}

func TestDesktopUpdatesManualConsent(t *testing.T) {
	p, file := diskCommandProfile(t)
	writeSettingsSource(t, file, "[updates]\nautomatic = false\n")
	const installed, available = "1.1.0-beta.17+build.3", "1.1.0"
	const private = "private-updater-error"
	var checks, installs, relaunches atomic.Int32
	installedVersions := make(chan string, 4)
	finishInstall := make(chan error, 1)
	check := func(_ context.Context, beta bool) (*mygo.Update, error) {
		if beta {
			return nil, errors.New("unexpected beta request")
		}
		switch checks.Add(1) {
		case 1:
			return nil, errors.New(private)
		case 2:
			return nil, nil
		default:
			return &mygo.Update{Version: available}, nil
		}
	}
	tt := mountUpdateSettings(t, p, desktopUpdateOptions{version: installed, check: check,
		install: func(ctx context.Context, offer *mygo.Update) error {
			installs.Add(1)
			installedVersions <- offer.Version
			select {
			case err := <-finishInstall:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		}, relaunch: func() { relaunches.Add(1) },
	})
	openUpdateSettings(t, tt)
	filterUpdateSettings(tt, "installed version")
	assertSettingsText(t, tt, installed)
	filterUpdateSettings(tt, "automatic installation")
	assertSettingsText(t, tt, "Off")
	filterUpdateSettings(tt, "check now")
	assertSettingsText(t, tt, "Not checked")
	tt.Key(0, ui.KeyRight)
	if checks.Load() != 0 {
		t.Fatal("automatic opt-out or navigation started a check")
	}

	tt.Key(0, ui.KeyEnter)
	waitRoot(t, tt, "manual check error was not shown", func() bool { return tt.HasText("Could not check for updates") })
	if tt.HasText(private) {
		t.Fatal("check error exposed internal details")
	}
	clickShell(t, tt, "Check now")
	waitRoot(t, tt, "successful manual check was not shown", func() bool { return tt.HasText("Up to date") })
	tt.Key(0, ui.KeyEnter)
	waitRoot(t, tt, "available update was not shown", func() bool { return tt.HasText("Update available") })
	filterUpdateSettings(tt, "install update")
	assertSettingsText(t, tt, available)
	for _, key := range []ui.Key{ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyTab} {
		tt.Key(0, key)
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	tt.KeyRepeat(0, ui.KeyEnter)
	if installs.Load() != 0 || relaunches.Load() != 0 || !tt.Focused("Filter settings") {
		t.Fatal("navigation, key repeat, or update availability acted without consent")
	}

	tt.Key(0, ui.KeyEnter)
	if got := receiveUpdateCall(t, installedVersions); got != available {
		t.Fatalf("installed %q, want %q", got, available)
	}
	assertSettingsText(t, tt, "Installing")
	tt.Key(0, ui.KeyEnter)
	finishInstall <- errors.New(private)
	waitRoot(t, tt, "installation error was not shown", func() bool { return tt.HasText("Could not install the update") })
	if installs.Load() != 1 || relaunches.Load() != 0 || tt.HasText(private) {
		t.Fatal("duplicate install, failed install requested relaunch, or error exposed internal details")
	}
	clickShell(t, tt, "Install update")
	if got := receiveUpdateCall(t, installedVersions); got != available {
		t.Fatalf("retry attempted %q, want %q", got, available)
	}
	finishInstall <- nil
	waitRoot(t, tt, "successful install did not offer relaunch", func() bool { return tt.HasText("Relaunch") })
	filterUpdateSettings(tt, "relaunch")
	tt.Key(0, ui.KeyRight)
	if relaunches.Load() != 0 {
		t.Fatal("successful install or navigation relaunched without consent")
	}
	clickShell(t, tt, "Relaunch")
	if got := relaunches.Load(); got != 1 {
		t.Fatalf("explicit Relaunch requested %d relaunches", got)
	}
}

func TestDesktopUpdatesAutomaticChannelAndLifetime(t *testing.T) {
	p, file := diskCommandProfile(t)
	const betaVersion, stableVersion = "1.2.1-beta.5", "1.2.0"
	const private = "fictional-tau-device"
	writeSettingsSource(t, file, "# "+private+"\n")
	type request struct {
		beta bool
		ctx  context.Context
	}
	calls := make(chan request, 8)
	answers := make(chan *mygo.Update, 1)
	var beta, checking, overlapping atomic.Bool
	var installs atomic.Int32
	check := desktopChannelCheck(func(on bool) {
		if checking.Load() {
			overlapping.Store(true)
		}
		beta.Store(on)
	}, func(ctx context.Context) (*mygo.Update, error) {
		checking.Store(true)
		defer checking.Store(false)
		calls <- request{beta.Load(), ctx}
		// Like a result arriving during cancellation, a held request can still return an offer.
		select {
		case offer := <-answers:
			return offer, nil
		case <-t.Context().Done():
			return nil, t.Context().Err()
		}
	})
	tt := mountUpdateSettings(t, p, desktopUpdateOptions{version: "1.1.0", check: check,
		install: func(context.Context, *mygo.Update) error { installs.Add(1); return nil },
	})
	if receiveUpdateCall(t, calls).beta {
		t.Fatal("launch did not default to Stable")
	}
	answers <- &mygo.Update{Version: stableVersion}
	waitRoot(t, tt, "automatic offer did not appear outside Settings", func() bool { return tt.HasText("Update available") })
	assertSettingsText(t, tt, "Paired Home")
	if tt.Focused("Filter settings") {
		t.Fatal("background offer opened Settings")
	}
	openUpdateSettings(t, tt)
	filterUpdateSettings(tt, "channel")
	assertSettingsText(t, tt, "Stable")
	tt.Key(ui.Ctrl, ui.KeyL)
	assertSettingsText(t, tt, "Beta")
	if !receiveUpdateCall(t, calls).beta {
		t.Fatal("opting into Beta did not recheck the beta channel")
	}
	answers <- &mygo.Update{Version: betaVersion}
	filterUpdateSettings(tt, "install update")
	waitRoot(t, tt, "beta offer was not shown", func() bool { return tt.HasText(betaVersion) })
	filterUpdateSettings(tt, "channel")
	clickShell(t, tt, "Channel")
	assertSettingsText(t, tt, "Stable")
	if tt.HasText(betaVersion) || receiveUpdateCall(t, calls).beta {
		t.Fatal("switching channels kept the beta offer or checked Beta")
	}
	answers <- nil
	filterUpdateSettings(tt, "check now")
	waitRoot(t, tt, "stable check did not finish", func() bool { return tt.HasText("Up to date") })

	filterUpdateSettings(tt, "channel")
	tt.Key(0, ui.KeyRight)
	pending := receiveUpdateCall(t, calls)
	if !pending.beta {
		t.Fatal("expected an in-flight beta check")
	}
	tt.Key(0, ui.KeyLeft)
	assertSettingsText(t, tt, "Stable") // configuration and network wait must not block the UI
	if pending.ctx.Err() == nil {
		t.Fatal("switching to Stable did not cancel the beta check")
	}
	answers <- &mygo.Update{Version: betaVersion}
	if receiveUpdateCall(t, calls).beta || overlapping.Load() {
		t.Fatal("changing global MyGo configuration was not serialized with checking")
	}
	answers <- &mygo.Update{Version: stableVersion}
	filterUpdateSettings(tt, "install update")
	waitRoot(t, tt, "the stable offer did not replace the cancelled check", func() bool { return tt.HasText(stableVersion) })
	if tt.HasText(betaVersion) || installs.Load() != 0 {
		t.Fatal("a stale beta offer appeared or automatic checks triggered installation")
	}

	tt.Key(0, ui.KeyEscape)
	colon(tt, "forget-server")
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyY)
	waitRoot(t, tt, "did not return to Connect", func() bool { return tt.Focused("Server address") })
	assertSettingsText(t, tt, stableVersion) // the current offer survives a session change
	tt.Key(0, ui.KeyEscape)
	openUpdateSettings(t, tt)
	filterUpdateSettings(tt, "automatic checks")
	clickShell(t, tt, "Automatic checks")
	button, ok := tt.AccessByRole(ui.RoleButton, "Automatic checks")
	if !ok || button.Description != "Off" {
		t.Fatalf("automatic checks did not turn off: %+v", button)
	}
	prefs, err := p.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if u, ok := prefs.Values["updates"].(map[string]any); !ok || u["automatic"] != false || u["channel"] != "stable" {
		t.Fatalf("changes did not persist on the device: %v", prefs.Values["updates"])
	}
	clickShell(t, tt, "Automatic checks")
	requestOnCleanup := receiveUpdateCall(t, calls)
	tt.Close()
	if requestOnCleanup.ctx.Err() == nil {
		t.Fatal("closing the root did not cancel its in-flight check")
	}
}

func TestDesktopUpdatesOfflineBuilds(t *testing.T) {
	for _, tc := range []struct {
		name, release, nix, version, reason string
		demo, dev, probe                    bool
	}{
		{name: "Demo", release: "1.1.0-beta.47", version: "1.1.0-beta.47", reason: "off in Demo", demo: true},
		{name: "preview", version: "Development build", reason: "off in this preview"},
		{name: "unversioned dev", version: "Development build", reason: "off in development builds"},
		{name: "MyGo dev", release: "1.1.0", version: "1.1.0", reason: "off in development builds", dev: true},
		{name: "Nix", nix: "1.0.0", version: "1.0.0", reason: "Managed by Nix"},
		{name: "not enabled", release: "1.1.0", version: "1.1.0", reason: "This installation cannot update itself", probe: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var config desktopUpdateOptions
			if tc.name != "preview" {
				config = desktopUpdatesForBuild(tc.demo, tc.dev, tc.release, tc.nix, func() bool {
					if !tc.probe {
						t.Fatal("offline build even probed updater availability")
					}
					return false
				})
			}
			if config.check != nil {
				t.Fatal("offline build received a network backend")
			}
			tt := mountUpdateSettings(t, local.Memory(), config)
			openUpdateSettings(t, tt)
			filterUpdateSettings(tt, "updates")
			assertSettingsText(t, tt, tc.version)
			assertSettingsText(t, tt, tc.reason)
			for _, label := range []string{"Check now", "Install update", "Relaunch"} {
				if _, visible := tt.AccessByRole(ui.RoleButton, label); visible {
					t.Fatalf("offline build exposes %q", label)
				}
			}
			tt.Key(0, ui.KeyEnter)
			if !tt.Focused("Filter settings") {
				t.Fatal("offline information row acted like a command")
			}
		})
	}
}
