package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/keys"
)

func TestConversationTableYanksOriginalSource(t *testing.T) {
	const column = "Second visible column"
	const table = "| Left anchor | " + column + " | Third visible column | Fourth visible column | Right anchor |\r\n" +
		"|---|---|---|---|---|\r\n| é🙂 | second  data | third data | fourth data | fifth data"
	const next = "Independent paragraph."
	for _, tc := range []struct{ name, ending string }{{"closing-pipe", " |"}, {"no-closing-pipe", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			want := table + tc.ending
			document := want + "\r\n\r\n" + next
			m := mountConversationFixture(t, conversationFixtureAgentText(t, document), client.DemoNormal, convFixtureIdle, 640, 850)
			m.Key(0, ui.KeyK) // From the last paragraph to the table above it.
			for _, width := range []float32{640, 1280} {
				m.Resize(width, 850)
				m.Frame()
				conversationTexts(t, m.Tester, column)
				m.SetClipboard("")
				m.Key(ui.Shift, ui.KeyV)
				if got := m.app.active().scope.Peek(); got != (keyScope{keys.Conversation, keys.Visual}) {
					t.Fatalf("physical V did not enter Visual: %+v", got)
				}
				m.Key(0, ui.KeyY)
				if got := m.Clipboard(); got != want {
					t.Errorf("%g-wide V y = %q, want %q", width, got, want)
				}
				if got := m.app.active().scope.Peek(); got != (keyScope{keys.Conversation, keys.Normal}) {
					t.Fatalf("Visual yank did not return to Normal: %+v", got)
				}
			}
			m.SetClipboard("")
			m.Key(0, ui.KeyY)
			m.Key(0, ui.KeyY)
			if got := m.Clipboard(); got != want {
				t.Errorf("normal y y = %q, want %q", got, want)
			}
			// Conversation's K source inspector shows the original full block.
			m.Key(ui.Shift, ui.KeyK)
			m.Advance(floatPanelSpring.Duration)
			conversationTexts(t, m.Tester, strings.ReplaceAll(want, "\r", "U+000D"))
			if err := m.Click("Copy source"); err != nil {
				t.Fatal(err)
			}
			if got := m.Clipboard(); got != document {
				t.Errorf("inspected source = %q, want %q", got, document)
			}
			m.Key(0, ui.KeyEscape)
			m.Key(0, ui.KeyJ)
			m.Key(ui.Shift, ui.KeyV)
			m.Key(0, ui.KeyY)
			if got := m.Clipboard(); got != next {
				t.Errorf("V y on next paragraph = %q, want %q", got, next)
			}
		})
	}
}

func TestConversationTerminalNestedTableYanksOriginalSource(t *testing.T) {
	for _, tc := range []struct{ name, want, separator, cell string }{
		{"quote", "> | H | J |\n> |---|---|\n> | x | quoted value |  ", "\n\n", "quoted value"},
		{"list-item", "- | H | J |\r\n  |---|---|\r\n  | é🙂 | listed value  ", "\r\n\r\n", "listed value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const next = "Independent paragraph."
			document := tc.want + tc.separator + next
			m := mountConversationFixture(t, conversationFixtureAgentText(t, document), client.DemoNormal, convFixtureIdle, 900, 850)
			m.Key(0, ui.KeyK) // From the paragraph to the quote or list item.
			conversationTexts(t, m.Tester, tc.cell)
			for _, visual := range []bool{true, false} {
				m.SetClipboard("")
				keys := "yy"
				if visual {
					keys = "V y"
					m.Key(ui.Shift, ui.KeyV)
				} else {
					m.Key(0, ui.KeyY)
				}
				m.Key(0, ui.KeyY)
				if got := m.Clipboard(); got != tc.want {
					t.Errorf("%s = %q, want %q", keys, got, tc.want)
				}
			}
			m.Key(ui.Shift, ui.KeyK)
			m.Frame()
			conversationTexts(t, m.Tester, strings.ReplaceAll(tc.want, "\r", "U+000D"))
			m.Key(0, ui.KeyEscape)
			m.Key(0, ui.KeyJ)
			m.SetClipboard("")
			m.Key(0, ui.KeyY)
			m.Key(0, ui.KeyY)
			if got := m.Clipboard(); got != next {
				t.Errorf("yy on next paragraph = %q, want %q", got, next)
			}
		})
	}
}

func TestTranscriptTableSourceAndStopBoundaries(t *testing.T) {
	const paragraph = "Leading é🙂 paragraph"
	const table = "| H | J |\r\n|---|---|\r\n| é🙂 | x   y |\t "
	const headerOnly = "| First | Second |\r\n|---|---|"
	const listItem = "- outer\r\n\r\n  | H | J |\r\n  |---|---|\r\n  | é | x |\r\n\r\n  tail"
	const quote = "> quoted\r\n> continuation"
	const next = "Following paragraph."
	const heading = "# Next heading"
	const terminalQuote = "> | H | J |\n> |---|---|\n> | x | y |"
	const terminalItem = "- outer\r\n\r\n  | H | J |\r\n  |---|---|\r\n  | é🙂 | x |\t "
	const deepTable = "> - a\n>\n>     | H | J |\n>     |---|---|\n>     | x | y  "
	const quotedHeaderOnly = "> | First | Second |\r\n> |---|---|  "
	const plainQuote = "> plain quote"
	for _, tc := range []struct {
		name, document string
		parts          []string
	}{
		{"top-level", paragraph + "\r\n\r\n  " + table + "\r\n\r\n" + next, []string{paragraph, table, next}},
		{"header-only", headerOnly + "\r\n\r\n" + next, []string{headerOnly, next}},
		{"nested-table-and-quote", listItem + "  \r\n- sibling\r\n\r\n" + quote + "\r\n\r\n" + next, []string{listItem, "- sibling", quote, next}},
		{"quote-at-eof", terminalQuote, []string{terminalQuote}},
		{"quote-before-heading", paragraph + "\n\n" + terminalQuote + "\n" + heading, []string{paragraph, terminalQuote, heading}},
		{"item-before-sibling", paragraph + "\r\n\r\n" + terminalItem + "\r\n- sibling\r\n\r\n" + next, []string{paragraph, terminalItem, "- sibling", next}},
		{"quote-list-item-without-trailing-pipe", deepTable + "\n\n" + next, []string{deepTable, next}},
		{"quoted-header-only", quotedHeaderOnly + "\r\n" + heading, []string{quotedHeaderOnly, heading}},
		{"plain-quote-still-trims", plainQuote + "  \n\n" + next, []string{plainQuote, next}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := entry(39, client.Agent)
			rows := appendMarkdownParts(nil, e, textBlock(e.ID, 2, tc.document))
			if len(rows) != len(tc.parts) {
				t.Fatalf("got %d stops, want %d", len(rows), len(tc.parts))
			}
			for i, want := range tc.parts {
				row := rows[i]
				key := ReaderStop{Kind: ReaderText, Entry: e.ID, Block: 2, Part: i}
				start := strings.Index(tc.document, want)
				if row.Key != key || row.Start != start || row.Source != want {
					t.Errorf("part %d = %+v at byte %d: %q; want %+v at %d: %q", i, row.Key, row.Start, row.Source, key, start, want)
				}
			}
		})
	}
}
