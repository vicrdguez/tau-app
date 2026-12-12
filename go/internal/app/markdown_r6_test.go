package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

func TestMarkdownBasisMouseCopiesOnlySelectedTextAndNotesWholeBlocks(t *testing.T) {
	const first = "😀 first para before selection"
	const last = "last para after selection tail"
	const source = first + "\n\n" + last + "\n\n> untouched block"
	var view *MarkdownSurface
	tt := ui.NewTester(func() {
		view = MountMarkdown(func() string { return source }, MarkdownOptions{Kind: MarkdownBasis})
	}, 520, 250)
	defer tt.Close()
	one, two := convBounds(t, tt, first), convBounds(t, tt, last)
	tt.Drag(ui.Point{X: one.X + 98, Y: one.Center().Y}, ui.Point{X: two.X + 95, Y: two.Center().Y})
	got, ok := view.Selection()
	if !ok || !got.Whole || got.Start != 0 || got.End != len(first)+2+len(last) {
		t.Errorf("note range = %+v (%v), want the entirety of both touched blocks", got, ok)
	}
	tt.SetClipboard("untouched")
	tt.Key(ui.Cmd, ui.KeyC)
	copied := tt.Clipboard()
	if !strings.Contains(copied, "selection") || !strings.Contains(copied, "last para") ||
		strings.Contains(copied, "😀 first") || strings.Contains(copied, "tail") || strings.Contains(copied, "untouched") {
		t.Errorf("native Copy = %q, want a partial selection across both blocks", copied)
	}
}

func TestMarkdownNativeLinkClicksEnterGuardedConfirm(t *testing.T) {
	const dest = "https://example.test/read?part=1&done=2"
	const link = "[Open guide](https://example.test/read?part=1&amp;done=2)"
	for _, where := range []struct {
		name  string
		mount func(*testing.T, string) (*ui.Tester, *App)
	}{
		{"Conversation", func(t *testing.T, basis string) (*ui.Tester, *App) {
			m := mountConversationFixture(t, conversationFixtureAgentText(t, basis), client.DemoNormal, convFixtureIdle, 1000, 800)
			return m.Tester, m.app
		}},
		{"Decision", func(t *testing.T, basis string) (*ui.Tester, *App) {
			tt, a, _ := mountDecisionTest(t, decisionTestFixture(t, basis), decisionDemoRef, 1100, nil)
			return tt, a
		}},
	} {
		for _, tc := range []struct{ name, source string }{
			{"prose", link + " for details."},
			{"table", "| Action |\n| --- |\n| " + link + " |"},
		} {
			t.Run(where.name+"/"+tc.name, func(t *testing.T) {
				tt, a := where.mount(t, tc.source)
				route := a.Route()
				node, ok := tt.AccessByRole(ui.RoleLink, "Open guide")
				if !ok || node.Offscreen {
					t.Fatalf("missing painted native link: %+v", node)
				}
				tt.ClickAt(node.Bounds.Center())
				if a.Focus() != FloatRegion || a.Route() != route || !tt.HasText("Open external link?") || !tt.HasText(dest) {
					t.Fatalf("native click didn't show guarded URL readback: %q", tt.Texts())
				}
				tt.Key(0, ui.KeyEnter)
				if len(tt.OpenedURLs()) != 0 {
					t.Fatal("click or Enter launched an external URL")
				}
				tt.Key(0, ui.KeyY)
				if opened := tt.OpenedURLs(); len(opened) != 1 || opened[0] != dest {
					t.Fatalf("fresh y didn't open exactly the confirmed URL: %q", opened)
				}
			})
		}
	}
}

func TestMarkdownLinkClickDoesNotConfirmOrExposeCredentials(t *testing.T) {
	const src = "[private](https://user:secret@example.test/path)\n\n" +
		"[unsafe](javascript:payload)\n\n" +
		"[hidden](<https://example.test/a\u200bb>)\n\n" +
		"[escaped](https://example.test/aU+200Bb)"
	var confirms int
	tt := ui.NewTester(func() {
		MountMarkdown(func() string { return src }, MarkdownOptions{ConfirmLink: func(string) { confirms++ }})
	}, 460, 240)
	defer tt.Close()
	for _, label := range []string{"private", "unsafe", "hidden"} {
		if err := tt.Hover(label); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		if confirms != 0 || len(tt.OpenedURLs()) != 0 {
			t.Fatalf("%s mouse click conferred link authority", label)
		}
	}
	for _, n := range tt.AccessAll() {
		if strings.Contains(n.Name+n.Description+n.Value, "secret") {
			t.Fatal("link accessibility exposes credentials")
		}
	}
}
