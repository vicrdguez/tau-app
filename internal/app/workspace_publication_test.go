package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Replay wire results through the normal paired mount. In particular the
// explicit predecessor is not the earlier request used by the notes margin.
func TestWorkspacePublicationUsesDecodedDetail(t *testing.T) {
	const preamble = "# Review body\n\nDecision context stays visible.\n\n"
	const sections = "## Start\n\nStable opening.\n\n## Middle\n\n"
	const end = "\n\n## End\n\nStable ending."
	const current = preamble + sections + "Blue wording." + end
	const older = preamble + sections + "Red wording." + end
	const prior = "publication:keel#1"

	for _, kind := range []string{"published", "legacy", "wrong basis", "cut block"} {
		t.Run(kind, func(t *testing.T) {
			var f map[string]any
			if err := json.Unmarshal(decisionTestFixture(t, current), &f); err != nil {
				t.Fatal(err)
			}
			calls := f["calls"].(map[string]any)["decision"].(map[string]any)
			result := calls[decisionDemoPath].(map[string]any)["result"].(map[string]any)
			if kind != "legacy" {
				start, basis := len(preamble), 72
				if kind == "wrong basis" {
					basis++
				}
				if kind == "cut block" {
					start += len("## Sta")
				}
				result["publication"] = map[string]any{"document": "colour", "number": 2,
					"body": map[string]int{"start": start, "end": len(current)}, "previous": map[string]any{"decision": prior, "basis": basis}}
			}
			calls[string(decisionDemoRef.Project)+"/"+prior] = map[string]any{"result": map[string]any{
				"decision": map[string]any{"id": prior, "basis": 72, "conversation": 42, "status": "superseded"}, "text": older,
				"publication": map[string]any{"document": "colour", "number": 1, "body": map[string]int{"start": len(preamble), "end": len(older)}, "previous": nil},
			}}
			fixture, err := json.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			tt, app := mountNativeDecisionRoot(t, fixture, 1280, Ink, false)
			tt.Advance(80 * time.Millisecond)
			decisionText(t, tt, "Decision context stays visible.")
			decisionText(t, tt, "Blue wording.")
			decisionText(t, tt, "Earlier: #1 revise · 2 notes")
			if kind != "published" {
				decisionText(t, tt, "Stable opening.")
				if tt.HasText("Show full text") || tt.HasText("changes since review") || tt.HasText("Red wording.") {
					t.Fatal("unverified publication did not render as ordinary detail")
				}
				return
			}
			decisionText(t, tt, "1 change since review 1")
			decisionText(t, tt, "Show full text")
			if tt.HasText("Stable opening.") || tt.HasText("Red wording.") {
				t.Fatal("unchanged section was not folded or history was shown by default")
			}
			route := app.Route()
			historyClick(t, &nativeReview{Tester: tt}, "Earlier: Middle")
			decisionText(t, tt, "Earlier wording")
			decisionText(t, tt, "Red wording.")
			decisionText(t, tt, "Decision context stays visible.")
			workspacePress(tt, ui.KeyEscape)
			decisionText(t, tt, "Blue wording.")
			if app.Route() != route {
				t.Fatal("preview navigated away from the current decision")
			}
		})
	}
}
