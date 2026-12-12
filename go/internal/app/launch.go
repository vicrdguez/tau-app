package app

import (
	"fmt"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
)

// Launch opens one native tau window and runs the production event loop.
// Demo changes the client and its profile, not the shell or any screen.
func Launch(demo bool) error {
	if err := RegisterFonts(); err != nil {
		return err
	}
	o := RootOptions{Paired: workspaceMount}
	var err error
	if demo {
		o.Profile, _, o.demoEpoch, err = client.DemoProfile(design.Fixture)
		o.Dial = func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) }
	} else {
		o.Profile, err = OpenLiveProfile("")
	}
	if err != nil {
		return fmt.Errorf("open tau profile: %w", err)
	}
	settings := loadCommandSettings(o.Profile)
	for _, problem := range settings.problems {
		fmt.Fprintln(os.Stderr, "tau Go: settings.toml:", problem)
	}
	o.Variant, o.ReduceMotion = settings.prefs.variant, !settings.prefs.motion

	const title = "tau Go"
	mygo.App.SetName(title)
	if o.Variant == EmberLight {
		mygo.Theme.SetSource(mygo.ThemeLight)
	} else {
		mygo.Theme.SetSource(mygo.ThemeDark)
	}
	background := o.Variant.Color("surface.read")
	mygo.App.WhenReady(func() {
		var window *mygo.Window
		window = mygo.NewWindow(mygo.WindowOptions{
			Title: title, Width: 1280, Height: 800, MinWidth: 640, MinHeight: 480,
			UseContentSize: true, TitleBarStyle: mygo.TitleBarHiddenInset,
			BackgroundColor:        fmt.Sprintf("#%02x%02x%02x", background.R, background.G, background.B),
			ConsumeActivationClick: true,
			Content: ui.View(func() {
				o.Platform = NativePlatform(window)
				MountRoot(o)
			}),
		})
	})
	return mygo.App.Run()
}
