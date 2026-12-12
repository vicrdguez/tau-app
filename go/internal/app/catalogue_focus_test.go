package app

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/go/internal/client"
	"tau/go/internal/keys"
)

func TestFT14MetricsCursorFollowsMountedFocus(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = Route{Kind: RouteMetrics} })
	tt.Advance(160 * time.Millisecond)
	workspacePress(tt, ui.KeyJ, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	coral := catalogueRGBA(Ember.Color("state.attn"))
	coralIn := func(b image.Rectangle) image.Rectangle {
		img := tt.Image()
		ink := image.Rectangle{}
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if img.RGBAAt(x, y) == coral {
					ink = ink.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		return ink
	}
	plot := func(want bool) {
		t.Helper()
		b := catalogueRect(convBounds(t, tt, "Metric plot"))
		ink := coralIn(b)
		if want && ink.Dy() != 2 {
			t.Errorf("plot with keys must paint only a 2 DIP bar below the selected strip; ink %+v in %+v", ink, b)
		}
		if !want && !ink.Empty() {
			t.Errorf("unfocused plot painted coral at %+v", ink)
		}
	}
	plot(true)
	tt.Key(ui.Ctrl, ui.KeyH)
	plot(false)
	tt.Key(ui.Ctrl, ui.KeyL)
	plot(true)
	workspacePress(tt, ui.KeySpace, ui.KeyM, ui.KeyR)
	workspaceText(t, tt, "COMMAND")
	plot(false)
	tt.Key(0, ui.KeyEscape)
	workspacePress(tt, ui.KeySpace, ui.KeyM, ui.KeyG)
	tt.Type("model")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(80 * time.Millisecond)
	workspaceText(t, tt, "one strip per model")
	strip := func() ui.AccessInfo {
		t.Helper()
		chart := catalogueRect(convBounds(t, tt, "Chart"))
		var selected []ui.AccessInfo
		strips := 0
		for _, row := range tt.AccessAll() {
			b := catalogueRect(row.Bounds)
			if row.Role != ui.RoleListItem || b.Empty() || !b.In(chart) {
				continue
			}
			strips++
			if row.Selected {
				selected = append(selected, row)
			}
		}
		ink := coralIn(chart)
		if strips < 2 || len(selected) != 1 || ink.Dy() != 2 || !ink.In(catalogueRect(selected[0].Bounds)) {
			t.Fatalf("coral paint %+v not confined to one selected strip (%d strips, selected %v)", ink, strips, selected)
		}
		base := image.Rect(ink.Min.X-100, ink.Min.Y-2, ink.Min.X, ink.Min.Y-1)
		if got := matchingPixels(tt.Image(), base, catalogueRGBA(Ember.Color("border.strong"))); got < 80 {
			t.Errorf("selected strip's zero line is not 2 DIPs above the cursor: %d line pixels", got)
		}
		return selected[0]
	}
	before := strip()
	tt.Key(0, ui.KeyJ)
	if after := strip(); before.Name == after.Name {
		t.Fatal("selected strip and its coral band did not move together")
	}
}

func TestFK9HomeSidebarAndPickerGiveTheCursorToOneRegion(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = Route{Kind: RouteHome} })
	tt.Advance(160 * time.Millisecond)
	const first = "Review the design · render-core · #3 · #2 · w1:3:design"
	coral := catalogueRGBA(Ember.Color("state.attn"))
	ink := func(b image.Rectangle) int { return matchingPixels(tt.Image(), b, coral) }
	head := func() image.Rectangle {
		r := catalogueRect(convBounds(t, tt, first))
		// The first 8 px are inside the head, before the diamond or text.
		return image.Rect(r.Min.X+2, r.Min.Y+5, r.Min.X+8, r.Min.Y+20)
	}
	home, ok := tt.AccessByRole(ui.RoleButton, "Home")
	if !ok {
		t.Fatal("sidebar Home button is missing")
	}
	sidebar := catalogueRect(convBounds(t, tt, "Sidebar"))
	sidebarRow := catalogueRect(home.Bounds)
	// The reference band starts 8 DIP into the sidebar and has a 2 DIP
	// rail. Use the actual Home button for the row's vertical extent.
	sidebarEdge := image.Rect(sidebar.Min.X, sidebarRow.Min.Y, sidebarRow.Min.X, sidebarRow.Max.Y)
	rail := image.Rect(sidebar.Min.X+8, sidebarRow.Min.Y, sidebar.Min.X+10, sidebarRow.Max.Y)
	if rail.Empty() || !rail.In(sidebarEdge) {
		t.Fatalf("Home rail %v is not in the sidebar row gutter %v", rail, sidebarEdge)
	}
	if stage, side := ink(head()), ink(sidebarEdge); stage == 0 || side != 0 {
		t.Errorf("Home starts with only its solid stage cursor: stage=%d sidebar=%d (%+v, %+v)", stage, side, head(), sidebarEdge)
	}
	tt.Key(ui.Ctrl, ui.KeyH)
	wantRail := rail.Dx() * rail.Dy()
	if stage, side, onRail := ink(head()), ink(sidebarEdge), ink(rail); stage != 0 || side != wantRail || onRail != wantRail {
		t.Errorf("Ctrl-H must transfer the coral cursor to the sidebar rail %v: stage=%d sidebar=%d rail=%d, want %d rail pixels and none outside it", rail, stage, side, onRail, wantRail)
	}
	tt.Key(ui.Ctrl, ui.KeyL)
	workspacePress(tt, ui.KeySpace, ui.KeyO, ui.KeyS)
	workspaceText(t, tt, "SERVER")
	if stage, side := ink(head()), ink(sidebarEdge); stage != 0 || side != 0 {
		t.Errorf("Server float has no selection; both other regions must be neutral: stage=%d sidebar=%d", stage, side)
	}
	tt.Key(0, ui.KeyEscape)
	workspacePress(tt, ui.KeySpace, ui.KeyPeriod)
	workspaceText(t, tt, "COMMAND")
	if stage, side := ink(head()), ink(sidebarEdge); stage != 0 || side != 0 {
		t.Errorf("picker left another region's cursor coral: stage=%d sidebar=%d", stage, side)
	}
}

// Exercise the printed Start invitations in the mode observed on the
// bottom bar, without consulting a chip's self-reported scope.
func TestFK3MountedStartInsertInvitationsResolve(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, nil)
	tt.Advance(160 * time.Millisecond)
	const prompt = "What do you want to work on?"
	if !tt.Focused(prompt) || !tt.HasExactText("INSERT") {
		t.Fatalf("Start did not paint Insert and focus its native field: %q", tt.Texts())
	}
	km, problems, err := keys.Load(design.Keymap, nil)
	if err != nil || len(problems) != 0 {
		t.Fatalf("parse production keymap: %v %v", err, problems)
	}
	for _, tc := range []struct {
		key    string
		cmd    keys.CommandID
		mod    ui.Modifiers
		code   ui.Key
		picker string
	}{
		{"<M-p>", "start.project", ui.Alt, ui.KeyP, "Filter projects"},
		{"<M-w>", "start.workflow", ui.Alt, ui.KeyW, "Filter choices"},
	} {
		seq, err := keys.Parse(tc.key)
		if err != nil || len(seq) != 1 {
			t.Fatalf("invalid test chord %s: %v", tc.key, err)
		}
		glyph := keys.Display(seq)
		if !tt.HasExactText(glyph) {
			t.Fatalf("missing %s while Start Insert has the keys: %q", glyph, tt.Texts())
		}
		var r keys.Resolver
		if got := r.Press(km, keys.Start, keys.Insert, seq[0], false, time.Time{}); got.Run.Command != tc.cmd {
			t.Errorf("Start Insert %s resolves to %v, not %s", glyph, got, tc.cmd)
		}
		tt.Key(tc.mod, tc.code)
		if !tt.HasExactText("COMMAND") || !tt.Focused(tc.picker) {
			t.Errorf("printed %s did not hand focus to %q: %q", glyph, tc.picker, tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		if !tt.HasExactText("INSERT") || !tt.Focused(prompt) {
			t.Fatal("closing picker did not restore Start Insert")
		}
	}
	if !tt.HasExactText("⌘⏎") {
		t.Fatal("Start Insert did not paint the send chord")
	}
	assertCatalogueKey(t, km, keys.Start, keys.Insert, "<D-CR>", "start.send")
	tt.Type("two")
	tt.Key(0, ui.KeyEnter)
	tt.Type("lines")
	field, ok := tt.AccessByRole(ui.RoleTextField, prompt)
	if !ok || field.Value != "two\nlines" {
		t.Fatalf("bare Return did not leave a draft with a newline: %+v", field)
	}
}

func assertCatalogueKey(t *testing.T, km *keys.Map, context keys.Context, mode keys.Mode, chord string, want keys.CommandID) {
	t.Helper()
	seq, err := keys.Parse(chord)
	if err != nil {
		t.Fatal(err)
	}
	var rr keys.Resolver
	var got keys.Result
	for _, key := range seq {
		got = rr.Press(km, context, mode, key, false, time.Time{})
	}
	if want == "" && got.Kind != keys.Builtin || want != "" && (got.Kind != keys.Command || got.Run.Command != want) {
		t.Errorf("painted %s in %s/%s resolves to %+v, want %q (empty means builtin)", chord, context, mode, got, want)
	}
}

func TestFK3MountedComposerUsesInsertBuiltinsAndCommands(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) {
		o.Initial = Route{Kind: RouteConversation, Conversation: convFixtureRunning}
	})
	tt.Advance(160 * time.Millisecond)
	tt.Key(0, ui.KeyI)
	if !tt.HasExactText("INSERT") || !tt.Focused("Composer") {
		t.Fatal("conversation didn't put the Composer in Insert")
	}
	km, problems, err := keys.Load(design.Keymap, nil)
	if err != nil || len(problems) != 0 {
		t.Fatalf("parse production keymap: %v %v", err, problems)
	}
	for _, key := range []struct {
		glyph, chord string
		command      keys.CommandID
	}{
		{"⌘⏎", "<D-CR>", "composer.send"},
		{"⌥⏎", "<M-CR>", "composer.followup"},
		{"Esc  jk  leave Insert", "<Esc>", ""},
	} {
		convBounds(t, tt, key.glyph)
		assertCatalogueKey(t, km, keys.Composer, keys.Insert, key.chord, key.command)
	}
	// jk belongs to the editor's timed InsertEscape, not its regular
	// Resolver table. Send text events with the two physical keydowns.
	editorTypeKey(tt, 0, ui.KeyJ, "j", false)
	tt.Advance(80 * time.Millisecond)
	editorTypeKey(tt, 0, ui.KeyK, "k", false)
	if !tt.HasExactText("NORMAL") || !tt.Focused("Composer") {
		t.Fatal("the printed jk builtin failed to return to Composer Normal")
	}
}

func TestFK3FK12MountedBindInvitationsFollowFocus(t *testing.T) {
	tt := catalogueMount(t, design.Fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = Route{Kind: RouteHome} })
	tt.Advance(160 * time.Millisecond)
	workspacePress(tt, ui.KeySpace, ui.KeyP, ui.KeyB)
	tt.Advance(80 * time.Millisecond)
	km, problems, err := keys.Load(design.Keymap, nil)
	if err != nil || len(problems) != 0 {
		t.Fatalf("parse production keymap: %v %v", err, problems)
	}
	check := func(action, glyph, chord string, mode keys.Mode) {
		t.Helper()
		n, ok := tt.AccessByRole(ui.RoleButton, action)
		if !ok || n.Disabled {
			t.Fatalf("missing or inert Bind invitation: %q (found=%v, button=%+v)", action, ok, n)
		}
		b := convBounds(t, tt, glyph)
		if b.X < n.Bounds.X || b.Y < n.Bounds.Y || b.X+b.W > n.Bounds.X+n.Bounds.W+0.01 || b.Y+b.H > n.Bounds.Y+n.Bounds.H+0.01 {
			t.Fatalf("glyph %q at %+v is not within Bind invitation %q at %+v", glyph, b, action, n.Bounds)
		}
		assertCatalogueKey(t, km, keys.Bind, mode, chord, "bind.keys")
	}
	const name = "name"
	if !tt.HasExactText("INSERT") || !tt.Focused(name) {
		t.Fatalf("Bind didn't paint Insert with Name focused: %q", tt.Texts())
	}
	check("next", "Tab", "<Tab>", keys.Insert)
	check("Esc cancel", "Esc", "<Esc>", keys.Insert)
	tt.Type("catalogue-project")
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("working directory") {
		t.Fatal("printed Tab didn't move to the next field")
	}
	tt.Type("/srv/catalogue")
	tt.Key(0, ui.KeyTab)
	// Tester.Focused can also match a label whose ancestor is the
	// focused float host. Prove checklist ownership with Space below.
	if !tt.HasExactText("COMMAND") {
		t.Fatalf("Bind didn't paint a Command badge: %q", tt.Texts())
	}
	check("toggle", "␣", "<Space>", keys.CommandMode)
	check("bind", "⏎", "<CR>", keys.CommandMode)
	check("cancel", "Esc", "<Esc>", keys.CommandMode)
	tt.Key(0, ui.KeySpace)
	workspaceText(t, tt, "☑")
	tt.Key(0, ui.KeyEnter)
	workspaceText(t, tt, "Bind catalogue-project")
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyEscape)
	if tt.HasText("Bind a project") {
		t.Fatal("printed Escape didn't close the checklist")
	}
}
