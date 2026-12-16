package app

import (
	"fmt"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
)

// Launch opens one native tau window and runs the production event loop.
// Demo changes the client and its profile, not the shell or any screen.
func Launch(demo bool) error {
	if err := configureDistribution(); err != nil {
		return err
	}
	if err := RegisterFonts(); err != nil {
		return err
	}
	o := RootOptions{Paired: workspaceMount,
		desktopUpdates: desktopUpdatesForBuild(demo, mygo.IsDev(), releaseVersion, nixVersion, mygo.Updater.Enabled),
	}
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
		fmt.Fprintln(os.Stderr, "tau: settings.toml:", problem)
	}
	o.Variant, o.ReduceMotion = settings.prefs.variant, !settings.prefs.motion

	const title = "tau"
	mygo.App.SetName(title)
	setNativeAppearance(o.Variant.dark())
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
				ctx := ui.Current()
				ui.Watch(ctx.Theme, func(theme, prev *ui.Theme) {
					if prev != nil && theme.Dark != prev.Dark {
						setNativeAppearance(theme.Dark)
					}
				})
			}),
		})
	})
	return mygo.App.Run()
}

func setNativeAppearance(dark bool) {
	if dark {
		mygo.Theme.SetSource(mygo.ThemeDark)
	} else {
		mygo.Theme.SetSource(mygo.ThemeLight)
	}
}
