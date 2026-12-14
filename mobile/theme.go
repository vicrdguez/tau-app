package main

import (
	"encoding/json"
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

type themeID string

const defaultTheme themeID = "tau-ink"

var themeChoices = [...]themeID{defaultTheme, "tau-paper", "ember", "ember-soft", "ember-light"}
var phoneThemes, themeErr = loadThemes(design.Tokens)

func loadThemes(data []byte) (map[themeID]*ui.Theme, error) {
	var tokens struct {
		Variants map[themeID]map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(data, &tokens); err != nil {
		return nil, err
	}
	themes := make(map[themeID]*ui.Theme, len(themeChoices))
	for _, id := range themeChoices {
		t := ui.DarkTheme()
		if id == "tau-paper" || id == "ember-light" {
			t = ui.LightTheme()
		}
		variant := tokens.Variants[id]
		for _, field := range []struct {
			group, name string
			color       *style.Color
		}{
			{"surface", "read", &t.Background},
			{"surface", "current", &t.Surface},
			{"surface", "bar", &t.SurfaceHover},
			{"surface", "cursor.read", &t.SurfacePressed},
			{"surface", "selection", &t.Selection},
			{"border", "hairline", &t.Border},
			{"border", "strong", &t.BorderStrong},
			{"rule", "focus", &t.Focus},
			{"fg", "default", &t.Text},
			{"fg", "muted", &t.TextMuted},
			{"state", "attn", &t.Accent},
			{"text", "ok", &t.Success},
			{"text", "failed", &t.Danger},
		} {
			var hex string
			if err := json.Unmarshal(variant[field.group][field.name], &hex); err != nil {
				return nil, fmt.Errorf("%s: unreadable %s.%s", id, field.group, field.name)
			}
			color, err := style.ParseHex(hex)
			if err != nil {
				return nil, fmt.Errorf("%s %s.%s: %w", id, field.group, field.name, err)
			}
			*field.color = color
		}
		// The palettes pair their attention color with the reading canvas.
		t.AccentText = t.Background
		t.AccentHover, t.AccentPressed = t.Accent, t.Accent
		t.Scrollbar = t.BorderStrong
		t.FontSize = 16
		themes[id] = t
	}
	return themes, nil
}

type preferences struct {
	theme   themeID
	project client.ProjectID
	problem string
}

func readPreferences(profile local.Profile) preferences {
	p := preferences{theme: defaultTheme}
	s, err := profile.Settings()
	if err != nil {
		p.problem = "Couldn't read phone settings."
		return p
	}
	if raw, exists := s.Values["theme"]; exists {
		name, _ := raw.(string)
		if id := themeID(name); phoneThemes[id] != nil {
			p.theme = id
		} else {
			p.problem = "Unknown phone theme. Using Tau Ink."
		}
	}
	if raw, exists := s.Values["last_project"]; exists {
		if id, ok := raw.(string); ok {
			p.project = client.ProjectID(id)
		} else {
			p.problem = "Couldn't read the last project."
		}
	}
	return p
}

func (a *app) chooseTheme(id themeID) {
	if err := a.profile.EditSetting([]string{"theme"}, string(id)); err != nil {
		a.pickerError.Set("Couldn't save theme. Check this phone's settings and try again.")
		return
	}
	a.theme.Set(id)
	a.settingsError.Set(readPreferences(a.profile).problem)
	a.picker.Set(noPicker)
}

func (a *app) chooseProject(id client.ProjectID) {
	if err := a.profile.EditSetting([]string{"last_project"}, string(id)); err != nil {
		a.pickerError.Set("Couldn't save project. Check this phone's settings and try again.")
		return
	}
	a.preferred.Set(id)
	a.settingsError.Set(readPreferences(a.profile).problem)
	a.picker.Set(noPicker)
}
