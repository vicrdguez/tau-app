package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/keys"
	"tau/internal/local"
)

type commandSettings struct {
	profile  local.Profile
	prefs    commandPreferences
	problems []string
}
type commandPreferences struct {
	variant Variant
	width   int
	motion  bool
}

var readingWidths = func() struct{ Measure, Min, Max, Step int } {
	var tokens struct {
		Tau struct {
			Layout struct {
				Reading struct{ Measure, Min, Max, Step int }
			}
		}
	}
	if err := json.Unmarshal(design.Tokens, &tokens); err != nil {
		panic(err)
	}
	r := tokens.Tau.Layout.Reading
	if r.Step <= 0 {
		panic("design tokens: missing reading measure")
	}
	return r
}()

func parsePreferences(values map[string]any) (commandPreferences, []string) {
	p := commandPreferences{defaultVariant, readingWidths.Measure, true}
	var problems []string
	if v, ok := values["theme"]; ok {
		name, _ := v.(string)
		// Profiles saved with the preview names keep their appearance.
		if name == "ink" || name == "paper" {
			name = "tau-" + name
		}
		if slices.Contains(settingsVariants, Variant(name)) {
			p.variant = Variant(name)
		} else {
			problems = append(problems, "theme must be tau-ink, tau-paper, ember, ember-soft or ember-light")
		}
	}
	if v, ok := values["reading_width"]; ok {
		if x, ok := v.(int64); ok {
			held := max(int64(readingWidths.Min), min(int64(readingWidths.Max), x))
			p.width = int(held)
			if x != held {
				problems = append(problems, fmt.Sprintf("reading_width %d is outside %d–%d px, so it is %d", x, readingWidths.Min, readingWidths.Max, held))
			}
		} else {
			problems = append(problems, fmt.Sprintf("reading_width takes a whole number of px from %d to %d", readingWidths.Min, readingWidths.Max))
		}
	}
	if v, ok := values["motion"]; ok {
		if x, ok := v.(bool); ok {
			p.motion = x
		} else {
			problems = append(problems, "motion must be true or false")
		}
	}
	return p, problems
}

func loadCommandSettings(profile local.Profile) commandSettings {
	settings, err := profile.Settings()
	if err != nil {
		prefs, _ := parsePreferences(nil)
		return commandSettings{profile, prefs, []string{settingsReadError(err)}}
	}
	prefs, problems := parsePreferences(settings.Values)
	return commandSettings{profile, prefs, problems}
}

func settingsReadError(err error) string {
	var p toml.ParseError
	if errors.As(err, &p) {
		return fmt.Sprintf("line %d: invalid settings TOML", p.Position.Line)
	}
	return "could not read settings.toml"
}

func (s *commandSession) reportSettings(a *App) {
	if s.settings == nil || len(s.settings.problems) == 0 {
		return
	}
	for _, p := range s.settings.problems {
		a.Say("settings.toml: " + p)
	}
	a.Say(fmt.Sprintf("settings.toml: %d %s · :messages", len(s.settings.problems),
		pluralNoun(len(s.settings.problems), "problem", "problems")))
}

func pluralNoun(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

var errSettingsReadback = errors.New("settings.toml would load different settings")

// A valid live change does not depend on I/O. EditSettings re-reads the file
// and preserves unrelated text, including legacy [keys]. Check that the
// saved preferences would match the live preferences before writing.
func (a *App) changeSettings(prefs commandPreferences, edit local.SettingEdit) string {
	s := a.commands.settings
	if s.prefs.variant != prefs.variant {
		a.SetVariant(prefs.variant)
	}
	if s.prefs.motion != prefs.motion {
		a.SetReduceMotion(!prefs.motion)
	}
	a.commands.width.Set(prefs.width)
	s.prefs = prefs

	var problems []string
	err := s.profile.EditSettings([]local.SettingEdit{edit}, func(candidate local.Settings) error {
		saved, prefsProblems := parsePreferences(candidate.Values)
		if saved != prefs {
			return errSettingsReadback
		}
		problems = prefsProblems
		return nil
	})
	if err == nil {
		s.problems = problems
		return ""
	}
	why := "could not save settings.toml"
	if errors.Is(err, errSettingsReadback) {
		why = errSettingsReadback.Error()
	} else if _, readErr := s.profile.Settings(); readErr != nil {
		why = settingsReadError(readErr)
	}
	why += " · not saved, so this lasts until you quit"
	a.Say(why)
	return why
}

func (a *App) cycleTheme(_ Run) { a.changePreference("theme", 1) }

func (a *App) appearanceTarget() Variant {
	switch a.theme.Get() {
	case Paper:
		return Ink
	case Ember, EmberSoft:
		return EmberLight
	case EmberLight:
		return Ember
	default:
		return Paper
	}
}

func (a *App) changeTheme(v Variant) string {
	p := a.commands.settings.prefs
	p.variant = v
	return a.changeSettings(p, local.SettingEdit{Path: []string{"theme"}, Value: string(v)})
}

func (a *App) changePreference(path string, by int) string {
	p := a.commands.settings.prefs
	var value any
	switch path {
	case "theme":
		i := slices.Index(settingsVariants, p.variant)
		return a.changeTheme(settingsVariants[(i+len(settingsVariants)+by)%len(settingsVariants)])
	case "reading_width":
		p.width = max(readingWidths.Min, min(readingWidths.Max, p.width+by*readingWidths.Step))
		value = p.width
	case "motion":
		p.motion = !p.motion
		value = p.motion
	}
	return a.changeSettings(p, local.SettingEdit{Path: []string{path}, Value: value})
}

func (a *App) openSettings(r Run) {
	s := a.commands.settings
	feedback := ui.NewSignal(strings.Join(s.problems, " · "))
	version := ui.NewSignal(0)
	rows := func(q string) []PickerRow {
		_ = version.Get()
		p := s.prefs
		out := []PickerRow{
			{ID: "theme", Group: "Preferences", Label: "theme", Meta: string(p.variant)},
			{ID: "reading_width", Group: "Preferences", Label: "reading width", Meta: fmt.Sprintf("%d px", p.width)},
			{ID: "motion", Group: "Preferences", Label: "motion", Meta: map[bool]string{true: "on", false: "off"}[p.motion]},
		}
		if a.updates != nil {
			out = append(out, a.updates.rows()...)
		}
		return slices.DeleteFunc(out, func(r PickerRow) bool { return !r.Matches(q) })
	}
	apply := func(row PickerRow, by int, activate bool) {
		if row.ID == "" || row.Why != "" {
			return
		}
		switch row.ID {
		case "theme", "reading_width", "motion":
			feedback.Set(a.changePreference(row.ID, by))
			version.Set(version.Peek() + 1)
		default:
			a.updates.choose(row.ID, activate)
		}
	}
	status := func() string {
		if a.updates != nil {
			if text := a.updates.feedback(); text != "" {
				if other := feedback.Get(); other != "" {
					return other + " · " + text
				}
				return text
			}
		}
		return feedback.Get()
	}
	controls := pickerControls{settings: true, verb: "change", status: status}
	controls.choose = func(p *picker, row PickerRow, _ bool) {
		if row.ID == "" || row.Why != "" {
			return
		}
		p.selected.Set(row.ID)
		if p.input != nil {
			p.input.Focus(ui.FocusOptions{PreventScroll: true})
		}
		apply(row, 1, true)
	}
	controls.handle = func(p *picker, k keys.Key, repeat bool) bool {
		switch k {
		case "<C-h>", "<Left>", "<C-l>", "<Right>":
			if repeat {
				return true
			}
			rows := p.visible()
			if i := p.current(rows); i >= 0 {
				by := 1
				if k == "<C-h>" || k == "<Left>" {
					by = -1
				}
				apply(rows[i], by, false)
			}
			return true
		}
		return false
	}
	a.openPicker(PickerOptions{Title: "Settings", Meta: "settings.toml", Label: "Filter settings", Noun: "setting", Keep: r.Target, Rows: rows}, controls)
}
