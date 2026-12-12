package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/content"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

type commandSettings struct {
	profile  local.Profile
	prefs    commandPreferences
	keymap   *keys.Map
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
var settingsVariants = []Variant{Ember, EmberSoft, EmberLight}

func parsePreferences(values map[string]any) (commandPreferences, []string) {
	p := commandPreferences{Ember, readingWidths.Measure, true}
	var problems []string
	if v, ok := values["theme"]; ok {
		if x, ok := v.(string); ok && slices.Contains(settingsVariants, Variant(x)) {
			p.variant = Variant(x)
		} else {
			problems = append(problems, "theme must be ember, ember-soft or ember-light")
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
		km, _ := loadSettingsKeys(nil)
		return commandSettings{profile, prefs, km, []string{settingsReadError(err)}}
	}
	prefs, problems := parsePreferences(settings.Values)
	km, refusals := loadSettingsKeys(settings.Source)
	return commandSettings{profile, prefs, km, appendKeyRefusals(problems, refusals)}
}

func loadSettingsKeys(source []byte) (*keys.Map, []keys.OverrideError) {
	km, refusals, err := keys.Load(design.Keymap, source)
	if err != nil {
		panic(err) // the embedded design keymap is invalid
	}
	return km, refusals
}

func settingsReadError(err error) string {
	var p toml.ParseError
	if errors.As(err, &p) {
		return fmt.Sprintf("line %d: invalid settings TOML", p.Position.Line)
	}
	return "could not read settings.toml"
}

func appendKeyRefusals(problems []string, refusals []keys.OverrideError) []string {
	for _, p := range refusals {
		// Some resolver errors include the actual TOML value. Show the
		// reason and line, never an untrusted key sequence or source line.
		reason := p.Reason
		switch {
		case strings.HasPrefix(reason, "invalid key"),
			strings.HasPrefix(reason, "unclosed key"),
			strings.HasPrefix(reason, "non-printing key"):
			reason = "invalid key sequence"
		case strings.HasPrefix(reason, "no which-key group for "):
			reason = "no which-key group for that prefix"
		case strings.Contains(reason, " overlaps "):
			reason = "key conflicts with another binding"
		}
		problems = append(problems, fmt.Sprintf("line %d: %s", p.Line, content.Escape(reason)))
	}
	return problems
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

// Only surviving moves participate in a new key batch. This also includes
// session-only moves, which need not have a readable or writable file behind them.
func effectiveOverrides(km *keys.Map) map[string]map[string]string {
	out := make(map[string]map[string]string)
	for _, e := range km.Entries() {
		for _, b := range e.Bindings {
			if slices.Equal(b.Design, b.Sequence) {
				continue
			}
			id := string(e.ID)
			if out[id] == nil {
				out[id] = make(map[string]string)
			}
			out[id][keys.Written(b.Design)] = keys.Written(b.Sequence)
		}
	}
	return out
}

func rebindSettings(km *keys.Map, edits []local.SettingEdit) (*keys.Map, string) {
	moves := effectiveOverrides(km)
	for _, edit := range edits {
		id, designKey := edit.Path[1], edit.Path[2]
		if edit.Value == nil {
			delete(moves[id], designKey)
		} else {
			if moves[id] == nil {
				moves[id] = make(map[string]string)
			}
			moves[id][designKey] = edit.Value.(string)
		}
	}
	var source bytes.Buffer
	if err := toml.NewEncoder(&source).Encode(map[string]any{"keys": moves}); err != nil {
		panic(err) // the candidate contains only string keys and values
	}
	next, refusals := loadSettingsKeys(source.Bytes())
	if len(refusals) != 0 {
		return nil, "proposed keys: " + strings.Join(appendKeyRefusals(nil, refusals), " · ")
	}
	return next, ""
}

var errSettingsReadback = errors.New("settings.toml would load different settings")

// A valid live change does not depend on I/O. EditSettings re-reads the file
// and preserves unrelated text. Check the effective result before writing:
// a key change must not awaken an old refusal or displace a live binding.
func (a *App) changeSettings(prefs commandPreferences, km *keys.Map, edits []local.SettingEdit) string {
	s := a.commands.settings
	if s.prefs.variant != prefs.variant {
		a.SetVariant(prefs.variant)
	}
	if s.prefs.motion != prefs.motion {
		a.SetReduceMotion(!prefs.motion)
	}
	a.commands.width.Set(prefs.width)
	if s.keymap != km {
		a.SetKeymap(km)
	}
	s.prefs, s.keymap = prefs, km

	var problems []string
	err := s.profile.EditSettings(edits, func(candidate local.Settings) error {
		saved, prefsProblems := parsePreferences(candidate.Values)
		savedKeys, refusals := loadSettingsKeys(candidate.Source)
		if saved != prefs || !maps.EqualFunc(effectiveOverrides(savedKeys), effectiveOverrides(km), maps.Equal) {
			return errSettingsReadback
		}
		for _, r := range refusals {
			for _, e := range edits {
				if len(e.Path) == 3 && e.Path[1] == string(r.Command) && e.Path[2] == r.Design {
					return errSettingsReadback
				}
			}
		}
		problems = appendKeyRefusals(prefsProblems, refusals)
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

func (a *App) changePreference(path string, by int) string {
	s := a.commands.settings
	p := s.prefs
	var value any
	switch path {
	case "theme":
		i := slices.Index(settingsVariants, p.variant)
		p.variant = settingsVariants[(i+len(settingsVariants)+by)%len(settingsVariants)]
		value = string(p.variant)
	case "reading_width":
		p.width = max(readingWidths.Min, min(readingWidths.Max, p.width+by*readingWidths.Step))
		value = p.width
	case "motion":
		p.motion = !p.motion
		value = p.motion
	}
	return a.changeSettings(p, s.keymap, []local.SettingEdit{{Path: []string{path}, Value: value}})
}

type settingsBinding struct {
	id     keys.CommandID
	design string
}

func (b settingsBinding) name() string { return string(b.id) + "/" + b.design }
func (b settingsBinding) edit(value any) local.SettingEdit {
	return local.SettingEdit{Path: []string{"keys", string(b.id), b.design}, Value: value}
}

func (a *App) openSettings(r Run) {
	s := a.commands.settings
	feedback := ui.NewSignal(strings.Join(s.problems, " · "))
	version := ui.NewSignal(0)
	recording := ui.NewSignal(false)
	typed := ui.NewSignal("")
	var sequence []keys.Key
	var capture settingsBinding
	var staged []local.SettingEdit
	bindings := map[string]settingsBinding{}
	totalKeys := 0
	rows := func(q string) []PickerRow {
		_ = version.Get()
		p := s.prefs
		out := []PickerRow{
			{ID: "theme", Group: "Preferences", Label: "theme", Meta: string(p.variant)},
			{ID: "reading_width", Group: "Preferences", Label: "reading width", Meta: fmt.Sprintf("%d px", p.width)},
			{ID: "motion", Group: "Preferences", Label: "motion", Meta: map[bool]string{true: "on", false: "off"}[p.motion]},
		}
		for _, e := range a.Keymap().Entries() {
			first := make(map[string]int)
			for _, b := range e.Bindings {
				design := keys.Written(b.Design)
				context := fmt.Sprintf("%s · %s", b.Context, modeLabel(b.Mode))
				if i, ok := first[design]; ok {
					out[i].Meta += ", " + context
					if out[i].Why == "" {
						out[i].Why = b.Fixed
					}
					continue
				}
				key := settingsBinding{e.ID, design}
				bindings[key.name()] = key
				first[design] = len(out)
				row := PickerRow{ID: key.name(), Group: "Keys", Label: e.Desc, Meta: context, Why: b.Fixed, Keys: []keys.Binding{b}}
				if e.Ex != "" && !strings.HasPrefix(e.Ex, "-") {
					row.Detail = ":" + e.Ex
				}
				out = append(out, row)
			}
		}
		totalKeys = len(out) - 3
		return slices.DeleteFunc(out, func(r PickerRow) bool { return !r.Matches(q) })
	}
	refresh := func(why string) {
		feedback.Set(why)
		version.Set(version.Peek() + 1)
	}
	stage := func(b settingsBinding, value any) {
		edit := b.edit(value)
		staged = slices.DeleteFunc(staged, func(e local.SettingEdit) bool { return slices.Equal(e.Path, edit.Path) })
		staged = append(staged, edit)
		km, why := rebindSettings(s.keymap, staged)
		if why != "" {
			feedback.Set(why)
			a.Say(why)
			return
		}
		refresh(a.changeSettings(s.prefs, km, staged))
		staged = nil
	}
	begin := func(row PickerRow, by int, activate bool) {
		if row.ID == "" {
			return
		}
		if b, ok := bindings[row.ID]; ok {
			if !activate {
				return
			}
			if row.Why != "" {
				feedback.Set(row.Why)
				return
			}
			capture, sequence = b, nil
			typed.Set("")
			recording.Set(true)
		} else {
			// A preference is a separate edit; never commit a still-invalid
			// key batch as a side effect of changing a preference.
			refresh(a.changePreference(row.ID, by))
		}
	}
	controls := pickerControls{settings: true, verb: "change", capturing: recording.Get}
	controls.count = func(n, total int, q string) string {
		if strings.TrimSpace(q) != "" {
			return fmt.Sprintf("%d of %d settings", n, total)
		}
		return fmt.Sprintf("3 preferences · %d keys", totalKeys)
	}
	controls.status = func() string {
		if recording.Get() {
			return "New key " + typed.Get() + " · ⏎ keep · Esc cancel"
		}
		return feedback.Get()
	}
	controls.capture = func(ev ui.KeyEvent) bool {
		if !recording.Peek() {
			return false
		}
		if ev.Repeat {
			return true
		}
		k, ok := nativeKey(ev)
		if !ok {
			return true
		}
		switch k {
		case "<Esc>", "<C-c>":
			recording.Set(false)
		case "<CR>":
			if len(sequence) > 0 {
				recording.Set(false)
				stage(capture, keys.Written(sequence))
			}
		case "<BS>":
			if len(sequence) > 0 {
				sequence = sequence[:len(sequence)-1]
			}
		default:
			if len(sequence) < 4 {
				sequence = append(sequence, k)
			}
		}
		typed.Set(keys.Display(sequence))
		return true
	}
	controls.choose = func(p *picker, row PickerRow, _ bool) {
		p.selected.Set(row.ID)
		if p.input != nil {
			p.input.Focus(ui.FocusOptions{PreventScroll: true})
		}
		begin(row, 1, true)
	}
	controls.handle = func(p *picker, k keys.Key, repeat bool) bool {
		switch k {
		case "<C-h>", "<Left>", "<C-l>", "<Right>", "<C-x>":
			if repeat {
				return true
			}
			rows := p.visible()
			if i := p.current(rows); i >= 0 {
				row := rows[i]
				switch k {
				case "<C-x>":
					if b, ok := bindings[row.ID]; ok {
						if row.Why != "" {
							feedback.Set(row.Why)
						} else {
							stage(b, nil)
						}
					}
				case "<C-h>", "<Left>":
					begin(row, -1, false)
				default:
					begin(row, 1, false)
				}
			}
			return true
		}
		return false
	}
	a.openPicker(PickerOptions{Title: "Settings", Meta: "settings.toml", Label: "Filter settings", Noun: "setting", Keep: r.Target, Rows: rows}, controls)
}

func modeLabel(m keys.Mode) string {
	switch m {
	case keys.Normal:
		return "Normal"
	case keys.Visual:
		return "Visual"
	case keys.Insert:
		return "Insert"
	case keys.CommandMode:
		return "Command"
	case keys.ReadbackMode:
		return "Readback"
	case keys.HintMode:
		return "Hint"
	case keys.PeekMode:
		return "Peek"
	case keys.OutboxMode:
		return "Outbox"
	case keys.ServerMode:
		return "Server"
	default:
		return string(m)
	}
}
