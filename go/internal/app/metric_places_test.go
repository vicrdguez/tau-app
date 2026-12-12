package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

// The same physical or ex command must refuse on a real pin but reveal a
// locally hidden failure on a Place that shows failures.
func TestMetricsShowHiddenUsesPlacesAvailability(t *testing.T) {
	const reason = "this place does not show hidden failures"
	for _, tc := range []struct {
		name, place, empty, revealed string
		openKey, lastKey             ui.Key
	}{
		{"default key", "Conversations", "1 failed run hidden on this device", "#5 · hidden on this device", ui.KeyC, ui.KeyH},
		{"overridden key", "Faults", "1 faulted task hidden on this device", "w1.design_answer", ui.KeyF, ui.KeyZ},
		{"ex alias", "Faults", "1 faulted task hidden on this device", "w1.design_answer", ui.KeyF, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, server := mountWorkspaceDemo(t, client.DemoNormal, func(p local.Profile) {
				s, paired, err := p.Current()
				if err != nil || !paired {
					t.Fatalf("Demo profile not paired: %v", err)
				}
				for doc, body := range map[local.Document]string{
					local.Metrics: `{"pins":[{"project":"render-core","metric":"pi.ai.cost","range":"1h"}],"unpinned":null}`,
					local.Places:  `{"conversations":{"filter":{"project":"render-core","state":"failed"}},"faults":{"filter":{"project":"render-core"}}}`,
					local.Home:    `{"hiddenFailedRuns":[{"Project":"render-core","ID":5}],"hiddenFaults":[{"Project":"render-core","Task":19}]}`,
				} {
					if err := s.Write(doc, []byte(body)); err != nil {
						t.Fatal(err)
					}
				}
				if err := p.EditSetting([]string{"motion"}, false); err != nil {
					t.Fatal(err)
				}
				if tc.lastKey == ui.KeyZ {
					if err := p.EditSetting([]string{"keys", "toggle.hidden", "<leader>th"}, "<leader>tz"); err != nil {
						t.Fatal(err)
					}
				}
			})
			read := func(doc local.Document) []byte {
				t.Helper()
				b, err := server.Read(doc)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			invoke := func() {
				if tc.lastKey != 0 {
					workspacePress(tt, ui.KeySpace, ui.KeyT, tc.lastKey)
				} else {
					tt.Key(ui.Shift, ui.KeySemicolon)
					tt.Type("show-hidden")
					if !tt.Focused("Command line") {
						t.Fatal(":show-hidden did not reach the native command line")
					}
					workspacePress(tt, ui.KeyEnter)
				}
			}
			workspaceClick(t, tt, "Metrics")
			workspaceText(t, tt, "pi.ai.cost")
			pins, places, home := read(local.Metrics), read(local.Places), read(local.Home)
			invoke()
			if !tt.HasExactText(reason) {
				t.Errorf("want exact Metrics refusal %q; painted %q", reason, tt.Texts())
			}
			if tc.lastKey == 0 {
				if !tt.Focused("Command line") {
					t.Error("the unavailable ex command closed the command line")
				}
				workspacePress(tt, ui.KeyEscape)
			}
			workspaceText(t, tt, "pi.ai.cost")
			if !bytes.Equal(pins, read(local.Metrics)) || !bytes.Equal(places, read(local.Places)) || !bytes.Equal(home, read(local.Home)) {
				t.Fatal("show-hidden on Metrics changed the pins or failure preferences")
			}

			workspacePress(tt, ui.KeySpace, ui.KeyO, tc.openKey)
			workspaceText(t, tt, tc.empty)
			invoke()
			workspaceText(t, tt, tc.revealed)
			if tt.HasText(tc.empty) || tt.Focused("Command line") {
				t.Fatal("show-hidden did not replace the empty state with the revealed row")
			}
			var saved map[string]struct{ ShowHidden bool }
			if b := read(local.Places); json.Unmarshal(b, &saved) != nil || !saved[strings.ToLower(tc.place)].ShowHidden {
				t.Fatalf("%s did not persist showHidden: %s", tc.place, b)
			}
			if !bytes.Equal(home, read(local.Home)) || !bytes.Equal(pins, read(local.Metrics)) {
				t.Fatal("revealing failures changed which rows are hidden or pinned")
			}
		})
	}
}
