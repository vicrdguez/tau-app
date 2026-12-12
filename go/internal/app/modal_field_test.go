package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/edit"
	"tau/go/internal/keys"
)

func mountModalField(t *testing.T, opts ModalFieldOptions) (*ModalField, *ui.Tester, *ui.Signal[bool]) {
	t.Helper()
	if opts.Keys == nil {
		var err error
		opts.Keys, _, err = keys.Load(design.Keymap, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	opts.Label = "draft"
	f := NewModalField(opts)
	show := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			ui.Show(show, func() { f.View().Style(style.Width(420), style.Height(100)) })
			ui.Button("elsewhere").OnClick(func() {})
		})
	}, 440, 200)
	t.Cleanup(tt.Close)
	if err := tt.Focus("draft"); err != nil {
		t.Fatal(err)
	}
	return f, tt, show
}

func editorKeys(tt *ui.Tester, text string) {
	for _, r := range text {
		tt.Type(string(r))
	}
}

// Key events supply the provenance that Type alone (e.g. an IME or dictation)
// cannot supply. The platforms send the text between key down and key up.
func editorTypeKey(tt *ui.Tester, mods ui.Modifiers, key ui.Key, text string, repeat bool) {
	if repeat {
		tt.KeyRepeat(mods, key)
	} else {
		tt.KeyPress(mods, key)
	}
	tt.Type(text)
	tt.KeyRelease(mods, key)
}

func checkField(t *testing.T, f *ModalField, text string, mode edit.Mode) {
	t.Helper()
	if got := f.Snapshot(); got.Text != text || got.Mode != mode {
		t.Fatalf("field = %+v; want %q in mode %v", got, text, mode)
	}
}

func TestModalEditorComposedChangeDotAndNativeHistory(t *testing.T) {
	const initial = "(old) (much longer)"
	f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: initial})
	if active, noIME := tt.TextInputActive(); !active || !noIME {
		t.Fatalf("Normal text input = %v, no IME = %v", active, noIME)
	}
	editorKeys(tt, "lci(")
	checkField(t, f, "() (much longer)", edit.Insert)
	if active, noIME := tt.TextInputActive(); !active || noIME {
		t.Fatalf("Insert text input = %v, no IME = %v", active, noIME)
	}
	tt.Advance(4 * time.Second)
	tt.Compose("に", 1)
	if r, marked := tt.TextInputState().Client.MarkedRange(); !marked || r.Start != 1 || r.End != 2 {
		t.Fatalf("native composition = %v, %v", r, marked)
	}
	checkField(t, f, "() (much longer)", edit.Insert) // preedit isn't a draft change
	tt.Compose("にほ", 2)
	tt.Advance(4 * time.Second)
	tt.Type("日本")
	checkField(t, f, "(日本) (much longer)", edit.Insert)
	tt.Advance(4 * time.Second)
	tt.Type("語")
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	const first = "(日本語) (much longer)"
	checkField(t, f, first, edit.Normal)
	if got := f.Snapshot().Selection; got != (edit.Selection{Anchor: 7, Head: 7}) {
		t.Fatalf("UTF-8 normal caret = %+v", got)
	}
	// Find the other enclosure and repeat the meaning, not the old byte range.
	editorKeys(tt, "f(l.")
	const second = "(日本語) (日本語)"
	checkField(t, f, second, edit.Normal)
	tt.Key(ui.Cmd, ui.KeyZ)
	checkField(t, f, first, edit.Normal)
	tt.Key(ui.Cmd, ui.KeyZ)
	checkField(t, f, initial, edit.Normal)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	checkField(t, f, first, edit.Normal)
	editorKeys(tt, "u")
	checkField(t, f, initial, edit.Normal)
	tt.Key(ui.Ctrl, ui.KeyR)
	checkField(t, f, first, edit.Normal)
	if !tt.Command("redo") {
		t.Fatal("native Edit > Redo wasn't handled")
	}
	checkField(t, f, second, edit.Normal)
}

func TestModalEditorTypedJKEscape(t *testing.T) {
	f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Note})
	f.BeginInsert()
	tt.Frame()
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	// Native input methods see the provisional j at its keystroke location.
	checkField(t, f, "j", edit.Insert)
	tt.Advance(120 * time.Millisecond)
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	checkField(t, f, "", edit.Normal)
	tt.Advance(time.Second)
	checkField(t, f, "", edit.Normal)

	f.BeginInsert()
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	tt.Advance(340 * time.Millisecond)
	checkField(t, f, "j", edit.Insert)
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	checkField(t, f, "jk", edit.Insert)
	// Arrow breaks the sequence and moves left of the just-typed j.
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	tt.Key(0, ui.KeyLeft)
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	checkField(t, f, "jkkj", edit.Insert)
	// A second j becomes the candidate; the first is now ordinary text.
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	checkField(t, f, "jkkjj", edit.Normal)
	tt.Key(ui.Cmd, ui.KeyZ)
	checkField(t, f, "", edit.Normal)
}

func TestModalEditorJKLeavesNativeSourcesAlone(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		input      func(*ui.Tester)
	}{
		{"repeat", "ejk", func(tt *ui.Tester) {
			editorTypeKey(tt, 0, ui.KeyJ, "j", false)
			editorTypeKey(tt, 0, ui.KeyK, "k", true)
		}},
		{"modified", "ejk", func(tt *ui.Tester) {
			editorTypeKey(tt, 0, ui.KeyJ, "j", false)
			editorTypeKey(tt, ui.Shift, ui.KeyK, "k", false)
		}},
		{"paste", "ejk", func(tt *ui.Tester) {
			editorTypeKey(tt, 0, ui.KeyJ, "j", false)
			tt.SetClipboard("k")
			tt.Command("paste")
		}},
		{"ime", "ejk", func(tt *ui.Tester) {
			editorTypeKey(tt, 0, ui.KeyJ, "j", false)
			tt.Compose("ko", 2)
			tt.Advance(time.Second)
			tt.Type("k")
		}},
		{"unpaired", "ejk", func(tt *ui.Tester) {
			tt.Type("j")
			editorTypeKey(tt, 0, ui.KeyK, "k", false)
		}},
		{"selection", "jk", func(tt *ui.Tester) {
			tt.Key(ui.Shift, ui.KeyLeft)
			editorTypeKey(tt, 0, ui.KeyJ, "j", false)
			editorTypeKey(tt, 0, ui.KeyK, "k", false)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Note, Text: "e"})
			editorKeys(tt, "a")
			tc.input(tt)
			checkField(t, f, tc.want, edit.Insert)
			tt.Key(0, ui.KeyEscape)
			tt.Key(ui.Cmd, ui.KeyZ)
			checkField(t, f, "e", edit.Normal)
		})
	}
}

func TestModalEditorPendingJAndNativeReplacement(t *testing.T) {
	f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Note, Text: "abcde"})
	editorKeys(tt, "A")
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	tt.TextInputState().Client.ReplaceText(&ui.TextInputRange{Start: 0, End: 1}, "k")
	tt.Frame()
	checkField(t, f, "kbcdej", edit.Insert)
	if got := f.Snapshot().Selection; got != (edit.Selection{Anchor: 1, Head: 1}) {
		t.Fatalf("replacement caret = %+v; want 1", got)
	}
	// The replacement breaks the typed sequence even within the deadline.
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	checkField(t, f, "kkbcdej", edit.Insert)
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Cmd, ui.KeyZ)
	checkField(t, f, "abcde", edit.Normal)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	checkField(t, f, "kkbcdej", edit.Normal)
}

func TestModalEditorPendingJAndNamedComposition(t *testing.T) {
	for _, tc := range []struct {
		name string
		want string
	}{
		{"unrelated", "日bcdej"},
		{"overlapping j", "abcde日"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Note, Text: "abcde"})
			editorKeys(tt, "A")
			editorTypeKey(tt, 0, ui.KeyJ, "j", false)
			client := tt.TextInputState().Client
			at := 0
			if tc.name == "overlapping j" {
				// An input method can ask to replace the letter before its caret.
				at = client.Selection().Caret() - 1
			}
			client.SetMarkedText(&ui.TextInputRange{Start: at, End: at + 1}, "にh", ui.TextInputRange{Start: 1, End: 2})
			tt.Frame()
			if r, ok := client.MarkedRange(); !ok || r != (ui.TextInputRange{Start: at, End: at + 2}) {
				t.Fatalf("marked range = %v, %v; want %d..%d", r, ok, at, at+2)
			}
			if sel := client.Selection().Range; sel != (ui.TextInputRange{Start: at + 1, End: at + 2}) {
				t.Fatalf("native preedit selection = %v; want %d..%d", sel, at+1, at+2)
			}
			checkField(t, f, "abcdej", edit.Insert)
			tt.Advance(time.Second) // the jk timer must not disturb preedit
			if got, _ := client.TextForRange(ui.TextInputRange{Start: at, End: at + 2}); got != "にh" {
				t.Fatalf("marked text after deadline = %q; want %q", got, "にh")
			}
			f.Cancel() // defer leaving until the IME is finished
			checkField(t, f, "abcdej", edit.Insert)
			client.ReplaceText(nil, "日")
			tt.Frame()
			checkField(t, f, tc.want, edit.Normal)
			tt.Key(ui.Cmd, ui.KeyZ)
			checkField(t, f, "abcde", edit.Normal)
			tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
			checkField(t, f, tc.want, edit.Normal)
		})
	}
}

func TestModalEditorUndoSkipsEmptyInsert(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input func(*ui.Tester)
	}{
		{"cancelled composition", func(tt *ui.Tester) {
			tt.Compose("ni", 2)
			tt.Compose("", 0)
			tt.Key(0, ui.KeyEscape)
		}},
		{"typed jk", func(tt *ui.Tester) {
			editorTypeKey(tt, 0, ui.KeyJ, "j", false)
			editorTypeKey(tt, 0, ui.KeyK, "k", false)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Note, Text: "abcde"})
			// Independent edits on either side of an Insert with no net change.
			editorKeys(tt, "xA")
			tc.input(tt)
			checkField(t, f, "bcde", edit.Normal)
			editorKeys(tt, "0x")
			checkField(t, f, "cde", edit.Normal)
			tt.Key(ui.Cmd, ui.KeyZ)
			checkField(t, f, "bcde", edit.Normal)
			tt.Key(ui.Cmd, ui.KeyZ)
			checkField(t, f, "abcde", edit.Normal)
			tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
			checkField(t, f, "bcde", edit.Normal)
			tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
			checkField(t, f, "cde", edit.Normal)
		})
	}
}

func TestModalEditorClosesOnCancelBlurAndUnmount(t *testing.T) {
	for _, exit := range []string{"cancel", "blur", "unmount"} {
		t.Run(exit, func(t *testing.T) {
			f, tt, show := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: "xy"})
			editorKeys(tt, "xA") // independent delete, then Insert at the end
			tt.Type("1")
			editorTypeKey(tt, 0, ui.KeyJ, "j", false)
			switch exit {
			case "cancel":
				f.Cancel()
			case "blur":
				if err := tt.Focus("elsewhere"); err != nil {
					t.Fatal(err)
				}
			case "unmount":
				show.Set(false)
				tt.Frame()
			}
			checkField(t, f, "y1j", edit.Normal)
			tt.Advance(time.Second)
			checkField(t, f, "y1j", edit.Normal)
			show.Set(true)
			tt.Frame()
			if err := tt.Focus("draft"); err != nil {
				t.Fatal(err)
			}
			editorKeys(tt, "A")
			tt.Type("2")
			tt.Key(0, ui.KeyEscape)
			tt.Key(ui.Cmd, ui.KeyZ)
			checkField(t, f, "y1j", edit.Normal)
			tt.Key(ui.Cmd, ui.KeyZ)
			checkField(t, f, "y", edit.Normal)
			tt.Key(ui.Cmd, ui.KeyZ)
			checkField(t, f, "xy", edit.Normal)
		})
	}
}

func TestModalEditorCancelMarkedTextAndPendingKeys(t *testing.T) {
	f, tt, _ := mountModalField(t, ModalFieldOptions{Context: keys.Composer, Text: "abc"})
	editorKeys(tt, "xA")
	tt.Compose("ni", 2)
	tt.Compose("", 0) // the input method, not the modal grammar, cancels preedit
	checkField(t, f, "bc", edit.Insert)
	tt.Type("z")
	tt.Key(0, ui.KeyEscape)
	checkField(t, f, "bcz", edit.Normal)
	tt.Key(ui.Cmd, ui.KeyZ)
	checkField(t, f, "bc", edit.Normal)
	editorKeys(tt, "d")
	f.Cancel()
	editorKeys(tt, "w")
	checkField(t, f, "bc", edit.Normal)
	tt.Key(ui.Cmd, ui.KeyZ)
	checkField(t, f, "abc", edit.Normal)
}

func TestModalFieldMultilineHostCommandsAndSearch(t *testing.T) {
	var hits []keys.CommandID
	var search []edit.Direction
	f, tt, _ := mountModalField(t, ModalFieldOptions{
		Context: keys.Composer, Text: "- item", Selection: edit.Selection{Anchor: 6, Head: 6},
		OnCommand: func(run keys.Run) { hits = append(hits, run.Command) },
		OnSearch:  func(dir edit.Direction) { search = append(search, dir) },
	})
	f.BeginInsert()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	checkField(t, f, "- item\n- ", edit.Insert)
	tt.Key(0, ui.KeyEnter)
	checkField(t, f, "- item\n", edit.Insert)
	tt.Key(0, ui.KeyTab)
	tt.Key(ui.Shift, ui.KeyTab)
	checkField(t, f, "- item\n", edit.Insert)
	tt.KeyRepeat(ui.Super, ui.KeyEnter)
	tt.KeyRepeat(ui.Alt, ui.KeyEnter)
	tt.Compose("candidate", 9)
	tt.Key(ui.Super, ui.KeyEnter)
	tt.Compose("", 0)
	tt.Key(ui.Super, ui.KeyEnter)
	tt.Key(ui.Alt, ui.KeyEnter)
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEnter) // bare Normal Enter does nothing
	tt.Key(ui.Super, ui.KeyEnter)
	editorKeys(tt, "/")
	if !slices.Equal(search, []edit.Direction{edit.Forward}) {
		t.Fatalf("search prompts = %v", search)
	}
	if err := tt.Focus("elsewhere"); err != nil {
		t.Fatal(err)
	}
	f.SubmitSearch("item")
	if got := f.Snapshot().Selection.Head; got != 2 {
		t.Fatalf("search did not land at the match: offset %d", got)
	}
	if err := tt.Focus("draft"); err != nil {
		t.Fatal(err)
	}
	editorKeys(tt, " ")
	editorKeys(tt, "oh") // global Home command
	tt.Key(0, ui.KeyEscape)
	if !slices.Equal(hits, []keys.CommandID{"composer.send", "composer.followup", "composer.send", "open.home", "float.close"}) {
		t.Fatalf("host commands = %v", hits)
	}
	checkField(t, f, "- item\n", edit.Normal)
}

func TestModalFieldSingleLineAndStartPickers(t *testing.T) {
	t.Run("field", func(t *testing.T) {
		var commits []string
		var moves []bool
		f, tt, _ := mountModalField(t, ModalFieldOptions{
			Context: keys.Field, Text: "é", Selection: edit.Selection{Anchor: 2, Head: 2},
			OnCommit:    func(s FieldSnapshot) { commits = append(commits, s.Text) },
			OnFocusMove: func(back bool) { moves = append(moves, back) },
		})
		f.BeginInsert()
		tt.Frame()
		tt.Key(0, ui.KeyTab)
		tt.Key(ui.Shift, ui.KeyTab)
		tt.SetClipboard("one\r\ntwo\nthree")
		tt.Key(ui.Cmd, ui.KeyV)
		checkField(t, f, "éone two three", edit.Insert)
		tt.Key(ui.Ctrl, ui.KeyF)
		tt.Key(0, ui.KeyBackspace)
		checkField(t, f, "éone two thre", edit.Insert)
		tt.KeyRepeat(0, ui.KeyEnter)
		tt.Key(0, ui.KeyEnter)
		tt.Key(0, ui.KeyEscape)
		tt.Key(0, ui.KeyEnter)
		if !slices.Equal(commits, []string{"éone two thre", "éone two thre"}) || !slices.Equal(moves, []bool{false, true}) {
			t.Fatalf("commits = %v, focus moves = %v", commits, moves)
		}
	})
	t.Run("start", func(t *testing.T) {
		var hits []keys.CommandID
		f, tt, _ := mountModalField(t, ModalFieldOptions{
			Context: keys.Start, OnCommand: func(run keys.Run) { hits = append(hits, run.Command) },
		})
		f.BeginInsert()
		tt.Frame()
		tt.Key(ui.Alt, ui.KeyP)
		tt.Key(ui.Alt, ui.KeyW)
		tt.KeyRepeat(ui.Super, ui.KeyEnter)
		tt.Key(ui.Super, ui.KeyEnter)
		tt.Key(0, ui.KeyEscape)
		tt.Key(ui.Alt, ui.KeyW)
		checkField(t, f, "", edit.Normal)
		if !slices.Equal(hits, []keys.CommandID{"start.project", "start.workflow", "start.send", "start.workflow"}) {
			t.Fatalf("host commands = %v", hits)
		}
	})
}

func TestModalFieldSnapshotIsReactiveAndSelectionIsPerField(t *testing.T) {
	f := NewModalField(ModalFieldOptions{Context: keys.Note, Text: "abc", Label: "first"})
	g := NewModalField(ModalFieldOptions{Context: keys.Field, Text: "other", Label: "second"})
	var observed FieldSnapshot
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			f.View().Style(style.Width(240), style.Height(50))
			g.View().Style(style.Width(240), style.Height(50))
			ui.Effect(func() { observed = f.Snapshot() })
		})
	}, 260, 160)
	defer tt.Close()
	if err := tt.Focus("first"); err != nil {
		t.Fatal(err)
	}
	editorKeys(tt, "lvh")
	if observed.Text != "abc" || observed.Mode != edit.Visual || observed.Selection != (edit.Selection{Anchor: 2, Head: 0}) {
		t.Fatalf("directed visual selection = %+v", observed)
	}
	editorKeys(tt, "c")
	tt.Type("xy")
	if observed.Text != "xyc" || observed.Mode != edit.Insert || observed.Selection.Head != 2 {
		t.Fatalf("observed replacement = %+v", observed)
	}
	if err := tt.Focus("second"); err != nil {
		t.Fatal(err)
	}
	editorKeys(tt, "lx")
	checkField(t, g, "oher", edit.Normal)
	checkField(t, f, "xyc", edit.Normal)
}
