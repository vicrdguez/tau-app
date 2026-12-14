package main

import (
	"tau/design"
	"tau/internal/client"
)

func newDemo() (appOptions, error) {
	// DemoProfile never consults the desktop profile, environment variables,
	// network, or keyring. Its paired server and settings share a memory store.
	p, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		return appOptions{}, err
	}
	// The fixture seeds the desktop's Ember setting. The phone starts in Ink.
	if err := p.EditSetting([]string{"theme"}, nil); err != nil {
		return appOptions{}, err
	}
	if err := p.EditSetting([]string{"last_project"}, "render-core"); err != nil {
		return appOptions{}, err
	}
	return appOptions{
		Profile: p, Server: server, Demo: true,
		Dial: func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) },
	}, nil
}
