package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

const legacyKeys = `
[keys."open.home"]
"<leader>oh" = "<leader>oy" # my home key
[keys."help.keys"]
"<leader>hk" = "<Space>ax" # local-private-key
`

func diskCommandProfile(t *testing.T) (local.Profile, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	tokens := filepath.Join(dir, "tokens")
	t.Setenv("TAU_TOKEN_DIR", tokens)
	p, err := local.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Remember("https://tau.example", "test-device", "test-token"); err != nil {
		t.Fatal(err)
	}
	return p, filepath.Join(dir, "settings.toml")
}

func settingsRoot(t *testing.T, p local.Profile) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: p, Dial: func(e client.Env) *client.Client { return client.Demo(design.Fixture, e) }, Paired: func(s PairedSession) ShellOptions {
			page := func(label string) Screen {
				return Screen{Ctx: keys.List, View: func(*App, Route) { ui.Text(label) }}
			}
			o := ShellOptions{Initial: Route{Kind: RouteConversations}, Pages: Pages{
				Home: page("Paired Home"), Conversations: page("Paired Conversations"),
			}}
			InstallCommands(&o, s.Profile)
			return o
		}})
	}, 1200, 800)
	t.Cleanup(tt.Close)
	return tt
}

func writeSettingsSource(t *testing.T, file, source string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertSettingsSource(t *testing.T, file, want string) {
	t.Helper()
	got, err := os.ReadFile(file)
	if err != nil || string(got) != want {
		t.Fatalf("settings on disk = %q, %v; want %q", got, err, want)
	}
}

func assertSettingsText(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	if !tt.HasText(want) {
		t.Fatalf("missing %q in %q", want, tt.Texts())
	}
}

func TestSettingsPreferencesIgnoreAndPreserveLegacyKeys(t *testing.T) {
	p, file := diskCommandProfile(t)
	const prefs = "# my settings\ntheme = \"ember\" # theme note\nreading_width = 840 # column note\nmotion = false\nunknown = 'leave alone'\n"
	writeSettingsSource(t, file, prefs+legacyKeys)

	checkKeys := func(tt *ui.Tester) {
		t.Helper()
		workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyY)
		assertSettingsText(t, tt, "Paired Conversations")
		workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyH)
		assertSettingsText(t, tt, "Paired Home")
		workspaceKeys(tt, ui.KeySpace, ui.KeyA, ui.KeyX)
		if tt.Focused("Filter keys") {
			t.Fatal("old keys opened Keys help")
		}
		workspaceKeys(tt, ui.KeySpace, ui.KeyH, ui.KeyK)
		assertSettingsText(t, tt, "every key in keymap.toml")
		tt.Key(0, ui.KeyEscape)
	}
	checkKeys(settingsRoot(t, p))

	tt := settingsRoot(t, p)
	workspaceKeys(tt, ui.KeySpace, ui.KeyH, ui.KeyT)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Type("theme")
	assertSettingsText(t, tt, "ember-soft")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("reading width")
	tt.Key(ui.Ctrl, ui.KeyL)
	assertSettingsText(t, tt, "880 px")
	want := strings.Replace(strings.Replace(prefs, `"ember"`, `"ember-soft"`, 1), "840", "880", 1)
	assertSettingsSource(t, file, want+legacyKeys)
	tt.Key(0, ui.KeyEscape)
	checkKeys(tt)
	checkKeys(settingsRoot(t, p))
}

func TestSettingsApplyForSessionWhenSaveFails(t *testing.T) {
	for _, tc := range []struct{ name, why, nextTheme string }{
		{"malformed", "line 2: invalid settings TOML", "tau-paper"},
		{"unreadable", "could not read settings.toml", "tau-paper"},
		{"unwritable", "could not save settings.toml", "ember-soft"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, file := diskCommandProfile(t)
			const secret = "local-private-marker"
			const valid = "# " + secret + "\ntheme = \"ember\"\n"
			const malformed = "theme = \"ember\"\nreading_width 760 # " + secret + "\n"
			source := valid
			switch tc.name {
			case "malformed":
				source = malformed
			case "unreadable":
				if err := os.Mkdir(file, 0700); err != nil {
					t.Fatal(err)
				}
				file = filepath.Join(file, secret)
			}
			writeSettingsSource(t, file, source)
			tt := settingsRoot(t, p)
			if tc.name == "unwritable" {
				if os.Geteuid() == 0 {
					t.Skip("root can write to a read-only profile directory")
				}
				dir := filepath.Dir(file)
				t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
				if err := os.Chmod(dir, 0500); err != nil {
					t.Fatal(err)
				}
			}
			workspaceKeys(tt, ui.KeySpace, ui.KeyH, ui.KeyT)
			colon(tt, "messages")
			tt.Key(0, ui.KeyEnter)
			assertSettingsText(t, tt, tc.why+" · not saved, so this lasts until you quit")
			if tt.HasText(secret) || tt.HasText("reading_width 760") {
				t.Fatal("settings feedback exposed raw input or a path")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Key(ui.Cmd, ui.KeyComma)
			tt.Type("theme")
			assertSettingsText(t, tt, tc.nextTheme)
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("reading width")
			tt.Key(ui.Ctrl, ui.KeyL)
			assertSettingsText(t, tt, "880 px")
			assertSettingsText(t, tt, "not saved, so this lasts until you quit")
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("theme")
			assertSettingsText(t, tt, tc.nextTheme)
			assertSettingsSource(t, file, source)
		})
	}
}

func TestSettingsCtrlXIsInert(t *testing.T) {
	p, file := diskCommandProfile(t)
	const source = "theme = \"ember\"\n" + legacyKeys
	writeSettingsSource(t, file, source)
	tt := settingsRoot(t, p)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Type("theme")
	assertSettingsText(t, tt, "ember")
	tt.Key(ui.Ctrl, ui.KeyX)
	if !tt.Focused("Filter settings") || !tt.HasExactText("ember") {
		t.Fatalf("Ctrl-X left Settings or changed the selected preference: %q", tt.Texts())
	}
	assertSettingsSource(t, file, source)
	tt.Key(0, ui.KeyEnter)
	assertSettingsText(t, tt, "ember-soft")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(":home")
	tt.Key(0, ui.KeyEnter)
	if tt.HasText("New key") || tt.HasExactText("home") || tt.HasText("not saved") || !tt.Focused("Filter settings") {
		t.Fatalf("Enter on an empty Settings filter was not inert: %q", tt.Texts())
	}
	assertSettingsSource(t, file, strings.Replace(source, "\"ember\"", "\"ember-soft\"", 1))
}
