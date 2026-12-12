package app

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/egoist/mygo/ui"

	"tau/design"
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

func TestNativeEditorReboundFieldCommitDoesNotReplayBareEnter(t *testing.T) {
	km, problems, err := keys.Load(design.Keymap, []byte("[keys.\"field.commit\"]\n\"<CR>\" = \"<C-g>\"\n"))
	if err != nil || len(problems) != 0 {
		t.Fatalf("override was rejected: %v, %v", err, problems)
	}
	var commits []string
	f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Field, Keys: km, Text: "é猫",
		OnCommit: func(snapshot FieldSnapshot) { commits = append(commits, snapshot.Text) },
	})
	f.BeginInsert()
	tt.Frame()
	coveragePress(t, tt, "<CR><Esc><CR>")
	if len(commits) != 0 {
		t.Fatalf("retired bare Enter still committed: %q", commits)
	}
	coveragePress(t, tt, "<C-g>i<C-g>")
	if len(commits) != 2 || commits[0] != "é猫" || commits[1] != "é猫" {
		t.Fatalf("effective commit must work in Normal and Insert: %q", commits)
	}
}

func TestNativeEditorMultibyteFindAndObjects(t *testing.T) {
	f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: "é (猫語) β (old)"})
	step := func(keys string, at int) {
		t.Helper()
		editorKeys(tt, keys)
		if got := f.Snapshot().Selection; got != (edit.Selection{Anchor: at, Head: at}) {
			t.Fatalf("after %q native selection %+v, want byte %d", keys, got, at)
		}
	}
	step("t猫", len("é "))
	step("f語", len("é (猫"))
	step("F猫", len("é ("))
	step("0%", len("é (猫語"))
	editorKeys(tt, "%lci(")
	checkField(t, f, "é () β (old)", edit.Insert)
	tt.Compose("に", 1)
	checkField(t, f, "é () β (old)", edit.Insert)
	tt.Type("日")
	tt.Key(0, ui.KeyEscape)
	editorKeys(tt, "f(l.")
	checkField(t, f, "é (日) β (日)", edit.Normal)
	editorKeys(tt, "u")
	checkField(t, f, "é (日) β (old)", edit.Normal)
	editorKeys(tt, "u")
	checkField(t, f, "é (猫語) β (old)", edit.Normal)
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
