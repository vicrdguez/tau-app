package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/local"
)

// Mount the whole paired desktop, not a populated projection or cursor
// fixture. Only blank model slots request data without input or Peek; change
// heads keep counts, and a narrow/blurred/unmounted Home stops delayed work.
func TestDesktopHomeModelsWithoutPeek(t *testing.T) {
	opens := make(chan int, 32)
	closed := make(chan int, 32)
	held := make(chan struct{}, 32)
	const token = "home-model-loopback-token"
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		sse := func(frame string) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", frame)
			w.(http.Flusher).Flush()
		}
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","projects","conversations","open"]}}`)
		case "/v1/inbox":
			sse(`{"ops":[["r",{}]]}`)
			<-r.Context().Done()
		case "/v1/projects":
			fmt.Fprint(w, `{"result":{"items":[{"project":"work"}]}}`)
		case "/v1/conversations":
			fmt.Fprint(w, `{"result":{"items":[
				{"conversation":1,"state":"running","name":"Independent work"},
				{"conversation":2,"state":"running","name":"Running member","owner":{"conversationId":4,"taskId":8}},
				{"conversation":3,"state":"running","name":"Awaiting facts"},
				{"conversation":4,"state":"running","name":"Whole change"},
				{"conversation":5,"state":"running","name":"Assigned work","model":"provider/assigned-model"}
			]}}`)
		case "/v1/open":
			var b struct {
				Project           string
				Conversation      int
				InitialEntryLimit json.RawMessage `json:"initialEntryLimit"`
				After             json.RawMessage `json:"after"`
			}
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Project != "work" ||
				r.Header.Get("Authorization") != "Bearer "+token {
				t.Errorf("not an authenticated status request: %+v (%v)", b, err)
			}
			if string(b.InitialEntryLimit) != "0" || b.After != nil {
				t.Errorf("model probe for %d: want explicit initialEntryLimit:0 and no after; got initialEntryLimit=%q after=%q",
					b.Conversation, string(b.InitialEntryLimit), string(b.After))
			}
			if b.Conversation == 5 {
				t.Error("Home opened a row with a model already in the list")
			}
			opens <- b.Conversation
			if b.Conversation == 3 {
				held <- struct{}{}
				<-r.Context().Done()
				closed <- b.Conversation
				return
			}
			model := map[int]string{1: "standalone-model", 2: "member-model", 4: "head-model"}[b.Conversation]
			sse(fmt.Sprintf(`{"ops":[["r",{"conversation":{"id":%d},"before":80,"entries":[],"docs":{"pi.live":{"run":{"taskId":9}},"pi.agent":{"model":{"provider":"provider","modelId":%q}}}}]]}`, b.Conversation, model))
			<-r.Context().Done()
		case "/v1/history":
			t.Error("named Home rows requested transcript history")
			fallthrough
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		}
	}))
	t.Cleanup(host.Close)
	tt, a := mountDesktopHomeModels(t, host.URL, token)
	seen := false
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("Home texts: %v; recorded open count: %d", tt.Texts(), len(opens))
		}
	})
	waitRoot(t, tt, "untouched Home did not paint the probed and listed models and request the delayed row", func() bool {
		select {
		case <-held:
			seen = true
		default:
		}
		return seen && tt.HasExactText("standalone-model") && tt.HasExactText("member-model") &&
			tt.HasExactText("Assigned work") && tt.HasExactText("assigned-model")
	})
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Peek"); ok || tt.HasExactText("head-model") ||
		!tt.HasText("2 of 2 running") {
		t.Fatalf("models changed Peek or replaced a grouped count: %v", tt.Texts())
	}
	a.FocusSidebar()
	tt.Advance(100 * time.Millisecond)
	if a.Focus() != SidebarRegion || !tt.HasExactText("standalone-model") || !tt.HasExactText("member-model") || len(closed) != 0 {
		t.Fatal("moving the key focus to the sidebar withdrew visible Home demand")
	}
	a.FocusStage()
	var refs []int
	for len(opens) > 0 {
		refs = append(refs, <-opens)
	}
	slices.Sort(refs)
	if !slices.Equal(refs, []int{1, 2, 3}) {
		t.Fatal("expected exactly the visible individual requests:", refs)
	}

	cancelled := func(why string) {
		t.Helper()
		waitRoot(t, tt, why, func() bool { return len(closed) > 0 })
		if id := <-closed; id != 3 {
			t.Fatal(id)
		}
	}
	started := func() {
		t.Helper()
		waitRoot(t, tt, "visible delayed row was not requested again", func() bool { return len(held) > 0 })
		<-held
	}
	tt.Resize(350, 800)
	cancelled("narrow Home retained an invisible model request")
	if strings.Contains(strings.Join(tt.Texts(), " "), "member-model") {
		t.Fatal("model displaced the label at narrow width")
	}
	tt.Resize(980, 800)
	started()
	tt.SetWindowActive(false)
	cancelled("blur did not cancel Home demand")
	tt.SetWindowActive(true)
	started()
	a.Show(Route{Kind: RouteConversations})
	cancelled("navigation away did not cancel Home demand")
}

// A long virtualized list must cancel opens for rows that scroll out, and
// let newly visible rows use the budget before waiting for the next poll.
func TestDesktopHomeModelsFollowScroll(t *testing.T) {
	const token = "scroll-loopback-token"
	opened, cancelled := make(chan int, 65), make(chan int, 65)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		switch r.URL.Path {
		case "/v1/":
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","projects","conversations","open"]}}`)
		case "/v1/inbox":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"ops\":[[\"r\",{}]]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/v1/projects":
			fmt.Fprint(w, `{"result":{"items":[{"project":"work"}]}}`)
		case "/v1/conversations":
			var rows []string
			for i := 1; i <= 65; i++ {
				rows = append(rows, fmt.Sprintf(`{"conversation":%d,"name":"Work %d","state":"running"}`, i, i))
			}
			fmt.Fprint(w, `{"result":{"items":[`+strings.Join(rows, ",")+`]}}`)
		case "/v1/open":
			var b struct{ Conversation int }
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
				t.Error(err)
				return
			}
			opened <- b.Conversation
			<-r.Context().Done()
			cancelled <- b.Conversation
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		}
	}))
	t.Cleanup(host.Close)
	tt, _ := mountDesktopHomeModels(t, host.URL, token)
	waitRoot(t, tt, "no probe batch for the top of Home", func() bool { return len(opened) >= 3 })
	first := []int{<-opened, <-opened, <-opened}
	slices.Sort(first)
	if !slices.Equal(first, []int{63, 64, 65}) {
		t.Fatalf("first requests outside the initial viewport: %v", first)
	}
	list := convBounds(t, tt, "Home list")
	tt.Scroll(ui.Point{X: list.X + list.W/2, Y: list.Y + list.H/2}, 0, 2800)
	left, entered := make(map[int]bool), false
	waitRoot(t, tt, "scroll did not replace obsolete probe demand", func() bool {
		for len(cancelled) > 0 {
			left[<-cancelled] = true
		}
		for len(opened) > 0 {
			if id := <-opened; id < 25 {
				entered = true
			}
		}
		return left[63] && left[64] && left[65] && entered
	})
}

func mountDesktopHomeModels(t *testing.T, url, token string) (*ui.Tester, *App) {
	t.Helper()
	profile := local.Memory()
	if _, err := profile.Remember(url, "home-model-test", token); err != nil {
		t.Fatal(err)
	}
	var a *App
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: profile, ReduceMotion: true, Paired: func(s PairedSession) ShellOptions {
			o := workspaceMount(s)
			o.Initial = Route{Kind: RouteHome}
			bottom := o.BottomRight
			o.BottomRight = func(app *App) { a = app; bottom(app) }
			return o
		}})
	}, 980, 800)
	t.Cleanup(tt.Close)
	return tt, a
}
