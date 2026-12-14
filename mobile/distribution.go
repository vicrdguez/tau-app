package main

import (
	"context"
	"strconv"
)

// Set by the Android release linker flags. Both are empty in local builds.
var releaseVersion, releaseCode string

type phoneDistribution struct {
	version string
	check   func(context.Context, bool) (*phoneUpdate, error)
}

// Only the Android host supplies a release distribution. Bad or missing
// stamps leave updates unavailable without preventing use of the phone.
func installedPhone(version, code string, check func(context.Context, int, bool) (*phoneUpdate, error)) phoneDistribution {
	installed, err := strconv.Atoi(code)
	tag := phoneReleaseTag.FindStringSubmatch("v" + version)
	if err != nil || installed <= phoneCodeBase || installed > phoneMaxCode || strconv.Itoa(installed) != code || tag == nil {
		return phoneDistribution{}
	}
	if tag[4] != "" && tag[4] != strconv.Itoa(installed-phoneCodeBase) {
		return phoneDistribution{}
	}
	return phoneDistribution{version: version, check: func(ctx context.Context, beta bool) (*phoneUpdate, error) {
		return check(ctx, installed, beta)
	}}
}
