package app

import (
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

func hintWorkspace(t *testing.T, width, height float32, variant Variant, fixture []byte) (*ui.Tester, **App, local.Server) {
	t.Helper()
	profile, server, epoch, err := client.DemoProfile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"motion"}, false); err != nil {
		t.Fatal(err)
	}
	if err := profile.EditSetting([]string{"theme"}, string(variant)); err != nil {
		t.Fatal(err)
	}
	var a *App
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: profile, demoEpoch: epoch, Dial: func(env client.Env) *client.Client {
			return client.Demo(fixture, env)
		}, Paired: func(s PairedSession) ShellOptions {
			o := workspaceMount(s)
			bottom := o.BottomRight
			o.BottomRight = func(app *App) { a = app; bottom(app) }
			return o
		}})
	}, width, height)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Advance(150 * time.Millisecond)
	return tt, &a, server
}

func gs(tt *ui.Tester) { workspacePress(tt, ui.KeyG, ui.KeyS) }

func typeHint(tt *ui.Tester, label string) {
	for _, r := range label {
		tt.Key(0, ui.KeyA+ui.Key(r-'a'))
	}
}

var hintSizes = []struct {
	width float32
	theme Variant
}{{1280, Ember}, {999, EmberSoft}, {720, EmberLight}}

func TestWorkspaceHintsSidebarMovesWithoutOpening(t *testing.T) {
	for _, c := range hintSizes {
		t.Run(fmt.Sprint(c.width), func(t *testing.T) {
			tt, app, _ := hintWorkspace(t, c.width, 800, c.theme, design.Fixture)
			a := *app
			gs(tt)
			if tt.HasExactText("HINT") || !tt.HasExactText("INSERT") {
				t.Fatal("gs escaped Insert")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Key(ui.Ctrl, ui.KeyH)
			from, before := a.jumpHere(SidebarRegion), len(a.jumps.spots)
			unlabeled := tt.Image()
			gs(tt)
			if !tt.HasExactText("HINT") {
				t.Fatalf("physical gs did not show native hints; echo: %q", a.echo.Peek())
			}
			var label string
			for _, caption := range []string{"New", "Find", "Home", "Server"} {
				key := sidebarCaptionHint(t, tt, a, caption, unlabeled)
				if caption == "Find" {
					label = key
				}
			}
			captureHints(t, tt, fmt.Sprintf("sidebar-%g-%s", c.width, c.theme))
			if tt.HasExactText("HINT") && a.Focus() != SidebarRegion {
				t.Fatal("hints stole the region")
			}
			typeHint(tt, label)
			if a.Route().Kind != RouteStart || a.Target(SidebarRegion).Sidebar != SidebarFind || a.top.Peek() != nil || len(a.jumps.spots) != before+1 {
				t.Fatalf("hint must move once without opening: route=%v stop=%v float=%v jumps=%d", a.Route(), a.Target(SidebarRegion), a.top.Peek() != nil, len(a.jumps.spots)-before)
			}
			if tt.HasExactText("HINT") || !tt.HasExactText("NORMAL") {
				t.Fatal("a complete label did not leave hint mode")
			}
			tt.Key(ui.Ctrl, ui.KeyO)
			if a.jumpHere(SidebarRegion) != from || a.Focus() != SidebarRegion {
				t.Fatal("C-o did not return to the Sidebar departure")
			}
			tt.Key(ui.Ctrl, ui.KeyI)
			if a.Target(SidebarRegion).Sidebar != SidebarFind || a.Route() != from.route || a.top.Peek() != nil {
				t.Fatal("C-i did not return to Find without opening it")
			}
			t.Logf("physical gs %s landed on Find; one jump, back/forward, no picker until Enter", label)
			tt.Key(0, ui.KeyEnter)
			if _, ok := tt.AccessByRole(ui.RoleTextField, "Search projects, conversations, decisions and events"); !ok {
				t.Fatal("separate Enter did not open Find from the real sidebar cursor")
			}
			gs(tt)
			if tt.HasExactText("HINT") {
				t.Fatal("gs leaked through the Find float")
			}
			workspacePress(tt, ui.KeyEscape)
			workspaceClick(t, tt, "Conversations")
			workspaceClick(t, tt, "Export the event log")
			tt.Advance(150 * time.Millisecond)
			route := a.Route()
			if route.Kind != RouteConversation {
				t.Fatalf("expected a tracked OPEN conversation, got %v", route)
			}
			// Leave the conversation tracked under OPEN but remove its matching
			// breadcrumb from Stage before locating the Sidebar identifier.
			workspacePress(tt, ui.KeySpace, ui.KeyC, ui.KeyN)
			if a.Route().Kind != RouteStart {
				t.Fatal("New did not return to Start")
			}
			workspacePress(tt, ui.KeyEscape)
			tt.Key(ui.Ctrl, ui.KeyH)
			gs(tt)
			sidebarCaptionHint(t, tt, a, fmt.Sprintf("#%d", route.Conversation.ID), nil)
		})
	}
}

func sidebarCaptionHint(t *testing.T, tt *ui.Tester, a *App, caption string, unlabeled *image.RGBA) string {
	t.Helper()
	row, ok := tt.Find(caption)
	if !ok {
		t.Fatalf("no laid-out Sidebar caption %q", caption)
	}
	x, bearing := row.X, float32(0)
	if unlabeled != nil {
		// Find returns the accessible button, not its nested caption. In the
		// unoccluded frame, locate the first caption ink after the icon slot.
		x = -1
		for px := int(row.X) + 16; px < int(row.X+row.W) && x < 0; px++ {
			bg := unlabeled.RGBAAt(px, int(row.Y)+1)
			for y := int(row.Y) + 4; y < int(row.Y+row.H)-4; y++ {
				if unlabeled.RGBAAt(px, y) != bg {
					x = float32(px)
					break
				}
			}
		}
		bearing = 2 // antialiasing and the first glyph's left bearing
	}
	for _, chip := range paintedHints(tt, a) {
		b := chip.box
		if b.X <= x && x-b.X <= bearing && b.Center().Y >= row.Y && b.Center().Y < row.Y+row.H {
			t.Logf("%s: laid-out leading edge %.0f DIP, hint at %.0f DIP, physical label %s", caption, x, b.X, chip.label)
			return chip.label
		}
	}
	t.Fatalf("no painted hint at the caption's leading edge: %s x=%.0f row=%+v", caption, x, row)
	return ""
}

// Use the geometry the paint callback dealt and independently require its
// chip background in the captured pixels. The typed target is never read
// out of the overlay: the test locates the chip beside the native text.
func hintAt(t *testing.T, tt *ui.Tester, a *App, name string) string {
	t.Helper()
	row, ok := tt.Find(name)
	if !ok {
		t.Fatalf("no painted target %q", name)
	}
	for _, chip := range paintedHints(tt, a) {
		b := chip.box
		if b.Y+b.H/2 >= row.Y-2 && b.Y+b.H/2 <= row.Y+row.H+2 && b.X >= row.X-10 && b.X < row.X+75 {
			return chip.label
		}
	}
	t.Fatalf("no painted hint at %q (%+v)", name, row)
	return ""
}

func TestHintEffectiveAlphabetAndDepth(t *testing.T) {
	for _, c := range []struct {
		alphabet string
		widths   [8]int
	}{{"asdfghjkl", [8]int{0, 1, 1, 2, 2, 3, 3, 4}}, {"zy", [8]int{0, 1, 4, 4, 7, 7, 10, 10}}} {
		alphabet := c.alphabet
		m, _, err := keys.Load([]byte(strings.Replace(string(design.Keymap), `hint_alphabet = "asdfghjkl"`, `hint_alphabet = "`+alphabet+`"`, 1)), nil)
		if err != nil {
			t.Fatal(err)
		}
		for j, n := range []int{0, 1, 9, 10, 81, 82, 729, 730} {
			labels := m.HintLabels(n)
			if len(labels) != n || n > 0 && labels[0] != strings.Repeat(alphabet[:1], c.widths[j]) {
				t.Fatalf("alphabet %q, %d stops: wrong deal", alphabet, n)
			}
			labels = slices.Clone(labels)
			slices.Sort(labels)
			for i, label := range labels {
				if len(label) != c.widths[j] || strings.Trim(label, alphabet) != "" || i > 0 && strings.HasPrefix(label, labels[i-1]) {
					t.Fatalf("alphabet %q, %d stops: unusable label %q", alphabet, n, label)
				}
			}
		}
	}
}

func captureHints(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("TAU_HINT_CAPTURES"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

func denseHintFixture(t *testing.T) []byte {
	t.Helper()
	// Replay the ordinary projects response with more genuinely bound projects.
	// The app still decodes the wire reply, projects and renders its native List.
	var doc map[string]json.RawMessage
	var calls map[string]json.RawMessage
	if err := json.Unmarshal(design.Fixture, &doc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(doc["calls"], &calls); err != nil {
		t.Fatal(err)
	}
	type project struct {
		Project string `json:"project"`
		Workdir string `json:"workdir"`
	}
	var items []project
	for i := range 120 {
		id := fmt.Sprintf("dense-%03d", i)
		items = append(items, project{id, "/srv/projects/" + id})
	}
	var err error
	calls["projects"], err = json.Marshal(map[string]any{"result": map[string]any{"items": items}})
	if err != nil {
		t.Fatal(err)
	}
	doc["calls"], err = json.Marshal(calls)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWorkspaceHintsDensePrefixAndStaleFrame(t *testing.T) {
	tt, app, _ := hintWorkspace(t, 1024, 2860, EmberSoft, denseHintFixture(t))
	a := *app
	workspaceClick(t, tt, "Projects")
	from, jumps := a.Target(StageRegion), len(a.jumps.spots)
	// Tester.Key normally paints after every event. Deliver this burst to the
	// same shell event entry point inside one window callback, before paint.
	a.ctx.Post(func() {
		for _, key := range []ui.Key{ui.KeyG, ui.KeyS, ui.KeyA, ui.KeyA, ui.KeyS} {
			a.onKey(ui.KeyEvent{Key: key})
		}
	})
	tt.Frame()
	if a.Target(StageRegion) != from || len(a.jumps.spots) != jumps || !tt.HasExactText("HINT") {
		t.Fatal("unpainted labels resolved, or swallowed the pending overlay")
	}
	late := hintAt(t, tt, a, "dense-090")
	early := hintAt(t, tt, a, "dense-001")
	if len(late) != 3 || len(early) != 3 || late == early {
		t.Fatalf("more than 81 painted rows need distinct three-letter labels: %q, %q", early, late)
	}
	painted := paintedHints(tt, a)
	if len(painted) <= 81 {
		t.Fatal("the production list did not paint all the eligible labels")
	}
	t.Logf("%d painted native project labels, including %s and %s", len(painted), early, late)
	for i, chip := range painted {
		for _, earlier := range painted[:i] {
			if !chip.box.Intersect(earlier.box).Empty() {
				t.Fatalf("two labels overlap: %q and %q", chip.label, earlier.label)
			}
		}
	}
	captureHints(t, tt, "dense-projects")
	typeHint(tt, late[:1])
	if paintedLabel(tt, a, early) || !paintedLabel(tt, a, late) || a.Target(StageRegion) != from {
		t.Fatal("label prefix did not filter without moving")
	}
	tt.Key(0, ui.KeyZ) // unbound keys are swallowed and keep the viable prefix
	tt.Key(0, ui.KeyBackspace)
	if !paintedLabel(tt, a, early) || !paintedLabel(tt, a, late) {
		t.Fatal("Backspace did not restore the unfiltered frozen labels")
	}
	typeHint(tt, late)
	if a.Target(StageRegion).Project != "dense-090" || len(a.jumps.spots) != jumps+1 || a.Route().Kind != RouteProjects {
		t.Fatalf("dense label did not move exactly once: target=%v jumps=%d route=%v", a.Target(StageRegion), len(a.jumps.spots)-jumps, a.Route())
	}
	tt.Key(ui.Ctrl, ui.KeyO)
	if a.Target(StageRegion) != from {
		t.Fatal("C-o did not return to the departure")
	}
	tt.Key(ui.Ctrl, ui.KeyI)
	if a.Target(StageRegion).Project != "dense-090" {
		t.Fatal("C-i did not return to the hint landing")
	}
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyG)
	gs(tt)
	late = hintAt(t, tt, a, "dense-090")
	from, jumps = a.Target(StageRegion), len(a.jumps.spots)
	tt.Resize(1024, 500)
	typeHint(tt, late)
	if a.Target(StageRegion) != from || len(a.jumps.spots) != jumps || a.Route().Kind != RouteProjects {
		t.Fatal("a label for a now clipped/unmounted row acted")
	}
	tt.Key(0, ui.KeyEscape)
	gs(tt)
	if small := len(paintedHints(tt, a)); small == 0 || small > 16 {
		t.Fatalf("labels escaped the clipped native list: %d", small)
	}
}

func paintedHints(tt *ui.Tester, a *App) []hintChip {
	h := a.hints.Peek()
	if h == nil {
		return nil
	}
	img := tt.Image()
	bg := a.Color("fg.default")
	var painted []hintChip
	for _, chip := range h.chips {
		x, y := int(chip.box.X+1), int(chip.box.Y+chip.box.H/2)
		c := img.RGBAAt(x, y)
		if c.R == bg.R && c.G == bg.G && c.B == bg.B {
			painted = append(painted, chip)
		}
	}
	return painted
}

func paintedLabel(tt *ui.Tester, a *App, label string) bool {
	return slices.ContainsFunc(paintedHints(tt, a), func(chip hintChip) bool { return chip.label == label })
}

func TestWorkspaceHintsDecisionChoiceRequiresAnotherCommand(t *testing.T) {
	tt, app, server := hintWorkspace(t, 1280, 800, Ember, design.Fixture)
	a := *app
	workspaceClick(t, tt, "Home")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(120 * time.Millisecond)
	tt.Key(ui.Shift, ui.KeyG)
	cursor, jumps := a.Target(StageRegion), len(a.jumps.spots)
	outbox, _ := server.Read(local.Outbox)
	gs(tt)
	label := hintAt(t, tt, a, "revise")
	captureHints(t, tt, "decision-choice")
	workspacePress(tt, ui.KeyEnter, ui.KeyY, ui.KeySpace, ui.KeyR, ui.KeyU)
	if !tt.HasExactText("HINT") || a.Target(StageRegion) != cursor || a.top.Peek() != nil {
		t.Fatal("unbound hint keys leaked to Decision")
	}
	typeHint(tt, label)
	if a.Target(StageRegion).Choice != "revise" || len(a.jumps.spots) != jumps+1 || a.top.Peek() != nil {
		t.Fatal("choice hint didn't move exactly once, or opened readback")
	}
	workspacePress(tt, ui.KeyY)
	now, _ := server.Read(local.Outbox)
	if string(now) != string(outbox) {
		t.Fatal("hint selection had write authority")
	}
	workspacePress(tt, ui.KeySpace, ui.KeyA, ui.KeyD)
	workspaceText(t, tt, "READBACK")
	gs(tt)
	typeHint(tt, label)
	if tt.HasExactText("HINT") || !tt.HasExactText("READBACK") {
		t.Fatal("gs overrode readback's root context")
	}
}

func TestWorkspaceHintsProjectChartAndReboundKeymap(t *testing.T) {
	tt, app, _ := hintWorkspace(t, 1280, 800, Ember, design.Fixture)
	a := *app
	workspaceClick(t, tt, "Projects")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	workspaceText(t, tt, "a path on the server")
	tt.Resize(990, 800) // remove the docked Metrics label from the observation
	projectFrom, jumps := a.here(), len(a.jumps.spots)
	gs(tt)
	if !tt.HasExactText("HINT") {
		t.Fatal("physical gs did not show hints in the native Project reader")
	}
	captureHints(t, tt, "project-reader")
	typeHint(tt, hintAt(t, tt, a, "Metrics"))
	if a.Target(StageRegion).Place != RouteMetrics || a.Route() != projectFrom.route || a.top.Peek() != nil || len(a.jumps.spots) != jumps+1 {
		t.Fatal("Project hint did not land in place and record one jump")
	}
	tt.Key(ui.Ctrl, ui.KeyO)
	if a.here() != projectFrom {
		t.Fatal("C-o did not return to the earlier Project row")
	}
	kmap, refusals, err := keys.Load([]byte(strings.Replace(string(design.Keymap), `hint_alphabet = "asdfghjkl"`, `hint_alphabet = "zy"`, 1)), []byte("[keys]\n\"hint.pane\" = { gs = \"gu\" }\n"))
	if err != nil || len(refusals) != 0 {
		t.Fatalf("cannot load rebound hints: %v %v", refusals, err)
	}
	a.SetKeymap(kmap)
	gs(tt)
	if tt.HasExactText("HINT") {
		t.Fatal("the unbound default gs still opened hints")
	}
	workspacePress(tt, ui.KeyG, ui.KeyU)
	if !tt.HasExactText("HINT") {
		t.Fatal("the effective mapping did not open hints")
	}
	for _, chip := range paintedHints(tt, a) {
		if strings.Trim(chip.label, "zy") != "" {
			t.Fatalf("label ignored the effective alphabet: %s", chip.label)
		}
	}
	label := hintAt(t, tt, a, "Metrics")
	// Completion sent only with repeated keys cannot select a target.
	for _, r := range label {
		tt.KeyRepeat(0, ui.KeyA+ui.Key(r-'a'))
	}
	if !tt.HasExactText("HINT") || a.Target(StageRegion).Place == RouteMetrics || a.top.Peek() != nil {
		t.Fatal("repeat resolved a hint")
	}
	typeHint(tt, label)
	if a.Target(StageRegion).Place != RouteMetrics || a.Route().Kind != RouteProject || a.top.Peek() != nil {
		t.Fatal("Project hint did not select the work row in place")
	}
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	if a.Route().Kind != RouteMetrics {
		t.Fatal("separate Enter did not open Metrics")
	}
	workspacePress(tt, ui.KeyJ, ui.KeyJ, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	if a.Route().Kind != RouteChart {
		t.Fatal("separate Enter did not open the selected chart")
	}
	from, jumps := a.Route(), len(a.jumps.spots)
	workspacePress(tt, ui.KeyG, ui.KeyU)
	texts := tt.Texts()
	i := slices.IndexFunc(texts, func(s string) bool { return strings.HasPrefix(s, "split ") })
	if i < 0 {
		t.Fatal("no painted split segment")
	}
	label = hintAt(t, tt, a, texts[i])
	captureHints(t, tt, "chart-facts")
	typeHint(tt, label)
	if target := a.Target(StageRegion); target.Fact.command() != "chart.split" {
		// Use the command identity, not a particular integer enum or chip order.
		t.Errorf("hint landed on the wrong chart fact: %+v", target)
	}
	if a.Route() != from || len(a.jumps.spots) != jumps+1 || a.top.Peek() != nil {
		t.Fatal("chart hint opened a cut or failed to record the departure")
	}
	workspacePress(tt, ui.KeyEnter)
	if a.top.Peek() == nil {
		t.Fatal("the separately selected command did not open a cut picker")
	}
}

func TestWorkspaceHintsDecisionJumpRestoresChoice(t *testing.T) {
	tt, app, _ := hintWorkspace(t, 1280, 800, Ember, design.Fixture)
	a := *app
	workspaceClick(t, tt, "Home")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(120 * time.Millisecond)
	tt.Key(ui.Shift, ui.KeyG)
	before := a.Target(StageRegion).Choice
	gs(tt)
	typeHint(tt, hintAt(t, tt, a, "revise"))
	tt.Key(ui.Ctrl, ui.KeyO)
	if to := a.Target(StageRegion).Choice; to == "" || to != before {
		t.Fatalf("Decision did not restore its earlier choice: %q, want %q", to, before)
	}
	// The native decision reader must also start its motions from the
	// restored choice; checking the shell Target alone would miss a split.
	tt.Key(0, ui.KeyK)
	if a.Target(StageRegion).Choice != "revise" {
		t.Fatal("k moved from a different Decision reader cursor than the restored choice")
	}
}

func TestWorkspaceHintsDecisionRemountedLinkIsInert(t *testing.T) {
	tt, app, _ := hintWorkspace(t, 1280, 800, Ember, design.Fixture)
	a := *app
	workspaceClick(t, tt, "Home")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(120 * time.Millisecond)
	tt.Key(0, ui.KeyV)
	gs(tt)
	if tt.HasExactText("HINT") || !tt.HasExactText("VISUAL") {
		t.Fatal("gs escaped Visual")
	}
	tt.Key(0, ui.KeyEscape)
	workspacePress(tt, ui.KeySpace, ui.KeyT, ui.KeyD)
	gs(tt)
	link, ok := tt.AccessByRole(ui.RoleLink, "#3")
	if !ok {
		t.Fatal("no painted Decision conversation link")
	}
	live := func() string {
		for _, chip := range paintedHints(tt, a) {
			if chip.box.Intersect(link.Bounds) != (ui.Rect{}) {
				return chip.label
			}
		}
		t.Fatal("Decision details link has no hint")
		return ""
	}
	label := live()
	from, jumps := a.here(), len(a.jumps.spots)
	tt.ClickAt(ui.Point{X: link.Bounds.X + 3, Y: link.Bounds.Y + 7})
	if a.here() != from || a.top.Peek() != nil {
		t.Fatal("click reached the link under the hint overlay")
	}
	// The paired workspace's real shared visibility preference can change
	// while a frame is held. Hide and remount the same link and geometry.
	a.workspace.details.Set(false)
	tt.Frame()
	a.workspace.details.Set(true)
	tt.Frame()
	if paintedLabel(tt, a, label) {
		t.Fatal("an old chip now labels a different mount")
	}
	typeHint(tt, label)
	if a.here() != from || len(a.jumps.spots) != jumps || a.top.Peek() != nil {
		t.Fatal("a stale link label acquired authority")
	}
	tt.Key(0, ui.KeyEscape)
	gs(tt)
	typeHint(tt, live())
	if a.Route() != from.route || len(a.jumps.spots) != jumps+1 || a.top.Peek() != nil {
		t.Fatal("a fresh link hint did not move exactly once")
	}
	workspacePress(tt, ui.KeyG, ui.KeyD)
	if a.Route().Kind != RouteConversation {
		t.Fatal("separate gd did not open the selected related conversation")
	}
}

func TestWorkspaceHintsConversationNativeReader(t *testing.T) {
	tt, app, server := hintWorkspace(t, 1280, 800, Ember, design.Fixture)
	a := *app
	workspaceClick(t, tt, "Conversations")
	workspacePress(tt, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	workspacePress(tt, ui.KeyG, ui.KeyG)
	viewport, ok := tt.Find("Conversation transcript")
	if !ok {
		t.Fatal("no native transcript")
	}
	before, jumps := a.here(), len(a.jumps.spots)
	outbox, _ := server.Read(local.Outbox)
	gs(tt)
	var label string
	for _, chip := range paintedHints(tt, a) {
		if chip.box.Intersect(viewport) == chip.box {
			label = chip.label // the last painted row, away from gg
		}
	}
	if label == "" {
		t.Fatal("no painted hints inside the reader")
	}
	captureHints(t, tt, "conversation-reader")
	typeHint(tt, label)
	after := a.here()
	now, _ := server.Read(local.Outbox)
	if after.route != before.route || !after.target.Stop.selectable() || after.target.Stop == before.target.Stop ||
		len(a.jumps.spots) != jumps+1 || a.top.Peek() != nil || string(now) != string(outbox) {
		t.Fatal("transcript hint failed to move without action, or moved outside the reader")
	}
	tt.Key(ui.Ctrl, ui.KeyO)
	if a.Target(StageRegion).Stop != before.target.Stop {
		t.Fatal("C-o did not restore the earlier typed transcript stop")
	}
}
