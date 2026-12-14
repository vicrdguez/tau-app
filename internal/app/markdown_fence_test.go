package app

import (
	"bytes"
	"image"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

func clickFenceCopy(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	n, ok := tt.AccessByRole(ui.RoleButton, "Copy code")
	if !ok || n.Disabled || n.Offscreen {
		t.Fatalf("want an enabled, painted native Copy button: %+v", n)
	}
	tt.SetClipboard("untouched")
	tt.ClickAt(n.Bounds.Center())
	if got := tt.Clipboard(); got != want {
		t.Errorf("native clipboard: %d bytes ending %q, want %d bytes ending %q", len(got), got[max(0, len(got)-50):], len(want), want[max(0, len(want)-50):])
	}
}

func TestMarkdownOrdinaryFenceFrameAndWrapping(t *testing.T) {
	if os.Getenv("TAU_ASSETS") != "" {
		if err := RegisterFonts(); err != nil {
			t.Fatal(err)
		}
	}
	const code = "// comment\nconst value uint32 = 42\nvar names = []string{\"Amber\"}\n"
	t.Run("Go frame", func(t *testing.T) {
		variant := ui.NewSignal(Ember)
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Padding(16)).Children(func() {
				MountMarkdown(func() string { return "```go\n" + code + "```" }, MarkdownOptions{Variant: variant.Get})
			})
		}, 360, 180)
		defer tt.Close()
		tt.SetLocale("en-US")
		frame := convBounds(t, tt, "Code, go")
		label := convBounds(t, tt, "go")
		copy := convBounds(t, tt, "Copy code")
		body := convBounds(t, tt, strings.TrimSpace(code))
		// The native 0.85em padding at 14-point prose plus the 1 DIP
		// border insets the text by 12.9 DIP. Three code lines use 60 DIP.
		if label.X-frame.X < 12.8 || label.X-frame.X > 13 || copy.X < frame.X+frame.W/2 ||
			label.Center().Y < copy.Y || label.Center().Y >= copy.Y+copy.H || body.H != 60 {
			t.Errorf("unexpected native fence geometry: frame=%+v label=%+v Copy=%+v body=%+v", frame, label, copy, body)
		}
		for _, v := range markdownPaletteSwitches {
			variant.Set(v)
			tt.Frame()
			img := tt.Image()
			for _, ink := range []string{"border.hairline", "surface.code", "fg.default", "syntax.comment", "syntax.keyword", "syntax.string", "syntax.constant", "syntax.type", "syntax.punct"} {
				if markdownInk(img, markdownPixelRect(frame), v, ink) == 0 {
					t.Errorf("%s fence painted no %s pixels", v, ink)
				}
			}
			if img.RGBAAt(int(frame.X), int(frame.Y)) == img.RGBAAt(int(frame.X), int(frame.Center().Y)) {
				t.Errorf("%s native frame lost its rounded corner", v)
			}
		}
		clickFenceCopy(t, tt, code)
	})
	t.Run("unlabelled wide token", func(t *testing.T) {
		const width = 720
		words := strings.TrimSpace(strings.Repeat("echo spaced_words ", 8))
		prefix := strings.Repeat("W", 293)
		body := func(first, second string) string { return "```\n" + first + "\n" + second + "\n```" }
		token := prefix + "ENDXTWO"
		source := ui.NewSignal(body(words, token))
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Padding(16)).Children(func() { MountMarkdown(source.Get, MarkdownOptions{}) })
		}, width, 260)
		defer tt.Close()
		tt.SetLocale("en-US")
		long := convBounds(t, tt, "Code")
		button := convBounds(t, tt, "Copy code")
		if long.X < 16 || long.X+long.W > width-16 || button.X < long.X+long.W/2 {
			t.Errorf("unlabelled native frame/header escaped the column: %+v / %+v", long, button)
		}
		source.Set(body("echo short", token))
		tt.Frame()
		spaceless := convBounds(t, tt, "Code")
		source.Set(body("echo short", "short"))
		tt.Frame()
		short := convBounds(t, tt, "Code")
		if long.H < spaceless.H+19.99 || long.W != spaceless.W || long.W != short.W {
			t.Errorf("want spaced lines wrapping inside the fixed frame, got long=%+v unbroken=%+v short=%+v", long, spaceless, short)
		}
		// The current pin can emergency-wrap even an unbroken word. Test
		// containment and the full clipboard text, not single-line clipping.
		source.Set(body(words, token))
		tt.Frame()
		clickFenceCopy(t, tt, words+"\n"+token+"\n")
		t.Logf("column=%v, spaced+wide=%v, short+wide=%v, both short=%v; Copy includes all %d token characters", long.W, long.H, spaceless.H, short.H, len(token))
	})
}

func TestMarkdownInlineAndDiffPaletteSwitchMatchesColdMount(t *testing.T) {
	if os.Getenv("TAU_ASSETS") != "" {
		if err := RegisterFonts(); err != nil {
			t.Fatal(err)
		}
	}
	const diff = "+added lines\n-deleted lines"
	const src = "## Heading\n\n**Strong emphasis**\n\n[Read the link](https://example.test)\n\n" +
		"`Inline code`\n\n> A quotation\n\n```diff\n" + diff + "\n```\n\n"
	wide := strings.Repeat("wide header ", 8)
	table := "| " + wide + " | " + wide + " |\n| --- | --- |\n| first column | second column |"
	scrollTable := func(tt *ui.Tester) {
		b := convBounds(t, tt, "first column")
		tt.Scroll(b.Center(), 120, 0)
	}
	mount := func(variant func() Variant) *ui.Tester {
		tt := ui.NewTester(func() {
			// Deliberately leave the window theme alone. Markdown's tokens are scoped.
			ui.Column().Style(style.Padding(8)).Children(func() {
				MountMarkdown(func() string { return src + table }, MarkdownOptions{Variant: variant})
			})
		}, 460, 530)
		tt.SetLocale("en-US")
		return tt
	}
	variant := ui.NewSignal(Ember)
	tt := mount(variant.Get)
	defer tt.Close()
	beforeScroll := convBounds(t, tt, "first column")
	scrollTable(tt)
	scrolled := convBounds(t, tt, "first column")
	if scrolled.X >= beforeScroll.X {
		t.Fatalf("table did not scroll sideways: before %+v, after %+v", beforeScroll, scrolled)
	}
	if err := tt.Focus("Copy code"); err != nil {
		t.Fatal(err)
	}
	for _, v := range markdownPaletteSwitches {
		before := tt.Stats()
		variant.Set(v)
		tt.Frame()
		assertMarkdownPaintOnly(t, tt, before, v)
		if !tt.Focused("Copy code") {
			t.Errorf("%s: Copy lost focus", v)
		}
		img := tt.Image()
		cold := mount(func() Variant { return v })
		if err := cold.Focus("Copy code"); err != nil {
			cold.Close()
			t.Fatal(err)
		}
		// Exclude the table's transient scrollbar from the pixel comparison;
		// its position and paint token are checked separately below.
		end := img.Stride * markdownPixelRect(convBounds(t, tt, "Code, diff")).Max.Y
		if !bytes.Equal(img.Pix[:end], cold.Image().Pix[:end]) {
			t.Errorf("%s: mounted repaint differs from a cold mount", v)
		}
		cold.Close()
		for _, c := range []struct{ text, token string }{
			{"Heading", "content.h2"}, {"Strong emphasis", "content.strong"},
			{"Read the link", "kind.link"}, {"Inline code", "kind.code"},
			{"Inline code", "surface.code"}, {"A quotation", "fg.alt"},
		} {
			box := markdownPixelRect(convBounds(t, tt, c.text))
			if markdownInk(img, box, v, c.token) == 0 {
				t.Errorf("%s: %q missing %s pixels", v, c.text, c.token)
			}
		}
		box := markdownPixelRect(convBounds(t, tt, diff))
		mid := box.Min.Y + box.Dy()/2
		if markdownInk(img, image.Rect(box.Min.X, box.Min.Y, box.Max.X, mid), v, "syntax.diff.plus") == 0 ||
			markdownInk(img, image.Rect(box.Min.X, mid, box.Max.X, box.Max.Y), v, "syntax.diff.minus") == 0 {
			t.Errorf("%s: missing added or deleted ink on its diff line", v)
		}
		if got := convBounds(t, tt, "first column"); got != scrolled {
			t.Errorf("%s: scrolled table cell moved from %+v to %+v", v, scrolled, got)
		}
		if markdownInk(img, image.Rect(8, int(scrolled.Y), 452, 530), v, "rule.note_leader") == 0 {
			t.Errorf("%s: horizontal table scrollbar missing its token", v)
		}
		copyBox := markdownPixelRect(convBounds(t, tt, "Copy code")).Inset(-3)
		if markdownInk(img, copyBox, v, "rule.focus") == 0 || markdownInk(img, copyBox, v, "fg.muted") == 0 {
			t.Errorf("%s: Copy button missing focus ring or label ink", v)
		}
	}
	clickFenceCopy(t, tt, diff+"\n")
}

func TestConversationFenceCopyLeavesBlockKeysUsable(t *testing.T) {
	const code = "const value = 42\n"
	fixture := conversationFixtureAgentText(t, "```go\n"+code+"```\n\nNext paragraph")
	m := mountConversationFixture(t, fixture, client.DemoNormal, convFixtureIdle, 1000, 800)
	m.SetLocale("en-US")
	m.Key(0, ui.KeyG)
	m.Key(0, ui.KeyG)
	before := m.app.Target(StageRegion)
	clickFenceCopy(t, m.Tester, code)
	m.Key(0, ui.KeyJ)
	if after := m.app.Target(StageRegion); after.Stop == before.Stop {
		t.Errorf("j after a native Copy did not move the reader: %+v -> %+v", before, after)
	}
}

func TestConversationClippedCommittedFenceCopiesVisibleLines(t *testing.T) {
	// A different top-level block uses lines from the same limit. Blank
	// code lines at the cut are still code, not trailing row whitespace.
	const head = "First paragraph\r\n\r\n"
	const opener = "````go\r\n"
	visible := "// visible\r\n```\r\n" + strings.Repeat("\r\n", 1995)
	original := head + opener + visible + "not visible\r\n````\r\n\r\nnot a visible stop"
	m := mountConversationFixture(t, conversationFixtureAgentText(t, original), client.DemoNormal, convFixtureIdle, 1000, 800)
	m.SetLocale("en-US")
	m.Key(0, ui.KeyG)
	m.Key(0, ui.KeyG)
	m.Key(0, ui.KeyJ)
	m.Key(0, ui.KeyJ)
	clickFenceCopy(t, m.Tester, strings.ReplaceAll(visible, "\r\n", "\n"))
	drawn := strings.Join(m.Texts(), "\n")
	if strings.Count(drawn, "… 4 more lines") != 1 || strings.Contains(drawn, "not visible") {
		t.Error("committed fence lost its single omission notice or drew hidden code")
	}
	m.Key(0, ui.KeyJ) // From the agent head to the first text block.
	m.Key(0, ui.KeyJ) // Then to the fence; Copy itself did not select it.
	m.Key(ui.Shift, ui.KeyK)
	m.Advance(floatPanelSpring.Duration)
	button, ok := m.AccessByRole(ui.RoleButton, "Copy source")
	if !ok || button.Offscreen || button.Bounds.W <= 0 || button.Bounds.H <= 0 {
		t.Fatalf("K source inspect has no painted Copy source: %+v", button)
	}
	m.SetClipboard("untouched")
	if err := m.Click("Copy source"); err != nil {
		t.Fatal(err)
	}
	if got := m.Clipboard(); got != original {
		t.Errorf("source inspect: %d bytes ending %q, want entire %d-byte original", len(got), got[max(0, len(got)-50):], len(original))
	}
}

func TestMarkdownTrueOpenStreamEnablesCopyOnlyOnRealClose(t *testing.T) {
	const head = "```go\nconst value = 42\n"
	const code = "const value = 42\n// xU+202Ey\n"
	m := mountConversationFixture(t, conversationFixtureAgentText(t, "Previous reply."), client.DemoNormal, convFixtureIdle, 1000, 800)
	tt := m.Tester
	tt.SetLocale("en-US")
	update := func(src string) {
		m.store.Update(func(model *client.Model) {
			for i := range model.Open {
				if c := &model.Open[i]; c.Ref == convFixtureIdle {
					c.Live = client.Live{State: client.Running, Task: 1, Writing: true, Generation: 1}
					c.Tail = []client.Block{textBlock(0, 0, src)}
				}
			}
		})
		tt.Frame()
	}
	for _, partial := range []string{head, head + "// x\u202ey\n``"} {
		update(partial)
		button, ok := tt.AccessByRole(ui.RoleButton, "Copy code")
		if !ok || !button.Disabled || button.Offscreen {
			t.Fatalf("true open fence must have disabled native Copy: %+v", button)
		}
		tt.SetClipboard("untouched")
		tt.ClickAt(button.Bounds.Center())
		if tt.Clipboard() != "untouched" {
			t.Fatal("click on a true open fence overwrote the clipboard")
		}
	}
	update(head + "// x\u202ey\n```\n")
	clickFenceCopy(t, tt, code)
}
