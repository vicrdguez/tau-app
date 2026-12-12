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

func (f *field) native(s string) {
	f.t.Helper()
	text, sel := marked(s)
	f.g.ObserveNative(f.text, f.sel, text, sel)
	f.text, f.sel = text, sel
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
		"f": {"f 猫", "|éa猫", "éa|猫", edit.Normal}, "t": {"t 猫", "|éa猫", "é|a猫", edit.Normal},
		"F": {"F 猫", "猫a|é", "|猫aé", edit.Normal}, "T": {"T 猫", "猫a|é", "猫|aé", edit.Normal},
		";": {"t 猫 ;", "|éa猫猫", "éa|猫猫", edit.Normal}, ",": {"f 猫 ; ,", "|é猫猫", "é|猫猫", edit.Normal},
		"%": {"%", "|é(猫[ø])", "é(猫[ø]|)", edit.Normal},
		"d": {"d w", "|é 猫", "|猫", edit.Normal}, "c": {"c w", "|é 猫", "| 猫", edit.Insert}, "y": {"y l $ p", "|é 猫", "é 猫|é", edit.Normal},
		"dd": {"d d", "é\n|猫\nø", "é\n|ø", edit.Normal}, "cc": {"c c", "é\n|猫\nø", "é\n|\nø", edit.Insert}, "yy": {"y y p", "|é\n猫", "é\n|é\n猫", edit.Normal},
		"D": {"D", "é|猫\nø", "|é\nø", edit.Normal}, "C": {"C", "é|猫\nø", "é|\nø", edit.Insert}, "x": {"x", "|é猫", "|猫", edit.Normal},
		"p": {"x p", "|é猫", "猫|é", edit.Normal}, "P": {"x P", "|é猫", "|é猫", edit.Normal},
		"J": {"J", "|é\n  猫", "é| 猫", edit.Normal}, ".": {"x l .", "|é猫ø文", "猫|文", edit.Normal},
		"v": {"v l", "|é猫ø", "~é猫|ø", edit.Visual}, "V": {"V j", "é|猫\nø文\nx", "~é猫\nø文|\nx", edit.VisualLine},
		"i": {"i", "é|猫", "é|猫", edit.Insert}, "a": {"a", "é|猫", "é猫|", edit.Insert}, "I": {"I", "  é|猫", "  |é猫", edit.Insert}, "A": {"A", "  é|猫", "  é猫|", edit.Insert},
		"o": {"o", "|é猫\nø", "é猫\n|\nø", edit.Insert}, "O": {"O", "é\n|猫", "é\n|\n猫", edit.Insert}, "r": {"2 r 文", "|é猫ø", "文|文ø", edit.Normal},
	}
	objects := map[string]builtinCase{
		"iw": {"d i w", "a é|猫 z", "a | z", edit.Normal}, "aw": {"d a w", "a é|猫 z", "a |z", edit.Normal},
		"ip": {"d i p", "a\n\né|猫\nδ\n\nz", "a\n\n|\nz", edit.Normal}, "ap": {"d a p", "a\n\né|猫\nδ\n\nz", "a\n\n|z", edit.Normal},
		"is": {"d i s", "É!  猫|é.  Z?", "É!  |  Z?", edit.Normal}, "as": {"d a s", "É!  猫|é.  Z?", "É!  |Z?", edit.Normal},
		`i"`: {`d i "`, `a "é|猫" z`, `a "|" z`, edit.Normal}, `a"`: {`d a "`, `a "é|猫" z`, `a | z`, edit.Normal},
		"i(": {"d i (", "a (é(猫)|ø) z", "a (|) z", edit.Normal}, "a(": {"d a (", "a (é(猫)|ø) z", "a | z", edit.Normal},
		"i[": {"d i [", "a [é|猫] z", "a [|] z", edit.Normal}, "a[": {"d a [", "a [é|猫] z", "a | z", edit.Normal},
		"i{": {"d i {", "a {é\n|猫} z", "a {|} z", edit.Normal}, "a{": {"d a {", "a {é\n|猫} z", "a | z", edit.Normal},
		"iq": {"d i q", "a 'é|猫' z", "a '|' z", edit.Normal}, "aq": {"d a q", "a `é|猫` z", "a | z", edit.Normal},
		"ib": {"d i b", "a (é[|猫]) z", "a (é[|]) z", edit.Normal}, "ab": {"d a b", "a [é{|猫}] z", "a [é|] z", edit.Normal},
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
				case "/", "?", "n", "N":
					start, want := "|猫 ø 猫 文 猫", "猫 ø |猫 文 猫"
					if key == "?" {
						want = "猫 ø 猫 文 |猫"
					}
					f := setup(t, start, edit.MultiLine, false)
					prompt := "/"
					if key == "?" {
						prompt = "?"
					}
					p := f.step(prompt)
					dir := edit.Forward
					if prompt == "?" {
						dir = edit.Backward
					}
					if p.Action != edit.PromptSearch || p.Direction != dir || p.Edit != nil {
						t.Fatalf("bad search request %+v", p)
					}
					f.apply(f.g.SubmitSearch(f.text, f.sel, "猫"))
					if key == "n" {
						f.step("n")
						want = "猫 ø 猫 文 |猫"
					}
					if key == "N" {
						f.step("N")
						want = start
					}
					f.check(want, edit.Normal)
				default:
					t.Fatalf("missing normal behavior for %q", key)
				}
			})
		}
	}
}

func TestCountsAndEdges(t *testing.T) {
	for _, c := range []builtinCase{
		{"h l j k w b e x d d J %", "|", "|", edit.Normal},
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
		{"d f 猫", "|éø猫文", "|文", edit.Normal},
		{"d T 猫", "猫éø|文", "猫|文", edit.Normal},
		{"d F 猫", "猫éø|文", "|文", edit.Normal},
		{"2 t 猫", "|é猫ø猫文", "é猫|ø猫文", edit.Normal},
		{"T 猫 ;", "猫猫é|ø", "猫|猫éø", edit.Normal},
		{"f 猫", "|é\n猫", "|é\n猫", edit.Normal},
		{"d %", "|(é[猫])ø", "|ø", edit.Normal},
		{"% %", "a[é]|)", "a[é]|)", edit.Normal},
		{"2 d i w", "|é 猫 ø", "| ø", edit.Normal},
		{"d 2 i (", "(é(|猫)ø)文", "(|)文", edit.Normal},
		{"c i (", "(|)", "(|)", edit.Insert},
		{"d i (", "|é猫", "|é猫", edit.Normal},
		{"d i q", "\"é\\\"|猫\" ø", "\"|\" ø", edit.Normal},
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
		{"l v $ d j .", "|abc\ndef\nghijkl\nmno", "adef\ng|mno", edit.Normal},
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
	for _, seq := range []string{"2 d 3", "d i", "d g", "d f", "r"} {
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
	f.keys("y l d i ( $ p")
	f.check("é 猫 ø|猫", edit.Normal) // a miss doesn't overwrite the register
}

func TestVisualDirectionAndRepeat(t *testing.T) {
	f := setup(t, "é猫|ø文 xyz", edit.MultiLine, false)
	f.keys("v h")
	f.check("é|猫ø~文 xyz", edit.Visual)
	f.step("h")
	f.check("|é猫ø~文 xyz", edit.Visual)
	f.keys("l l l")
	f.check("é猫~ø文| xyz", edit.Visual)
	f.step("<Esc>")
	f.check("é猫ø|文 xyz", edit.Normal)
	f.keys("v h d l .")
	f.check("é猫 |z", edit.Normal)
	f = setup(t, "  é\n猫\n  |ø\n文", edit.MultiLine, false)
	f.keys("V k")
	f.check("  é\n|猫\n  ø~\n文", edit.VisualLine)
	f.step("y")
	f.check("  é\n|猫\n  ø\n文", edit.Normal)
	f.keys("G P")
	f.check("  é\n猫\n  ø\n|猫\n  ø\n文", edit.Normal)
	f = setup(t, "a (é|猫) z", edit.MultiLine, false)
	f.keys("v i (")
	f.check("a (~é猫|) z", edit.Visual)
	f.step("x")
	f.check("a (|) z", edit.Normal)
}

func TestSearchCountsCancelAndReplace(t *testing.T) {
	f := setup(t, "|é猫 ø é猫 ø é猫", edit.MultiLine, false)
	f.keys("2 /")
	f.apply(f.g.SubmitSearch(f.text, f.sel, "é猫"))
	f.check("é猫 ø é猫 ø |é猫", edit.Normal)
	f.step("n")
	f.check("|é猫 ø é猫 ø é猫", edit.Normal)
	f.keys("? <Esc> n")
	f.check("é猫 ø |é猫 ø é猫", edit.Normal)
	f.step("?")
	f.apply(f.g.SubmitSearch(f.text, f.sel, ""))
	f.check("|é猫 ø é猫 ø é猫", edit.Normal)
	f.step("n")
	f.check("é猫 ø é猫 ø |é猫", edit.Normal)
	f.keys("N 2 r 文 N .")
	f.check("文文 ø 文|文 ø é猫", edit.Normal)
	f.step("/")
	f.apply(f.g.SubmitSearch(f.text, f.sel, "missing"))
	f.check("文文 ø 文|文 ø é猫", edit.Normal)
}

func TestNativeChangeAndDotAreSingleUndoGroups(t *testing.T) {
	f := setup(t, "f(o|ld) g(longer) h()", edit.MultiLine, false)
	p := f.keys("c i (")
	if p.Group != edit.BeginGroup || p.Edit == nil || *p.Edit != (edit.Edit{Start: 2, End: 5}) {
		t.Fatalf("change must open group before deletion: %+v", p)
	}
	f.check("f(|) g(longer) h()", edit.Insert)
	if p := f.step("x"); p.Action != edit.Pass || p.Group != edit.NoGroup {
		t.Fatalf("ordinary text is native: %+v", p)
	}
	f.native("f(かな|) g(longer) h()")
	f.native("f(猫|) g(longer) h()") // committed replacement, not a key sequence
	p = f.step("<Esc>")
	if p.Group != edit.EndGroup || p.Edit != nil {
		t.Fatalf("escape closes the same group: %+v", p)
	}
	f.check("f(|猫) g(longer) h()", edit.Normal)
	f.sel = edit.Selection{Anchor: 10, Head: 10}
	p = f.step(".")
	if p.Group != edit.OneGroup || p.Edit == nil || *p.Edit != (edit.Edit{Start: 9, End: 15, Text: "猫"}) {
		t.Fatalf("dot must be one replacement of the new object's interior: %+v", p)
	}
	f.check("f(猫) g(|猫) h()", edit.Normal)
	if p := f.step("u"); p.Action != edit.Undo || p.Count != 1 || p.Edit != nil {
		t.Fatalf("undo belongs to host: %+v", p)
	}
	f.text, f.sel = marked("f(猫) g(|longer) h()") // host undo left the first transaction intact
	if p := f.step("<C-r>"); p.Action != edit.Redo || p.Count != 1 {
		t.Fatalf("redo belongs to host: %+v", p)
	}
	f.text, f.sel = marked("f(猫) g(猫) h(|)")
	f.step(".")
	f.check("f(猫) g(猫) h(|猫)", edit.Normal)
}

func TestDotRecordsNetNativeEffectsNotOldContext(t *testing.T) {
	f := setup(t, "a(|old)b c(long)d", edit.MultiLine, false)
	f.keys("c i (")
	f.native("a(仮|)b c(long)d")
	f.native("a(|)b c(long)d") // cancelled committed text
	f.native("a(猫|)b c(long)d")
	f.native("a(猫)β| c(long)d") // separate edit after an unchanged delimiter
	f.step("<Esc>")
	f.sel = edit.Selection{Anchor: len("a(猫)β c("), Head: len("a(猫)β c(")}
	f.step(".")
	f.check("a(猫)β c(猫)|β", edit.Normal)

	f = setup(t, "éé|é zzz", edit.MultiLine, false)
	f.step("i")
	f.native("é|é zzz") // Backspace deletes BEFORE the (ambiguous, repeated) caret
	f.step("<Esc>")
	f.sel = edit.Selection{Anchor: len("éé z"), Head: len("éé z")}
	f.step(".")
	f.check("éé| zz", edit.Normal)

	f = setup(t, "|é 猫 ø", edit.MultiLine, false)
	f.keys("x i")
	f.native("X| 猫 ø")
	f.native("| 猫 ø")
	f.step("<Esc>")
	f.keys("w .")
	f.check(" | ø", edit.Normal) // a no-change Insert doesn't replace the last x
}

func TestInsertGroupingCountNewlineAndSingleLine(t *testing.T) {
	f := setup(t, "|é", edit.MultiLine, false)
	if p := f.keys("3 i"); p.Group != edit.BeginGroup {
		t.Fatalf("expected open group: %+v", p)
	}
	f.native("猫|é")
	p := f.step("<Esc>")
	if p.Group != edit.EndGroup || p.Edit == nil {
		t.Fatalf("repeat count belongs in open group: %+v", p)
	}
	f.check("猫猫|猫é", edit.Normal)
	f = setup(t, "3. é|", edit.MultiLine, true)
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
