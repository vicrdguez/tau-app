package updates_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"tau/internal/local"
	"tau/internal/updates"
)

func TestPreferencesSurviveReopenAndForget(t *testing.T) {
	profile, root := diskProfile(t)
	const unrelated = "# keep this comment\ntheme = 'ember' # and this one\n"
	writeSettings(t, root, unrelated)
	stable := updates.Preferences{Channel: updates.Stable, Automatic: true}
	beta := updates.Preferences{Channel: updates.Beta, Automatic: false}
	c := updates.New[string](nil, profile, nil, nil)
	wantPreferences(t, c, stable, false)
	c.SetPreferences(beta)
	wantPreferences(t, c, beta, false)
	c.Close()

	profile = reopen(t, root)
	c = updates.New[string](nil, profile, nil, nil)
	wantPreferences(t, c, beta, false)
	for _, host := range []string{"https://one.example", "https://two.example"} {
		s, err := profile.Remember(host, "test", "test-token")
		must(t, err)
		must(t, s.Forget())
		wantPreferences(t, updates.New[string](nil, reopen(t, root), nil, nil), beta, false)
	}
	s, err := profile.Settings()
	must(t, err)
	if !strings.Contains(string(s.Source), unrelated) {
		t.Fatalf("unrelated settings changed:\n%s", s.Source)
	}
	c.SetPreferences(stable)
	wantPreferences(t, updates.New[string](nil, reopen(t, root), nil, nil), stable, false)
}

func TestInvalidSettingsDoNotStartAutomaticChecks(t *testing.T) {
	for _, source := range []string{
		"[updates\nchannel = 'beta'\n",
		"[updates]\nchannel = 'nightly'\n",
		"[updates]\nautomatic = 'false'\n",
		"updates = false\n",
	} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				profile, root := diskProfile(t)
				writeSettings(t, root, source)
				h := newHarness(t, profile)
				wantPreferences(t, h.c, updates.Preferences{Channel: updates.Stable}, true)
				h.c.SetActive(true)
				h.expectQuiet(t)
				h.c.CheckNow()
				call := h.take(t, false)
				h.complete(call, reply{})
				h.want(t, updates.UpToDate, nil, nil)
				h.expectQuiet(t)
				s, _ := profile.Settings()
				if string(s.Source) != source {
					t.Fatalf("read or check rewrote the invalid settings: %q", s.Source)
				}
			})
		})
	}
}

func TestInvalidPreferenceRejectedAndInvalidScalarCanBeRepaired(t *testing.T) {
	profile, root := diskProfile(t)
	const source = "[updates]\nchannel = 'beta'\nautomatic = 'false' # hand edited\n"
	writeSettings(t, root, source)
	c := updates.New[string](nil, profile, nil, nil)
	betaOff := updates.Preferences{Channel: updates.Beta}
	wantPreferences(t, c, betaOff, true)
	c.SetPreferences(updates.Preferences{Channel: "nightly", Automatic: true})
	wantPreferences(t, c, betaOff, true)
	s, err := profile.Settings()
	must(t, err)
	if string(s.Source) != source {
		t.Fatalf("rejected preference was written: %q", s.Source)
	}
	c.SetPreferences(betaOff)
	wantPreferences(t, c, betaOff, false)
	wantPreferences(t, updates.New[string](nil, reopen(t, root), nil, nil), betaOff, false)
}

func TestBlockedSaveStillOptsOutWhileRunning(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory write permissions")
	}
	synctest.Test(t, func(t *testing.T) {
		profile, root := diskProfile(t)
		const source = "[updates]\nchannel = 'beta'\nautomatic = true\n"
		writeSettings(t, root, source)
		h := newHarness(t, profile)
		h.c.SetActive(true)
		call := h.take(t, true)
		must(t, os.Chmod(root, 0500))
		t.Cleanup(func() { must(t, os.Chmod(root, 0700)) })
		betaOff := updates.Preferences{Channel: updates.Beta}
		h.c.SetPreferences(betaOff)
		wantPreferences(t, h.c, betaOff, true)
		mustCancel(t, call)
		h.complete(call, reply{offer: new("late beta")})
		h.want(t, updates.Idle, nil, nil)
		h.expectQuiet(t)
		s, err := profile.Settings()
		must(t, err)
		if string(s.Source) != source {
			t.Fatalf("failed save changed the settings: %q", s.Source)
		}
		must(t, os.Chmod(root, 0700))
		h.c.SetPreferences(betaOff) // retry without changing the live value
		wantPreferences(t, h.c, betaOff, false)
		wantPreferences(t, updates.New[string](nil, reopen(t, root), nil, nil), betaOff, false)
	})
}

func TestLaunchPeriodRetryAndManualStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		profile := local.Memory()
		must(t, profile.EditSetting([]string{"updates", "channel"}, "beta"))
		h := newHarness(t, profile)
		h.expectQuiet(t) // a restored but inactive phone does not check
		h.c.SetActive(true)
		h.want(t, updates.Checking, nil, nil)
		launch := h.take(t, true) // first call already uses the saved channel
		h.c.SetActive(true)
		h.expectQuiet(t) // no duplicate check or timer while the request is pending
		h.complete(launch, reply{})
		h.want(t, updates.UpToDate, nil, nil)

		h.fireTimer(t)
		h.want(t, updates.Checking, nil, nil)
		problem := errors.New("offline")
		h.complete(h.take(t, true), reply{err: problem})
		h.want(t, updates.Failed, nil, problem)

		h.c.CheckNow()
		h.want(t, updates.Checking, nil, nil)
		manual := h.take(t, true)
		h.c.CheckNow()
		h.expectQuiet(t)
		offer := new("beta download")
		h.complete(manual, reply{offer: offer})
		h.want(t, updates.OfferAvailable, offer, nil)
		h.fireTimer(t)
		h.complete(h.take(t, true), reply{})
		h.want(t, updates.UpToDate, nil, nil)

		h.c.SetActive(false)
		h.expectQuiet(t) // timer was disarmed in background
		h.c.SetActive(true)
		h.complete(h.take(t, true), reply{})
		h.want(t, updates.UpToDate, nil, nil)
	})
}

func TestOptOutDropsQueuedAutomaticResultButAllowsManual(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, local.Memory())
		h.c.SetActive(true)
		launch := h.take(t, false)
		launch.reply <- reply{offer: new("discard")}
		posted := h.nextPost(t) // backend returned; UI has not yet applied it
		stableOff := updates.Preferences{Channel: updates.Stable}
		h.c.SetPreferences(stableOff)
		posted()
		h.want(t, updates.Idle, nil, nil)
		h.expectQuiet(t)

		h.c.CheckNow()
		h.want(t, updates.Checking, nil, nil)
		offer := new("manual stable download")
		h.complete(h.take(t, false), reply{offer: offer})
		h.want(t, updates.OfferAvailable, offer, nil)
		h.expectQuiet(t)
		h.c.SetPreferences(updates.Preferences{Channel: updates.Stable, Automatic: true})
		h.complete(h.take(t, false), reply{})
		h.want(t, updates.UpToDate, nil, nil)
		h.c.SetPreferences(stableOff)
		h.expectQuiet(t) // opt-out also disarms an already scheduled timer
	})
}

func TestRestoredOptOutAndManualIntentDuringAutomaticCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		profile := local.Memory()
		must(t, profile.EditSetting([]string{"updates", "automatic"}, false))
		h := newHarness(t, profile)
		h.c.SetActive(true)
		h.expectQuiet(t)
		h.c.SetPreferences(updates.Preferences{Channel: updates.Stable, Automatic: true})
		call := h.take(t, false)
		h.c.CheckNow() // coalesces with the automatic check but preserves manual intent
		h.c.SetPreferences(updates.Preferences{Channel: updates.Stable})
		h.expectQuiet(t)
		if call.ctx.Err() != nil {
			t.Fatal("opt-out canceled a user-requested check")
		}
		h.complete(call, reply{})
		h.want(t, updates.UpToDate, nil, nil)
		h.expectQuiet(t)
	})
}

func TestChannelSwitchNeverPublishesOldChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, local.Memory())
		h.c.SetActive(true)
		stable := h.take(t, false)
		stable.reply <- reply{offer: new("old stable")}
		posted := h.nextPost(t)
		h.c.SetPreferences(updates.Preferences{Channel: updates.Beta, Automatic: true})
		beta := h.take(t, true)
		posted()
		h.want(t, updates.Checking, nil, nil)
		offer := new("current beta")
		h.complete(beta, reply{offer: offer})
		h.want(t, updates.OfferAvailable, offer, nil)

		h.c.SetPreferences(updates.Preferences{Channel: updates.Stable})
		h.want(t, updates.Idle, nil, nil)
		h.expectQuiet(t)
		h.c.CheckNow()
		manual := h.take(t, false)
		h.c.SetPreferences(updates.Preferences{Channel: updates.Beta})
		mustCancel(t, manual)
		h.complete(manual, reply{err: errors.New("old channel error")})
		h.want(t, updates.Idle, nil, nil)
		h.expectQuiet(t)
	})
}

func TestBackgroundAndCloseDiscardResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, local.Memory())
		h.c.SetActive(true)
		launch := h.take(t, false)
		h.c.SetActive(false)
		mustCancel(t, launch)
		h.complete(launch, reply{offer: new("background")})
		h.want(t, updates.Idle, nil, nil)
		h.expectQuiet(t)

		h.c.SetActive(true)
		call := h.take(t, false)
		call.reply <- reply{offer: new("closed")}
		posted := h.nextPost(t)
		notices := len(h.notices)
		h.c.Close()
		h.c.Close()
		mustCancel(t, call)
		posted()
		h.c.SetActive(true)
		h.c.CheckNow()
		h.c.SetPreferences(updates.Preferences{Channel: updates.Beta})
		h.want(t, updates.Unavailable, nil, nil)
		h.expectQuiet(t)
		if len(h.notices) != notices {
			t.Fatal("closed checker notified its former UI")
		}
	})
}

func TestCloseDisarmsPeriodicTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, local.Memory())
		h.c.SetActive(true)
		h.complete(h.take(t, false), reply{})
		h.c.Close()
		h.expectQuiet(t)
	})
}

func TestNoBackendNeverSchedulesOrChecks(t *testing.T) {
	ui := &eventLoop{}
	profile := local.Memory()
	c := updates.New[string](ui, profile, nil, nil) // demo, dev or Nix
	c.SetActive(true)
	c.CheckNow()
	c.SetPreferences(updates.Preferences{Channel: updates.Beta, Automatic: true})
	c.CheckNow()
	if c.State().Status != updates.Unavailable || ui.tick != nil {
		t.Fatal("a check was started or scheduled without a backend")
	}
	wantPreferences(t, updates.New[string](nil, profile, nil, nil), updates.Preferences{Channel: updates.Beta, Automatic: true}, false)
	c.Close()
}

type eventLoop struct {
	posts chan func()
	tick  func()
	delay time.Duration
}

func (u *eventLoop) Post(f func()) { u.posts <- f }
func (u *eventLoop) After(d time.Duration, f func()) func() {
	if u.tick != nil {
		panic("duplicate armed timer")
	}
	u.delay, u.tick = d, f
	return func() { u.tick = nil }
}

type request struct {
	ctx   context.Context
	beta  bool
	reply chan reply
}

type reply struct {
	offer *string
	err   error
}

type harness struct {
	c       *updates.Checker[string]
	ui      *eventLoop
	calls   chan request
	notices []updates.State[string]
}

func newHarness(t *testing.T, p local.Profile) *harness {
	h := &harness{ui: &eventLoop{posts: make(chan func(), 8)}, calls: make(chan request, 8)}
	h.c = updates.New(h.ui, p, func(ctx context.Context, beta bool) (*string, error) {
		r := request{ctx, beta, make(chan reply, 1)}
		h.calls <- r
		select {
		case v := <-r.reply:
			return v.offer, v.err // deliberately can return after cancellation
		case <-t.Context().Done():
			return nil, t.Context().Err()
		}
	}, func() { h.notices = append(h.notices, h.c.State()) })
	t.Cleanup(h.c.Close)
	return h
}

func (h *harness) take(t *testing.T, beta bool) request {
	t.Helper()
	synctest.Wait()
	select {
	case r := <-h.calls:
		if r.beta != beta {
			t.Fatalf("check beta = %v, want %v", r.beta, beta)
		}
		return r
	default:
		t.Fatal("backend was not called")
		return request{}
	}
}

func (h *harness) expectQuiet(t *testing.T) {
	t.Helper()
	synctest.Wait()
	if len(h.calls) != 0 || h.ui.tick != nil {
		t.Fatal("unexpected check or periodic timer")
	}
}

func (h *harness) nextPost(t *testing.T) func() {
	t.Helper()
	synctest.Wait()
	select {
	case f := <-h.ui.posts:
		return f
	default:
		t.Fatal("result was not posted to UI")
		return nil
	}
}

func (h *harness) complete(r request, v reply) {
	r.reply <- v
	synctest.Wait()
	for len(h.ui.posts) != 0 {
		(<-h.ui.posts)()
	}
}

func (h *harness) fireTimer(t *testing.T) {
	t.Helper()
	if h.ui.delay <= 0 || h.ui.tick == nil {
		t.Fatal("no positive periodic delay was scheduled")
	}
	tick := h.ui.tick
	h.ui.tick = nil
	tick()
}

func (h *harness) want(t *testing.T, status updates.Status, offer *string, err error) {
	t.Helper()
	s := h.c.State()
	if s.Status != status || s.Offer != offer || s.Err != err {
		t.Fatalf("state = %+v, want status %v, offer %v, err %v", s, status, offer, err)
	}
	if status != updates.Unavailable && (len(h.notices) == 0 || h.notices[len(h.notices)-1] != s) {
		t.Fatal("UI was not notified of the visible state")
	}
}

func mustCancel(t *testing.T, r request) {
	t.Helper()
	if r.ctx.Err() != context.Canceled {
		t.Fatal("backend context was not canceled")
	}
}

func wantPreferences(t *testing.T, c *updates.Checker[string], prefs updates.Preferences, wantError bool) {
	t.Helper()
	if s := c.State(); s.Preferences != prefs || (s.SettingsError != nil) != wantError {
		t.Fatalf("preferences = %+v (error %v), want %+v (error present: %t)", s.Preferences, s.SettingsError, prefs, wantError)
	}
}

func diskProfile(t *testing.T) (local.Profile, string) {
	t.Helper()
	t.Setenv("TAU_TOKEN_DIR", "")
	root := t.TempDir()
	must(t, os.Chmod(root, 0700))
	return reopen(t, root), root
}

func reopen(t *testing.T, root string) local.Profile {
	t.Helper()
	p, err := local.Open(root, testTokens{})
	must(t, err)
	return p
}

func writeSettings(t *testing.T, root, source string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(root, "settings.toml"), []byte(source), 0600))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type testTokens struct{}

func (testTokens) Save(string, string, string) error { return nil }
func (testTokens) Delete(string, string) error       { return nil }
func (testTokens) Load(string, string) (string, error) {
	return "", fs.ErrNotExist
}
