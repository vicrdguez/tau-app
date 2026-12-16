package main

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"tau/internal/local"
)

// Shared Go so the production host wiring is type-checked without an NDK.
// Only the Android entry point calls this. The desktop entry is Demo-only.
func runAndroidPhone() error {
	release := installedPhone(releaseVersion, releaseCode, checkPhoneUpdate)
	activity := newPhoneActivity()
	activity.setFocused(false)
	off := activity.bindApp()
	defer off()

	mygo.App.SetName("Tau")
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{
			Title: "Tau",
			Content: ui.View(func() {
				mountPhoneSession(func() (local.Profile, error) {
					dir, err := mygo.App.Path(mygo.PathUserData)
					if err != nil {
						return local.Profile{}, err
					}
					return openPhoneProfile(dir, phoneSecrets{})
				}, activity, release)
			}),
		})
		activity.bindWindow(w)
	})
	mygo.App.OnWindowAllClosed(mygo.App.Quit)
	return mygo.App.Run()
}
