package local_test

import (
	"errors"

	"os"
	"path/filepath"
	"strings"
	"tau/go/internal/local"
	"testing"
)

func TestSettingsBatchValidatesFinalCandidateBeforeWriting(t *testing.T) {
	root := privateRoot(t)
	p := open(t, root, &tokens{})
	path := filepath.Join(root, "settings.toml")
	const before = "# my keys\n[keys.'open.home']\n'<leader>oh' = 'z' # keep\n"
	check(t, os.WriteFile(path, []byte(before), 0600))
	edits := []local.SettingEdit{
		{Path: []string{"keys", "open.home", "<leader>oh"}, Value: "<leader>oc"},
		{Path: []string{"keys", "open.conversations", "<leader>oc"}, Value: "<leader>oh"},
	}
	refused := errors.New("candidate refused")
	err := p.EditSettings(edits, func(s local.Settings) error {
		if !strings.Contains(string(s.Source), `'<leader>oh' = "<leader>oc" # keep`) ||
			!strings.Contains(string(s.Source), `"<leader>oc" = "<leader>oh"`) {
			t.Fatalf("validator saw partial candidate or lost comments: %s", s.Source)
		}
		data, err := os.ReadFile(path)
		check(t, err)
		if string(data) != before {
			t.Fatal("file written before validation")
		}
		return refused
	})
	if !errors.Is(err, refused) {
		t.Fatalf("validation: %v", err)
	}
	data, err := os.ReadFile(path)
	check(t, err)
	if string(data) != before {
		t.Fatal("refused candidate was written")
	}
	if os.Geteuid() != 0 {
		// An ordinary read still succeeds, but creating the temporary
		// file to replace it fails. The final candidate must not leak.
		check(t, os.Chmod(root, 0500))
		err = p.EditSettings(edits, nil)
		check(t, os.Chmod(root, 0700))
		if err == nil {
			t.Fatal("accepted a write to a non-writable profile")
		}
		data, err = os.ReadFile(path)
		check(t, err)
		if string(data) != before {
			t.Fatal("failed disk write changed the old settings")
		}
	}
	check(t, p.EditSettings(edits, nil))
	data, err = os.ReadFile(path)
	check(t, err)
	if !strings.Contains(string(data), "# my keys") || !strings.Contains(string(data), `"<leader>oc" = "<leader>oh"`) {
		t.Fatalf("accepted candidate not installed: %s", data)
	}
}

func TestSettingsSourceAndValues(t *testing.T) {
	root := privateRoot(t)
	p := open(t, root, &tokens{})
	path := filepath.Join(root, "settings.toml")
	settings, err := p.Settings()
	check(t, err)
	if len(settings.Source) != 0 || len(settings.Values) != 0 {
		t.Fatal("missing settings did not give empty defaults")
	}

	// Keep CRLF, comments, and blank lines exactly as the keys loader will see them.
	const source = "# user settings\r\n\r\ntheme = 'ember' # keep\r\n\r\n[keys.'start.workflow']\r\n'<M-w>' = false # invalid override on this line\r\n"
	check(t, os.WriteFile(path, []byte(source), 0600))
	settings, err = p.Settings()
	check(t, err)
	if string(settings.Source) != source || settings.Values["theme"] != "ember" {
		t.Fatal("source and values do not describe the same user settings")
	}

	const malformed = "theme = 'ember'\r\n\r\n[keys.'start.workflow'\r\n"
	check(t, os.WriteFile(path, []byte(malformed), 0600))
	settings, err = p.Settings()
	if err == nil || settings.Values != nil || string(settings.Source) != malformed {
		t.Fatal("malformed settings should expose only the original bytes and an error")
	}
}

func TestSettingsTargetedEdits(t *testing.T) {
	for _, tc := range []struct {
		name, before string
		path         []string
		value        any
		want         string
	}{
		{
			"quoted scalar and hand edit",
			"# top\r\n 'motion'  =  true  # keep\r\nnewer = { other = true } # hand edit\r\n",
			[]string{"motion"}, false,
			"# top\r\n 'motion'  =  false  # keep\r\nnewer = { other = true } # hand edit\r\n",
		},
		{
			"multiline text is not a setting",
			"future = \"\"\"\nmotion = true\n[keys]\n\"\"\" # future\nmotion = true # toggle\n",
			[]string{"motion"}, false,
			"future = \"\"\"\nmotion = true\n[keys]\n\"\"\" # future\nmotion = false # toggle\n",
		},
		{
			"ordinary override",
			"theme = 'ember'\n[keys.\"start.workflow\"] # cmd\n '<M-w>' = '<M-m>'  # keep\n 'gg' = 'GG'\n",
			[]string{"keys", "start.workflow", "<M-w>"}, "<M-a>",
			"theme = 'ember'\n[keys.\"start.workflow\"] # cmd\n '<M-w>' = \"<M-a>\"  # keep\n 'gg' = 'GG'\n",
		},
		{
			"inline override",
			"[keys]\n\"start.workflow\" = { \"<M-w>\" = '<M-m>', x = 'y' } # keep\n",
			[]string{"keys", "start.workflow", "<M-w>"}, "<M-a>",
			"[keys]\n\"start.workflow\" = { \"<M-w>\" = \"<M-a>\", x = 'y' } # keep\n",
		},
		{
			"dotted override",
			"keys.'start.workflow'.'<M-w>' = '<M-m>' # keep\n",
			[]string{"keys", "start.workflow", "<M-w>"}, "<M-a>",
			"keys.'start.workflow'.'<M-w>' = \"<M-a>\" # keep\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := privateRoot(t)
			p := open(t, root, &tokens{})
			path := filepath.Join(root, "settings.toml")
			_, err := p.Settings() // launch, before the user writes the file
			check(t, err)
			check(t, os.WriteFile(path, []byte(tc.before), 0600))
			check(t, p.EditSetting(tc.path, tc.value))
			if got := string(file(t, path)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSettingsAddAndReset(t *testing.T) {
	for _, old := range []string{
		"# global\n[future]\nname = 'new'\n",
		"# global\n[keys]\n\"start.workflow\" = {} # inline\n[future]\nname = 'new'\n",
		"# global\nkeys = { \"start.workflow\" = { other = 'ok' } }\n[future]\nname = 'new'\n",
		"# global\nkeys.\"start.workflow\".other = 'ok'\n[future]\nname = 'new'\n",
	} {
		t.Run(old, func(t *testing.T) {
			root := privateRoot(t)
			p := open(t, root, &tokens{})
			path := filepath.Join(root, "settings.toml")
			check(t, os.WriteFile(path, []byte(old), 0600))
			override := []string{"keys", "start.workflow", "<M-w>"}
			check(t, p.EditSetting([]string{"reading_width"}, 880))
			check(t, p.EditSetting(override, "<M-m>"))
			settings, err := p.Settings()
			check(t, err)
			if settings.Values["reading_width"] != int64(880) {
				t.Fatalf("width: %v", settings.Values)
			}
			cmd := settings.Values["keys"].(map[string]any)["start.workflow"].(map[string]any)
			if cmd["<M-w>"] != "<M-m>" {
				t.Fatalf("override: %v", cmd)
			}
			check(t, p.EditSetting(override, nil))
			settings, err = p.Settings()
			check(t, err)
			keys, _ := settings.Values["keys"].(map[string]any)
			after, exists := keys["start.workflow"]
			got := string(file(t, path))
			if strings.Contains(old, "other =") {
				if !exists || len(after.(map[string]any)) != 1 || after.(map[string]any)["other"] != "ok" {
					t.Fatalf("lost sibling override: %v", settings.Values)
				}
			} else if exists {
				t.Fatalf("empty command still present: %v", settings.Values)
			}
			for _, keep := range []string{"# global", "[future]\nname = 'new'\n"} {
				if !strings.Contains(got, keep) {
					t.Errorf("lost %q in %q", keep, got)
				}
			}
			if strings.Contains(old, "# inline") && !strings.Contains(got, "# inline") {
				t.Fatal("lost inline comment")
			}
		})
	}
}

func TestSettingsRefuseKeyPathConflict(t *testing.T) {
	for _, old := range []string{"keys = false\n", "[keys]\n'cmd' = 'not a table'\n", "[keys.cmd]\nx = [1, 2]\n"} {
		t.Run(old, func(t *testing.T) {
			root := privateRoot(t)
			p := open(t, root, &tokens{})
			path := filepath.Join(root, "settings.toml")
			check(t, os.WriteFile(path, []byte(old), 0600))
			if err := p.EditSetting([]string{"keys", "cmd", "x"}, "y"); err == nil {
				t.Fatal("overwrote a path conflict")
			}
			if string(file(t, path)) != old {
				t.Fatal("settings changed")
			}
		})
	}
}
