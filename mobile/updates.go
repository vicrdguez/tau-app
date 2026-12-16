package main

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/local"
	"tau/internal/updates"
)

// One per Android release window, independent of which server is paired.
type phoneUpdates struct {
	version string
	checker *updates.Checker[phoneUpdate]
	changed *ui.Signal[int]
	edited  bool
}

func newPhoneUpdates(c *ui.Context, profile local.Profile, release phoneDistribution) *phoneUpdates {
	u := &phoneUpdates{version: release.version, changed: ui.NewSignal(0)}
	u.checker = updates.New(c, profile, release.check, func() { u.changed.Set(u.changed.Peek() + 1) })
	return u
}

func (u *phoneUpdates) state() updates.State[phoneUpdate] {
	u.changed.Get()
	return u.checker.State()
}

type updatesRoute struct{}

func (updatesRoute) view(a *app) { a.updates.view(a.back) }

func (u *phoneUpdates) homeEntry(open func()) {
	phoneButton("Updates", open).Style(style.Width(style.Fill), style.Padding(0, 12),
		style.Justify(style.Start), style.Background(style.Palette.Surface)).Children(func() {
		ui.Text("Updates").Style(style.FontWeight(style.Semibold))
		spacer()
		ui.DynamicOn(func() bool { return u.state().Status == updates.OfferAvailable }, func(available bool) {
			if available {
				ui.Text("Update available").Style(metaText, style.TextColor(style.Palette.Accent))
			}
		})
		ui.Text("›").Style(metaText, style.FontSize(20)).AccessHidden(true)
	})
}

func (u *phoneUpdates) view(back func()) {
	prefs := u.checker.State().Preferences
	selected := 0
	if prefs.Channel == updates.Beta {
		selected = 1
	}
	channel := ui.NewSignal(selected)
	automatic := ui.NewSignal(prefs.Automatic)
	ui.Watch(func() updates.Preferences {
		selected := updates.Stable
		if channel.Get() == 1 {
			selected = updates.Beta
		}
		return updates.Preferences{Channel: selected, Automatic: automatic.Get()}
	}, func(prefs, _ updates.Preferences) {
		if prefs != u.checker.State().Preferences {
			u.edited = true
			u.checker.SetPreferences(prefs)
		}
	})

	phoneScreen(func() {
		phoneBar(func() {
			phoneButton("Back", back).Style(style.Padding(0, 6)).Children(func() { ui.Text("‹  Back") })
			titleText("Updates")
		})
	}, func() {
		ui.Column().Style(style.Width(style.Fill), style.Background(style.Palette.Surface),
			style.Radius(8), style.Padding(12), style.Gap(4)).Children(func() {
			ui.Text("Installed version").Style(metaText)
			ui.Text(u.version).Style(style.FontSize(20), style.BreakAll(true))
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
			ui.Text("Release channel").Style(metaText, style.FontWeight(style.Semibold))
			choices := ui.Segmented(channel, "Stable", "Beta").FillEqually()
			choices.Label("Release channel")
			for i := range 2 {
				choices.Choice(i).Style(style.MinHeight(48), style.TextColor(style.Palette.TextMuted),
					style.Checked(style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText), style.FontWeight(style.Semibold)))
			}
			ui.Text(func() string {
				if channel.Get() == 1 {
					return "Includes early builds and newer stable releases."
				}
				return "Only newer stable releases. Switching never downgrades Tau."
			}).Style(metaText)
		})
		ui.Column().Style(style.Width(style.Fill)).Children(func() {
			ui.Switch(automatic, "Automatic checks").Style(style.Width(style.Fill), style.MinHeight(48))
			ui.Text("Checks GitHub on launch and while Tau is in use.").Style(metaText)
		})
		ui.Dynamic(func() {
			if u.state().SettingsError != nil {
				if u.edited {
					errorLine("Couldn't save update preferences. Changes last until you close Tau.")
				} else {
					errorLine("Couldn't read update preferences. Automatic checks are off.")
				}
			}
		})
		ui.Box().Style(line)
		ui.DynamicOn(u.state, u.result)
	}, func() {
		phoneButton("Check now", u.checker.CheckNow).Disabled(func() bool { return u.state().Status == updates.Checking }).
			Style(style.Width(style.Fill), style.MinHeight(52), style.Background(style.Palette.Surface),
				style.Disabled(style.TextColor(style.Palette.TextMuted)), style.FontWeight(style.Semibold)).
			Children(func() { ui.Text("Check now") })
	})
}

func (u *phoneUpdates) result(s updates.State[phoneUpdate]) {
	switch s.Status {
	case updates.Idle:
		noticeText("Check now to look for updates.")
	case updates.Checking:
		noticeText("Checking GitHub for updates…")
	case updates.Failed:
		errorLine("Couldn't check for updates. Check your internet connection and try again.")
	case updates.UpToDate:
		noticeText("You're up to date on this channel.")
	case updates.OfferAvailable:
		offer := s.Offer
		c := ui.Current()
		problem := ui.NewSignal(false)
		ui.Text(offer.Version+" is available").Role(ui.RoleHeading).Style(style.FontSize(18), style.FontWeight(style.Semibold))
		ui.Text("Open the downloaded APK in your browser. Approve the update in Android and, if asked, allow installs from your browser.").Style(metaText)
		pairButton("Download APK in browser", func() {
			if u.checker.State().Offer != offer {
				return
			}
			problem.Set(false)
			c.OpenURLThen(offer.URL, func(err error) { problem.Set(err != nil) })
		}, func() bool { return true })
		ui.DynamicOn(problem.Get, func(failed bool) {
			if failed {
				errorLine("Couldn't open your browser. Check that a browser is installed and try again.")
			}
		})
	}
}
