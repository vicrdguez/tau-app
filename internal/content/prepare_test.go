package content_test

import (
	"strings"
	"testing"

	"tau/internal/content"
)

func TestPrepareMarkdownKeepsOnlyParserSoftBreaks(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"one\ntwo  \nthree\\\nfour", "one  \ntwo  \nthree\\\nfour"},
		{"one\r\ntwo\rthree", "one  \r\ntwo  \rthree"},
		{"one\n\n> quote\n> same\n\n- first\n  same\n- next", "one\n\n> quote  \n> same\n\n- first  \n  same\n- next"},
		{"`a\nb`\nnext\n\n```txt\na\nb\n```\n\n    x\n    y", "`a\nb`  \nnext\n\n```txt\na\nb\n```\n\n    x\n    y"},
		{"title\n-----\n\nx\u200by &#x202e; &ZeroWidthSpace; \\&ZeroWidthSpace; `&ZeroWidthSpace;`",
			"title\n-----\n\nxU+200By U+202E U+200B \\&ZeroWidthSpace; `&ZeroWidthSpace;`"},
		{strings.Repeat("x\n\n", 1000) + "omitted", strings.Repeat("x\n\n", 1000)},
	} {
		if got := content.Prepare(tc.src); got != tc.want {
			t.Errorf("Prepare(%q) = %q, want %q", tc.src[:min(96, len(tc.src))], got[:min(96, len(got))], tc.want[:min(96, len(tc.want))])
		}
	}
}

func TestPrepareClosesOnlyFencesCutByTheLineLimit(t *testing.T) {
	for _, tc := range []struct{ name, visible, omitted, close string }{
		{"long backtick fence with literal shorter fences", "````go\n```\n~~~\n" + strings.Repeat("// value\n", 1997), "// hidden\n````\n", "````\n"},
		{"tilde fence with CRLF", "  ~~~~~ txt\r\n" + strings.Repeat("  value\r\n", 1999), "  ~~~~~\r\n", "~~~~~\r\n"},
		{"quote in a list", "1. > ~~~txt\n" + strings.Repeat("   > value\n", 1999), "   > ~~~\n", "   > ~~~\n"},
		{"opener exactly at the cutoff", strings.Repeat("p\n\n", 999) + "\n- ```txt\n", "  value\n  ```\n", "  ```\n"},
		{"task opener at the cutoff", strings.Repeat("p\n\n", 999) + "\n- [x] ```txt\n", "  value\n  ```\n", "  ```\n"},
		{"footnote opener", strings.Repeat("p\n\n", 999) + "\n[^with>marker]: ~~~txt\n", "    value\n    ~~~\n", "    ~~~\n"},
		{"already closed", "```txt\nvalue\n```\n" + strings.Repeat("\n", 1997), "hidden", ""},
		{"not clipped", "```txt\n" + strings.Repeat("value\n", 1999), "", ""},
		{"indented code and span", "`~~~`\n\n" + strings.Repeat("    ```\n", 1998), "    hidden", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.visible + tc.omitted
			if got, want := content.Prepare(src), tc.visible+tc.close; got != want {
				t.Errorf("prepared suffix = %q, want %q", got[max(0, len(got)-50):], want[max(0, len(want)-50):])
			}
		})
	}
}

func TestBlocksUseOriginalTopLevelUTF16Bounds(t *testing.T) {
	const src = "\r\n  😀 x\r\nx\u200b\r\n  \r\n- one\r\n  - two\r\n\r\nTitle\r\n-----\r\n\r\n```txt\r\n😀 x\r\n```\r\n"
	want := []content.Range{{2, 12}, {18, 32}, {36, 48}, {52, 69}}
	got := content.Blocks(src)
	if len(got) != len(want) {
		t.Fatalf("top-level bounds = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("block %d = %+v; want %+v", i, got[i], want[i])
		}
	}
	if got := content.Blocks(" \n\t\r\n"); len(got) != 0 {
		t.Errorf("blank basis has blocks: %+v", got)
	}
}
