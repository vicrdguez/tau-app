package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

func TestPhoneHome(t *testing.T) {
	for _, size := range []struct{ w, h float32 }{{320, 640}, {390, 780}} {
		t.Run(fmt.Sprint(size.w), func(t *testing.T) {
			o := demoOptions(t)
			p := mountPhone(t, o, size.w, size.h)
			defer func() { p.Close() }()
			visible(t, p, "Needs you", "Review the design", "Resolve forecast", "render-core", "Event log retention")
			snapshot(t, p, fmt.Sprintf("%g-home-ink", size.w))

			tap(t, p, "Review the design, render-core #3")
			visible(t, p, "render-core · w1:3:design#2")
			p.Key(0, ui.KeyBack)
			visible(t, p, "Needs you")

			tap(t, p, "Switch project")
			tap(t, p, "notes-cli")
			visible(t, p, "Review the design", "Resolve forecast", "notes-cli", "Write a migration test")
			if p.HasText("Event log retention") {
				t.Fatal("previous project's conversations still shown")
			}
			tap(t, p, "Switch project")
			tap(t, p, "forecasts")
			visible(t, p, "What changed in pi-durable", "Review the design", "Resolve forecast")
			tap(t, p, "Conversation forecasts #3")
			visible(t, p, "forecasts · #3")
			tap(t, p, "Back")
			p.Close()

			p = mountPhone(t, o, size.w, size.h)
			visible(t, p, "forecasts", "What changed in pi-durable", "Needs you")
			p.SetInsets(26, 8, 250, 10) // simulated keyboard covering the bottom
			cta := target(t, p, "New conversation")
			if cta.Y+cta.H > size.h-250 || cta.Y < 26 {
				t.Fatalf("fixed New conversation under system UI: %v", cta)
			}
			tap(t, p, "New conversation")
			visible(t, p, "Project: forecasts")
			p.Key(0, ui.KeyEscape)
			visible(t, p, "Needs you")
		})
	}
}

func TestPhoneHomeReadFailures(t *testing.T) {
	const (
		projectsFailed  = "Couldn't load projects."
		convsFailed     = "Couldn't load conversations. Asking again soon."
		waitingProjects = "Waiting for projects…"
		waitingConvs    = "Waiting for conversations…"
		emptyProjects   = "No projects on this server yet."
		emptyConvs      = "No conversations in this project yet."
		refusal         = `{"refused":{"code":"storage_failed","message":"internal server detail"}}`
		empty           = `{"result":{"items":[]}}`
	)
	answer := func(t *testing.T, p *ui.Tester, replies chan string, body string) {
		t.Helper()
		awaitPhone(t, p, func() bool {
			select {
			case replies <- body:
				return true
			default:
				return false
			}
		})
	}
	t.Run("projects", func(t *testing.T) {
		replies := make(chan string)
		s := servePhoneAnswers(t)
		s.listReplies.Store(map[string]chan string{"/v1/projects": replies})
		activity := newPhoneActivity()
		p := s.mount(t, activity, 320)
		visible(t, p, waitingProjects, answerTitle)
		answer(t, p, replies, refusal)
		awaitPhone(t, p, func() bool { return p.HasExactText(projectsFailed) })
		phoneHistoryAbsent(t, p, waitingProjects, emptyProjects, "internal server detail", convsFailed)

		// A live inbox update and decision read still work with no projects.
		s.frames <- answerInboxAbsent
		awaitPhone(t, p, func() bool { return p.HasExactText("No requests need you right now.") })
		s.frames <- answerInbox
		awaitPhone(t, p, func() bool { return p.HasExactText(answerTitle) })
		answerReader(t, p)
		p.Key(0, ui.KeyBack)
		insidePhone(t, target(t, p, "Retry projects"), 320, 640, 24)
		tap(t, p, "Retry projects")
		answer(t, p, replies, `{"result":{"items":[{"project":"render-core"},{"project":"notes-cli"}]}}`)
		awaitPhone(t, p, func() bool { return p.HasExactText("render-core") && !p.HasExactText(projectsFailed) })

		// Reconnect uses the same catalogue read, this time with cached projects.
		activity.setFocused(false)
		p.Frame()
		activity.setFocused(true)
		answer(t, p, replies, refusal)
		awaitPhone(t, p, func() bool { return p.HasExactText("Connected") && p.HasExactText(projectsFailed) })
		tap(t, p, "Switch project")
		tap(t, p, "notes-cli")
		visible(t, p, "notes-cli", projectsFailed)
		phoneHistoryAbsent(t, p, waitingProjects, emptyProjects)

		activity.setFocused(false)
		p.Frame()
		visible(t, p, "Paused")
		phoneHistoryAbsent(t, p, "Retry projects")
		activity.setFocused(true)
		awaitPhone(t, p, func() bool { return p.HasExactText("Connected") })
		s.frames <- `{"end":{"reason":"revoked"}}`
		awaitPhone(t, p, func() bool { return p.HasExactText("Access revoked") })
		visible(t, p, "Re-pair ›", "notes-cli")
		phoneHistoryAbsent(t, p, projectsFailed, waitingProjects, emptyProjects, "Retry projects")
	})
	t.Run("conversations", func(t *testing.T) {
		replies := make(chan string)
		s := servePhoneAnswers(t)
		s.listReplies.Store(map[string]chan string{"/v1/conversations": replies})
		p := s.mount(t, newPhoneActivity(), 320)
		awaitPhone(t, p, func() bool { return p.HasExactText(waitingConvs) })
		answer(t, p, replies, refusal)
		awaitPhone(t, p, func() bool { return p.HasExactText(convsFailed) })
		phoneHistoryAbsent(t, p, waitingConvs, emptyConvs, projectsFailed, "Retry projects", "internal server detail")

		p.Advance(10 * time.Second) // the existing conversation poll, without a tap
		answer(t, p, replies, `{"result":{"items":[{"conversation":7,"name":"Cached conversation"}]}}`)
		awaitPhone(t, p, func() bool { return p.HasExactText("Cached conversation") })
		phoneHistoryAbsent(t, p, convsFailed, emptyConvs)
		p.Advance(10 * time.Second)
		answer(t, p, replies, refusal)
		awaitPhone(t, p, func() bool { return p.HasExactText(convsFailed) })
		visible(t, p, "Cached conversation", answerTitle)
		target(t, p, "Conversation render-core #7")
		phoneHistoryAbsent(t, p, waitingConvs, emptyConvs)
		p.Advance(10 * time.Second)
		answer(t, p, replies, empty)
		awaitPhone(t, p, func() bool { return p.HasExactText(emptyConvs) })
		phoneHistoryAbsent(t, p, convsFailed, "Cached conversation")
	})
}

func TestPhoneHomeActivityFreshness(t *testing.T) {
	const (
		staleProjects = "Showing last received projects."
		staleConvs    = "Conversations aren't up to date."
		emptyConvs    = "No conversations in this project yet."
		projectList   = `{"result":{"items":[{"project":"alpha"},{"project":"forecasts"}]}}`
	)
	h := serveWorkPhone(t, true)
	p := h.mount(t, 390, 780)
	awaitPhone(t, p, func() bool {
		return h.model.ProjectsCurrent() && h.model.ConversationsCurrent("alpha") && h.model.ConversationsCurrent("forecasts")
	})
	visible(t, p, "First chat")
	phoneHistoryAbsent(t, p, staleProjects, staleConvs)
	tap(t, p, "Switch project")
	tap(t, p, "forecasts")
	visible(t, p, emptyConvs)

	// A new epoch invalidates the directory and both lists, but keeps the last
	// complete data. Hold the real HTTP replies until both views are checked.
	h.holdLists.Store(true)
	h.activity <- `{"ops":[["r",{"epoch":"restarted","stamps":{"alpha":"1","forecasts":"1"}}]]}`
	projects := workTake(t, p, h.projects, "projects")
	first := workTake(t, p, h.convLists, "conversations")
	second := workTake(t, p, h.convLists, "conversations")
	if first.body == second.body {
		t.Fatalf("expected one read for each project, got %s twice", first.body)
	}
	visible(t, p, staleProjects, staleConvs)
	phoneHistoryAbsent(t, p, emptyConvs)
	tap(t, p, "Switch project")
	visible(t, p, staleProjects, "alpha", "forecasts")
	tap(t, p, "alpha")
	visible(t, p, "First chat", staleConvs)
	target(t, p, "Conversation alpha #7")
	tap(t, p, "New conversation")
	tap(t, p, "Select start project")
	visible(t, p, staleProjects, "forecasts")
	tap(t, p, "Close")
	tap(t, p, "Back")

	projects.reply <- projectList
	for _, read := range []workWire{first, second} {
		read.reply <- `{"result":{"items":[]}}`
	}
	awaitPhone(t, p, func() bool { return p.HasExactText(emptyConvs) && !p.HasExactText(staleProjects) })
	phoneHistoryAbsent(t, p, "First chat", staleConvs)
}

func TestPhoneFixedActionWhileScrolling(t *testing.T) {
	p := mountPhone(t, demoOptions(t), 320, 640)
	defer p.Close()
	footer := target(t, p, "New conversation")
	project := target(t, p, "Switch project")
	from := ui.Point{X: 160, Y: footer.Y - 24}
	to := ui.Point{X: 160, Y: from.Y - 200}
	p.FingerDown(from)
	p.FingerMove(to)
	p.FingerUp(to)
	p.Frame()
	if after := target(t, p, "Switch project"); after.Y >= project.Y {
		t.Fatalf("home content didn't scroll: before %v, after %v", project, after)
	}
	if after := target(t, p, "New conversation"); after != footer {
		t.Fatalf("New conversation scrolled: before %v, after %v", footer, after)
	}
}

func TestPhoneThemesApplyAndReload(t *testing.T) {
	choices := []struct {
		name      string
		bg, brand color.RGBA
	}{
		{"tau-paper", color.RGBA{0xed, 0xea, 0xe6, 255}, color.RGBA{0x29, 0x3b, 0x3c, 255}},
		{"ember", color.RGBA{0x15, 0x14, 0x12, 255}, color.RGBA{0xe0, 0x80, 0x60, 255}},
		{"ember-soft", color.RGBA{0x1c, 0x1b, 0x19, 255}, color.RGBA{0xe0, 0x80, 0x60, 255}},
		{"ember-light", color.RGBA{0xf0, 0xe8, 0xd8, 255}, color.RGBA{0xaf, 0x48, 0x2e, 255}},
		{"tau-ink", color.RGBA{0x1e, 0x28, 0x29, 255}, color.RGBA{0xe6, 0xe2, 0xdc, 255}},
	}
	for _, w := range []float32{320, 390} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			o := demoOptions(t)
			p := mountPhone(t, o, w, 680)
			defer func() { p.Close() }()
			canvasColor(t, p, choices[4].bg) // Fresh phone uses Ink, not the demo's desktop setting.
			for _, choice := range choices {
				tap(t, p, "Theme")
				for _, option := range choices {
					r := target(t, p, option.name)
					if r.X < 10 || r.X+r.W > w-8 || r.Y < 26 || r.Y+r.H > 680-24 {
						t.Fatalf("theme choice outside safe area: %s at %v", option.name, r)
					}
				}
				if choice.name == "tau-paper" {
					snapshot(t, p, fmt.Sprintf("%g-theme-picker", w))
				}
				tap(t, p, choice.name)
				visible(t, p, "Needs you")
				scene := canvasColor(t, p, choice.bg)
				wordmarkColor(t, p, scene, choice.brand)
				switch choice.name {
				case "tau-paper":
					snapshot(t, p, fmt.Sprintf("%g-home-paper", w))
				case "ember":
					snapshot(t, p, fmt.Sprintf("%g-home-ember", w))
				}
				p.Close()
				p = mountPhone(t, o, w, 680)
				canvasColor(t, p, choice.bg)
			}
			tap(t, p, "Theme")
			p.Key(0, ui.KeyBack)
			if p.HasText("ember-soft") {
				t.Fatal("system Back did not dismiss theme picker")
			}
		})
	}
}

func TestPhoneSettingsSaveFailure(t *testing.T) {
	o := demoOptions(t)
	p := mountPhone(t, o, 390, 780)
	defer p.Close()
	// Simulate a profile whose settings cannot be edited at either scalar path.
	for _, key := range []string{"theme", "last_project"} {
		setPhoneSetting(t, o.Profile, []string{key}, nil)
		setPhoneSetting(t, o.Profile, []string{key, "conflict"}, true)
	}
	tap(t, p, "Theme")
	tap(t, p, "tau-paper")
	visible(t, p, "Couldn't save theme")
	p.Key(0, ui.KeyBack)
	canvasColor(t, p, color.RGBA{0x1e, 0x28, 0x29, 255})
	tap(t, p, "Switch project")
	tap(t, p, "forecasts")
	visible(t, p, "Couldn't save project")
	p.Key(0, ui.KeyBack)
	visible(t, p, "Event log retention")
}

func TestPhoneConnectionError(t *testing.T) {
	o := demoOptions(t)
	o.Dial = func(env client.Env) *client.Client { return client.Demo([]byte("broken fixture"), env) }
	p := mountPhone(t, o, 320, 640)
	defer p.Close()
	visible(t, p, "Couldn't connect")
	if p.HasText("No requests need you") {
		t.Fatal("showed an empty inbox without a successful read")
	}
}

func demoOptions(t *testing.T) appOptions {
	t.Helper()
	o, err := newDemo()
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func setPhoneSetting(t *testing.T, p local.Profile, path []string, value any) {
	t.Helper()
	if err := p.EditSetting(path, value); err != nil {
		t.Fatal(err)
	}
}

// mountPhone and tap drive the same mount as the host, with virtual time and
// actual touch input. Reuse appOptions to simulate reopening one phone profile.
func mountPhone(t *testing.T, o appOptions, w, h float32) *ui.Tester {
	t.Helper()
	p := ui.NewTester(func() { mount(o) }, w, h)
	p.SetInsets(26, 8, 24, 10)
	p.Advance(160 * time.Millisecond)
	t.Cleanup(func() {
		if got := p.Untracked(); len(got) != 0 {
			t.Errorf("untracked reactive reads: %v", got)
		}
		if got := p.StoreWrites(); len(got) != 0 {
			t.Errorf("store writes during render: %v", got)
		}
	})
	return p
}

func target(t *testing.T, p *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := p.Find(label)
	if !ok {
		t.Fatalf("missing touch target %q; text: %v", label, p.Texts())
	}
	return r
}

func tap(t *testing.T, p *ui.Tester, label string) {
	t.Helper()
	r := target(t, p, label)
	if r.W < 44 || r.H < 44 {
		t.Fatalf("touch target %q too small: %v", label, r)
	}
	pt := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	p.FingerDown(pt)
	p.FingerUp(pt)
	p.Frame()
}

func visible(t *testing.T, p *ui.Tester, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !p.HasText(text) {
			t.Errorf("missing %q; text: %v", text, p.Texts())
		}
	}
}

func canvasColor(t *testing.T, p *ui.Tester, want color.RGBA) *image.RGBA {
	t.Helper()
	scene := p.Image()
	if got := scene.RGBAAt(2, 2); got != want {
		t.Errorf("rendered canvas = %v, want %v", got, want)
	}
	return scene
}

func wordmarkColor(t *testing.T, p *ui.Tester, scene *image.RGBA, want color.RGBA) {
	t.Helper()
	r := target(t, p, "Tau")
	// The first letter is coral in the Ember variants, while Ink and Paper
	// tint the whole wordmark with the foreground. Sample the first letter.
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W/3); x++ {
			if scene.RGBAAt(x, y) == want {
				return
			}
		}
	}
	t.Errorf("wordmark has no pixels of expected color %v in %v", want, r)
}

func snapshot(t *testing.T, p *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("TAU_PHONE_RENDERS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, p.Image())
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
}
