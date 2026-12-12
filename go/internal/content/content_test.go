package content_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"tau/design"
	"tau/go/internal/content"
)

func TestFS4PlainAndMarkdownEscapes(t *testing.T) {
	src := "The tests passed\u202e! ton did yeht\u202c and a zero\u200bwidth space."
	want := "The tests passedU+202E! ton did yehtU+202C and a zeroU+200Bwidth space."
	if !strings.Contains(string(design.Fixture), src) {
		t.Fatal("FS4 passage is missing from the hostile fixture")
	}
	if got := content.Plain(src); got != want {
		t.Fatalf("Plain = %q, want %q", got, want)
	}
	if got := content.Prepare(src + " &#x2060; &#9; &#10;"); got != want+" U+2060 U+0009 U+000A" {
		t.Fatalf("prepared = %q", got)
	}
}

func TestPlainIsOneLiteralLine(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"", ""},
		{"# **ok** · `notes.json` [go](https://example.org) &amp; <b>", "# **ok** · notes.json [go](https://example.org) &amp; <b>"},
		{"``a`b`` and `unclosed", "a`b and `unclosed"},
		{"`a ``b`` c`", "a ``b`` c"},
		{"`é\u200d😀`\r\n\t\x1b\u0085\u2028\u2029\ufeff", "éU+200D😀U+000DU+000AU+0009U+001BU+0085U+2028U+2029U+FEFF"},
	} {
		if got := content.Plain(tc.src); got != tc.want {
			t.Errorf("Plain(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
}

func TestClipPreservesSourceAndCountsOmittedLines(t *testing.T) {
	prefix := "```json\r\n" + strings.Repeat("😀\r\n", 1999)
	for _, tc := range []struct {
		src, keep string
		omitted   int
	}{
		{"", "", 0}, {"a\n", "a\n", 0}, {prefix, prefix, 0},
		{prefix + "last\r\n```", prefix, 2},
		{strings.Repeat("\r", 2001), strings.Repeat("\r", 2000), 1},
		{strings.Repeat("\n", 1999) + "last", strings.Repeat("\n", 1999) + "last", 0},
	} {
		if keep, omitted := content.Clip(tc.src); keep != tc.keep || omitted != tc.omitted {
			t.Errorf("Clip(%d bytes) = (%d bytes, %d omitted), want (%d bytes, %d omitted)", len(tc.src), len(keep), omitted, len(tc.keep), tc.omitted)
		}
	}
}

func TestFA7FixtureRanges(t *testing.T) {
	var f struct {
		Calls struct {
			Decision map[string]struct{ Result struct{ Text string } }
		}
		Local struct {
			NoteDrafts map[string][]struct{ Range *struct{ Start, End int } }
		}
	}
	if err := json.Unmarshal(design.Fixture, &f); err != nil {
		t.Fatal(err)
	}
	const id = "render-core/w1:3:design#2"
	src := f.Calls.Decision[id].Result.Text
	if len(src) != 2203 || utf8.RuneCountInString(src) != len(src) {
		t.Fatal("fixture must remain ASCII at these byte/wire offsets")
	}
	blocks := content.Blocks(src)
	for i, passage := range []string{"A longer event is written whole; the limit is reported, not enforced.", "500 entries a page is a guess."} {
		r := f.Local.NoteDrafts[id][i].Range
		if r == nil || src[r.Start:r.End] != passage {
			t.Fatalf("stored fixture range changed for %q: %+v", passage, r)
		}
		if !slices.ContainsFunc(blocks, func(b content.Range) bool { return b.Start < r.End && r.Start < b.End }) {
			t.Errorf("stored passage %q touches no displayed block", passage)
		}
	}
	for _, tc := range [][2]string{{"```json", "\n\n- Lines end"}, {"| Step |", "\n\n## Partial writes"}} {
		a, z := strings.Index(src, tc[0]), strings.Index(src, tc[1])
		if !slices.Contains(blocks, content.Range{Start: a, End: z}) {
			t.Errorf("no complete native block from %q to %q", tc[0], tc[1])
		}
	}
}
