package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

const (
	movedHome   = "\n[keys.\"open.home\"]\n\"<leader>oh\" = \"<leader>oy\" # my home key\n"
	refusedHelp = "\n[keys.\"help.keys\"]\n\"<leader>hk\" = \"<Space>ax\" # refused\n"
)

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

func TestSettingsLaunchKeepsValidMoveBesideRefusal(t *testing.T) {
	for _, tc := range []struct{ name, refused string }{{"clean control", ""}, {"refused line", refusedHelp}} {
		t.Run(tc.name, func(t *testing.T) {
			p, file := diskCommandProfile(t)
			writeSettingsSource(t, file, movedHome+tc.refused)
			tt := settingsRoot(t, p)
			if tc.refused != "" {
				colon(tt, "messages")
				tt.Key(0, ui.KeyEnter)
				assertSettingsText(t, tt, "line 6: the answer prefix does not take other commands")
				tt.Key(0, ui.KeyEscape)
			}
			workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyH)
			assertSettingsText(t, tt, "Paired Conversations")
			workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyY)
			assertSettingsText(t, tt, "Paired Home")
			workspaceKeys(tt, ui.KeySpace, ui.KeyA, ui.KeyX)
			if tt.Focused("Filter keys") {
				t.Fatal("refused binding opened Keys help")
			}
			workspaceKeys(tt, ui.KeySpace, ui.KeyH, ui.KeyK)
			assertSettingsText(t, tt, "every key in keymap.toml")
		})
	}
}

func TestSettingsPreferencesSaveBesideRefusal(t *testing.T) {
	for _, tc := range []struct{ name, refused string }{{"clean control", ""}, {"refused line", refusedHelp}} {
		t.Run(tc.name, func(t *testing.T) {
			p, file := diskCommandProfile(t)
			const prefs = "# my settings\ntheme = \"ember\" # theme note\nreading_width = 840 # column note\nmotion = false\nunknown = 'leave alone'\n"
			source := prefs + movedHome + tc.refused
			writeSettingsSource(t, file, source)
			tt := settingsRoot(t, p)
			workspaceKeys(tt, ui.KeySpace, ui.KeyH, ui.KeyT)
			tt.Key(ui.Cmd, ui.KeyComma)
			tt.Type("theme")
			assertSettingsText(t, tt, "ember-soft")
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("reading width")
			tt.Key(ui.Ctrl, ui.KeyL)
			assertSettingsText(t, tt, "880 px")
			want := strings.Replace(strings.Replace(source, `"ember"`, `"ember-soft"`, 1), "840", "880", 1)
			assertSettingsSource(t, file, want)
			for _, launch := range []*ui.Tester{tt, settingsRoot(t, p)} {
				if launch == tt {
					launch.Key(0, ui.KeyEscape)
				}
				workspaceKeys(launch, ui.KeySpace, ui.KeyO, ui.KeyY)
				assertSettingsText(t, launch, "Paired Home")
				workspaceKeys(launch, ui.KeySpace, ui.KeyA, ui.KeyX)
				if launch.Focused("Filter keys") {
					t.Fatal("preference change enabled a refused binding")
				}
			}
		})
	}
}

func TestSettingsApplyForSessionWhenSaveFails(t *testing.T) {
	for _, tc := range []struct{ name, why string }{
		{"malformed", "line 2: invalid settings TOML"},
		{"unreadable", "could not read settings.toml"},
		{"unwritable", "could not save settings.toml"},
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
			assertSettingsText(t, tt, "ember-soft")
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("reading width")
			tt.Key(ui.Ctrl, ui.KeyL)
			assertSettingsText(t, tt, "880 px")
			assertSettingsText(t, tt, "not saved, so this lasts until you quit")
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("theme")
			assertSettingsText(t, tt, "ember-soft")
			if tc.name == "malformed" {
				tt.Key(ui.Cmd, ui.KeyA)
				tt.Type(":home")
				tt.Key(0, ui.KeyEnter)
				workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyY, ui.KeyEnter)
				assertSettingsText(t, tt, "␣oy")
				workspaceKeys(tt, ui.KeyEscape, ui.KeySpace, ui.KeyO, ui.KeyY)
				assertSettingsText(t, tt, "Paired Home")
			}
			assertSettingsSource(t, file, source)
		})
	}
}

func TestSettingsDoesNotSaveChangesThatActivateAnotherRefusedKey(t *testing.T) {
	p, file := diskCommandProfile(t)
	source := movedHome + strings.Replace(refusedHelp, "<Space>ax", "<leader>oy", 1)
	writeSettingsSource(t, file, source)
	tt := settingsRoot(t, p)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Type(":keys")
	tt.Key(0, ui.KeyEnter)
	workspaceKeys(tt, ui.KeySpace, ui.KeyH, ui.KeyY, ui.KeyEnter)
	assertSettingsText(t, tt, "␣hy")
	assertSettingsText(t, tt, "not saved, so this lasts until you quit")
	assertSettingsSource(t, file, source)
	workspaceKeys(tt, ui.KeyEscape, ui.KeySpace, ui.KeyO, ui.KeyY)
	assertSettingsText(t, tt, "Paired Conversations")
	workspaceKeys(tt, ui.KeySpace, ui.KeyH, ui.KeyY)
	assertSettingsText(t, tt, "every key in keymap.toml")
}

func TestSettingsRejectsNewInvalidBatchAndKeepsAuthorityProtected(t *testing.T) {
	p, file := diskCommandProfile(t)
	writeSettingsSource(t, file, refusedHelp)
	tt := settingsRoot(t, p)
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Type(":answer")
	tt.Key(0, ui.KeyEnter)
	assertSettingsText(t, tt, "authority keys do not move")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(":home")
	tt.Key(0, ui.KeyEnter)
	workspaceKeys(tt, ui.KeySpace, ui.KeyA, ui.KeyX, ui.KeyEnter)
	assertSettingsText(t, tt, "the answer prefix does not take other commands")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(":conversations")
	tt.Key(0, ui.KeyEnter)
	workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyY, ui.KeyEnter)
	assertSettingsSource(t, file, refusedHelp)
	tt.Key(0, ui.KeyEscape)
	workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyH, ui.KeySpace, ui.KeyO, ui.KeyY)
	assertSettingsText(t, tt, "Paired Home")
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Type(":conversations")
	tt.Key(0, ui.KeyEnter)
	tt.Key(ui.Ctrl, ui.KeyBracketLeft)
	tt.Key(0, ui.KeyEnter)
	assertSettingsText(t, tt, "exit keys do not move")
	assertSettingsSource(t, file, refusedHelp)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(":conversations")
	tt.Key(0, ui.KeyEnter)
	workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyY, ui.KeyEnter, ui.KeyEscape)
	workspaceKeys(tt, ui.KeySpace, ui.KeyO, ui.KeyY)
	assertSettingsText(t, tt, "Paired Conversations")
}
