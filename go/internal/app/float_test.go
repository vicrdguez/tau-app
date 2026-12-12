package app

import (
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// FK5: a panel must not cover the row it is about, even on an intermediate
// frame. Neither the sidebar nor the window footer gives up any space.
func TestFK5FloatKeepsRowAboveSpring(t *testing.T) {
	open := ui.NewSignal(false)
	rows := make([]int, 50)
	for i := range rows {
		rows[i] = i
	}
	const target = 18
	var list *ui.ListElement[int, int]
	var row, stage, sidebar, bar, title ui.Element
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Box().Style(style.Height(34))
			ui.Row().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
				sidebar = ui.Column().Style(style.Width(150), style.AlignSelf(style.Stretch)).Children(func() { ui.Button("Sidebar") })
				stage = floatStage(floatLayout{
					Open:       open.Get,
					PanelStyle: []style.Attr{style.Background(style.Hex("#008000"))},
					Page: func() {
						list = ui.List(rows, func(i int) int { return i }, func(i int, _ ui.ListRow) {
							e := ui.Textf("row %d", i).Style(style.Height(24))
							if i == target {
								row = e
							}
						}).RowHeight(24).Style(style.Grow(1))
					},
					Title:  func() { title = ui.Text("Answer").Style(style.Height(20)) },
					Body:   func() { ui.Box().Style(style.Height(300)) },
					Reveal: func(float32) { list.Reveal(target, 0, 24) },
				})
			})
			bar = ui.Box().Style(style.Height(26))
		})
	}, 560, 400)
	t.Cleanup(tt.Close)
	list.ScrollTo(target, style.End)
	tt.Frame()
	side, bottom := sidebar.Bounds(), bar.Bounds()
	fullPage := list.Bounds()
	sidePixel := tt.Image().RGBAAt(149, 250)
	nearFloatPx(t, "closed page fills stage", fullPage.H, 340)
	nearFloatPx(t, "initial row bottom", row.Bounds().Y+row.Bounds().H, fullPage.Y+fullPage.H)

	open.Set(true)
	minGap := float32(math.Inf(1))
	intermediate := false
	for range 35 {
		tt.Frame()
		// Head content starts 12 px below the painted edge.
		edge := title.Bounds().Y - 12
		unraised := stage.Bounds().Y + stage.Bounds().H - 10
		if edge >= unraised || list.Bounds().H == fullPage.H {
			continue // the first frame may just measure the newly mounted content
		}
		if !row.Valid() {
			t.Fatal("acted-on list row was lost while the float rose")
		}
		intermediate = intermediate || (unraised-edge > 1 && unraised-edge < 159)
		gap := edge - row.Bounds().Y - row.Bounds().H
		minGap = min(minGap, gap)
		if gap < 11.99 {
			t.Fatalf("the spring covered the acted-on row: gap %.2f, edge %.2f, row %v", gap, edge, row.Bounds())
		}
		nearFloatPx(t, "page bottom", list.Bounds().Y+list.Bounds().H, edge-12)
		if sidebar.Bounds() != side || bar.Bounds() != bottom {
			t.Fatalf("float displaced chrome: sidebar %v -> %v, footer %v -> %v", side, sidebar.Bounds(), bottom, bar.Bounds())
		}
	}
	if !intermediate {
		t.Fatal("open skipped the panel spring")
	}
	nearFloatPx(t, "settled edge", title.Bounds().Y-12, 204) // 374 - 10 - 40% of 400
	img := tt.Image()
	if img.RGBAAt(149, 250) != sidePixel || img.RGBAAt(162, 250) != (color.RGBA{G: 128, A: 255}) {
		t.Fatal("panel paint is not confined to the inset stage")
	}
	t.Logf("closest sampled gap: %.2f px; stage %v; open list %v", minGap, stage.Bounds(), list.Bounds())

	open.Set(false)
	tt.Frame()
	if !title.Valid() || list.Bounds().H >= fullPage.H {
		t.Fatal("close skipped the panel spring")
	}
	tt.Advance(550 * time.Millisecond)
	if list.Bounds() != fullPage || title.Valid() {
		t.Fatalf("close did not restore the full page: list %v, want %v; title mounted: %t", list.Bounds(), fullPage, title.Valid())
	}
}

func TestFloatFitsScrollsAndResizes(t *testing.T) {
	open := ui.NewSignal(true)
	tall := ui.NewSignal(false)
	var title, foot ui.Element
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Box().Style(style.Height(50))
			floatStage(floatLayout{
				Open:       open.Get,
				Page:       func() {},
				PanelStyle: []style.Attr{style.Background(style.Hex("#008000"))},
				Title:      func() { title = ui.Text("Picker").Style(style.Height(20)) },
				Body: func() {
					ui.For(func() []string {
						if tall.Get() {
							return []string{"First", "Second", "Third", "Fourth", "Fifth", "Sixth", "Seventh", "Eighth", "Ninth", "Last"}
						}
						return []string{"First"}
					}, func(s string) string { return s }, func(s string) {
						ui.Button(s).Style(style.Height(30))
					})
				},
				Foot: func() { foot = ui.Text("Help").Style(style.Height(24)) },
			})
			ui.Box().Style(style.Height(30))
		})
	}, 440, 400)
	t.Cleanup(tt.Close)
	tt.Advance(550 * time.Millisecond)
	checkFrame := func(windowWidth, windowHeight int, height float32) {
		t.Helper()
		wantBottom := windowHeight - 30 - 10
		wantTop := float32(wantBottom) - height
		nearFloatPx(t, "title top", title.Bounds().Y, wantTop+12)
		nearFloatPx(t, "foot bottom", foot.Bounds().Y+foot.Bounds().H, float32(wantBottom)-10)
		img := tt.Image()
		green := color.RGBA{G: 128, A: 255}
		inside := []ui.Point{{X: 12, Y: wantTop}, {X: float32(windowWidth - 13), Y: float32(wantBottom - 1)}}
		outside := []ui.Point{
			{X: 11, Y: wantTop}, {X: 12, Y: wantTop - 1},
			{X: float32(windowWidth - 12), Y: float32(wantBottom - 1)}, {X: 12, Y: float32(wantBottom)},
		}
		for _, p := range inside {
			if got := img.RGBAAt(int(p.X), int(p.Y)); got != green {
				t.Errorf("paint at inner edge %v = %v, want panel color %v", p, got, green)
			}
		}
		for _, p := range outside {
			if got := img.RGBAAt(int(p.X), int(p.Y)); got == green {
				t.Errorf("panel painted outside its edge at %v", p)
			}
		}
	}
	checkFrame(440, 400, 96) // 12 + 20 + 30 + 24 + 10
	if first, ok := tt.AccessByRole(ui.RoleButton, "First"); !ok || first.Bounds.H != 30 {
		t.Fatalf("short body was not completely visible: %+v", first)
	}

	tall.Set(true)
	tt.Advance(550 * time.Millisecond)
	checkFrame(440, 400, 160)
	if last, ok := tt.AccessByRole(ui.RoleButton, "Last"); !ok || last.Bounds.H != 0 {
		t.Fatalf("unscrolled body spills out: last row %+v", last)
	}
	tt.Scroll(ui.Point{X: 200, Y: 275}, 0, 600)
	if last, ok := tt.AccessByRole(ui.RoleButton, "Last"); !ok || last.Bounds.H != 30 {
		t.Fatalf("could not scroll the last row into view: %+v", last)
	}
	checkFrame(440, 400, 160)

	tt.Resize(520, 300)
	tt.Advance(550 * time.Millisecond)
	checkFrame(520, 300, 120)
	tt.Resize(480, 500)
	tt.Advance(550 * time.Millisecond)
	checkFrame(480, 500, 200)
}

func TestFloatClipsPageAndReleasesFocusOnClose(t *testing.T) {
	open := ui.NewSignal(false)
	value := ui.NewSignal("")
	var clicked, confirmed int
	var page, title, composer ui.Element
	tt := ui.NewTester(func() {
		floatStage(floatLayout{
			Open: open.Get,
			Page: func() {
				page = ui.Column().Style(style.Grow(1), style.Background(style.Hex("#ff00ff"))).Children(func() {
					ui.Box().Style(style.Grow(1)) // transcript fills the space above the composer
					composer = ui.Text("Composer").Style(style.Height(28))
					ui.Button("Page action").Style(style.Position(style.Absolute), style.Top(260), style.Left(0), style.Width(135)).OnClick(func() { clicked++ })
				})
			},
			Title: func() { title = ui.Text("Confirm").Style(style.Height(20)) },
			Body: func() {
				ui.TextInput(value).Label("Filter commands")
				ui.Button("Confirm action").OnClick(func() { confirmed++ })
			},
		})
	}, 420, 320)
	t.Cleanup(tt.Close)
	p := ui.Point{X: 6, Y: 275} // in the exposed stage inset, not under the panel
	tt.ClickAt(p)
	if clicked != 1 {
		t.Fatal("the page action is not reachable before opening")
	}
	open.Set(true)
	tt.Advance(550 * time.Millisecond)
	nearFloatPx(t, "composer lifted above the float", composer.Bounds().Y+composer.Bounds().H, title.Bounds().Y-24)
	tt.ClickAt(p)
	if clicked != 1 {
		t.Fatal("an action below the page clip received a pointer click")
	}
	if px := tt.Image().RGBAAt(6, 275); px == (color.RGBA{R: 255, B: 255, A: 255}) {
		t.Fatal("the page painted in the stage inset below its clip")
	}
	if a, ok := tt.AccessNamed("Page action"); ok && a.Bounds.H != 0 {
		t.Fatalf("page action shows outside its accessibility clip: %+v", a)
	}
	if err := tt.Focus("Filter commands"); err != nil {
		t.Fatal(err)
	}
	tt.Type("tau")
	if a, ok := tt.AccessByRole(ui.RoleTextField, "Filter commands"); !ok || !a.Focused || a.Value != "tau" || a.Offscreen {
		t.Fatalf("open filter is not usable with focus/accessibility: %+v", a)
	}
	if err := tt.Focus("Confirm action"); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("Confirm action") {
		t.Fatal("confirm did not take focus while open")
	}
	open.Set(false)
	tt.Key(0, ui.KeyEnter)
	if !title.Valid() || page.Bounds().H >= 320 {
		t.Fatal("test did not reach the exit spring with the float still painted")
	}
	if tt.Focused("Confirm action") || confirmed != 0 {
		t.Fatal("closing float retained input focus or handled Enter")
	}
	if a, ok := tt.AccessNamed("Filter commands"); ok {
		t.Fatalf("closing float is still in the accessibility tree: %+v", a)
	}
	tt.Advance(550 * time.Millisecond)
	nearFloatPx(t, "composer restored to stage foot", composer.Bounds().Y+composer.Bounds().H, 320)
	tt.ClickAt(p)
	if clicked != 2 {
		t.Fatal("page action stayed clipped after close")
	}
}

func TestFloatMotionOffSnaps(t *testing.T) {
	for _, system := range []bool{false, true} {
		name := "app preference"
		if system {
			name = "Reduce Motion"
		}
		t.Run(name, func(t *testing.T) {
			open := ui.NewSignal(false)
			var page, title ui.Element
			tt := ui.NewTester(func() {
				floatStage(floatLayout{
					Open:   open.Get,
					Motion: func() bool { return system },
					Page:   func() { page = ui.Box().Style(style.Grow(1)) },
					Title:  func() { title = ui.Text("Title").Style(style.Height(20)) },
					Body:   func() { ui.Box().Style(style.Height(300)) },
				})
			}, 400, 300)
			t.Cleanup(tt.Close)
			tt.SetPreferences(ui.Preferences{ReduceMotion: system})
			open.Set(true)
			// One layout measures the mounted slots; the next must paint the
			// final geometry, without any intermediate-height frames.
			tt.Frame()
			tt.Frame()
			nearFloatPx(t, "snapped title", title.Bounds().Y, 182) // 300 - 10 - 120 + 12
			nearFloatPx(t, "snapped page", page.Bounds().H, 158)   // 300 - 120 - 22
			open.Set(false)
			tt.Frame()
			nearFloatPx(t, "instant restored page", page.Bounds().H, 300)
			if title.Valid() {
				t.Fatal("despite motion off, closing kept the title mounted")
			}
		})
	}
}

func nearFloatPx(t *testing.T, what string, got, want float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > .01 {
		t.Fatalf("%s: %.2f px, want %.2f px", what, got, want)
	}
}
