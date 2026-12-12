package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

// The group label must not pay for the ordinary model column. Ordinary and
// member facts must still stand in the same grid, including retained ones.
func TestPlaceConversationColumns(t *testing.T) {
	const root = "Export the event log"
	m := placeModel()
	north := convRef("north", 2)
	worker := convRef("orchard", 7)
	m.Conversations = []client.ConvRow{
		polled("orchard", 3, 0, root, client.Idle),
		polled("orchard", 7, 3, "Running child", client.Running),
		polled("orchard", 1, 0, "Failed run", client.Failed),
		polled("orchard", 2, 0, "Unknown model", client.Idle),
		polled("north", 2, 0, "Other project", client.Idle),
	}
	m.Open = []client.Conv{
		{Ref: placeA, Agent: client.AgentSettings{Model: "anthropic/claude-sonnet-4-5"}, ReceivedAt: placeStamp},
		{Ref: north, Agent: client.AgentSettings{Model: "openai/gpt-5.4"}, ReceivedAt: placeStamp},
		{Ref: worker, StreamLive: true, Agent: client.AgentSettings{Model: "anthropic/claude-opus-4-5"}, ReceivedAt: placeStamp},
	}
	const sonnet, opus, gpt = "claude-sonnet-4-5", "claude-opus-4-5", "gpt-5.4"
	for _, width := range []int{1280, 999, 720} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s := placeServer(t)
			if err := s.Write(local.Places, []byte(`{"conversations":{"cursor":"conversation orchard/3"}}`)); err != nil {
				t.Fatal(err)
			}
			p := NewListPlaces(PlaceOptions{Server: s, Peek: func(a *App, read func() PlacePeek) {
				ui.Text(func() string { return fmt.Sprintf("Peek target %d", read().Conversation.ID) })
			}})
			store := ui.NewStore(m)
			tt, a := mountPlaces(t, store, p, RouteConversations, float32(width), "", true)
			t.Cleanup(tt.Close)
			tt.Advance(500 * time.Millisecond)
			if width == 1280 {
				placeText(t, tt, "Peek target 3")
			} else if tt.HasText("Peek target") {
				t.Fatal("narrow stage drew a Peek rail")
			}
			head := convBounds(t, tt, root)
			badge := convBounds(t, tt, "· whole change")
			count := convBounds(t, tt, "1 of 2 running")
			id := convBounds(t, tt, "#3")
			failed := convBounds(t, tt, "Failed run")
			child := convBounds(t, tt, "Running child")
			if head.X+head.W > badge.X || badge.X+badge.W > count.X || count.X+count.W > id.X || !slices.IsSorted([]float32{head.Y, child.Y, failed.Y}) || child.X-failed.X != 16 {
				t.Errorf("overlap or lost hierarchy: head=%+v badge=%+v count=%+v id=%+v child=%+v failed=%+v", head, badge, count, id, child, failed)
			}
			for _, s := range []struct{ text, role string }{{root, "ui.strong"}, {"· whole change", "ui.small"}, {"#3", "mono.small"}, {sonnet, "ui"}, {opus, "ui"}, {gpt, "ui"}} {
				box := convBounds(t, tt, s.text)
				if want := ui.ShapeText(s.text, Type(s.role).Style(), 0).Width; box.W+0.5 < want {
					t.Errorf("%q clipped: %+v, needs %.1f DIP", s.text, box, want)
				}
			}
			model, workerModel, otherModel := convBounds(t, tt, sonnet), convBounds(t, tt, opus), convBounds(t, tt, gpt)
			if model.X != otherModel.X || model.X != workerModel.X || model.X+model.W > id.X || model.Y < failed.Y || model.Y > failed.Y+failed.H || otherModel.Y < convBounds(t, tt, "Other project").Y {
				t.Errorf("model facts left their columns/rows: %v %v %v", model, workerModel, otherModel)
			}
			for _, model := range []string{sonnet, opus, gpt} {
				if n := len(slices.DeleteFunc(tt.Texts(), func(s string) bool { return s != model })); n != 1 {
					t.Errorf("model %q painted %d times (unopened row must stay blank)", model, n)
				}
			}
			placeKey(tt, ui.KeyZ, ui.KeyA) // list context has no fold command
			placeText(t, tt, "Running child")
			if a.Target(StageRegion).Conv != placeC {
				t.Fatal("facts or mounting Peek moved the target", a.Target(StageRegion))
			}
		})
	}
}

func TestHomeWorkColumns(t *testing.T) {
	const root, child, running = "Export the event log", "Event log retention", "Port the config loader from JSON to TOML"
	const sonnet, opus, rootModel = "claude-sonnet-4-5", "claude-opus-4-5", "gpt-5.4"
	const failed, fault, cold = "Write a migration test for v3 notes", "w2.due", "Running without model facts"
	const stamp = "Nov 12 08:03"
	now := time.Date(2026, 11, 14, 16, 40, 0, 0, time.UTC)
	for _, tc := range []struct {
		width, listX, listW   int
		projectX, idX, extX   float32
		detailX               float32
		peek, extension, time bool
	}{
		// Rust scene tree and pixels: the 536 DIP list has room from x314
		// to x372 for a truncated label, then the four aligned fact columns.
		{1280, 276, 536, 384, 492, 530, 572, true, true, true},
		{999, 28, 943, 543, 651, 689, 731, false, true, true},
		{720, 28, 664, 264, 372, 410, 452, false, true, true},
		// At a genuinely narrow width the label wins over the optional
		// timestamp and extension, but reason and model still fit.
		{440, 28, 384, 0, 0, 0, 0, false, false, false},
	} {
		t.Run(fmt.Sprint(tc.width), func(t *testing.T) {
			m := placeModel()
			worker := convRef("orchard", 7)
			m.Conversations = []client.ConvRow{
				polled("orchard", 3, 0, root, client.Idle),
				polled("orchard", 7, 3, child, client.Running),
				polled("orchard", 1, 0, failed, client.Failed),
				polled("orchard", 4, 0, running, client.Running),
				polled("orchard", 2, 0, cold, client.Running),
			}
			m.Projects[0].Faults = []client.Fault{{Task: 19, Conv: convRef("orchard", 6), Kind: fault}}
			m.Projects[0].Timeline.Entries = []client.Entry{
				{ID: 1, Kind: client.Record, RecordKind: "w1.event", Related: placeC},
				{ID: 2, Kind: client.Record, RecordKind: "w1.event", Related: worker},
			}
			store := ui.NewStore(m)
			p := NewListPlaces(PlaceOptions{Server: placeServer(t), Now: func() time.Time { return now }})
			tt, a := mountPlaces(t, store, p, RouteHome, float32(tc.width), "", true)
			t.Cleanup(tt.Close)
			list := convBounds(t, tt, "Home list")
			_, docked := tt.AccessByRole(ui.RoleGroup, "Peek")
			if list.X != float32(tc.listX) || list.W != float32(tc.listW) || docked != tc.peek {
				t.Fatalf("unexpected list or Peek placement: list=%+v docked=%v", list, docked)
			}
			target := a.Target(StageRegion)
			for _, s := range []string{sonnet, opus, rootModel, stamp} {
				if tt.HasExactText(s) {
					t.Errorf("cold Home guessed %q", s)
				}
			}
			store.Update(func(m *client.Model) {
				m.Open = []client.Conv{
					{Ref: placeC, Agent: client.AgentSettings{Model: "openai/" + rootModel}, ReceivedAt: placeStamp},
					{Ref: convRef("orchard", 4), Agent: client.AgentSettings{Model: "anthropic/" + sonnet}, ReceivedAt: placeStamp},
					{Ref: worker, Agent: client.AgentSettings{Model: "anthropic/" + opus}, StreamLive: true, ReceivedAt: placeStamp},
				}
				m.Projects = slices.Clone(m.Projects)
				m.Projects[0].Faults = slices.Clone(m.Projects[0].Faults)
				m.Projects[0].Faults[0].EndedAt = client.Stamp{Present: true, Millis: time.Date(2026, 11, 12, 8, 3, 0, 0, time.UTC).UnixMilli()}
			})
			tt.Frame()
			savePlacesEvidence(t, tt, fmt.Sprintf("home-work-%d", tc.width))
			if a.Route().Kind != RouteHome || a.Focus() != StageRegion || a.Target(StageRegion) != target {
				t.Error("received facts moved Home's stage cursor")
			}
			if tt.HasExactText(rootModel) {
				t.Error("Home head displayed the individual root model")
			}

			texts := tt.AccessAll()
			head := convBounds(t, tt, root)
			heading := homeRowText(texts, list, head)
			badge := wholeHomeText(t, heading, "· whole change", "ui.small")
			count := wholeHomeText(t, heading, "1 of 2 running", "ui.small")
			rootID := wholeHomeText(t, heading, "#3", "mono.small")
			if tc.time {
				wholeHomeText(t, heading, root, "ui.strong")
			}
			if tc.extension && !tc.peek {
				ext := wholeHomeText(t, heading, "w1", "mono.small")
				if ext.X < rootID.X+rootID.W {
					t.Errorf("head extension overlaps its ID: %+v, %+v", ext, rootID)
				}
			} else if heading["w1"].W > 0 {
				t.Errorf("head extension took space from its identity: %v", heading)
			}
			if head.X+head.W > badge.X || badge.X+badge.W > count.X || count.X+count.W > rootID.X {
				t.Errorf("head overlaps its identity: label=%+v badge=%+v count=%+v id=%+v", head, badge, count, rootID)
			}
			regular, member := convBounds(t, tt, running), convBounds(t, tt, child)
			if member.X-regular.X != 16 || head.Y >= member.Y {
				t.Errorf("lost hierarchy: head=%+v ordinary=%+v member=%+v", head, regular, member)
			}
			projectX, idX, detailX := tc.projectX, tc.idX, tc.detailX
			for _, row := range []struct{ label, id, extension, detail, at string }{
				{running, "#4", "", sonnet, ""},
				{child, "#7", "w1", opus, ""},
				{failed, "#1", "", "run failed", ""},
				{fault, "#6", "w2", "task faulted", stamp},
				{cold, "#2", "", "", ""},
			} {
				label := convBounds(t, tt, row.label)
				paint := homeRowText(texts, list, label)
				project := paint["orchard"] // the project itself may elide in the narrow case
				id := wholeHomeText(t, paint, row.id, "mono.small")
				if projectX == 0 {
					projectX, idX, detailX = project.X, id.X, paint[row.detail].X
				}
				if label.X+label.W > project.X || project.X+project.W > id.X || (row.label != fault && label.W < 40) || project.X != projectX || id.X != idX {
					t.Errorf("%s: lost readable non-overlapping label and identity columns: label=%+v project=%+v id=%+v", row.id, label, project, id)
				}
				var facts []string
				if row.extension != "" && tc.extension {
					facts = append(facts, row.extension)
					ext := wholeHomeText(t, paint, row.extension, "mono.small")
					if ext.X != tc.extX {
						t.Errorf("%s: extension x=%.1f, want %.1f", row.id, ext.X, tc.extX)
					}
				}
				if row.detail != "" {
					facts = append(facts, row.detail)
					detail := wholeHomeText(t, paint, row.detail, "ui.small")
					if detail.X != detailX || id.X+id.W > detail.X {
						t.Errorf("%s: detail x=%.1f, want %.1f beyond ID %+v", row.id, detail.X, detailX, id)
					}
				}
				if row.at != "" && tc.time {
					facts = append(facts, row.at)
					at := wholeHomeText(t, paint, row.at, "mono.small")
					if at.X+at.W != list.X+list.W-12 {
						t.Errorf("%s: timestamp not right-aligned: %+v", row.id, at)
					}
				}
				for text, box := range paint {
					if box.X > id.X && !slices.Contains(facts, text) {
						t.Errorf("%s: unexpected fact %q at %+v", row.id, text, box)
					}
				}
				t.Logf("%s %q %v", row.id, row.label, paint)
			}
			for _, r := range []struct{ label, id string }{{root, "#3"}, {running, "#4"}, {child, "#7"}, {failed, "#1"}, {cold, "#2"}} {
				if _, ok := tt.AccessByRole(ui.RoleListItem, r.label+" · orchard · "+r.id); !ok {
					t.Errorf("lost typed list item %q %s", r.label, r.id)
				}
			}
			for _, at := range append(slices.Clone(tt.Untracked()), tt.OwnedWrites()...) {
				if strings.Contains(at, "/place_rows.go:") || strings.Contains(at, "/list_navigation.go:") || strings.Contains(at, "/conversation_list.go:") {
					t.Errorf("Home reactive diagnostic: %s", at)
				}
			}
		})
	}
}

// Bound the search by the drawn label's row and the list's edges, excluding
// same-named facts in other rows, the Sidebar and Peek.
func homeRowText(nodes []ui.AccessInfo, list, label ui.Rect) map[string]ui.Rect {
	text := make(map[string]ui.Rect)
	y := label.Y + label.H/2
	for _, n := range nodes {
		r := n.Bounds
		if n.Role == ui.RoleText && r.W > 0 && r.H > 0 && r.X >= list.X && r.X+r.W <= list.X+list.W && r.Y <= y && y < r.Y+r.H {
			text[n.Name] = r
		}
	}
	return text
}

func wholeHomeText(t *testing.T, row map[string]ui.Rect, text, role string) ui.Rect {
	t.Helper()
	box := row[text]
	if want := ui.ShapeText(text, Type(role).Style(), 0).Width; box.W+0.5 < want {
		t.Errorf("%q missing or clipped: %+v, needs %.1f DIP in row %v", text, box, want, row)
	}
	return box
}

// Reach the actual native Home and Timeline rows and the filter's empty state.
// Check mygo's diagnostics, not just whether the route happens to paint.
func TestPlaceMountReactiveDiagnostics(t *testing.T) {
	m := placeModel()
	for id := client.EntryID(2); id <= 12; id++ {
		m.Projects[0].Timeline.Entries = append(m.Projects[0].Timeline.Entries, client.Entry{ID: id, Kind: client.Record, RecordKind: "w1.event", At: placeStamp})
		m.Projects[0].Timeline.Blocks = append(m.Projects[0].Timeline.Blocks, client.Block{Entry: id, Kind: client.TextBlock, Text: "A recorded event"})
	}
	for _, kind := range []RouteKind{RouteHome, RouteTimeline, RouteConversations} {
		t.Run(placeName(kind), func(t *testing.T) {
			s := placeServer(t)
			if err := s.Write(local.Places, []byte(`{"conversations":{"filter":{"project":"north","state":"failed"}}}`)); err != nil {
				t.Fatal(err)
			}
			tt, _ := mountPlaces(t, ui.NewStore(m), NewListPlaces(PlaceOptions{Server: s}), kind, 720, "", false)
			t.Cleanup(tt.Close)
			tt.Advance(time.Minute)
			if kind == RouteConversations {
				placeText(t, tt, "No failed conversations in north.")
			} else {
				placeText(t, tt, "A recorded event")
			}
			for _, at := range append(slices.Clone(tt.Untracked()), tt.OwnedWrites()...) {
				for _, file := range []string{"/place_rows.go:", "/list_navigation.go:", "/places.go:"} {
					if strings.Contains(at, file) {
						t.Errorf("Places reactive diagnostic: %s", at)
					}
				}
			}
		})
	}
}
