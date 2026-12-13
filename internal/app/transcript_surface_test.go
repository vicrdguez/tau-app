package app

import (
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

func TestConversationToolSourceUsesNativeSyntaxColors(t *testing.T) {
	for _, tc := range []struct{ name, arg, src, quoted string }{
		{"bash", "command", "if true; then echo '日本'; fi", "'日本'"},
		{"codemode", "code", "const value = '日本';\nreturn value;", "'日本'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := callBlock(1, 0, "call", tc.name)
			b.Argument, b.ArgumentText = tc.arg, tc.src
			c := client.Conv{Ref: readerRef, Entries: []client.Entry{entry(1, client.Agent)}, Blocks: []client.Block{b}}
			store := ui.NewStore(client.Model{Open: []client.Conv{c}})
			var r *ConversationReader
			tt := ui.NewTester(func() { r = MountConversationReader(store, readerRef, &ReaderNavigation{}, ReaderOptions{}) }, 650, 400)
			defer tt.Close()
			r.Activate(ReaderPin{Ref: readerRef, Stop: ReaderStop{Kind: ReaderTool, Call: b.Call}})
			tt.Frame()
			conversationTexts(t, tt, tc.quoted)
			button, ok := tt.Find("Copy input")
			if !ok {
				t.Fatal("input did not open")
			}
			im := tt.Image()
			for _, token := range []string{"syntax.keyword", "syntax.string"} {
				p := Variant("tau-ink").Color(token)
				hit := false
				for y := int(button.Y + button.H); y < min(im.Bounds().Dy(), int(button.Y+button.H)+50); y++ {
					for x := 32; x < int(button.X); x++ {
						hit = hit || im.RGBAAt(x, y) == (color.RGBA{R: p.R, G: p.G, B: p.B, A: p.A})
					}
				}
				if !hit {
					t.Fatalf("open tool body did not paint %s", token)
				}
			}
			if err := tt.Click("Copy input"); err != nil {
				t.Fatal(err)
			}
			if got := tt.Clipboard(); got != tc.src {
				t.Fatalf("source Copy = %q", got)
			}
		})
	}
}

func TestConversationBodyClipKeepsOriginalSourceAndSummary(t *testing.T) {
	original := strings.Repeat("One visible paragraph.\n\n", 1000) + "hidden after the line limit"
	a := entry(1, client.Agent)
	a.At = client.Stamp{Present: true, Millis: 1000}
	a.Finished, a.Spent = true, 6000
	c := client.Conv{Ref: readerRef, Entries: []client.Entry{a}, Blocks: []client.Block{textBlock(1, 0, original)}}
	store := ui.NewStore(client.Model{Open: []client.Conv{c}})
	var r *ConversationReader
	var last ReaderMarkdown
	tt := ui.NewTester(func() {
		r = MountConversationReader(store, readerRef, &ReaderNavigation{}, ReaderOptions{Markdown: func(p ReaderMarkdown) {
			last = p
			ui.Text(p.Source)
		}})
	}, 900, 600)
	defer tt.Close()
	r.ScrollToEnd()
	tt.Frame()
	if got := len(r.Stops()); got != 1001 {
		t.Fatalf("clipped body has %d stops, want 1001", got)
	}
	conversationTexts(t, tt, "… 1 more lines", "for 6.0 s")
	if strings.Contains(strings.Join(tt.Texts(), " "), "hidden after") || last.Document != original {
		t.Fatal("body exposed clipped text or lost the full source")
	}
}

func TestConversationTranscriptNativeWakeBudget(t *testing.T) {
	conv := client.Conv{Ref: readerRef, StreamLive: true,
		Entries: []client.Entry{entry(1, client.Agent)},
		Blocks:  []client.Block{textBlock(1, 0, "Committed paragraph."), callBlock(1, 1, "live", "bash")},
		Live:    client.Live{State: client.Running, Task: 1, Writing: true, Generation: 1},
		Tools:   []client.Tool{{Call: "live", Name: "bash", Output: "old tool output"}},
		Tail:    []client.Block{textBlock(0, 0, "First live paragraph.\n\nA growing tail")},
	}
	store := ui.NewStore(client.Model{Open: []client.Conv{conv}})
	var view *conversationView
	mounted := make(map[ReaderStop]*MarkdownSurface)
	tt := ui.NewTester(func() {
		view = &conversationView{variant: func() Variant { return Ember }}
		markdown := func(row ReaderMarkdown) { mounted[row.Pin.Stop] = view.markdown(row) }
		view.reader = MountConversationReader(store, readerRef, &ReaderNavigation{}, ReaderOptions{
			Markdown: markdown, StreamMarkdown: markdown,
		})
	}, 900, 650)
	defer tt.Close()
	conversationTexts(t, tt, "Committed paragraph.", "First live paragraph.", "A growing tail", "old tool output")
	committed, live := mounted[ReaderStop{Kind: ReaderText, Entry: 1}], mounted[ReaderStop{Kind: readerWriting}]
	if committed == nil || live == nil {
		t.Fatal("missing mounted Markdown surfaces")
	}
	committedID, firstID := committed.Blocks()[0].Element.ID(), live.Blocks()[0].Element.ID()
	before, derived := tt.Stats().Bindings, view.reader.derivations
	store.Update(func(m *client.Model) { m.Metrics = []client.Series{{}} })
	tt.Frame()
	if got := tt.Stats().Bindings - before; got != 0 {
		t.Fatalf("unrelated update ran %d bindings", got)
	}
	updateReaderConv(store, 0, func(c *client.Conv) {
		c.Tail = []client.Block{textBlock(0, 0, "First live paragraph.\n\nA growing tail with **bold**")}
	})
	tt.Frame()
	conversationTexts(t, tt, "A growing tail with bold")
	if mounted[ReaderStop{Kind: readerWriting}] != live || live.Blocks()[0].Element.ID() != firstID {
		t.Fatal("appended token remounted the native streaming Markdown or its completed paragraph")
	}
	before = tt.Stats().Bindings
	updateReaderConv(store, 0, func(c *client.Conv) {
		c.Tools = slices.Clone(c.Tools)
		c.Tools[0].Output = "updated tool output"
	})
	tt.Frame()
	conversationTexts(t, tt, "updated tool output")
	if got := tt.Stats().Bindings - before; got != 1 {
		t.Fatalf("tool output ran %d bindings, want 1", got)
	}
	if committed.Blocks()[0].Element.ID() != committedID || view.reader.derivations != derived {
		t.Fatal("stream updates touched the committed transcript")
	}
}
