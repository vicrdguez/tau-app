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
	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
	"tau/internal/local"
	"tau/internal/metrics"
)

// Failures at the shell seam: wrong key context, handler or caption;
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

func mountMetricDemo(t *testing.T, server local.Server, epoch time.Time, w int, variant Variant) *metricRig {
	t.Helper()
	r := &metricRig{model: ui.NewStore(client.Model{})}
	r.Tester = ui.NewTester(func() {
		ctx := ui.Current()
		start := ctx.Now()
		r.session = client.Demo(design.Fixture, client.Env{Local: server, Post: ctx.Post, After: ctx.After, Commit: r.model.Update, Now: func() time.Time { return epoch.Add(ctx.Now().Sub(start)) }})
		ui.OnCleanup(r.session.Close)
		pages := newTestListPlaces(server, PlaceOptions{Client: r.session})
		o := ShellOptions{Model: r.model, Pages: pages.Screens(), Initial: Route{Kind: RouteHome}, Variant: variant, ReduceMotion: true}
		w := installTestWorkspace(&o, PairedSession{Model: r.model, Client: r.session, Server: server}, WorkspaceOptions{Counts: pages.Counts})
		InstallMetrics(&o, server.MetricsFile(), r.session, MetricsOptions{Places: pages, Offset: func() int { return 0 }, LastProject: func() client.ProjectID { return "render-core" }, DetailsVisible: w.DetailsVisible})
		InstallCommands(&o, local.Memory())
		project := NewProjectDetail(ProjectDetailOptions{Model: r.model, Client: r.session, Drafts: server.ProjectOptionsFile(),
			FilterPlace: func(a *App, kind RouteKind, project client.ProjectID) {
				pages.SetPlaceFilter(a, kind, PlaceFilter{Project: project})
			}})
		o.Pages.Project = project.ProjectScreen()
		r.app = Mount(o)
		r.app.SetVariant(variant) // InstallCommands loaded the saved default; choose the scene variant now.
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

func TestFT15MetricsNativeKeysAndHistory(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 900, Ember)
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
	assertMetricText(t, r.Tester, "range last hour", "update pin", "␣mp")
	r.press(ui.KeySpace, ui.KeyM, ui.KeyP)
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
	r.press(ui.KeySpace, ui.KeyM, ui.KeyN)
	r.pick("phase.duration")
	assertMetricText(t, r.Tester, "range last 7 days")
	r.ctrl(ui.KeyO)
	r.press(ui.KeySpace, ui.KeyM, ui.KeyN)
	assertMetricText(t, r.Tester, "Not pinned 1")
	r.press(ui.KeyEnter)
	assertMetricText(t, r.Tester, "pi.durable.phase.duration", "range last 7 days")
	r.press(ui.KeyH)
	if r.app.Route().Kind != RouteChart {
		t.Fatal("chart motion left the chart")
	}
	r.press(ui.KeySpace, ui.KeyM, ui.KeyP)
	assertMetricText(t, r.Tester, "Pinned to the board")
	r.ctrl(ui.KeyO)
	r.press(ui.KeyEnter)
	assertMetricText(t, r.Tester, "pi.durable.phase.duration", "range last 7 days")
	if r.app.Route().Metric != "pi.durable.phase.duration" {
		t.Fatal("Back did not select the new pin")
	}
}

func TestChartBackAndForwardSavePoints(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	writeIdentityDoc(t, server, local.Jumps, `{"entries":null,"next":0}`)
	r := mountMetricDemo(t, server, epoch, 900, Ember)
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(40 * time.Millisecond)
	r.press(ui.KeyJ, ui.KeyEnter)
	r.Advance(40 * time.Millisecond)
	if r.app.Route().Kind != RouteChart {
		t.Fatal("expected the chart opened from a board pin")
	}
	before, err := server.Read(local.Jumps)
	if err != nil || len(before) == 0 {
		t.Fatalf("opening a chart should save the board stop: %v", err)
	}
	r.press(ui.KeySpace, ui.KeyM, ui.KeyR)
	r.pick("last hour")
	r.press(ui.KeySpace, ui.KeyM, ui.KeyP)
	assertMetricText(t, r.Tester, "Pin updated")
	chart, target := r.app.Route(), r.app.Target(StageRegion)
	requireIdentityDoc(t, server, local.Jumps, string(before))
	r.ctrl(ui.KeyO)
	if r.app.Route().Kind != RouteMetrics || target.Pin == "" || r.app.Target(StageRegion) != metricPinTarget(target.Pin) {
		t.Fatal("Chart Back did not land on the updated board pin")
	}
	requireIdentityDoc(t, server, local.Jumps, string(before))
	r.ctrl(ui.KeyI)
	if r.app.Route() != chart || r.app.Target(StageRegion) != target {
		t.Fatal("Forward lost the live chart or its cursor")
	}
	after, err := server.Read(local.Jumps)
	if err != nil || string(after) == string(before) {
		t.Fatalf("Forward did not save the new history: %v", err)
	}
	w := readIdentityWorkspace(server)
	got := w.readJumps().List()
	if got.Next != len(got.Entries)-1 || len(got.Entries) < 2 ||
		got.Entries[got.Next] != (spot{Route: chart, Target: target}) ||
		got.Entries[got.Next-1] != (spot{Route: Route{Kind: RouteMetrics}, Target: metricPinTarget(target.Pin)}) {
		t.Fatalf("Forward did not persist both updated stops and the visited index: %+v", got)
	}

	// Without a prior board, Chart Back uses normal Navigate and saves.
	writeIdentityDoc(t, server, local.Jumps, `{"entries":null,"next":0}`)
	r = mountMetricDemo(t, server, epoch, 900, Ember)
	r.app.Show(chart)
	r.Frame()
	from := r.app.Target(StageRegion)
	r.ctrl(ui.KeyO)
	if r.app.Route().Kind != RouteMetrics {
		t.Fatal("Chart Back without a board stop did not open Metrics")
	}
	got = readIdentityWorkspace(server).readJumps().List()
	if got.Next != 1 || len(got.Entries) != 1 || got.Entries[0] != (spot{Route: chart, Target: from}) {
		t.Fatalf("Chart Back fallback did not save the departed chart at the live end: %+v", got)
	}
}

func TestFT15MetricsFreezesOpenerAndClickSelectsItsOwnPin(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 900, Ember)
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(40 * time.Millisecond)
	r.press(ui.KeySpace, ui.KeyM)
	// A new painted stage stop after the first key must not retarget the
	// pending command. Take that stop from the actual saved chart value.
	pins, err := readMetricPins(server.MetricsFile())
	if err != nil {
		t.Fatal(err)
	}
	var forecasts metrics.Key
	for _, c := range pins.Visible("") {
		if c.Project == "forecasts" {
			forecasts = c.Key()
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
	r.app.SetTarget(StageRegion, metricPinTarget(pins.Visible("")[0].Key()))
	r.Frame()
	r.pick("open")
	if r.app.Route().Project != "forecasts" {
		t.Fatal("command line opened a different pin")
	}
	r.ctrl(ui.KeyO)
	if got := r.app.Target(StageRegion).Pin; got != forecasts {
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

func TestMetricsPeekEnterUsesLiveBoardPin(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 900, Ember)
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM, ui.KeyG, ui.KeyG)
	r.press(ui.KeyJ) // cost pin
	r.Key(ui.Shift, ui.KeyK)
	if r.app.Focus() != FloatRegion || !r.HasExactText("Peek") {
		t.Fatal("board did not open narrow Peek")
	}
	r.press(ui.KeyK, ui.KeyEnter) // move to tokens from inside Peek, then open
	if route := r.app.Route(); route.Kind != RouteChart || route.Metric != "pi.ai.tokens" || r.app.Focus() != StageRegion {
		t.Fatalf("Peek opened its old pin instead of the current selection: %+v", route)
	}
}

func TestMetricsLivePaletteKeepsScrolledPin(t *testing.T) {
	if os.Getenv("TAU_ASSETS") != "" {
		if err := RegisterFonts(); err != nil {
			t.Fatal(err)
		}
	}
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 900, Ink)
	r.Resize(900, 400) // make the existing demo board overflow
	r.press(ui.KeySpace, ui.KeyO, ui.KeyM)
	r.Advance(40 * time.Millisecond)
	r.press(ui.KeyJ)

	pin := func(prefix string) ui.AccessInfo {
		t.Helper()
		for _, row := range r.AccessAll() {
			if row.Role == ui.RoleButton && strings.HasPrefix(row.Name, prefix) {
				return row
			}
		}
		t.Fatalf("no pin labeled %q", prefix)
		return ui.AccessInfo{}
	}
	const cost = "pi.ai.cost,"
	const tokens = "pi.ai.tokens · by model"
	list := convBounds(t, r.Tester, "Pinned charts")
	initial := pin(cost)
	if !initial.Selected || initial.Offscreen {
		t.Fatalf("j did not select and reveal the cost pin: %+v", initial)
	}
	r.Scroll(list.Center(), 0, initial.Bounds.Y-list.Y+16)
	scrolled := pin(cost)
	box := convBounds(t, r.Tester, scrolled.Name) // positioned box, before viewport clipping
	if !scrolled.Selected || box.Y >= list.Y || scrolled.Bounds.Y != list.Y || scrolled.Bounds.H < 8 || scrolled.Bounds.H >= initial.Bounds.H {
		t.Fatalf("wheel must clip the selected pin without deselecting it: before %v, box %v, visible %v, list %v", initial.Bounds, box, scrolled.Bounds, list)
	}
	target := r.app.Target(StageRegion)

	for _, variant := range []Variant{Ink, Ember, Ink, Paper, EmberSoft, EmberLight} {
		r.app.SetVariant(variant)
		r.Frame()
		row := pin(cost)
		if !row.Selected || r.app.Target(StageRegion) != target || r.app.Focus() != StageRegion || r.app.Route().Kind != RouteMetrics {
			t.Errorf("%s changed the board's selection, focus or route", variant)
		}
		if got := convBounds(t, r.Tester, row.Name); got != box || row.Bounds != scrolled.Bounds {
			t.Fatalf("%s moved the scrolled pin: box %v, visible %v; want box %v, visible %v", variant, got, row.Bounds, box, scrolled.Bounds)
		}
		if got := convBounds(t, r.Tester, "Pinned charts"); got != list {
			t.Errorf("%s moved the viewport: got %v, want %v", variant, got, list)
		}
		img := r.Image()
		x, y := int(row.Bounds.X), int(row.Bounds.Center().Y)
		for _, sample := range []struct {
			x     int
			token string
		}{{x + 1, "state.attn"}, {x + 5, "surface.cursor.read"}, {int(list.X) - 6, "surface.read"}} {
			if got, want := img.RGBAAt(sample.x, y), catalogueRGBA(variant.Color(sample.token)); got != want {
				t.Errorf("%s pixel at (%d,%d) = %v, want %s (%v)", variant, sample.x, y, got, sample.token, want)
			}
		}
	}

	if row := pin(tokens); !row.Offscreen {
		t.Errorf("previous pin must be outside the scrolled viewport before k: %v", row.Bounds)
	}
	r.press(ui.KeyK)
	if row := pin(tokens); !row.Selected || row.Bounds != convBounds(t, r.Tester, row.Name) {
		t.Errorf("k did not select and fully reveal the previous pin: %+v", row)
	}
	r.press(ui.KeyEnter)
	if route := r.app.Route(); route.Kind != RouteChart || route.Project != "render-core" || route.Metric != "pi.ai.tokens" {
		t.Fatalf("Enter did not open the newly revealed pin: %+v", route)
	}
}

func TestMetricsListSearchRepeatsInBothDirections(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 900, Ember)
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
	r := mountMetricDemo(t, server, epoch, 900, Ember)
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
	next := mountMetricDemo(t, server, epoch, 900, Ember)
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
	r := mountMetricDemo(t, server, epoch, 900, Ember)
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

func TestMetricsRoutePublishesOnlyOutsideViewEvaluation(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 1280, Ember)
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

func TestMetricsBoardHideBoundary(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	r := mountMetricDemo(t, server, epoch, 800, Ember)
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
			r := mountMetricDemo(t, server, epoch, tc.w, tc.variant)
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
	r := mountMetricDemo(t, server, epoch, 900, Ember)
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
	pins, err := readMetricPins(server.MetricsFile())
	shown := pins.Visible("")
	if err != nil || len(shown) != 1 || shown[0].Filter("kind").Text != "kept\u200bvalue" || shown[0].By != "attr\u202e" {
		t.Fatalf("unpin/undo changed the cut: %+v (%v)", pins, err)
	}
}

func TestFT10MetricsVisibleDemoRefresh(t *testing.T) {
	server, epoch := metricDemoProfile(t)
	if err := server.Write(local.Metrics, []byte(`{"pins":[{"project":"render-core","metric":"pi.ai.cost","range":"1h"}],"unpinned":null}`)); err != nil {
		t.Fatal(err)
	}
	r := mountMetricDemo(t, server, epoch, 900, Ember)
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
