package app

import (
	"bytes"
	"encoding/json"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
	"tau/internal/keys"
	"tau/internal/local"
)

func TestWorkspaceNativeTableKeyCoverage(t *testing.T) {
	const intro = "A passage before the tables."
	const between = "Prose between tables keeps its own layout."
	const column = "Second substantial column"
	const neighbor = "Second neighboring column"
	const table = "| First substantial column | " + column +
		" | Third substantial column | Fourth substantial column | Fifth substantial column | Sixth substantial column | Seventh substantial column |\n" +
		"|---|---|---|---|---|---|---|\n| one | two | three | four | five | six | seven"
	source := strings.Join([]string{intro, table, between, strings.ReplaceAll(table, "substantial", "neighboring")}, "\n\n")
	for _, tc := range []struct {
		name, yank string
		kind       RouteKind
		ctx        keys.Context
		fixture    func(*testing.T, string) []byte
	}{
		{"Decision", "y", RouteDecision, keys.Decision, decisionTestFixture},
		{"Conversation", "yy", RouteConversation, keys.Conversation, conversationTableFixture},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := tc.fixture(t, source)
			a, tt := coverageWorkspace(t, 640, func(_ local.Profile, o *RootOptions) {
				o.Dial = func(env client.Env) *client.Client { return client.Demo(fixture, env) }
			})
			// Leave both table headers visible with the prose gaps between them.
			tt.Resize(640, 648)
			route := coverageRoute(tc.kind)
			if !a.Show(route) {
				t.Fatalf("real %s route unavailable", tc.name)
			}
			tt.Advance(80 * time.Millisecond)
			press := func(seq string) { t.Helper(); coveragePress(t, tt, seq) }
			press("gg/")
			tt.Type(intro)
			press("<CR>}") // next block is the first table, not the adjacent prose
			copyHere := func(seq, want string) {
				t.Helper()
				tt.SetClipboard("untouched")
				press(seq)
				if got := tt.Clipboard(); got != want {
					t.Fatalf("%s copied %q, want the original source %q", seq, got, want)
				}
			}
			copyHere(tc.yank, table)

			bounds := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing laid out %q", label)
				}
				return r
			}
			type surroundings struct {
				stage, intro, between ui.Rect
				neighbor              paintedTableHeader
			}
			around := func() surroundings {
				return surroundings{bounds("Stage"), bounds(intro), bounds(between), tableHeaderOnScreen(t, tt, neighbor)}
			}
			wantAround := around()
			target, sidebar := a.Target(StageRegion), a.Target(SidebarRegion)
			outbox := slices.Clone(a.Model.Peek().Outbox)
			decisions := slices.Clone(a.Model.Peek().Decisions)
			checkIsolation := func(input string, mode keys.Mode) {
				t.Helper()
				if got := around(); got != wantAround {
					t.Errorf("%s moved the neighboring table, outer scroll or layout: %+v -> %+v", input, wantAround, got)
				}
				if a.Route() != route || a.Target(StageRegion) != target || a.Target(SidebarRegion) != sidebar ||
					a.Focus() != StageRegion || !a.region(StageRegion).host.FocusWithin() || a.active().scope.Peek() != (keyScope{tc.ctx, mode}) {
					t.Errorf("%s changed the route, reader stop, sidebar target or physical key scope (want %s/%s)", input, tc.ctx, mode)
				}
				if a.top.Peek() != nil || !slices.Equal(a.Model.Peek().Outbox, outbox) || !slices.Equal(a.Model.Peek().Decisions, decisions) {
					t.Errorf("%s opened a float or changed write/answer state", input)
				}
			}
			start := tableHeaderOnScreen(t, tt, column)
			wheel := ui.Point{X: start.box.X + 8, Y: start.box.Y + start.box.H/2}
			wheelBy := func(dx float32, mode keys.Mode) {
				t.Helper()
				before := tableHeaderOnScreen(t, tt, column)
				tt.Scroll(wheel, dx, 0)
				after := tableHeaderOnScreen(t, tt, column)
				t.Logf("%s wheel %+.0f: header X %.1f -> %.1f DIP, painted ink X %d -> %d px", mode, dx, before.box.X, after.box.X, before.ink, after.ink)
				if math.Abs(float64(after.box.X-before.box.X+dx)) > 0.1 || math.Abs(float64(after.ink-before.ink)+float64(dx)) > 1 ||
					after.box.Y != before.box.Y || after.box.W != before.box.W || after.box.H != before.box.H {
					t.Fatalf("native table did not wheel-pan by %.0f DIP at 640px width: %+v -> %+v", -dx, before, after)
				}
				checkIsolation("horizontal wheel", mode)
			}
			wheelBy(75, keys.Normal)
			wheelBy(20, keys.Normal) // establish actual room on both sides of the tested position
			wheelBy(-20, keys.Normal)
			checkKeys := func(mode keys.Mode) {
				t.Helper()
				bindings := a.Keymap().ActiveBindings(tc.ctx, mode)
				for _, seq := range []string{"zh", "zl"} {
					if hasEffectiveBinding(bindings, seq, "") {
						t.Errorf("%s/%s still advertises %s", tc.ctx, mode, seq)
					}
				}
				for _, seq := range []string{"zh", "zl", "2zh", "2zl"} {
					before := tableHeaderOnScreen(t, tt, column)
					tt.SetClipboard("untouched")
					press(seq)
					if after := tableHeaderOnScreen(t, tt, column); after != before {
						t.Errorf("%s [builtin] reader_motions %s panned a wheel-only native table: header X %.1f -> %.1f DIP, painted ink X %d -> %d px", mode, seq, before.box.X, after.box.X, before.ink, after.ink)
						// Reset via physical wheel so a broken key doesn't leave the
						// next check at a scroll limit or outside the viewport.
						tt.Scroll(wheel, -1000, 0)
						tt.Scroll(wheel, 75, 0)
					}
					if tt.Clipboard() != "untouched" {
						t.Errorf("%s changed the clipboard", seq)
					}
					checkIsolation(seq, mode)
				}
			}
			checkKeys(keys.Normal)
			copyHere(tc.yank, table)
			press("{V}") // select both the prose block and the table
			checkKeys(keys.Visual)
			wheelBy(-75, keys.Visual)
			if got := tableHeaderOnScreen(t, tt, column); got.box != start.box {
				t.Errorf("reverse wheel did not restore the original table bounds: %+v -> %+v", start.box, got.box)
			}
			copyHere("y", intro+"\n\n"+table)
		})
	}
}

// Substitute a passage in the real recorded assistant frame. Keep the real
// route, server timestamps, links, and reader setup for the physical probes.
func conversationTableFixture(t *testing.T, source string) []byte {
	t.Helper()
	original := []byte(`"I'll read how the log is stored first."`)
	if bytes.Count(design.Fixture, original) != 1 {
		t.Fatal("recorded assistant passage is missing or ambiguous")
	}
	replacement, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Replace(design.Fixture, original, replacement, 1)
}

type paintedTableHeader struct {
	box ui.Rect
	ink int
}

// Layout alone can report a header that is clipped out of the scroll port.
// Require visible native header semantics and actual contrasting glyph ink.
func tableHeaderOnScreen(t *testing.T, tt *ui.Tester, label string) paintedTableHeader {
	t.Helper()
	r, found := tt.Find(label)
	node, ok := tt.AccessByRole(ui.RoleColumnHeader, label)
	if !found || !ok || node.Offscreen {
		t.Fatalf("missing visible native table header %q: %+v", label, node)
	}
	img := tt.Image()
	clip := img.Bounds().Intersect(image.Rect(int(r.X)+6, int(r.Y)+7, int(r.X+r.W/2), int(r.Y+r.H)-7))
	for x := clip.Min.X + 1; x < clip.Max.X; x++ {
		for y := clip.Min.Y; y < clip.Max.Y; y++ {
			if int(img.RGBAAt(x, y).G)-int(img.RGBAAt(clip.Min.X, y).G) > 60 {
				return paintedTableHeader{r, x}
			}
		}
	}
	t.Fatalf("no painted header glyphs for %q in %+v", label, r)
	return paintedTableHeader{}
}
