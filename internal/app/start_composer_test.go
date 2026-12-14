package app

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
)

func TestStartComposerReference(t *testing.T) {
	if os.Getenv("TAU_ASSETS") == "" {
		t.Skip("Start raster comparison needs the packaged TAU_ASSETS fonts")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	for _, scene := range []struct{ width, left int }{{1280, 444}, {999, 180}, {720, 40}} {
		t.Run(fmt.Sprint(scene.width), func(t *testing.T) {
			p, server, _, err := client.DemoProfile(design.Fixture)
			if err != nil {
				t.Fatal(err)
			}
			if err := p.EditSetting([]string{"theme"}, "ember"); err != nil {
				t.Fatal(err)
			}
			tt := ui.NewTesterWith(func() {
				MountRoot(RootOptions{Profile: p, Paired: workspaceMount, Variant: Ember, ReduceMotion: true,
					Dial: func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) },
				})
			}, float32(scene.width), 800, ui.TesterOptions{Dark: true, ReduceMotion: true})
			defer tt.Close()
			tt.Advance(150 * time.Millisecond)
			assertStartField(t, tt, "")
			img := tt.Image()
			startComposerPNG(t, img, scene.width)

			x := scene.left
			var top, bottom int
			for y := 260; y < 450; y++ {
				if c := img.RGBAAt(x+320, y); c.R > 200 && c.G < 145 && c.B < 115 {
					if top == 0 {
						top = y
					}
					bottom = y
				}
			}
			if top != 281 || bottom != 398 {
				t.Errorf("painted composer border y=%d..%d, want 281..398", top, bottom)
			}
			line := startComposerInk(img, image.Rect(x, 410, x+130, 442))
			if line.Min.Y < 413 || line.Min.Y > 416 || line.Min.X != x+5 {
				t.Errorf("painted Start line = %v, want top near 414 and x=%d", line, x+5)
			}
			left := startComposerInk(img, image.Rect(x+10, 362, x+250, 393))
			right := startComposerInk(img, image.Rect(x+520, 362, x+635, 393))
			if left.Min.X < x+19 || left.Min.X > x+21 || left.Min.Y < 371 || left.Max.Y > 383 || left.Dx() < 185 || left.Dx() > 198 {
				t.Errorf("left attachment ink = %v, want x=%d, y=372..380, width about 191", left, x+20)
			}
			if right.Max.X < x+622 || right.Max.X > x+626 || right.Min.Y < 371 || right.Max.Y > 383 {
				t.Errorf("right send ink = %v, want right inset about 15 and y=372..380", right)
			}
			// Inside each hit box, just above the ink, the paper is bare.
			surface := img.RGBAAt(x+320, 353)
			for _, dx := range []int{25, 121} {
				if c := img.RGBAAt(x+dx, 369); c != surface {
					t.Errorf("attachment control painted a fill at %d: %v, want %v", x+dx, c, surface)
				}
			}

			// Accept the original names here to report the old hit bounds too;
			// the following assertions still require the reference captions.
			file := startComposerButton(t, tt, "Attach file")
			folder := startComposerButton(t, tt, "Attach folder")
			send := startComposerButton(t, tt, "start")
			t.Logf("file=%v folder=%v send=%v, painted frame=%d..%d", file.Bounds, folder.Bounds, send.Bounds, top, bottom)
			if file.Name != "Attach file…" || folder.Name != "Attach folder…" {
				t.Errorf("attachment button names: %q, %q", file.Name, folder.Name)
			}
			if !nearDIP(file.Bounds.X, float32(x+15)) || file.Bounds.H != 22 || folder.Bounds.H != 22 ||
				!nearDIP(folder.Bounds.X-file.Bounds.X-file.Bounds.W, 6) ||
				!nearDIP(send.Bounds.X+send.Bounds.W, float32(x+625)) || file.Bounds.Center().Y != send.Bounds.Center().Y ||
				folder.Bounds.Center().Y != send.Bounds.Center().Y {
				t.Error("attachment targets should lead the row, centered on Send with the reference inset and gap")
			}

			// In Insert, Tab indents. In Normal, physical Tab should traverse
			// the controls in visual order without editing the draft.
			tt.Key(0, ui.KeyEscape)
			for _, name := range []string{file.Name, folder.Name, send.Name} {
				tt.Key(0, ui.KeyTab)
				if !tt.Focused(name) {
					t.Errorf("Tab should focus %q", name)
				}
			}
			for range 3 {
				tt.Key(ui.Shift, ui.KeyTab)
			}
			assertStartField(t, tt, "")

			// A real newline is draft text. The control row stays fixed until
			// the draft outgrows the minimum text area.
			tt.Type("first")
			tt.Key(0, ui.KeyEnter)
			tt.Type("second")
			assertStartField(t, tt, "first\nsecond")
			if got := startComposerButton(t, tt, "Attach file").Bounds; got != file.Bounds {
				t.Errorf("short multiline draft moved Attach: %v → %v", file.Bounds, got)
			}
			// The project picker doesn't cover this short draft. Inactive Start
			// controls retain their position, but cannot open attachment review.
			tt.Key(ui.Alt, ui.KeyP)
			if !tt.Focused("Filter projects") {
				t.Fatal("project picker did not take focus")
			}
			if off := startComposerButton(t, tt, "Attach file"); !off.Disabled || off.Bounds != file.Bounds {
				t.Errorf("inactive Attach must stay put and be disabled: %v → %+v", file.Bounds, off)
			} else {
				tt.ClickAt(file.Bounds.Center())
				if tt.HasExactText("Review attachments") {
					t.Error("inactive Start opened an attachment review")
				}
			}
			if tt.Focused("Filter projects") {
				tt.Key(0, ui.KeyEscape)
			}
			tt.Frame()
			assertStartField(t, tt, "first\nsecond")

			long := "first\nsecond" + strings.Repeat("\nmore draft", 18)
			tt.Type(strings.TrimPrefix(long, "first\nsecond"))
			assertStartDraft(t, server, "render-core", long)
			grown := startComposerButton(t, tt, "Attach file").Bounds
			if grown.X != file.Bounds.X || !nearDIP(grown.Y-file.Bounds.Y, 18*Type("prose").Line-60) || grown.H != file.Bounds.H {
				t.Errorf("long draft should cap the editor at 18 lines, preserving the control row: %v → %v", file.Bounds, grown)
			}
			tt.Compose("漢字", 1)
			tt.Key(ui.Super, ui.KeyEnter)
			tt.Type("漢字") // commit the marked text without submitting the draft
			assertStartField(t, tt, long+"漢字")
			assertStartDraft(t, server, "render-core", long+"漢字")
		})
	}
}

func TestStartComposerScroll(t *testing.T) {
	if os.Getenv("TAU_ASSETS") == "" {
		t.Skip("Start line geometry needs the packaged TAU_ASSETS fonts")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	for _, scene := range []struct {
		name                   string
		lines, topEnd, tailBeg int
		suffix                 string
	}{
		{"newlines", 27, 18, 10, " review the import"},
		// Each paragraph at this width takes two visual rows. Fewer than
		// 18 newlines must still overflow the 18-row viewport.
		{"wraps", 14, 9, 6, strings.Repeat(" Check the result.", 8)},
	} {
		t.Run(scene.name, func(t *testing.T) {
			p, server, _, err := client.DemoProfile(design.Fixture)
			if err != nil {
				t.Fatal(err)
			}
			dial := func(env client.Env) *client.Client { return client.Demo(design.Fixture, env) }
			tt := startTester(t, p, dial)
			tt.Advance(150 * time.Millisecond)
			assertStartField(t, tt, "")
			short := startComposerButton(t, tt, "Attach file").Bounds
			var paragraphs []string
			for i := 1; i <= scene.lines; i++ {
				paragraphs = append(paragraphs, fmt.Sprintf("%02d%s", i, scene.suffix))
			}
			draft := strings.Join(paragraphs, "\n")
			tt.SetClipboard(draft)
			tt.Key(ui.Super, ui.KeyV)
			// Let layout and the caret reveal reach the painted frame.
			tt.Advance(120 * time.Millisecond)
			assertStartField(t, tt, draft)
			assertStartVisibleLines(t, tt, "paste", scene.tailBeg, scene.lines)
			field, _ := tt.AccessByRole(ui.RoleTextField, startPrompt)
			if want := 18 * Type("prose").Line; !nearDIP(field.Bounds.H, want) {
				t.Errorf("tall window shows %.0f DIP of prompt, want %.0f (18 rows)", field.Bounds.H, want)
			}

			controls := []string{"Attach file", "Attach folder", "start", "Project: render-core", "w1 workflow"}
			var bounds []ui.Rect
			for _, label := range controls {
				bounds = append(bounds, startComposerButton(t, tt, label).Bounds)
			}
			wheel := func(label string, dy float32, first, last int) {
				t.Helper()
				tt.Scroll(field.Bounds.Center(), 0, dy)
				// Sample after later frames too: scrolling away from the
				// caret must stick, not just move for one frame.
				tt.Advance(250 * time.Millisecond)
				assertStartVisibleLines(t, tt, label, first, last)
				for i, name := range controls {
					if got := startComposerButton(t, tt, name).Bounds; got != bounds[i] {
						t.Errorf("%s moved %s: %v → %v", label, name, bounds[i], got)
					}
				}
				for _, n := range tt.Access().Nodes {
					if n.Label == startPrompt && (n.SelStart != len(draft) || n.SelEnd != len(draft)) {
						t.Errorf("%s moved the caret: selection %d..%d, want %d", label, n.SelStart, n.SelEnd, len(draft))
					}
				}
			}
			wheel("wheel up", -1000, 1, scene.topEnd)
			wheel("wheel down", 1000, scene.tailBeg, scene.lines)
			wheel("wheel away from caret", -1000, 1, scene.topEnd)
			tt.Type(" Today.")
			draft += " Today."
			assertStartField(t, tt, draft)
			assertStartDraft(t, server, "render-core", draft)
			assertStartVisibleLines(t, tt, "typed at end", scene.tailBeg, scene.lines)

			if scene.name != "newlines" {
				return
			}
			tt.Key(0, ui.KeyEscape)
			tt.Type("g")
			tt.Type("g")
			assertStartVisibleLines(t, tt, "gg", 1, 18)
			editorTypeKey(tt, ui.Shift, ui.KeyG, "G", false)
			assertStartVisibleLines(t, tt, "G", 10, 27)

			// A Normal-mode replacement leaves the caret's offset unchanged.
			tt.Scroll(field.Bounds.Center(), 0, -1000)
			tt.Advance(120 * time.Millisecond)
			assertStartVisibleLines(t, tt, "wheel before replace", 1, 18)
			tt.Type("r")
			tt.Type("X")
			draft = strings.Replace(draft, "\n27", "\nX7", 1)
			assertStartField(t, tt, draft)
			assertStartVisibleLines(t, tt, "replaced at caret", 10, 27)

			tt.Resize(800, 600)
			tt.Advance(120 * time.Millisecond)
			assertStartVisibleLines(t, tt, "resized to 800×600", 14, 27)
			field, _ = tt.AccessByRole(ui.RoleTextField, startPrompt)
			if want := 14 * Type("prose").Line; !nearDIP(field.Bounds.H, want) {
				t.Errorf("compact window shows %.0f DIP of prompt, want %.0f (14 rows)", field.Bounds.H, want)
			}
			for i, label := range controls {
				c := startComposerButton(t, tt, label)
				if c.Offscreen || c.Bounds.H < bounds[i].H || c.Bounds.W == 0 {
					t.Errorf("compact window clips %s: %v", label, c.Bounds)
				}
			}

			tt.Close()
			tt = startTester(t, p, dial)
			tt.Advance(150 * time.Millisecond)
			assertStartField(t, tt, draft)
			assertStartVisibleLines(t, tt, "reopened draft", 10, 27)
			tt.Key(ui.Super, ui.KeyA)
			tt.Type("short")
			assertStartField(t, tt, "short")
			assertStartVisibleLines(t, tt, "shortened draft", 1, 1)
			if got := startComposerButton(t, tt, "Attach file").Bounds; got != short {
				t.Errorf("shortened draft did not restore short composer: %v, originally %v", got, short)
			}
		})
	}
}

// LineBoxes describes the actual lines painted in view, not the full draft
// returned by the field's accessible Value. It counts logical lines; the
// wrapped fixture reaches the cap after nine two-row paragraphs.
func assertStartVisibleLines(t *testing.T, tt *ui.Tester, step string, first, last int) {
	t.Helper()
	for _, n := range tt.Access().Nodes {
		if n.Label != startPrompt {
			continue
		}
		if boxes := n.LineBoxes; len(boxes) != 0 {
			from, to := boxes[0].Line+1, boxes[len(boxes)-1].Line+1
			t.Logf("%s: visible lines %d–%d", step, from, to)
			if from != first || to != last {
				t.Errorf("%s: visible lines %d–%d, want %d–%d", step, from, to, first, last)
			}
			return
		}
	}
	t.Errorf("%s: no visible prompt lines", step)
}

func TestStartComposerFrozenTargets(t *testing.T) {
	tt, server, calls, release := startHTTP(t, "options render-core", "")
	tt.Type("hold this draft")
	file := startComposerButton(t, tt, "Attach file")
	folder := startComposerButton(t, tt, "Attach folder")
	tt.Key(ui.Super, ui.KeyEnter)
	if got := nextStartCall(t, tt, calls); got.name != "create" || got.body["workflow"] != "w1" {
		t.Fatalf("CmdEnter did not start the drawn workflow: %+v", got)
	}
	if !tt.HasExactText("starting…") {
		t.Fatal("no frozen status after create")
	}
	for _, before := range []ui.AccessInfo{file, folder} {
		off := startComposerButton(t, tt, before.Name)
		if !off.Disabled || off.Bounds != before.Bounds {
			t.Errorf("frozen target %q: %v → %+v", before.Name, before.Bounds, off)
		}
		tt.ClickAt(before.Bounds.Center())
	}
	if tt.HasExactText("Review attachments") {
		t.Error("frozen Start opened an attachment review")
	}
	tt.Type("not in the draft")
	assertStartDraft(t, server, "render-core", "hold this draft")
	assertNoStartCall(t, tt, calls)
	release()
}

func startComposerButton(t *testing.T, tt *ui.Tester, label string) ui.AccessInfo {
	t.Helper()
	for _, name := range []string{label + "…", label} {
		if got, ok := tt.AccessByRole(ui.RoleButton, name); ok {
			return got
		}
	}
	t.Fatalf("no accessible button %q", label)
	return ui.AccessInfo{}
}

func nearDIP(got, want float32) bool { return got >= want-1 && got <= want+1 }

func startComposerInk(img *image.RGBA, area image.Rectangle) image.Rectangle {
	var ink image.Rectangle
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if c := img.RGBAAt(x, y); min(c.R, c.G, c.B) > 75 {
				ink = ink.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return ink
}

func startComposerPNG(t *testing.T, img image.Image, width int) {
	t.Helper()
	if dir := os.Getenv("TAU_START_COMPOSER_EVIDENCE"); dir != "" {
		path := filepath.Join(dir, fmt.Sprintf("%dx800", width))
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(path, "start.png"))
		if err != nil {
			t.Fatal(err)
		}
		encode, closeErr := png.Encode(f, img), f.Close()
		if encode != nil || closeErr != nil {
			t.Fatalf("write evidence: %v %v", encode, closeErr)
		}
	}
}
