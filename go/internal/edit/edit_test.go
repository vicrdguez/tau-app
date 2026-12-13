package edit_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	"tau/design"
	"tau/go/internal/edit"
)

// The harness has the host's text, not the grammar's internals. | marks the
// head; when present, ~ marks the other end of the directed selection.
type field struct {
	t    *testing.T
	g    *edit.Grammar
	text string
	sel  edit.Selection
}

func marked(s string) (string, edit.Selection) {
	h, a := strings.IndexByte(s, '|'), strings.IndexByte(s, '~')
	if h < 0 {
		panic("missing head marker: " + s)
	}
	s = strings.Replace(s, "|", "", 1)
	if a < 0 {
		return s, edit.Selection{Anchor: h, Head: h}
	}
	s = strings.Replace(s, "~", "", 1)
	if a < h {
		h--
	} else {
		a--
	}
	return s, edit.Selection{Anchor: a, Head: h}
}

func setup(t *testing.T, s string, lines edit.Lines, insert bool) *field {
	text, sel := marked(s)
	f := &field{t, edit.New(lines), text, sel}
	if insert {
		f.apply(f.g.BeginInsert(f.text, f.sel))
	}
	return f
}

func (f *field) check(s string, mode edit.Mode) {
	f.t.Helper()
	text, sel := marked(s)
	if f.text != text || f.sel != sel || f.g.Mode() != mode {
		f.t.Fatalf("got %q %+v mode %v; want %q %+v mode %v", f.text, f.sel, f.g.Mode(), text, sel, mode)
	}
}

func (f *field) apply(p edit.Plan) edit.Plan {
	f.t.Helper()
	boundary := func(s string, i int) bool { return i >= 0 && i <= len(s) && (i == len(s) || utf8.RuneStart(s[i])) }
	if p.Edit != nil {
		e := p.Edit
		if p.Action != edit.Consume || e.Start > e.End || !boundary(f.text, e.Start) || !boundary(f.text, e.End) || !utf8.ValidString(e.Text) {
			f.t.Fatalf("invalid edit %+v in plan %+v over %q", *e, p, f.text)
		}
		f.text = f.text[:e.Start] + e.Text + f.text[e.End:]
	}
	if p.Action == edit.Consume {
		if !boundary(f.text, p.Selection.Anchor) || !boundary(f.text, p.Selection.Head) {
			f.t.Fatalf("invalid selection %+v in %q", p.Selection, f.text)
		}
		f.sel = p.Selection
	}
	if p.Mode != f.g.Mode() {
		f.t.Fatalf("plan mode %v, grammar mode %v", p.Mode, f.g.Mode())
	}
	return p
}

func (f *field) step(k string) edit.Plan { return f.apply(f.g.Step(f.text, f.sel, k)) }

func (f *field) keys(seq string) edit.Plan {
	f.t.Helper()
	var p edit.Plan
	for _, k := range strings.Fields(seq) {
		p = f.step(k)
	}
	return p
}

type builtinCase struct {
	seq, start, want string
	mode             edit.Mode
}

func TestAdvertisedBuiltins(t *testing.T) {
	var keymap struct{ Builtin map[string][]string }
	if _, err := toml.Decode(string(design.Keymap), &keymap); err != nil {
		t.Fatal(err)
	}
	// Every advertised sequence is driven through Step with a behavioral
	// assertion. Extra cases are kept in the individual tests below.
	normal := map[string]builtinCase{
		"h": {"h", "猫|é", "|猫é", edit.Normal}, "l": {"l", "|猫é", "猫|é", edit.Normal},
		"j": {"j", "ø猫|é\nβδ", "ø猫é\nβ|δ", edit.Normal}, "k": {"k", "ø猫é\nβ|δ", "ø|猫é\nβδ", edit.Normal},
		"w": {"w", "|é.猫 z", "é|.猫 z", edit.Normal}, "b": {"b", "é.|猫 z", "é|.猫 z", edit.Normal}, "e": {"e", "|é猫 z", "é|猫 z", edit.Normal},
		"W": {"W", "|é.猫 z", "é.猫 |z", edit.Normal}, "B": {"B", "é.猫 |z", "|é.猫 z", edit.Normal}, "E": {"E", "|é.猫 z", "é.|猫 z", edit.Normal},
		"0": {"0", "  é|猫", "|  é猫", edit.Normal}, "^": {"^", "  é|猫", "  |é猫", edit.Normal}, "$": {"$", "|é猫\nz", "é|猫\nz", edit.Normal},
		"gg": {"g g", "  é\n|猫", "  |é\n猫", edit.Normal}, "G": {"G", "|é\n  猫", "é\n  |猫", edit.Normal},
		"d": {"d w", "|é 猫", "|猫", edit.Normal}, "c": {"c w", "|é 猫", "| 猫", edit.Insert}, "y": {"y l $ p", "|é 猫", "é 猫|é", edit.Normal},
		"dd": {"d d", "é\n|猫\nø", "é\n|ø", edit.Normal}, "cc": {"c c", "é\n|猫\nø", "é\n|\nø", edit.Insert}, "yy": {"y y p", "|é\n猫", "é\n|é\n猫", edit.Normal},
		"D": {"D", "é|猫\nø", "|é\nø", edit.Normal}, "C": {"C", "é|猫\nø", "é|\nø", edit.Insert}, "x": {"x", "|é猫", "|猫", edit.Normal},
		"p": {"x p", "|é猫", "猫|é", edit.Normal}, "P": {"x P", "|é猫", "|é猫", edit.Normal},
		"J": {"J", "|é\n  猫", "é| 猫", edit.Normal},
		"v": {"v l", "|é猫ø", "~é猫|ø", edit.Visual}, "V": {"V j", "é|猫\nø文\nx", "~é猫\nø文|\nx", edit.VisualLine},
		"i": {"i", "é|猫", "é|猫", edit.Insert}, "a": {"a", "é|猫", "é猫|", edit.Insert}, "I": {"I", "  é|猫", "  |é猫", edit.Insert}, "A": {"A", "  é|猫", "  é猫|", edit.Insert},
		"o": {"o", "|é猫\nø", "é猫\n|\nø", edit.Insert}, "O": {"O", "é\n|猫", "é\n|\n猫", edit.Insert}, "r": {"2 r 文", "|é猫ø", "文|文ø", edit.Normal},
	}
	objects := map[string]builtinCase{
		"iw": {"d i w", "a é|猫 z", "a | z", edit.Normal}, "aw": {"d a w", "a é|猫 z", "a |z", edit.Normal},
	}
	inserts := map[string]builtinCase{
		"<Esc>": {"<Esc>", "é猫|", "é|猫", edit.Normal}, "jk": {"jk", "é猫|", "é|猫", edit.Normal},
		"<C-w>": {"<C-w>", "é 猫ø|", "é |", edit.Insert}, "<C-u>": {"<C-u>", "é\n猫ø|", "é\n|", edit.Insert},
		"<C-t>": {"<C-t>", " é|猫", "\t é|猫", edit.Insert}, "<S-Tab>": {"<S-Tab>", "\t é|猫", " é|猫", edit.Insert},
		"<C-j>": {"<C-j>", "- 猫|", "- 猫\n- |", edit.Insert}, "<C-k>": {"<C-k>", "é|猫ø\n文", "é|\n文", edit.Insert},
		"<Tab>": {"<Tab>", "é|猫", "é\t|猫", edit.Insert},
	}
	native := map[string]edit.NativeCommand{
		"<C-d>": edit.DeleteForward, "<C-f>": edit.MoveRight, "<C-n>": edit.MoveDown, "<C-p>": edit.MoveUp, "<BS>": edit.Backspace,
	}
	for _, section := range []struct {
		name  string
		cases map[string]builtinCase
	}{
		{"editor_normal", normal}, {"editor_textobjects", objects}, {"editor_insert", inserts},
	} {
		keys := keymap.Builtin[section.name]
		if len(keys) == 0 {
			t.Fatalf("no builtins in %s", section.name)
		}
		for _, key := range keys {
			t.Run(section.name+"/"+key, func(t *testing.T) {
				insert := section.name == "editor_insert"
				if c, ok := section.cases[key]; ok {
					f := setup(t, c.start, edit.MultiLine, insert)
					if p := f.keys(c.seq); p.Action != edit.Consume {
						t.Fatalf("sequence %q returned %v", c.seq, p.Action)
					}
					f.check(c.want, c.mode)
					return
				}
				if insert {
					f := setup(t, "é|猫", edit.MultiLine, true)
					p := f.step(key)
					if cmd, ok := native[key]; ok {
						if p.Action != edit.Native || p.Native != cmd || p.Edit != nil {
							t.Fatalf("want native command %v, got %+v", cmd, p)
						}
						f.check("é|猫", edit.Insert)
					} else if key != "<C-CR>" || p.Action != edit.Commit || p.Edit != nil {
						t.Fatalf("missing insert behavior for %q: %+v", key, p)
					}
					return
				}
				if section.name != "editor_normal" {
					t.Fatalf("missing object behavior for %q", key)
				}
				switch key {
				case "u", "<C-r>":
					f := setup(t, "|é猫", edit.MultiLine, false)
					p := f.keys("2 " + key)
					want := edit.Undo
					if key == "<C-r>" {
						want = edit.Redo
					}
					if p.Action != want || p.Count != 2 || p.Edit != nil {
						t.Fatalf("want two history steps, got %+v", p)
					}
				default:
					t.Fatalf("missing normal behavior for %q", key)
				}
			})
		}
	}
}

func TestCountsAndEdges(t *testing.T) {
	for _, c := range []builtinCase{
		{"h l j k w b e x d d J", "|", "|", edit.Normal},
		{"999999999999999999999999w", "|é猫", "é|猫", edit.Normal},
		{"h h h l l l", "é|猫\n文", "é|猫\n文", edit.Normal},
		{"j j k k", "é猫|ø\nx\n文δá", "é猫|ø\nx\n文δá", edit.Normal},
		{"2 d 3 w", "|é a b c d e 猫", "|猫", edit.Normal},
		{"d 0", "é猫|ø", "|ø", edit.Normal},
		{"d w", "one |猫\nø", "one| \nø", edit.Normal},
		{"2 G", "é\n  猫\n|ø", "é\n  |猫\nø", edit.Normal},
		{"3 g g", "|é\n  猫\nø", "é\n  猫\n|ø", edit.Normal},
		{"2 d d", "é\n|猫\nø", "|é", edit.Normal},
		{"d j", "|é\n猫\nø", "|ø", edit.Normal},
		{"d 2 $", "é|猫\nø文\nβ", "|é\nβ", edit.Normal},
		{"2 d i w", "|é 猫 ø", "| ø", edit.Normal},
		{"r 文", "é|\n\n猫", "|文\n\n猫", edit.Normal}, // off-line caret clamps before replacement
		{"2 r 文", "é|猫\nø", "é|猫\nø", edit.Normal},
		{"<Esc>", "é|猫", "é|猫", edit.Normal},
	} {
		t.Run(c.seq+"/"+c.start, func(t *testing.T) {
			f := setup(t, c.start, edit.MultiLine, false)
			if strings.HasSuffix(c.seq, "999w") {
				for _, k := range c.seq {
					f.step(string(k))
				}
			} else {
				f.keys(c.seq)
			}
			f.check(c.want, c.mode)
		})
	}
}

// Finding #37, checked against Vim: J leaves the cursor at the final
// join, r<CR> at the new line, and charwise Visual $ includes the newline.
func TestVimLineBoundaries(t *testing.T) {
	for _, c := range []builtinCase{
		{"3 J", "|a\nb\nc\nd", "a b| c\nd", edit.Normal},
		{"r <CR>", "a|bc", "a\n|c", edit.Normal},
		{"v $ d", "a|bc\nd", "a|d", edit.Normal},
		{"v $ <Esc>", "|abc\nd", "ab|c\nd", edit.Normal},
	} {
		t.Run(c.seq, func(t *testing.T) {
			f := setup(t, c.start, edit.MultiLine, false)
			f.keys(c.seq)
			f.check(c.want, c.mode)
		})
	}
}

func TestPendingAndFailedCommands(t *testing.T) {
	f := setup(t, "|é 猫 ø", edit.MultiLine, false)
	for _, seq := range []string{"2 d 3", "d i", "d g", "r"} {
		if p := f.keys(seq); p.Action != edit.Consume || p.Edit != nil || !f.g.Pending() {
			t.Fatalf("not pending after %q: %+v", seq, p)
		}
		f.step("<Esc>")
		if f.g.Pending() {
			t.Fatalf("still pending after cancelling %s", seq)
		}
	}
	if p := f.step("<Esc>"); p.Action != edit.Pass {
		t.Fatalf("idle Esc should reach host: %+v", p)
	}
	if p := f.keys("d z"); p.Action != edit.Consume || f.g.Pending() {
		t.Fatalf("bad operand should cancel: %+v", p)
	}
	if p := f.step("z"); p.Action != edit.Pass {
		t.Fatalf("unbound key should reach host: %+v", p)
	}
	f.step("w")
	f.check("é |猫 ø", edit.Normal)
	f.keys("y l d k $ p")
	f.check("é 猫 ø|猫", edit.Normal) // a miss doesn't overwrite the register
}

func TestVisualDirectionAndObjects(t *testing.T) {
	f := setup(t, "é猫|ø文 xyz", edit.MultiLine, false)
	f.keys("v h")
	f.check("é|猫ø~文 xyz", edit.Visual)
	f.step("h")
	f.check("|é猫ø~文 xyz", edit.Visual)
	f.keys("l l l")
	f.check("é猫~ø文| xyz", edit.Visual)
	f.step("<Esc>")
	f.check("é猫ø|文 xyz", edit.Normal)
	f.keys("v h d l")
	f.check("é猫 |xyz", edit.Normal)
	f = setup(t, "  é\n猫\n  |ø\n文", edit.MultiLine, false)
	f.keys("V k")
	f.check("  é\n|猫\n  ø~\n文", edit.VisualLine)
	f.step("y")
	f.check("  é\n|猫\n  ø\n文", edit.Normal)
	f.keys("G P")
	f.check("  é\n猫\n  ø\n|猫\n  ø\n文", edit.Normal)
	f = setup(t, "a (é|猫) z", edit.MultiLine, false)
	f.keys("v i w")
	f.check("a (~é猫|) z", edit.Visual)
	f.step("x")
	f.check("a (|) z", edit.Normal)
}

func TestNativeChangeUsesOneUndoGroup(t *testing.T) {
	f := setup(t, "f(o|ld) g(longer)", edit.MultiLine, false)
	p := f.keys("c i w")
	if p.Group != edit.BeginGroup || p.Edit == nil || *p.Edit != (edit.Edit{Start: 2, End: 5}) {
		t.Fatalf("change must open group before deletion: %+v", p)
	}
	f.check("f(|) g(longer)", edit.Insert)
	if p := f.step("x"); p.Action != edit.Pass || p.Group != edit.NoGroup {
		t.Fatalf("ordinary text is native: %+v", p)
	}
	f.text, f.sel = marked("f(猫|) g(longer)") // a native commit
	p = f.step("<Esc>")
	if p.Group != edit.EndGroup || p.Edit != nil {
		t.Fatalf("escape closes the same group: %+v", p)
	}
	f.check("f(|猫) g(longer)", edit.Normal)
	if p := f.step("u"); p.Action != edit.Undo || p.Count != 1 || p.Edit != nil {
		t.Fatalf("undo belongs to host: %+v", p)
	}
	if p := f.step("<C-r>"); p.Action != edit.Redo || p.Count != 1 || p.Edit != nil {
		t.Fatalf("redo belongs to host: %+v", p)
	}
}

func TestInsertNewlineAndSingleLine(t *testing.T) {
	f := setup(t, "3. é|", edit.MultiLine, true)
	f.step("<CR>")
	f.check("3. é\n4. |", edit.Insert)
	f.step("<CR>")
	f.check("3. é\n|", edit.Insert)
	f.step("<C-w>")
	f.check("3. é|", edit.Insert)
	f = setup(t, "é~猫|ø", edit.MultiLine, true)
	f.step("<C-u>")
	f.check("é|ø", edit.Insert)
	f = setup(t, "|é猫", edit.SingleLine, false)
	f.keys("o O j k")
	f.check("|é猫", edit.Normal)
	f.keys("y y p")
	f.check("éé|猫猫", edit.Normal)
	f.step("A")
	for _, pair := range []struct {
		key    string
		action edit.Action
	}{{"<Tab>", edit.FocusNext}, {"<S-Tab>", edit.FocusPrevious}, {"<CR>", edit.Commit}, {"<C-j>", edit.Commit}} {
		if p := f.step(pair.key); p.Action != pair.action || p.Edit != nil {
			t.Fatalf("%s single-line disposition: %+v", pair.key, p)
		}
	}
	f.check("éé猫猫|", edit.Insert)
}
