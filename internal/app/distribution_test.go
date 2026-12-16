package app

import (
	"os"
	"testing"

	"github.com/egoist/mygo"
)

func TestDistributionVersion(t *testing.T) {
	oldRelease, oldNix, oldVersion := releaseVersion, nixVersion, mygo.App.Version()
	t.Cleanup(func() {
		releaseVersion, nixVersion = oldRelease, oldNix
		mygo.App.SetVersion(oldVersion)
	})
	t.Setenv("TAU_ASSETS", t.TempDir())

	for _, tc := range []struct{ release, nix, want string }{
		{"0.2.1-beta.42+build.3", "0.1.0", "0.2.1-beta.42+build.3"},
		{"", "0.1.0", "0.1.0"},
		{"", "", ""},
	} {
		releaseVersion, nixVersion = tc.release, tc.nix
		if err := configureDistribution(); err != nil {
			t.Fatal(err)
		}
		if got := mygo.App.Version(); got != tc.want {
			t.Errorf("App.Version() = %q, want %q", got, tc.want)
		}
	}
}

func TestDistributionAssetPath(t *testing.T) {
	oldVersion := mygo.App.Version()
	bundled := t.TempDir()
	mygo.App.SetPath(mygo.PathResources, bundled)
	t.Cleanup(func() {
		mygo.App.SetPath(mygo.PathResources, "")
		mygo.App.SetVersion(oldVersion)
	})
	explicit := t.TempDir()
	for _, tc := range []struct{ assets, want string }{
		{explicit, explicit},
		{"", bundled},
	} {
		t.Setenv("TAU_ASSETS", tc.assets)
		if err := configureDistribution(); err != nil {
			t.Fatal(err)
		}
		if got := os.Getenv("TAU_ASSETS"); got != tc.want {
			t.Errorf("TAU_ASSETS = %q, want %q", got, tc.want)
		}
	}
}
