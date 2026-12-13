package app

import (
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/edit"
	"tau/go/internal/keys"
)

func declaredBuiltins(t *testing.T) map[string][]string {
	t.Helper()
	var source struct{ Builtin map[string][]string }
	if _, err := toml.Decode(string(design.Keymap), &source); err != nil {
		t.Fatal(err)
	}
	return source.Builtin
}

func TestNativeEditorInsertBuiltinCoverage(t *testing.T) {
	// | marks the native caret at a UTF-8 byte offset. Test resulting text,
	// selection or submit payload, not whether the adapter swallowed the key.
	cases := map[string]struct{ start, want string }{
		"<Esc>": {"é猫|", "é|猫"}, "jk": {"é猫|", "é|猫"},
		"<C-w>": {"é 猫文|", "é |"}, "<C-u>": {"é\n猫文|", "é\n|"},
		"<C-t>": {" é|猫", "\t é|猫"}, "<S-Tab>": {"\t é|猫", " é|猫"},
		"<C-d>": {"é|猫文", "é|文"}, "<C-j>": {"- 猫|", "- 猫\n- |"},
		"<C-k>": {"é|猫文\nβ", "é|\nβ"}, "<C-f>": {"é|猫文", "é猫|文"},
		"<C-n>": {"|猫\néβ", "猫\n|éβ"}, "<C-p>": {"猫\n|éβ", "|猫\néβ"},
		"<Tab>": {"é|猫", "é\t|猫"}, "<BS>": {"é|猫", "|猫"},
		"<C-CR>": {"é|猫", "é|猫"},
	}
	for _, seq := range declaredBuiltins(t)["editor_insert"] {
		t.Run(seq, func(t *testing.T) {
			tc, ok := cases[seq]
			if !ok {
				t.Fatalf("[builtin] editor_insert %s has no native behavior probe", seq)
			}
			selection := func(marked string) (string, edit.Selection) {
				at := strings.IndexByte(marked, '|')
				return strings.Replace(marked, "|", "", 1), edit.Selection{Anchor: at, Head: at}
			}
			start, sel := selection(tc.start)
			var submitted []FieldSnapshot
			f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: start, Selection: sel,
				OnCommit: func(s FieldSnapshot) { submitted = append(submitted, s) },
			})
			f.BeginInsert()
			tt.Frame()
			mode := edit.Insert
			if seq == "jk" {
				editorTypeKey(tt, 0, ui.KeyJ, "j", false)
				editorTypeKey(tt, 0, ui.KeyK, "k", false)
				mode = edit.Normal
			} else {
				coveragePress(t, tt, seq)
				if seq == "<Esc>" {
					mode = edit.Normal
				}
			}
			want, at := selection(tc.want)
			checkField(t, f, want, mode)
			if got := f.Snapshot().Selection; got != at {
				t.Errorf("selection = %+v; want %+v", got, at)
			}
			if seq == "<C-CR>" && (len(submitted) != 1 || submitted[0].Text != want) {
				t.Fatalf("commit payloads = %+v", submitted)
			}
		})
	}
}

func TestNativeEditorFieldCommitUsesEnter(t *testing.T) {
	var commits []string
	f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Field, Text: "é猫",
		OnCommit: func(snapshot FieldSnapshot) { commits = append(commits, snapshot.Text) },
	})
	f.BeginInsert()
	tt.Frame()
	coveragePress(t, tt, "<C-g><Esc><C-g>")
	if len(commits) != 0 {
		t.Fatalf("unbound Ctrl-G committed: %q", commits)
	}
	coveragePress(t, tt, "<CR>i<CR>")
	if len(commits) != 2 || commits[0] != "é猫" || commits[1] != "é猫" {
		t.Fatalf("Enter must commit exactly once each in Normal and Insert: %q", commits)
	}
}

func TestNativeEditorMultibyteWordChange(t *testing.T) {
	f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: "é (猫語) β (old)"})
	step := func(seq string, at int) {
		t.Helper()
		coveragePress(t, tt, seq)
		if got := f.Snapshot().Selection; got != (edit.Selection{Anchor: at, Head: at}) {
			t.Fatalf("after %q native selection %+v, want byte %d", seq, got, at)
		}
	}
	step("w", len("é "))
	step("e", len("é (猫"))
	step("b", len("é ("))
	step("0", 0)
	coveragePress(t, tt, "2wciw")
	checkField(t, f, "é () β (old)", edit.Insert)
	tt.Compose("に", 1)
	checkField(t, f, "é () β (old)", edit.Insert)
	tt.Type("日")
	tt.Key(0, ui.KeyEscape)
	coveragePress(t, tt, "2Wlciw")
	tt.Type("日")
	tt.Key(0, ui.KeyEscape)
	checkField(t, f, "é (日) β (日)", edit.Normal)
	coveragePress(t, tt, "u")
	checkField(t, f, "é (日) β (old)", edit.Normal)
	coveragePress(t, tt, "u")
	checkField(t, f, "é (猫語) β (old)", edit.Normal)
}

func TestNativeEditorRetiredKeys(t *testing.T) {
	const left = "header\n\n( [ { \"'"
	const draft = left + "é猫 words'\" } ] ).  End.\n\nlast"
	at := len(left)
	for _, setup := range []string{"", "v"} {
		for _, seq := range []string{"f)", "t)", "F(", "T(", ";", ",", "%", "."} {
			t.Run(setup+"/"+seq, func(t *testing.T) {
				f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: draft, Selection: edit.Selection{Anchor: at, Head: at}})
				// Seed an edit so a leftover dot implementation can do work.
				coveragePress(t, tt, "x"+setup)
				before := f.Snapshot()
				coveragePress(t, tt, seq)
				if got := f.Snapshot(); got != before || !tt.Focused("draft") {
					t.Fatalf("retired key changed the field: got %+v; want %+v and draft focus", got, before)
				}
			})
		}
	}
	for _, setup := range []string{"c", "v"} {
		for _, prefix := range []string{"i", "a"} {
			for _, operand := range "ps\"([{qb" {
				t.Run(setup+prefix+string(operand), func(t *testing.T) {
					f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: draft, Selection: edit.Selection{Anchor: at, Head: at}})
					coveragePress(t, tt, setup)
					before := f.Snapshot()
					coveragePress(t, tt, prefix+string(operand))
					if got := f.Snapshot(); got != before {
						t.Fatalf("retired object changed the field: got %+v; want %+v", got, before)
					}
					// The rejected object must also clear the operator/object prefix.
					coveragePress(t, tt, "l")
					if got := f.Snapshot(); got.Text != draft || got.Mode != before.Mode || got.Selection.Head <= before.Selection.Head {
						t.Fatalf("retired object interfered with the next motion: %+v", got)
					}
				})
			}
		}
	}
}

func TestNativeEditorRetiredDraftSearch(t *testing.T) {
	for _, tc := range []struct {
		label, open string
		route       Route
	}{
		{"Composer", "i", Route{Kind: RouteConversation, Conversation: convFixtureRunning}},
		{"Note", "<Space>mw", authorityRoute},
	} {
		t.Run(tc.label, func(t *testing.T) {
			tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = tc.route })
			tt.Advance(160 * time.Millisecond)
			coveragePress(t, tt, tc.open)
			if active, noIME := tt.TextInputActive(); !active || noIME || !tt.Focused(tc.label) {
				t.Fatalf("%s did not enter Insert", tc.label)
			}
			// The note fixture may start with a saved draft.
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("cat dog cat")
			coveragePress(t, tt, "<Esc>0")
			for _, seq := range []string{"/", "?", "n", "N"} {
				coveragePress(t, tt, seq)
				if active, noIME := tt.TextInputActive(); !active || !noIME || !tt.Focused(tc.label) {
					t.Fatalf("%s took focus from %s Normal", seq, tc.label)
				}
			}
			coveragePress(t, tt, "x")
			if field, ok := tt.AccessByRole(ui.RoleTextField, tc.label); !ok || field.Value != "at dog cat" {
				t.Fatalf("retired search affected the caret or next command: %+v", field)
			}
		})
	}
}

func TestNativeEditorCountedInsertActsOnce(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{"i", " éx猫\nz"}, {"a", " é猫x\nz"}, {"I", " xé猫\nz"}, {"A", " é猫x\nz"},
		{"o", " é猫\nx\nz"}, {"O", "x\n é猫\nz"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			const draft = " é猫\nz"
			at := len(" é")
			f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: draft, Selection: edit.Selection{Anchor: at, Head: at}})
			coveragePress(t, tt, "3"+tc.key)
			if got := f.Snapshot().Mode; got != edit.Insert {
				t.Fatalf("counted %s must still enter Insert; got %v", tc.key, got)
			}
			editorTypeKey(tt, 0, ui.KeyX, "x", false)
			coveragePress(t, tt, "<Esc>")
			checkField(t, f, tc.want, edit.Normal)
			coveragePress(t, tt, "u")
			checkField(t, f, draft, edit.Normal)
		})
	}
}

func TestNativeEditorVimLineBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, start, want string
		at                int
		typeKeys          func(*ui.Tester)
	}{
		{"3J", "é\n猫\nc\nd", "é 猫 c\nd", len("é 猫"), func(tt *ui.Tester) { editorKeys(tt, "3J") }},
		{"r-enter", "é猫c", "é\nc", len("é\n"), func(tt *ui.Tester) {
			editorKeys(tt, "lr")
			tt.Key(0, ui.KeyEnter)
		}},
		{"visual-dollar-delete", "é猫文\nd", "éd", len("é"), func(tt *ui.Tester) { editorKeys(tt, "lv$d") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: tc.start})
			tc.typeKeys(tt)
			checkField(t, f, tc.want, edit.Normal)
			if got := f.Snapshot().Selection; got != (edit.Selection{Anchor: tc.at, Head: tc.at}) {
				t.Errorf("selection = %+v; want caret at byte %d", got, tc.at)
			}
			editorKeys(tt, "u")
			checkField(t, f, tc.start, edit.Normal)
			tt.Key(ui.Ctrl, ui.KeyR)
			checkField(t, f, tc.want, edit.Normal)
		})
	}
}
