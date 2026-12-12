package app

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"tau/design"
	"tau/go/internal/client"
)

// The real client replays fixture call replies and SSE ops into its normal
// reducer. There is no app-side fixture decoder or hand-assembled Model.
func TestFM1HomeWireFixture(t *testing.T) {
	run := func(width float32, check bool) {
		_, server, epoch, err := client.DemoProfile(design.Fixture)
		if err != nil {
			t.Fatal(err)
		}
		m := ui.NewStore(client.Model{})
		epoch = epoch.UTC() // Rust's reference frames use UTC.
		clock := func() time.Time { return epoch }
		p := NewListPlaces(PlaceOptions{Server: server, Now: func() time.Time { return clock() }})
		tt, a := mountPlaces(t, m, p, RouteHome, width, "", true, func(a *App) {
			born := a.ctx.Now()
			clock = func() time.Time { return epoch.Add(a.ctx.Now().Sub(born)) }
			c := client.Demo(design.Fixture, client.Env{
				Local: server, Now: clock, Post: a.ctx.Post, After: a.ctx.After, Commit: m.Update,
			})
			p.Client = c
			t.Cleanup(c.Close)
		})
		tt.Advance(160 * time.Millisecond)
		if v := p.Counts(a); !v.NeedsKnown || !v.FailedKnown || v.Needs != 3 || v.Failed != 4 || v.Running != 2 {
			t.Fatal(v, tt.Texts())
		}
		placeText(t, tt, "Needs you")
		placeText(t, tt, "Failed 4")
		placeText(t, tt, "Running 2 · in 2 changes")
		placeText(t, tt, "3 new for you")
		design := convBounds(t, tt, "The design is ready for review.")
		forecast := convBounds(t, tt, "Forecast resolved yes. Brier score: 0.090.")
		if design.Y >= forecast.Y {
			t.Fatal("first Timeline frames did not merge in timestamp order", design, forecast)
		}
		savePlacesEvidence(t, tt, fmt.Sprintf("%gx800-home", width))
		if !check {
			return
		}
		for _, id := range []client.DecisionID{"w1:3:design#2", "w2:2:pi-durable-2#1", "w2:2:rune-release#2"} {
			if got := a.Target(StageRegion).Decision.ID; got != id {
				t.Fatal("not oldest-first", got, id)
			}
			if id != "w2:2:rune-release#2" {
				placeKey(tt, ui.KeyJ)
			}
		}
		restored := NewListPlaces(PlaceOptions{Server: server})
		if got := restored.places[RouteHome].Peek().Cursor.Decision.ID; got != "w2:2:rune-release#2" {
			t.Fatal("Demo cursor did not save", got)
		}
		if got := restored.places[RouteConversations].Peek().Cursor.Conv; got != (client.ConvRef{Project: "render-core", ID: 7}) {
			t.Fatal("Demo Conversations cursor did not load", got)
		}
		tt.Advance(time.Second)
		if v := p.Counts(a); v.Needs != 2 {
			t.Fatal(v)
		}
		if got := a.Target(StageRegion).Decision.ID; got == "w2:2:rune-release#2" {
			t.Fatal("answered row still selected")
		}
		placeText(t, tt, "answered elsewhere")
	}
	run(1280, true)
	if os.Getenv("TAU_PLACES_EVIDENCE") != "" {
		run(999, false)
		run(720, false)
	}
}
