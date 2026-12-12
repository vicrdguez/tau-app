package app

import (
	"bytes"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

// #51 / FM2 / FK1 / FK2: search must not hide unrelated Needs you rows,
// save its query, or act on the result. Counts and repeat must walk drawn
// labels from the pinned stop in the right direction, with a jump back.
// Cancel, no match and a vanished result must not substitute another stop.
func TestPlaceSearchHomeKeepsNeedsAcrossReload(t *testing.T) {
	server := placeServer(t)
	model := placeModel()
	ref := client.DecisionRef{Project: "orchard", ID: "w:1:review#1"}
	model.Inbox = []client.Decision{{Ref: ref, Status: "open", Title: "Approve the plan", RequestedAt: placeStamp}}
	m := ui.NewStore(model)
	p := NewListPlaces(PlaceOptions{Server: server})
	tt, a := mountPlaces(t, m, p, RouteHome, 720, "", false)
	assertRow := func(want Target) {
		t.Helper()
		if a.Route().Kind != RouteHome || a.Focus() != StageRegion || a.Target(StageRegion) != want {
			t.Fatalf("Home search landed %v, %v, %v; want stage at %v", a.Route(), a.Focus(), a.Target(StageRegion), want)
		}
		placeText(t, tt, "Approve the plan")
		placeText(t, tt, "Second change")
	}
	assertRow(Target{Decision: ref})
	placeKey(tt, ui.KeySlash)
	tt.Type("second")
	placeKey(tt, ui.KeyEnter)
	assertRow(Target{Conv: placeB})
	tt, a = mountPlaces(t, m, NewListPlaces(PlaceOptions{Server: server}), RouteHome, 720, "", false)
	assertRow(Target{Conv: placeB})
	placeKey(tt, ui.KeyN)
	assertRow(Target{Conv: placeB})
	b, err := server.Read(local.Places)
	if err != nil || bytes.Contains(b, []byte(`"search"`)) {
		t.Fatalf("Places saved a search: %s (%v)", b, err)
	}

	// Upgrade a device that was left with an invisible filter already saved.
	if err := server.Write(local.Places, []byte(`{"home":{"search":"second","cursor":"decision orchard/w:1:review#1"}}`)); err != nil {
		t.Fatal(err)
	}
	tt, a = mountPlaces(t, m, NewListPlaces(PlaceOptions{Server: server}), RouteHome, 720, "", false)
	assertRow(Target{Decision: ref})
}

func TestPlaceSearchCountsDirectionsOverridesAndJumps(t *testing.T) {
	model := placeModel()
	model.Conversations = nil
	for i, name := range []string{"After", "Review two", "Review three", "Review four", "Not a match", "Review six", "Review seven", "Before"} {
		model.Conversations = append(model.Conversations, client.ConvRow{Ref: client.ConvRef{Project: "orchard", ID: client.ConversationID(i + 1)}, Name: name})
	}
	m := ui.NewStore(model)
	tt, a := mountPlaces(t, m, NewListPlaces(PlaceOptions{Server: placeServer(t)}), RouteConversations, 720, "[keys.\"list.open\"]\n\"<CR>\" = \"f\"\n", false)
	at := func(want client.ConversationID) {
		t.Helper()
		if a.Route().Kind != RouteConversations || a.Focus() != StageRegion || a.Target(StageRegion).Conv.ID != want {
			t.Fatalf("want stage at #%d, got %v, %v, %v", want, a.Route(), a.Focus(), a.Target(StageRegion))
		}
	}
	at(8)
	placeKey(tt, ui.Key2, ui.KeySlash)
	tt.Type("REVIEW")
	placeKey(tt, ui.KeyEnter)
	at(6)
	placeText(t, tt, "Not a match")
	for _, leave := range []ui.Key{ui.KeyEscape, ui.KeyEnter} {
		placeKey(tt, ui.KeySlash)
		tt.Type("unmatched")
		placeKey(tt, leave)
		at(6)
		placeText(t, tt, "Not a match")
		if leave == ui.KeyEnter {
			placeText(t, tt, "No matching rows.")
		}
	}
	tt.Key(ui.Ctrl, ui.KeyO) // neither cancel nor no match made a jump
	at(8)
	tt.Key(ui.Ctrl, ui.KeyI)
	at(6)
	placeKey(tt, ui.KeyN) // unsuccessful searches did not replace the last motion
	at(4)
	tt.Key(ui.Ctrl, ui.KeyO)
	at(6)
	tt.Key(ui.Ctrl, ui.KeyI)
	at(4)
	tt.Key(ui.Shift, ui.KeyN)
	at(6)
	tt.Key(ui.Shift, ui.KeyG)
	at(1)
	tt.Key(ui.Shift, ui.KeySlash)
	tt.Type("review")
	placeKey(tt, ui.KeyEnter)
	at(2)
	placeKey(tt, ui.Key2, ui.KeyN)
	at(4)
	tt.Key(ui.Shift, ui.KeyN)
	at(3)
	placeKey(tt, ui.KeyEnter) // list.open is rebound; search Enter did not run it either
	at(3)
	placeKey(tt, ui.KeyF)
	if a.Route().Kind != RouteConversation || a.Route().Conversation.ID != 3 {
		t.Fatal(a.Route())
	}
}

func TestPlaceSearchPinsDrawnLabelsAndNeverSubstitutes(t *testing.T) {
	model := placeModel()
	model.Conversations[0].Name, model.Conversations[1].Name = "Find this fallback", "Find this first"
	m := ui.NewStore(model)
	tt, a := mountPlaces(t, m, NewListPlaces(PlaceOptions{}), RouteConversations, 720, "", false)
	placeText(t, tt, "Find this first")
	placeKey(tt, ui.KeySlash)
	tt.Type("find this")
	m.Update(func(m *client.Model) {
		m.Open = []client.Conv{{Ref: placeB, Name: "Live rename", StreamLive: true}}
	})
	tt.Frame()
	placeKey(tt, ui.KeyEnter)
	if a.Target(StageRegion).Conv != placeB || a.Route().Kind != RouteConversations {
		t.Fatal("search ignored the label drawn when / was pressed", a.Target(StageRegion), a.Route())
	}
	placeText(t, tt, "Live rename")

	placeKey(tt, ui.KeySlash)
	tt.Type("find this")
	m.Update(func(m *client.Model) {
		m.Conversations = slices.DeleteFunc(slices.Clone(m.Conversations), func(r client.ConvRow) bool { return r.Ref == placeA })
		m.Conversations = append(m.Conversations, client.ConvRow{Ref: client.ConvRef{Project: "orchard", ID: 9}, Name: "Find this new arrival"})
	})
	tt.Frame()
	placeKey(tt, ui.KeyEnter)
	if a.Target(StageRegion).Conv != placeB || a.Route().Kind != RouteConversations {
		t.Fatal("search substituted a new row for a vanished one", a.Target(StageRegion), a.Route())
	}
}
