package app

import (
	"fmt"
	"os"

	"github.com/egoist/mygo"
)

// The desktop release and Nix package each set only their own version.
var releaseVersion string
var nixVersion string

func configureDistribution() error {
	version := releaseVersion
	if version == "" {
		version = nixVersion
	}
	mygo.App.SetVersion(version)

	// Explicit overrides and the Nix asset path (set by cmd/tau) take priority.
	if os.Getenv("TAU_ASSETS") != "" {
		return nil
	}
	dir, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return fmt.Errorf("locate tau runtime assets: %w", err)
	}
	return os.Setenv("TAU_ASSETS", dir)
}
