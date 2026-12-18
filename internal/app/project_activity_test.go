package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

type activityTimelineRequest struct {
	Project client.ProjectID
	After   client.EntryID
	frame   chan string
	closed  chan struct{}
}

// Mount the real paired desktop and client. Hold list replies and first SSE
// frames separately, so a rendered receipt cannot stand in for stamp freshness.
func TestDesktopActivityDemandAndFreshness(t *testing.T) {
	const empty = `{"result":{"items":[]}}`
	activity := make(chan chan string, 4)
	timelines := make(chan activityTimelineRequest, 16)
	statusGate := make(chan struct{})
	directoryGate := make(chan struct{})
	var refresh, newProject, activityBroken atomic.Bool
	var latest atomic.Value
	stamp := func(value string) string {
		return fmt.Sprintf(`{"ops":[["r",{"epoch":"mount","stamps":{"orchard":%q,"north":"one"}}]]}`, value)
	}
	latest.Store(stamp("one"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		reply := func(s string) { fmt.Fprint(w, s) }
		frame := func(s string) {
			fmt.Fprintf(w, "data: %s\n\n", s)
			w.(http.Flusher).Flush()
		}
		sse := func() { w.Header().Set("Content-Type", "text/event-stream") }
		switch r.URL.Path {
		case "/v1/":
			reply(`{"refused":{"code":"unknown_call","message":"","calls":["projectActivity"]}}`)
		case "/v1/inbox":
			sse()
			frame(`{"ops":[["r",{}]]}`)
			<-r.Context().Done()
		case "/v1/projectActivity":
			sse()
			if activityBroken.Load() {
				frame(`{"end":{"reason":"failed"}}`)
				return
			}
			frame(latest.Load().(string))
			updates := make(chan string, 2)
			activity <- updates
			for {
				select {
				case s, ok := <-updates:
					if !ok {
						frame(`{"end":{"reason":"failed"}}`)
						return
					}
					frame(s)
				case <-r.Context().Done():
					return
				}
			}
		case "/v1/projects":
			rows := `{"project":"orchard","workdir":"/srv/orchard"},{"project":"north","workdir":"/srv/north"}`
			if newProject.Load() {
				select {
				case <-directoryGate:
					rows += `,{"project":"fresh"}`
				case <-r.Context().Done():
					return
				}
			}
			reply(`{"result":{"items":[` + rows + `]}}`)
		case "/v1/conversations":
			var req struct{ Project string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Project != "orchard" {
				reply(empty)
				return
			}
			if refresh.Load() {
				select {
				case <-statusGate:
					reply(empty)
				case <-r.Context().Done():
				}
				return
			}
			reply(`{"result":{"items":[{"conversation":17,"name":"Held work","state":"failed"},{"conversation":18,"name":"Running work","state":"running"}]}}`)
		case "/v1/timeline":
			req := activityTimelineRequest{frame: make(chan string, 1), closed: make(chan struct{})}
			_ = json.NewDecoder(r.Body).Decode(&req)
			defer close(req.closed)
			timelines <- req
			sse()
			select {
			case s := <-req.frame:
				frame(s)
				<-r.Context().Done()
			case <-r.Context().Done():
			}
		case "/v1/history":
			var req struct {
				Project      string
				Conversation int
				MaxEntryID   int `json:"maxEntryId"`
				Order        string
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Project == "orchard" && req.Conversation == 91 && req.MaxEntryID == 2 && req.Order == "descending" {
				reply(`{"result":{"items":[{"id":2,"conversationId":91,"kind":"workflow.event","data":{"text":"orchard history event","at":1,"conversation":17}}]}}`)
				return
			}
			reply(empty)
		case "/v1/open":
			sse()
			frame(`{"ops":[["r",{"conversation":{"id":17},"entries":[],"docs":{}}]]}`)
			<-r.Context().Done()
		default:
			reply(empty)
		}
	}))
	t.Cleanup(server.Close)
	profile := local.Memory()
	binding, err := profile.Remember(server.URL, "desktop-test", "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := binding.Write(local.Places, []byte(`{"timeline":{"filter":{"project":"orchard"}}}`)); err != nil {
		t.Fatal(err)
	}
	var a *App
	var session PairedSession
	var places *ListPlaces
	tt := ui.NewTester(func() {
		MountRoot(RootOptions{Profile: profile, ReduceMotion: true, Paired: func(s PairedSession) ShellOptions {
			session = s
			o := workspaceMount(s)
			places = o.Workspace.opts.Places
			bottom := o.BottomRight
			o.BottomRight = func(app *App) { a = app; bottom(app) }
			return o
		}})
	}, 1240, 900)
	t.Cleanup(tt.Close)
	pump := func(why string, done func() bool) {
		t.Helper()
		until := time.Now().Add(2 * time.Second)
		for !done() {
			if time.Now().After(until) {
				t.Fatalf("%s: %q", why, tt.Texts())
			}
			tt.Frame()
			time.Sleep(time.Millisecond)
		}
		tt.Frame()
	}
	wantText := func(s string) { t.Helper(); pump(s, func() bool { return tt.HasText(s) }) }
	wantTimeline := func(id client.ProjectID, after client.EntryID) activityTimelineRequest {
		t.Helper()
		var req activityTimelineRequest
		pump("timeline for "+string(id), func() bool {
			select {
			case req = <-timelines:
				return true
			default:
				return false
			}
		})
		if req.Project != id || req.After != after {
			t.Fatalf("timeline = %s after %d, want %s after %d", req.Project, req.After, id, after)
		}
		return req
	}
	closed := func(req activityTimelineRequest) bool {
		select {
		case <-req.closed:
			return true
		default:
			return false
		}
	}
	update := func(s string) {
		t.Helper()
		latest.Store(s)
		select {
		case updates := <-activity:
			activity <- updates
			updates <- s
		case <-time.After(time.Second):
			t.Fatal("missing activity stream")
		}
	}
	log := func(id int, kind, text string) string {
		return fmt.Sprintf(`{"ops":[["r",{"conversation":{"id":91},"before":%d,"entries":[{"id":%d,"conversationId":91,"kind":%q,"data":{"text":%q,"at":%d,"conversation":17}}],"docs":{}}]]}`, id-1, id, kind, text, places.now(a).UnixMilli())
	}
	emptyLog := `{"ops":[["r",{"conversation":{"id":91},"entries":[],"docs":{}}]]}`
	show := func(k RouteKind) { t.Helper(); a.Show(Route{Kind: k}); tt.Frame() }
	noTimeline := func() {
		t.Helper()
		select {
		case req := <-timelines:
			t.Fatalf("unused timeline requested for %s", req.Project)
		default:
		}
	}
	pump("global status without event demand", func() bool {
		if a == nil {
			return false
		}
		m := session.Model.Peek()
		return m.ConversationsCurrent("orchard") && m.FaultsCurrent("north")
	})
	noTimeline()
	workspaceText(t, tt, "× 1")
	a.global["open.server"](a, Run{})
	tt.Frame()
	workspaceText(t, tt, "Project activity")
	a.CloseFloat()
	show(RouteTimeline)
	orchard := wantTimeline("orchard", 0)
	if tt.HasText("No events in orchard") {
		t.Fatal("pending first frame reported an empty timeline")
	}
	noTimeline()

	// Find overlaps the filtered list and reaches the other project. Closing
	// Find cancels only north; the underlying Timeline still owns orchard.
	a.openFind(Run{})
	north := wantTimeline("north", 0)
	tt.Type("e:orchard")
	wantText("Results may be out of date")
	tt.Key(0, ui.KeyEscape)
	pump("closed Find released north", func() bool { return closed(north) })
	if closed(orchard) {
		t.Fatal("closing Find canceled the visible Timeline")
	}
	orchard.frame <- log(3, "workflow.event", "orchard event one")
	wantText("orchard event one")
	wantText("orchard history event") // Older still works without a live Timeline stream.
	cursor := a.Target(StageRegion)
	if cursor.Entry != 3 {
		t.Fatalf("Timeline did not land on the first event: %+v", cursor)
	}

	// A stamp update is not a new receipt. Keep the drawn row and cursor
	// while both the new status and event reads are still outstanding.
	m := session.Model.Peek()
	pr, _ := projectByID(m, "orchard")
	lastEvents, lastConversations := pr.Timeline.ReceivedAt, pr.ConversationsAt
	refresh.Store(true)
	update(stamp("two"))
	orchard = wantTimeline("orchard", 3)
	pump("stale Timeline header", func() bool { return tt.HasExactText("out of date") })
	workspaceText(t, tt, "orchard event one")
	workspaceText(t, tt, "× 1")
	m = session.Model.Peek()
	if a.Target(StageRegion) != cursor || m.EventsCurrent("orchard") {
		t.Fatal("unresolved refresh lost the drawn cursor or claimed freshness")
	}
	pr, _ = projectByID(session.Model.Peek(), "orchard")
	if pr.Timeline.ReceivedAt != lastEvents || pr.ConversationsAt != lastConversations {
		t.Fatal("stamp update changed a last receipt")
	}
	orchard.frame <- log(4, "review.event", "orchard event two")
	wantText("orchard event two")
	if a.Target(StageRegion) != cursor || tt.HasExactText("out of date") {
		t.Fatal("a current snapshot reordered the active cursor or looked stale", tt.Texts())
	}

	show(RouteHome)
	north = wantTimeline("north", 0)
	workspaceText(t, tt, "orchard event one")
	workspaceText(t, tt, "Held work")
	workspaceText(t, tt, "Failed 1")
	workspaceText(t, tt, "Running 1")
	if tt.HasText(noEvents) {
		t.Fatal("Home reported a current empty Activity during discovery")
	}
	a.openFind(Run{})
	tt.Frame()
	tt.Type("e:")
	wantText("orchard event two")
	tt.Key(0, ui.KeyDown) // keep the drawn choice while a new result arrives
	north.frame <- log(1, "workflow.event", "north-only event")
	wantText("north-only event")
	tt.Key(0, ui.KeyEscape)
	show(RouteConversations)
	workspaceText(t, tt, "Held work")
	workspaceText(t, tt, "out of date")
	workspaceText(t, tt, "review") // latest event supplies the held conversation's new extension
	a.Show(Route{Kind: RouteProject, Project: "orchard"})
	wantText("2 · 1 running · 1 failed · out of date")
	close(statusGate)
	pump("cleared global failure", func() bool {
		m := session.Model.Peek()
		return !tt.HasText("× 1") && m.ConversationsCurrent("orchard")
	})
	show(RouteStart)
	a.openFind(Run{})
	tt.Frame()
	tt.Type("e:north-only")
	wantText("north-only event")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(500 * time.Millisecond) // let the closed picker finish painting out

	// An active since-visit line is global even on a filtered Timeline.
	now := places.now(a)
	places.Now = func() time.Time { return now }
	places.WindowFocused(a, false)
	now = now.Add(6 * time.Minute)
	places.WindowFocused(a, true)
	show(RouteTimeline)
	// Reconnect while the mounted demand is still held. A matching orchard
	// stamp can be reused; a changed north stamp must still be demanded.
	latest.Store(`{"ops":[["r",{"epoch":"mount","stamps":{"orchard":"two","north":"two"}}]]}`)
	session.Client.Reconnect()
	north = wantTimeline("north", 1)
	north.frame <- log(2, "workflow.event", "north since visit")
	wantText("1 event")
	if tt.HasText("north since visit") || tt.HasText("north-only event") {
		t.Fatal("global since demand changed the Timeline filter", tt.Texts())
	}
	places.WindowFocused(a, false)
	places.SetPlaceFilter(a, RouteTimeline, PlaceFilter{Project: "north"})
	tt.Frame()
	wantText("north since visit")
	if tt.HasText("orchard event one") {
		t.Fatal("changing the filter left orchard events visible")
	}

	// Change epoch to invalidate both cached event lists. A filtered page
	// only acquires its own project, then releases an unfinished request.
	select {
	case <-activity: // discard the pre-reconnect channel
	case <-time.After(time.Second):
		t.Fatal("missing activity stream")
	}
	update(`{"ops":[["r",{"epoch":"next","stamps":{"orchard":"two","north":"two"}}]]}`)
	north = wantTimeline("north", 2)
	show(RouteStart)
	pump("leaving Timeline canceled north", func() bool { return closed(north) })
	noTimeline()

	// The reader itself does not demand a timeline. Its mounted Details
	// panel does, for just this project, and dismissal releases it.
	a.Show(Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "orchard", ID: 17}})
	tt.Frame()
	noTimeline()
	a.global["toggle.details"](a, Run{})
	orchard = wantTimeline("orchard", 4)
	workspaceText(t, tt, "orchard event two")
	a.global["toggle.details"](a, Run{})
	pump("closed details canceled orchard", func() bool { return closed(orchard) })

	// While a filtered page is open, demand also follows a project that
	// hasn't made it into the directory yet. Empty means a received frame.
	places.SetPlaceFilter(a, RouteTimeline, PlaceFilter{Project: "fresh"})
	newProject.Store(true)
	update(`{"ops":[["r",{"epoch":"next","stamps":{"orchard":"two","north":"two","fresh":"one"}}]]}`)
	pump("pending project directory", func() bool {
		m := session.Model.Peek()
		return !m.ProjectsCurrent()
	})
	show(RouteProjects)
	workspaceText(t, tt, "orchard")
	workspaceText(t, tt, "out of date")
	show(RouteMetrics)
	workspaceText(t, tt, "Project directory out of date")
	show(RouteStart)
	workspaceText(t, tt, "Project directory out of date")
	a.Show(Route{Kind: RouteProject, Project: "fresh"})
	tt.Frame()
	if tt.HasText("gone from the server") {
		t.Fatal("unresolved membership was treated as an authoritative removal")
	}
	show(RouteTimeline)
	close(directoryGate)
	fresh := wantTimeline("fresh", 0)
	if tt.HasText("No events in fresh") {
		t.Fatal("unresolved membership or event frame reported a current zero")
	}
	fresh.frame <- emptyLog
	wantText("No events in fresh yet.")
	noTimeline()

	activityBroken.Store(true)
	close(<-activity)
	wantText("Project activity may be out of date")
	if tt.HasText("The server keeps failing to stream .") || tt.HasText("Open decisions may be out of date") {
		t.Fatal("activity failure was presented as an unnamed stream or an inbox failure")
	}
}

func TestDesktopActivityDemoHomeAndFind(t *testing.T) {
	tt, _ := mountWorkspaceDemo(t, client.DemoNormal, nil)
	workspaceClick(t, tt, "Home")
	workspaceText(t, tt, "Activity")
	workspaceText(t, tt, "The design is ready for review.")
	workspaceClick(t, tt, "Find")
	tt.Type("e:the designer is revising")
	workspaceText(t, tt, "The designer is revising the design.")
	if tt.HasText("Results may be out of date") {
		t.Fatal("Demo's received timeline looks stale")
	}
}
