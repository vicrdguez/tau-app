package updates

import (
	"errors"
	"fmt"

	"tau/internal/local"
)

// Channel is the release channel selected on this device.
type Channel string

const (
	Stable Channel = "stable"
	Beta   Channel = "beta"
)

// Preferences belong to the device, not the currently paired server.
type Preferences struct {
	Channel   Channel
	Automatic bool
}

const (
	settingsTable = "updates"
	channelKey    = "channel"
	automaticKey  = "automatic"
)

func loadPreferences(profile local.Profile) (Preferences, error) {
	s, err := profile.Settings()
	if err != nil {
		return Preferences{Channel: Stable}, fmt.Errorf("could not read update settings: %w", err)
	}
	return parsePreferences(s)
}

func parsePreferences(s local.Settings) (Preferences, error) {
	p := Preferences{Channel: Stable}
	var table map[string]any
	if raw, exists := s.Values[settingsTable]; exists {
		var ok bool
		table, ok = raw.(map[string]any)
		if !ok {
			return p, errors.New("settings.toml: updates must be a table")
		}
	}
	if raw, exists := table[channelKey]; exists {
		channel, _ := raw.(string)
		switch Channel(channel) {
		case Stable, Beta:
			p.Channel = Channel(channel)
		default:
			return p, errors.New("settings.toml: updates.channel must be stable or beta")
		}
	}
	p.Automatic = true
	if raw, exists := table[automaticKey]; exists {
		automatic, ok := raw.(bool)
		p.Automatic = automatic
		if !ok {
			return p, errors.New("settings.toml: updates.automatic must be true or false")
		}
	}
	return p, nil
}

func savePreferences(profile local.Profile, p Preferences) error {
	return profile.EditSettings([]local.SettingEdit{
		{Path: []string{settingsTable, channelKey}, Value: string(p.Channel)},
		{Path: []string{settingsTable, automaticKey}, Value: p.Automatic},
	}, func(candidate local.Settings) error {
		saved, err := parsePreferences(candidate)
		if err != nil {
			return err
		}
		if saved != p {
			return errors.New("settings.toml would load different update preferences")
		}
		return nil
	})
}
