package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/local"
)

func TestPhoneUpdatesThroughPairAndHome(t *testing.T) {
	open, _, _ := privatePhone(t)
	server := newPairServer(t, "alpha")
	feed := newUpdateFeed()
	release := installedPhone("0.1.0", "142", feed.check)
	p := mountUpdatePhone(t, open, newPhoneActivity(), 320, 640, release)
	defer func() { p.Close() }()
	awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
	launch := feed.next(t, p, false)
	typePair(t, p, server.URL, "TEST-CODE")
	p.SetInsets(26, 8, 260, 10)
	insidePhone(t, target(t, p, "Updates"), 320, 640, 260)
	snapshot(t, p, "320-updates-pair-ime")
	tap(t, p, "Updates")
	visible(t, p, "Installed version", "0.1.0", "Checking GitHub")
	insidePhone(t, target(t, p, "Check now"), 320, 640, 260)
	p.Key(0, ui.KeyBack)
	p.SetInsets(26, 8, 24, 10)
	tap(t, p, "Pair phone") // The URL and password field must both survive Back.
	awaitPhone(t, p, func() bool { return p.HasExactText("Connected") && p.HasExactText("alpha") })
	if server.pairs.Load() != 1 {
		t.Fatal("pairing didn't finish independently of the launch check")
	}
	snapshot(t, p, "320-updates-home")
	tap(t, p, "Updates")
	visible(t, p, "Checking GitHub")
	launch.reply(nil, nil)
	awaitPhone(t, p, func() bool { return p.HasText("You're up to date") })
	tap(t, p, "Automatic checks")
	tap(t, p, "Beta")
	feed.quiet(t, p)
	tap(t, p, "Check now")
	check := feed.next(t, p, true)
	check.reply(updateAPK("0.1.1-beta.43", "143"), nil)
	awaitPhone(t, p, func() bool { return p.HasText("0.1.1-beta.43 is available") })
	tap(t, p, "Back")
	tap(t, p, "Connection settings")
	visible(t, p, "Forget this connection?")
	tap(t, p, "Forget and re-pair")
	awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
	tap(t, p, "Updates")
	visible(t, p, "0.1.1-beta.43 is available")
	feed.quiet(t, p)
	p.Close()

	p = mountUpdatePhone(t, open, newPhoneActivity(), 390, 780, release)
	awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
	tap(t, p, "Updates")
	visible(t, p, "Check now to look for updates")
	feed.quiet(t, p) // Restored auto-off must not start a launch check.
	tap(t, p, "Check now")
	feed.next(t, p, true) // The Beta selection survives Forget and restart.
}

func TestPhoneUpdatesActivityAndCleanup(t *testing.T) {
	open, _, _ := privatePhone(t)
	activity := newPhoneActivity()
	activity.setFocused(false)
	feed := newUpdateFeed()
	p := mountUpdatePhone(t, open, activity, 390, 780, installedPhone("0.1.0", "142", feed.check))
	defer p.Close()
	awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
	tap(t, p, "Updates")
	feed.quiet(t, p) // No automatic requests until the window is active.
	activity.setFocused(true)
	launch := feed.next(t, p, false)
	activity.setForeground(false)
	p.Frame()
	launch.cancelled(t)
	launch.reply(updateAPK("0.2.0", "143"), nil)
	p.Advance(12 * time.Hour)
	feed.quiet(t, p)
	if p.HasText("0.2.0 is available") {
		t.Fatal("backgrounded check exposed a late result")
	}
	activity.setForeground(true)
	resumed := feed.next(t, p, false)
	resumed.reply(nil, nil)
	awaitPhone(t, p, func() bool { return p.HasText("You're up to date") })
	activity.setSuspended(true)
	p.Frame()
	p.Advance(12 * time.Hour)
	feed.quiet(t, p) // The completed check's timer was disarmed.
	activity.setSuspended(false)
	woke := feed.next(t, p, false)
	woke.reply(nil, nil)
	awaitPhone(t, p, func() bool { return p.HasText("You're up to date") })
	p.Advance(6 * time.Hour)
	periodic := feed.next(t, p, false)
	p.Close()
	periodic.cancelled(t)
}

func TestPhoneUpdatesChannelAndBrowser(t *testing.T) {
	open, _, _ := privatePhone(t)
	feed := newUpdateFeed()
	p := mountUpdatePhone(t, open, newPhoneActivity(), 320, 640, installedPhone("0.1.0", "142", feed.check))
	defer p.Close()
	awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
	tap(t, p, "Updates")
	launch := feed.next(t, p, false)
	tap(t, p, "Automatic checks")
	launch.cancelled(t)
	launch.reply(updateAPK("0.2.0", "143"), nil)
	visible(t, p, "Check now to look for updates")
	p.Advance(12 * time.Hour)
	feed.quiet(t, p)

	tap(t, p, "Beta")
	tap(t, p, "Check now")
	beta := feed.next(t, p, true)
	tap(t, p, "Stable")
	beta.cancelled(t)
	beta.reply(updateAPK("0.2.1-beta.44", "144"), nil)
	feed.quiet(t, p)
	if p.HasText("0.2.1-beta.44") {
		t.Fatal("late Beta result appeared on Stable")
	}
	tap(t, p, "Beta")
	tap(t, p, "Check now")
	feed.next(t, p, true).reply(updateAPK("0.2.1-beta.44", "144"), nil)
	awaitPhone(t, p, func() bool { return p.HasText("0.2.1-beta.44 is available") })
	tap(t, p, "Stable")
	if _, found := p.Find("Download APK in browser"); found || p.HasText("0.2.1-beta.44") {
		t.Fatal("Beta download survived opt-out")
	}
	tap(t, p, "Check now")
	feed.next(t, p, false).reply(nil, errors.New("private/internal network details"))
	awaitPhone(t, p, func() bool { return p.HasText("Couldn't check for updates") })
	if p.HasText("private/internal network details") {
		t.Fatal("raw check error was exposed")
	}
	snapshot(t, p, "320-updates-check-failed")
	tap(t, p, "Check now")
	apk := updateAPK("0.2.0", "143")
	feed.next(t, p, false).reply(apk, nil)
	awaitPhone(t, p, func() bool { return p.HasText("0.2.0 is available") })
	if got := p.OpenedURLs(); len(got) != 0 {
		t.Fatalf("download opened before a tap: %v", got)
	}
	visible(t, p, "Approve", "browser")
	snapshot(t, p, "320-updates-offer")
	// On a short viewport the APK button is reachable by scrolling; Back and
	// the check action stay in the safe area.
	p.SetInsets(26, 8, 200, 10)
	p.Scroll(ui.Point{X: 160, Y: 240}, 0, 650)
	p.Frame()
	insidePhone(t, target(t, p, "Download APK in browser"), 320, 640, 200)
	p.FailOpenURL(errors.New("no handler"))
	tap(t, p, "Download APK in browser")
	awaitPhone(t, p, func() bool { return p.HasText("Couldn't open your browser") })
	p.FailOpenURL(nil)
	p.Scroll(ui.Point{X: 160, Y: 240}, 0, 650)
	p.Frame()
	tap(t, p, "Download APK in browser")
	if got := p.OpenedURLs(); !slices.Equal(got, []string{apk.URL, apk.URL}) {
		t.Fatalf("wrong browser handoff: %v", got)
	}
	if p.HasText("Couldn't open your browser") {
		t.Fatal("browser error survived successful retry")
	}
}

func TestPhoneUpdatesBadSettings(t *testing.T) {
	open, _, _ := privatePhone(t)
	profile, err := open()
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"updates"}, "invalid-table"); err != nil {
		t.Fatal(err)
	}
	feed := newUpdateFeed()
	p := mountUpdatePhone(t, open, newPhoneActivity(), 390, 780, installedPhone("0.1.0", "142", feed.check))
	defer p.Close()
	awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
	tap(t, p, "Updates")
	visible(t, p, "Couldn't read update preferences")
	feed.quiet(t, p)
	tap(t, p, "Beta")
	visible(t, p, "Couldn't save update preferences", "until you close Tau")
	tap(t, p, "Check now")
	feed.next(t, p, true).reply(nil, nil)
	awaitPhone(t, p, func() bool { return p.HasText("You're up to date") })
	visible(t, p, "Couldn't save update preferences")
}

func TestPhoneUpdatesUnavailableOutsideRelease(t *testing.T) {
	for _, tc := range []struct{ name, version, code string }{
		{"dev", "", ""}, {"no-version", "", "142"}, {"no-code", "0.1.0", ""},
		{"invalid-code", "0.1.0", "not-a-code"}, {"invalid-version", "local", "142"},
		{"invalid-beta-stamp", "0.1.1-beta.43", "142"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open, _, _ := privatePhone(t)
			feed := newUpdateFeed()
			p := mountUpdatePhone(t, open, newPhoneActivity(), 320, 640, installedPhone(tc.version, tc.code, feed.check))
			defer p.Close()
			awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
			if _, found := p.Find("Updates"); found {
				t.Fatal("non-release build offers updates")
			}
			p.Advance(12 * time.Hour)
			feed.quiet(t, p)
		})
	}
	t.Run("demo-even-with-linker-stamps", func(t *testing.T) {
		oldVersion, oldCode := releaseVersion, releaseCode
		t.Cleanup(func() { releaseVersion, releaseCode = oldVersion, oldCode })
		releaseVersion, releaseCode = "0.1.0", "142"
		o, err := newDemo()
		if err != nil {
			t.Fatal(err)
		}
		p := ui.NewTester(func() { mount(o) }, 390, 780)
		defer p.Close()
		visible(t, p, "Demo", "Needs you")
		if _, found := p.Find("Updates"); found {
			t.Fatal("Demo exposed release controls")
		}
	})
}

func mountUpdatePhone(t *testing.T, open func() (local.Profile, error), activity *phoneActivity, w, h float32, release phoneDistribution) *ui.Tester {
	t.Helper()
	p := ui.NewTester(func() { mountPhoneSession(open, activity, release) }, w, h)
	p.SetInsets(26, 8, 24, 10)
	t.Cleanup(func() {
		if got := p.Untracked(); len(got) != 0 {
			t.Errorf("untracked reactive reads: %v", got)
		}
		if got := p.StoreWrites(); len(got) != 0 {
			t.Errorf("store writes during render: %v", got)
		}
	})
	return p
}

func updateAPK(version, code string) *phoneUpdate {
	return &phoneUpdate{Version: version, URL: "https://github.com/vicrdguez/tau-app/releases/download/v" + version + "/tau-phone-" + version + "-" + code + ".apk"}
}

type updateAttempt struct {
	ctx    context.Context
	code   int
	beta   bool
	answer chan updateAnswer
}

type updateAnswer struct {
	apk *phoneUpdate
	err error
}

func newUpdateFeed() updateFeed { return make(updateFeed, 8) }

type updateFeed chan updateAttempt

func (f updateFeed) check(ctx context.Context, code int, beta bool) (*phoneUpdate, error) {
	a := updateAttempt{ctx: ctx, code: code, beta: beta, answer: make(chan updateAnswer, 1)}
	f <- a
	select {
	case r := <-a.answer:
		return r.apk, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a updateAttempt) reply(apk *phoneUpdate, err error) { a.answer <- updateAnswer{apk, err} }

func (a updateAttempt) cancelled(t *testing.T) {
	t.Helper()
	select {
	case <-a.ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("check did not cancel")
	}
}

func (f updateFeed) next(t *testing.T, p *ui.Tester, beta bool) updateAttempt {
	t.Helper()
	var call updateAttempt
	awaitPhone(t, p, func() bool {
		select {
		case call = <-f:
			return true
		default:
			return false
		}
	})
	if call.beta != beta || call.code != 142 {
		t.Fatalf("check called with code %d, beta %t; want 142, %t", call.code, call.beta, beta)
	}
	return call
}

func (f updateFeed) quiet(t *testing.T, p *ui.Tester) {
	t.Helper()
	p.Frame()
	select {
	case call := <-f:
		t.Fatalf("unexpected check (code %d, beta %t)", call.code, call.beta)
	case <-time.After(15 * time.Millisecond):
	}
}
