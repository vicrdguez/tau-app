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
	"tau/go/internal/client"
)

func TestStartComposerReference(t *testing.T) {
	if os.Getenv("TAU_ASSETS") == "" {
		t.Skip("Start raster comparison needs the packaged TAU_ASSETS fonts")
	}
	if err := RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	// Rust's paired Start scene: a 640 DIP frame, y=281..399, with a
	// 22 DIP controls row. Button ink starts 20 DIP inside the left edge;
	// Start-line ink starts at y=414. Allow small rasterizer differences.
	for _, scene := range []struct{ width, left int }{{1280, 444}, {999, 180}, {720, 40}} {
		t.Run(fmt.Sprint(scene.width), func(t *testing.T) {
			p, server, _, err := client.DemoProfile(design.Fixture)
			if err != nil {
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

			// A real newline is draft text. A longer draft must grow without
			// separating the row, and scrolling past 12 lines must not bury it.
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
			if grown.X != file.Bounds.X || grown.Y-file.Bounds.Y < 179 || grown.Y-file.Bounds.Y > 194 || grown.H != file.Bounds.H {
				t.Errorf("long draft should cap the editor at 12 lines, preserving the control row: %v → %v", file.Bounds, grown)
			}
			tt.Compose("漢字", 1)
			tt.Key(ui.Super, ui.KeyEnter)
			tt.Type("漢字") // commit the marked text without submitting the draft
			assertStartField(t, tt, long+"漢字")
			assertStartDraft(t, server, "render-core", long+"漢字")
		})
	}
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
