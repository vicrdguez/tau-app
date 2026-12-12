package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/keys"
	"tau/go/internal/local"
)

// Failures at the shell seam: wrong context or caption after a rebind;
// modal keys leaking to the board; cuts changing the invoking pin or losing
// the chart on Back/Forward; pin/filter not surviving a new paired mount;
// a hidden page continuing to refresh; refused, missing and unknown reads
// collapsing into the same copy; display escaping changing an opaque cut.
type metricRig struct {
	*ui.Tester
	app     *App
	model   *ui.Store[client.Model]
	session *client.Client
}

func mountMetricDemo(t *testing.T, server local.Server, epoch time.Time, w int, variant Variant, overrides string) *metricRig {
	t.Helper()
	km, problems, err := keys.Load(design.Keymap, []byte(overrides))
	if err != nil || len(problems) != 0 {
		t.Fatalf("keymap: %v %v", problems, err)
	}
	r := &metricRig{model: ui.NewStore(client.Model{})}
	r.Tester = ui.NewTester(func() {
		ctx := ui.Current()
		start := ctx.Now()
		r.session = client.Demo(design.Fixture, client.Env{Local: server, Post: ctx.Post, After: ctx.After, Commit: r.model.Update, Now: func() time.Time { return epoch.Add(ctx.Now().Sub(start)) }})
		ui.OnCleanup(r.session.Close)
		pages := NewListPlaces(PlaceOptions{Server: server, Client: r.session})
		o := ShellOptions{Model: r.model, Keys: km, Pages: pages.Screens(), Initial: Route{Kind: RouteHome}, Variant: variant, ReduceMotion: true}
		w := InstallWorkspace(&o, PairedSession{Model: r.model, Client: r.session, Server: server}, WorkspaceOptions{Counts: pages.Counts})
		m := InstallMetrics(&o, server, r.session, MetricsOptions{Places: pages, Offset: func() int { return 0 }, LastProject: func() client.ProjectID { return "render-core" }, DetailsVisible: w.DetailsVisible})
		InstallCommands(&o, local.Memory())
		project := NewProjectDetail(ProjectDetailOptions{Session: PairedSession{Model: r.model, Client: r.session, Server: server},
			FilterPlace: func(a *App, kind RouteKind, project client.ProjectID) {
				if kind == RouteMetrics {
					m.SetProjectFilter(a, project)
					return
				}
				pages.SetPlaceFilter(a, kind, PlaceFilter{Project: project})
			}})
		o.Pages.Project = project.ProjectScreen()
		r.app = Mount(o)
		r.app.SetVariant(variant) // InstallCommands loaded the saved default; choose the scene variant now.
		if overrides != "" {
			r.app.SetKeymap(km)
		} // runtime keymap swap, not a direct handler call
	}, float32(w), 880)
	t.Cleanup(r.Close)
	r.Advance(100 * time.Millisecond)
	return r
}

func (r *metricRig) press(seq ...ui.Key) {
	for _, k := range seq {
		r.Key(0, k)
		r.Frame()
	}
}
func (r *metricRig) ctrl(k ui.Key) { r.Key(ui.Ctrl, k); r.Frame() }
func (r *metricRig) pick(query string) {
	r.Type(query)
	r.Frame()
	r.press(ui.KeyEnter)
	r.Advance(40 * time.Millisecond)
}

func metricDemoProfile(t *testing.T) (local.Server, time.Time) {
	t.Helper()
	_, server, epoch, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	return server, epoch
}

func TestFT15MetricsNativeRebindAndHistory(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 900, Ember, "[keys.\"chart.pin\"]\n\"<leader>mp\" = \"<leader>mz\"\n[keys.\"chart.new\"]\n\"<leader>mn\" = \"<leader>mb\"\n")
	r.Key(ui.Shift, ui.KeySemicolon)
	r.pick("metrics")
	for _, kind := range []RouteKind{RouteMetrics, RouteChart} {
		screen := r.app.pages.screen(kind)
		for _, binding := range r.app.Keymap().ActiveBindings(screen.Ctx, keys.Normal) {
			if binding.Context == screen.Ctx && screen.Run[binding.Command] == nil {
				t.Errorf("%s binding %s has no handler", screen.Ctx, binding.Command)
			}
		}
		for id := range screen.Run {
			if !r.app.Keymap().Applies(id, screen.Ctx) {
				t.Errorf("%s handles %s outside its keymap context", screen.Ctx, id)
			}
		}
	}
	r.press(ui.KeyJ, ui.KeyEnter)
	r.Advance(40 * time.Millisecond)
	if r.app.Route().Kind != RouteChart {
		t.Fatalf("did not open chart: %v", r.app.Route())
	}
	assertMetricText(t, r.Tester, "pi.ai.cost")
	r.press(ui.KeySpace, ui.KeyT, ui.KeyD)
	assertMetricText(t, r.Tester, "About", "It can't show")
	r.press(ui.KeySpace, ui.KeyM, ui.KeyR)
	if r.app.Focus() != FloatRegion {
		t.Fatal("range did not take keys")
	}
	r.pick("last hour")
	assertMetricText(t, r.Tester, "range last hour", "update pin", "␣mz")
	r.press(ui.KeySpace, ui.KeyM, ui.KeyP)
	assertMetricText(t, r.Tester, "update pin")
	r.press(ui.KeySpace, ui.KeyM, ui.KeyZ)
	assertMetricText(t, r.Tester, "Pin updated")
	r.ctrl(ui.KeyO)
	if r.app.Route().Kind != RouteMetrics {
		t.Fatalf("Back = %v", r.app.Route())
	}
	r.ctrl(ui.KeyI)
	assertMetricText(t, r.Tester, "range last hour", "pi.ai.cost")
	r.ctrl(ui.KeyO)
	r.Key(ui.Shift, ui.KeyK)
	r.Frame()
	if r.app.Focus() != FloatRegion {
		t.Fatal("narrow Peek did not take keys")
	}
	assertMetricText(t, r.Tester, "pi.ai.cost", "last hour")
	r.press(ui.KeyX)
	if r.app.Focus() != FloatRegion {
		t.Fatal("stage took keys under Peek")
	}
	r.press(ui.KeyEscape, ui.KeyX)
	assertMetricText(t, r.Tester, "Unpinned pi.ai.cost")
	r.press(ui.KeyU, ui.KeyEnter)
	assertMetricText(t, r.Tester, "pi.ai.cost", "range last hour")
	r.ctrl(ui.KeyO)
	r.press(ui.KeySpace, ui.KeyM, ui.KeyB)
	r.pick("phase.duration")
	assertMetricText(t, r.Tester, "range last 7 days")
	r.ctrl(ui.KeyO)
	r.press(ui.KeySpace, ui.KeyM, ui.KeyB)
	assertMetricText(t, r.Tester, "Not pinned 1")
	r.press(ui.KeyEnter)
	assertMetricText(t, r.Tester, "pi.durable.phase.duration", "range last 7 days")
	r.press(ui.KeyH)
	if r.app.Route().Kind != RouteChart {
		t.Fatal("chart motion left the chart")
	}
	r.press(ui.KeySpace, ui.KeyM, ui.KeyZ)
	assertMetricText(t, r.Tester, "Pinned to the board")
	r.ctrl(ui.KeyO)
	r.press(ui.KeyEnter)
	assertMetricText(t, r.Tester, "pi.durable.phase.duration", "range last 7 days")
	if r.app.Route().Metric != "pi.durable.phase.duration" {
		t.Fatal("Back did not select the new pin")
	}
}

func TestFT15MetricsFreezesOpenerAndClickSelectsItsOwnPin(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 900, Ember, "")
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(40 * time.Millisecond)
	r.press(ui.KeySpace, ui.KeyM)
	// A new painted stage stop after the first key must not retarget the
	// pending command. Take that stop from the actual saved chart value.
	pins, err := readMetricPins(server)
	if err != nil {
		t.Fatal(err)
	}
	var forecasts string
	for _, c := range pins.Pins {
		if c.Project == "forecasts" {
			forecasts = c.key()
		}
	}
	if forecasts == "" {
		t.Fatal("fixture has no forecasts pin")
	}
	r.app.SetTarget(StageRegion, metricPinTarget(forecasts))
	r.Frame()
	r.press(ui.KeyN)
	if r.app.Focus() != FloatRegion || !r.HasText("pi.ai.cost") || !r.HasText("w1.designs") {
		t.Fatal(r.Texts())
	}
	r.press(ui.KeyEscape)
	// The command line also carries its first-key target even if the board
	// cursor gets a different selection while the float holds the keys.
	r.Key(ui.Shift, ui.KeySemicolon)
	r.app.SetTarget(StageRegion, metricPinTarget(pins.Pins[0].key()))
	r.Frame()
	r.pick("open")
	if r.app.Route().Project != "forecasts" {
		t.Fatal("command line opened a different pin")
	}
	r.ctrl(ui.KeyO)
	if got := r.app.Target(StageRegion).Pin; got != metricChartKey(forecasts) {
		t.Fatalf("Back restored %q instead of its initiating pin", got)
	}
	clickMetric(t, r.Tester, "pi.ai.cost")
	r.Frame()
	if route := r.app.Route(); route.Kind != RouteChart || route.Metric != "pi.ai.cost" {
		t.Fatal(route)
	}
	r.ctrl(ui.KeyO)
	r.press(ui.KeyEnter)
	if r.app.Route().Metric != "pi.ai.cost" {
		t.Fatal("Back did not restore the clicked pin")
	}
}

func TestMetricsListSearchRepeatsInBothDirections(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 900, Ember, "")
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM, ui.KeySlash)
	r.pick("pi.ai.tokens")
	r.press(ui.KeyN, ui.KeyEnter)
	if r.app.Route().Project != "notes-cli" {
		t.Fatalf("n did not select the next matching pin: %v", r.app.Route())
	}
	r.ctrl(ui.KeyO)
	r.Key(ui.Shift, ui.KeyN)
	r.Frame()
	r.press(ui.KeyEnter)
	if r.app.Route().Project != "render-core" || r.app.Route().Metric != "pi.ai.tokens" {
		t.Fatalf("N did not select the previous matching pin: %v", r.app.Route())
	}
}

func TestMetricsProjectFilterAndPinSurvivePairedRemount(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 900, Ember, "")
	r.app.Navigate(Route{Kind: RouteProject, Project: "render-core"})
	r.Frame()
	r.press(ui.KeyJ, ui.KeyJ, ui.KeyJ, ui.KeyEnter)
	r.Advance(40 * time.Millisecond)
	assertMetricText(t, r.Tester, "show all", "render-core 3 charts")
	if r.HasText("notes-cli 1 chart") {
		t.Fatal("Project link didn't filter the board")
	}
	r.press(ui.KeyJ)
	r.app.Show(Route{Kind: RouteHome})
	r.Frame()
	next := mountMetricDemo(t, server, epoch, 900, Ember, "")
	next.press(ui.KeySpace, ui.KeyO, ui.KeyM, ui.KeyEnter)
	assertMetricText(t, next.Tester, "pi.ai.cost", "range last 7 days")
	next.ctrl(ui.KeyO)
	clickMetric(t, next.Tester, "show all")
	next.Frame()
	next.Advance(40 * time.Millisecond)
	assertMetricText(t, next.Tester, "notes-cli 1 chart")
	next.press(ui.KeyEnter)
	if route := next.app.Route(); route.Kind != RouteChart || route.Metric != "pi.ai.cost" {
		t.Fatalf("showing all projects lost the still-visible pin under the cursor: %+v", route)
	}
}

func TestFT3MetricsRefusalIsNotEmptyInNativeShell(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	if err := server.Write(local.Metrics, []byte(`{"pins":[{"project":"scratch","metric":"pi.ai.tokens","range":"24h"},{"project":"render-core","metric":"pi.ai.tokens","range":"24h","filters":{"kind":"not recorded"}}],"unpinned":null}`)); err != nil {
		t.Fatal(err)
	}
	r := mountMetricDemo(t, server, epoch, 900, Ember, "")
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(40 * time.Millisecond)
	assertMetricText(t, r.Tester, "scratch opened without telemetry")
	r.press(ui.KeyEnter)
	assertMetricText(t, r.Tester, "tau: telemetry scratch")
	if r.HasText("No measurements of") {
		t.Fatal("refusal rendered as a successful empty read")
	}
	r.ctrl(ui.KeyO)
	r.press(ui.KeyJ, ui.KeyEnter)
	assertMetricText(t, r.Tester, "No measurements of pi.ai.tokens in render-core")
	if r.HasText("opened without telemetry") {
		t.Fatal("empty cut rendered as a refusal")
	}
}

// The chart has real values but no messages. Its Normal keys move data;
// inherited text keys act on the painted facts and measurements, not fake stops.
func TestMetricsChartSearchAndVisual(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 800, Ember, "")
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(50 * time.Millisecond)
	r.press(ui.KeyJ, ui.KeyJ, ui.KeyEnter)
	r.Advance(50 * time.Millisecond)
	assertMetricText(t, r.Tester, "16:30 to now · so far 9 measurements")
	r.press(ui.Key2, ui.Key9, ui.KeyH)
	assertMetricText(t, r.Tester, "09:15 to 09:30 · 5 measurements · mean unknown · max unknown")

	r.press(ui.KeySlash)
	if r.app.active().scope.Peek().ctx != keys.Picker {
		t.Fatal("/ did not open Chart value search")
	}
	r.pick("phase implement")
	if got := r.app.Target(StageRegion).Fact; got != factKeep {
		t.Fatalf("search did not select the painted keep fact: %v", got)
	}
	r.press(ui.KeyEnter)
	assertMetricText(t, r.Tester, "Keep only")
	r.press(ui.KeyEscape)
	r.press(ui.KeySlash)
	r.pick("measurements")
	if r.app.Target(StageRegion).Fact != 0 {
		t.Fatal("measurement search left a picker fact selected")
	}
	r.press(ui.KeyV)
	if got := r.app.active().scope.Peek().mode; got != keys.Visual {
		t.Fatalf("v over summary text left mode %v", got)
	}
	before := r.Image()
	r.press(ui.KeyW)
	if after := r.Image(); string(before.Pix) == string(after.Pix) {
		t.Fatal("Visual word motion did not extend the painted selection")
	}
	r.press(ui.KeyEscape)
	if got := r.app.active().scope.Peek().mode; got != keys.Normal {
		t.Fatalf("Esc left mode %v", got)
	}
	r.Key(ui.Shift, ui.KeySlash)
	r.pick("split none")
	if got := r.app.Target(StageRegion).Fact; got != factSplit {
		t.Fatalf("backward search did not select the split fact: %v", got)
	}
	r.press(ui.KeySpace, ui.KeyT, ui.KeyD)
	r.press(ui.KeySlash)
	r.Type("Attributes")
	assertMetricText(t, r.Tester, "Attributes")
	r.press(ui.KeyEnter)
	if r.app.Target(StageRegion).Fact != 0 {
		t.Fatal("selecting detail text kept an unrelated fact active")
	}
	r.press(ui.KeySlash)
	r.pick("split none")
	r.press(ui.KeyG, ui.KeyG) // a reader jump from a fact to the actual title
	r.ctrl(ui.KeyO)
	if got := r.app.Route().Kind; got != RouteMetrics {
		t.Fatalf("Chart Back after reading a fact = %v, want the Metrics board", got)
	}
}

func TestMetricsChartReaderMovesPaintedTextNotTheDataCursor(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 1280, Ember, "")
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(100 * time.Millisecond)
	r.press(ui.KeyJ, ui.KeyJ, ui.KeyEnter)
	r.Advance(90 * time.Millisecond)
	ink := Ember.Color("surface.selection")
	mark := func() ui.Rect {
		t.Helper()
		frame := r.Image()
		stage, _ := r.Find("Stage")
		plot, _ := r.Find("Metric plot")
		loX, loY, hiX, hiY := frame.Bounds().Max.X, frame.Bounds().Max.Y, 0, 0
		for y := int(stage.Y); y < int(stage.Y+stage.H); y++ {
			if y >= int(plot.Y) && y < int(plot.Y+plot.H) { // the band uses the same color
				continue
			}
			for x := int(stage.X); x < frame.Bounds().Max.X; x++ {
				c := frame.RGBAAt(x, y)
				if c.R == ink.R && c.G == ink.G && c.B == ink.B {
					loX, hiX = min(loX, x), max(hiX, x)
					loY, hiY = min(loY, y), max(hiY, y)
				}
			}
		}
		if hiX < loX || hiY < loY {
			t.Fatalf("no selection ink on the Chart: %q", r.Texts())
		}
		return ui.Rect{X: float32(loX), Y: float32(loY), W: float32(hiX - loX + 1), H: float32(hiY - loY + 1)}
	}
	search := func(s string) { r.press(ui.KeySlash); r.pick(s) }
	search("where")
	where := mark()
	r.press(ui.KeyW)
	phase := mark()
	r.press(ui.KeyE)
	end := mark()
	r.press(ui.KeyB)
	if got := mark(); phase.X <= where.X || end.X <= phase.X || got != phase {
		t.Fatalf("word stops: where=%+v phase=%+v end=%+v b=%+v", where, phase, end, got)
	}
	r.press(ui.Key0)
	lineStart := mark()
	r.Key(ui.Shift, ui.Key4)
	if got := mark(); got.X <= lineStart.X {
		t.Fatalf("$ did not cross the painted line: from=%+v to=%+v", lineStart, got)
	}
	search("mean")
	first := mark()
	r.press(ui.KeyN)
	next := mark()
	r.Key(ui.Shift, ui.KeyN)
	if next == first || mark() != first {
		t.Fatal("n/N did not traverse repeated visible values in opposite directions")
	}
	r.Key(ui.Shift, ui.Key8)
	star := mark()
	r.Key(ui.Shift, ui.Key3)
	if star == first || mark() != first {
		t.Fatal("*/# did not traverse the visible word under the cursor")
	}
	r.press(ui.KeyG, ui.KeyG)
	top := mark()
	r.Key(ui.Shift, ui.KeyG)
	bottom := mark()
	r.Key(ui.Shift, ui.Key9)
	if got := mark(); bottom.Y <= top.Y || got.Y >= bottom.Y {
		t.Fatalf("G and ( did not navigate real values: gg=%+v G=%+v (=%+v", top, bottom, got)
	}
	r.Key(ui.Shift, ui.Key0)
	if got := mark(); got.Y != bottom.Y {
		t.Fatalf(") did not return to the last text block: %+v", got)
	}
	r.press(ui.KeyG, ui.KeyG)
	r.Key(ui.Shift, ui.KeyBracketRight)
	if got := mark(); got.Y <= top.Y {
		t.Fatalf("} did not move to the next painted block: %+v", got)
	}
	r.Key(ui.Shift, ui.KeyBracketLeft)
	if got := mark(); got != top {
		t.Fatalf("{ did not return to the previous painted block: %+v", got)
	}
	r.Key(ui.Shift, ui.KeyL)
	lastLine := mark()
	r.Key(ui.Shift, ui.KeyH)
	firstLine := mark()
	r.Key(ui.Shift, ui.KeyM)
	if mid := mark(); mid.Y <= firstLine.Y || mid.Y >= lastLine.Y {
		t.Fatalf("H/M/L did not land on viewport lines: %+v %+v %+v", firstLine, mid, lastLine)
	}
	r.Resize(720, 800)
	search("where")
	r.Key(ui.Shift, ui.KeyV)
	one := mark()
	r.press(ui.KeyJ)
	if two := mark(); two.H <= one.H {
		t.Fatalf("V and j did not extend across wrapped summary lines: %+v -> %+v", one, two)
	}
	assertMetricText(t, r.Tester, "16:30 to now · so far 9 measurements")
}

func TestMetricsRoutePublishesOnlyOutsideViewEvaluation(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 1280, Ember, "")
	initial := len(r.OwnedWrites())
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(100 * time.Millisecond)
	assertMetricText(t, r.Tester, "render-core 3 charts")
	r.press(ui.KeyJ, ui.KeyJ, ui.KeyEnter)
	r.Advance(90 * time.Millisecond)
	assertMetricText(t, r.Tester, "297 measurements")
	r.ctrl(ui.KeyO)
	assertMetricText(t, r.Tester, "render-core 3 charts")
	r.press(ui.KeySpace, ui.KeyO, ui.KeyH)
	for _, at := range r.OwnedWrites()[initial:] {
		if strings.Contains(at, "/metric_screen.go:") || strings.Contains(at, "/metrics.go:") ||
			strings.Contains(at, "/metrics_view.go:") || strings.Contains(at, "/places.go:") || strings.Contains(at, "/client/session.go:") {
			t.Errorf("Metrics route wrote during view evaluation: %s", at)
		}
	}
}

func TestMetricsChartViewportAndBoardHideBoundary(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 800, Ember, "")
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(50 * time.Millisecond)
	before, err := server.Read(local.Metrics)
	if err != nil {
		t.Fatal(err)
	}
	r.Key(ui.Shift, ui.KeySemicolon)
	r.pick("hide")
	after, err := server.Read(local.Metrics)
	if err != nil || string(before) != string(after) {
		t.Fatalf(":hide wrote the pins: %v", err)
	}
	r.press(ui.KeyEscape)
	r.press(ui.KeyJ, ui.KeyJ, ui.KeyEnter)
	r.Advance(50 * time.Millisecond)
	r.Resize(800, 360)
	r.press(ui.KeyG, ui.KeyG)
	b, ok := r.Find("Metric plot")
	if !ok || b.H != 280 {
		t.Fatalf("missing plotted histogram: %+v", b)
	}
	r.ctrl(ui.KeyD)
	a, ok := r.Find("Metric plot")
	if !ok || a.Y >= b.Y {
		t.Fatalf("half-page scroll did not move the native plot: before=%+v after=%+v", b, a)
	}
	r.ctrl(ui.KeyU)
	if a, ok = r.Find("Metric plot"); !ok || a.Y != b.Y {
		t.Fatalf("reverse half-page scroll did not return: before=%+v after=%+v", b, a)
	}
}

func TestMetricsDemoBoardAndHistogram(t *testing.T) {
	type scene struct {
		w       int
		variant Variant
		name    string
	}
	cases := []scene{{800, Ember, "800-ember"}, {1100, EmberSoft, "1100-soft"}, {1440, EmberLight, "1440-light"}}
	if os.Getenv("TAU_METRICS_CAPTURES") != "" {
		if err := RegisterFonts(); err != nil {
			t.Fatal(err)
		}
		// Keep the default test small; the capture run exercises the full matrix.
		cases = append(cases, scene{800, EmberSoft, "800-soft"}, scene{800, EmberLight, "800-light"},
			scene{1100, Ember, "1100-ember"}, scene{1100, EmberLight, "1100-light"},
			scene{1440, Ember, "1440-ember"}, scene{1440, EmberSoft, "1440-soft"}, scene{1280, Ember, "1280-ember"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, epoch := metricDemoProfile(t)
			r := mountMetricDemo(t, server, epoch, tc.w, tc.variant, "")
			r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
			r.Advance(40 * time.Millisecond)
			assertMetricText(t, r.Tester, "render-core 3 charts", "pi.ai.tokens", "pi.durable.phase.duration", "mean", "max")
			if group, ok := r.Find("render-core 3 charts"); !ok || group.Y > 170 {
				t.Fatalf("board is not top-aligned: %+v", group)
			}
			im := r.Image()
			red, green, blue, _ := im.At(im.Bounds().Max.X-6, 780).RGBA()
			bg := tc.variant.Color("surface.read")
			if uint8(red>>8) != bg.R || uint8(green>>8) != bg.G || uint8(blue>>8) != bg.B {
				t.Fatalf("scene did not paint %s", tc.variant)
			}
			captureMetric(t, r.Tester, "board-"+tc.name)
			r.press(ui.KeyJ, ui.KeyJ, ui.KeyEnter)
			assertMetricText(t, r.Tester, "pi.durable.phase.duration", "measurements", "mean", "max", "min", "unknown: a measurement")
			if plot, ok := r.Find("Metric plot"); !ok || plot.Y > 325 {
				t.Fatalf("chart is not top-aligned: %+v", plot)
			}
			captureMetric(t, r.Tester, "histogram-"+tc.name)
			r.press(ui.Key2, ui.Key9, ui.KeyH)
			assertMetricText(t, r.Tester, "09:15 to 09:30 · 5 measurements · mean unknown · max unknown")
			captureMetric(t, r.Tester, "histogram-null-"+tc.name)
			empty := false
			for i := 0; i < 96; i++ {
				for _, txt := range r.Texts() {
					if strings.HasSuffix(txt, " · no measurements") {
						empty = true
					}
				}
				if empty {
					break
				}
				r.press(ui.KeyH)
			}
			if !empty {
				t.Fatal("time cursor never reached a gap")
			}
			captureMetric(t, r.Tester, "histogram-gap-"+tc.name)
		})
	}
}

func TestMetricsDisplayEscapesWithoutChangingChartKey(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	if err := server.Write(local.Metrics, []byte(`{"pins":[{"project":"render\u202e-core","metric":"metric\u200bname","range":"24h","by":"attr\u202e","filters":{"kind":"kept\u200bvalue"}}],"unpinned":null}`)); err != nil {
		t.Fatal(err)
	}
	r := mountMetricDemo(t, server, epoch, 900, Ember, "")
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	assertMetricText(t, r.Tester, content.Plain("render\u202e-core"), content.Plain("metric\u200bname"), content.Plain("kept\u200bvalue"))
	for _, node := range r.Access().Nodes {
		if strings.ContainsAny(node.Label+node.Description, "\u202e\u200b") {
			t.Fatalf("hostile text reached accessibility: %+v", node)
		}
	}
	r.press(ui.KeyEnter)
	if route := r.app.Route(); route.Metric != "metric\u200bname" || route.Project != "render\u202e-core" {
		t.Fatalf("display escape changed the chart address: %+v", route)
	}
	r.ctrl(ui.KeyO)
	r.press(ui.KeyX, ui.KeyU)
	pins, err := readMetricPins(server)
	if err != nil || len(pins.Pins) != 1 || pins.Pins[0].Filters["kind"].Text != "kept\u200bvalue" || pins.Pins[0].By != "attr\u202e" {
		t.Fatalf("unpin/undo changed the cut: %+v (%v)", pins, err)
	}
}

func TestFT10MetricsVisibleDemoRefresh(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	if err := server.Write(local.Metrics, []byte(`{"pins":[{"project":"render-core","metric":"pi.ai.cost","range":"1h"}],"unpinned":null}`)); err != nil {
		t.Fatal(err)
	}
	r := mountMetricDemo(t, server, epoch, 900, Ember, "")
	at := func() client.Stamp {
		for _, s := range r.model.Peek().Metrics {
			if s.Query == (client.Query{Project: "render-core", Metric: "pi.ai.cost", Range: client.Hour1}) {
				return s.ReceivedAt
			}
		}
		return client.Stamp{}
	}
	if at().Present {
		t.Fatal("Home started a Metrics read")
	}
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(40 * time.Millisecond)
	first := at()
	if !first.Present {
		t.Fatal("visible pin wasn't watched")
	}
	r.press(ui.KeyEnter)
	r.Advance(40 * time.Millisecond)
	if at() != first {
		t.Fatal("opening the identical query sent a redundant read")
	}
	r.session.SetFocused(false)
	r.Advance(11 * time.Second)
	if at() != first {
		t.Fatal("an unfocused window refreshed")
	}
	r.session.SetFocused(true)
	r.Advance(11 * time.Second)
	refreshed := at()
	if refreshed == first {
		t.Fatalf("focused chart did not refresh: link=%+v metrics=%d\n%s", r.model.Peek().Link, len(r.model.Peek().Metrics), strings.Join(r.Texts(), " | "))
	}
	r.session.Reconnect()
	r.Advance(100 * time.Millisecond)
	if at() == refreshed || !at().Present {
		t.Fatal("reconnect did not ask again for the visible chart")
	}
	refreshed = at()
	r.press(ui.KeySpace, ui.KeyO, ui.KeyH)
	r.Advance(11 * time.Second)
	if at() != refreshed && at().Present {
		t.Fatal("unmounted chart refreshed")
	}
}

func captureMetric(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("TAU_METRICS_CAPTURES"); dir != "" {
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
