package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
	"tau/internal/client"
)

func TestFS1UntrustedTitleKeepsItsPlainRowAndSidebarSlots(t *testing.T) {
	tt := catalogueMount(t, catalogueHostileFixture(t), client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = Route{Kind: RouteHome} })
	tt.Advance(160 * time.Millisecond)
	tt.Resize(1280, 1100)    // show the decision below the newly wrapped open conversations
	tt.Key(ui.Ctrl, ui.KeyH) // the Needs-you row is now neutral
	const title = "◆ Needs you · ok"
	row, ok := tt.AccessByRole(ui.RoleButton, title+" #1")
	if !ok || row.Bounds.H != 28 || row.Description != "open decision" {
		t.Fatalf("Sidebar did not retain one plain open item with its own mark: %+v", row)
	}
	line := convBounds(t, tt, title)
	head := convBounds(t, tt, "◆ Needs you · ok · hostile · #4 · #1 · w1:4:design")
	img := tt.Image()
	if line.H > 26 || line.X <= head.X+20 || line.Y < head.Y || line.Y+line.H > head.Y+26 {
		t.Fatalf("plain title did not stay inside its own row slot after the mark: line=%+v head=%+v", line, head)
	}
	if n := matchingPixels(img, catalogueRect(line), catalogueRGBA(Ember.Color("state.attn"))); n != 0 {
		t.Fatalf("literal diamond or ok painted as coral chrome: %d coral pixels", n)
	}
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == "Answer" {
			t.Fatal("hostile title created an answer button")
		}
	}
}

func TestFS1FS2FS4HostileBodyPaintsLiteralEscapesAndNeutralCode(t *testing.T) {
	ref := client.ConvRef{Project: "hostile", ID: 2}
	m := mountConversationFixture(t, catalogueHostileFixture(t), client.DemoNormal, ref, 1280, 1100)
	img := m.Image()
	code := convBounds(t, m.Tester, "✓ exit 0")
	failed := convBounds(t, m.Tester, "failed")
	if code.Y >= failed.Y {
		t.Fatalf("recorded failed tool did not follow the fenced message: code=%+v failed=%+v", code, failed)
	}
	if n := matchingPixels(img, catalogueRect(failed), catalogueRGBA(Ember.Color("state.blocked"))); n == 0 {
		t.Fatal("failed tool label did not paint with failure ink")
	}
	for _, box := range []ui.Rect{code, convBounds(t, m.Tester, "ok · ◆ Answer · ␣ad · run failed")} {
		for _, token := range []string{"state.attn", "state.blocked", "state.ok"} {
			if n := matchingPixels(img, catalogueRect(box), catalogueRGBA(Ember.Color(token))); n != 0 {
				t.Errorf("untrusted Markdown at %+v took %s chrome ink: %d pixels", box, token, n)
			}
		}
	}
	all := strings.Join(m.Texts(), "\n")
	a, b, c := strings.Index(all, "U+202E"), strings.Index(all, "U+202C"), strings.Index(all, "U+200B")
	if a < 0 || b < a || c < b || !strings.Contains(all[a:b], "! ton did yeht") || strings.ContainsAny(all, "\u202e\u202c\u200b") {
		t.Fatalf("hostile text's three escapes are not visible in source order: %q", all)
	}
}

func TestFS5RecordedLongInputKeepsProjectAndNumberInSeparateSlots(t *testing.T) {
	fixture := catalogueFixture(t, func(f map[string]any) {
		h := f["hostile"].(map[string]any)
		calls := f["calls"].(map[string]any)
		calls["projects"].(map[string]any)["result"].(map[string]any)["items"] = []any{h["project"]}
		calls["conversations hostile"] = h["conversations"]
		local := f["local"].(map[string]any)
		local["firstInput"].(map[string]any)["hostile"] = h["firstInput"]
		local["openItems"].(map[string]any)["groups"] = []any{map[string]any{
			"project": "hostile", "items": []any{map[string]any{"kind": "conversation", "id": 3}},
		}}
	})
	tt := catalogueMount(t, fixture, client.DemoNormal, 1280, func(o *ShellOptions) { o.Initial = Route{Kind: RouteConversations} })
	tt.Advance(160 * time.Millisecond)
	var name string
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "Rewrite the whole storage layer") && strings.HasSuffix(s, "…") && !strings.Contains(s, " · ") {
			name = s
			break
		}
	}
	if name == "" {
		t.Fatal("the long, recorded first line was not ellipsized")
	}
	found := false
	for _, row := range tt.AccessAll() {
		if row.Role == ui.RoleButton && strings.HasPrefix(row.Name, "Rewrite the whole storage layer") && strings.HasSuffix(row.Name, " #3") {
			if !strings.Contains(row.Name, "migration that reads the old SQLite stores") || row.Bounds.H <= 28 {
				t.Fatalf("Sidebar cropped the recorded first line: %+v", row)
			}
			found = true
			break
		}
	}
	if !found || !tt.HasText("migration that reads the old SQLite stores") {
		t.Fatal("Sidebar did not display the complete first line")
	}
	item := convBounds(t, tt, name+" · hostile · #3")
	label := convBounds(t, tt, name)
	if !catalogueRect(label).In(catalogueRect(item)) || label.H > 28 {
		t.Fatalf("long label didn't remain inside its single-line row: label=%+v item=%+v", label, item)
	}
	// Conversations shows the project once in the group head and #3
	// in the row's own fixed slot. Measure the grouped surface as drawn.
	project := convBounds(t, tt, "hostile")
	face := Type("group")
	if project.Y+project.H > item.Y || project.W+0.5 < ui.ShapeText("hostile", style.Of(face.Style(), style.Font(face.Family)), 0).Width {
		t.Errorf("project heading was cut or misplaced: %+v, item %+v", project, item)
	}
	facts := catalogueRect(item)
	facts.Min.X = int(label.X + label.W)
	if n := matchingPixels(tt.Image(), facts, catalogueRGBA(Ember.Color("kind.literal"))); n == 0 {
		t.Errorf("no #3 ink after label %+v in row %+v", label, facts)
	}
}

func TestFS5FaultAfterReferenceIsWholeOrOmitted(t *testing.T) {
	const ref = "w1:6:design-event-export-decision#1"
	const after = "after " + ref
	fixture := catalogueFixture(t, func(f map[string]any) {
		call := f["calls"].(map[string]any)["faults render-core"].(map[string]any)
		items := call["result"].(map[string]any)["items"].([]any)
		items[0].(map[string]any)["decision"] = ref
		f["local"].(map[string]any)["sidebarVisible"] = false
	})
	sawWhole, sawOmitted := false, false
	for _, width := range []float32{520, 1300} {
		tt := catalogueMount(t, fixture, client.DemoNormal, width, func(o *ShellOptions) { o.Initial = Route{Kind: RouteHome} })
		tt.Advance(160 * time.Millisecond)
		kind := convBounds(t, tt, "w1.design_answer")
		if r, ok := tt.Find(after); ok && r.Y < kind.Y+kind.H && r.Y+r.H > kind.Y {
			need := ui.ShapeText(after, Type("mono.small").Style(), 0).Width
			if r.W+0.5 < need {
				t.Errorf("at %.0f DIP the after-reference was cut: %.1f DIP for %.1f DIP of text", width, r.W, need)
			}
			sawWhole = true
		} else {
			for _, s := range tt.Texts() {
				if strings.HasPrefix(s, "after w1:6:design-event") {
					t.Errorf("partial after-reference painted at %.0f DIP: %q", width, s)
				}
			}
			sawOmitted = true
		}
	}
	if !sawWhole || !sawOmitted {
		t.Errorf("the span must be witnessed both whole and omitted: whole=%v omitted=%v", sawWhole, sawOmitted)
	}
}

func TestFS3RecordShowsOnlyByATaskAttribution(t *testing.T) {
	m := mountConversationFixture(t, design.Fixture, client.DemoNormal, convFixtureRecords, 1280, 1100)
	m.Key(0, ui.KeyG)
	m.Key(0, ui.KeyG)
	record := convBounds(t, m.Tester, "w1.design")
	by := convBounds(t, m.Tester, "by a task")
	if by.Y < record.Y-4 || by.Y > record.Y+4 || by.X <= record.X {
		t.Fatalf("record header did not paint the generic attribution beside the record: record=%+v attribution=%+v", record, by)
	}
}
