package app

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/local"
)

func TestAssistantOutboxRestoresBeforeLookup(t *testing.T) {
	for _, tc := range []struct {
		name, project string
		id            client.ConversationID
		kind          RouteKind
	}{
		{"shared", "@tau", 96, RouteAssistant},
		{"project", "render-core", 3, RouteConversation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const prompt = "Keep  the original draft\nand line break."
			const start = `{"lastProject":"notes-cli","lastWorkflow":{},"startDraft":null}`
			var server local.Server
			a, tt := coverageWorkspace(t, 999, func(p local.Profile, _ *RootOptions) {
				var ok bool
				var err error
				if server, ok, err = p.Current(); err != nil || !ok {
					t.Fatalf("no demo server: %v", err)
				}
				body := fmt.Sprintf(`{"project":%q,"conversation":%d,"text":%q,"requestId":"r-old","whenBusy":"followUp"}`, tc.project, tc.id, prompt)
				raw := fmt.Sprintf(`{"device":%q,"rows":[{"id":"w-old","call":"input","state":"refused","at":{"Millis":123,"Present":true},"refusal":{"code":"bad_request","message":"try again"},"body":%q}]}`, server.Device(), body)
				writeIdentityDoc(t, server, local.Start, start)
				writeIdentityDoc(t, server, local.Outbox, raw)
			})
			if m := a.Model.Peek(); len(m.Outbox) != 1 || !m.Outbox[0].CanOpenDraft || m.ServerChat.Ref != (client.ConvRef{}) {
				t.Fatalf("want one restorable write before any assistant lookup, got %+v / %+v", m.Outbox, m.ServerChat)
			}
			coveragePress(t, tt, "<Esc><leader>ru")
			if a.Focus() != FloatRegion {
				t.Fatal("Outbox did not open")
			}
			if tc.kind == RouteAssistant {
				if _, ok := tt.AccessByRole(ui.RoleButton, "input · Tau Assistant"); !ok {
					t.Fatal("Outbox presented assistant as a project")
				}
			}
			coveragePress(t, tt, "<CR>")
			want := Route{Kind: tc.kind}
			if tc.kind == RouteConversation {
				want.Conversation = client.ConvRef{Project: client.ProjectID(tc.project), ID: tc.id}
			}
			if a.Route() != want || a.Focus() != StageRegion || len(a.Model.Peek().Outbox) != 0 {
				t.Fatalf("restoring routed to %v, focus %v, with %d outbox rows; want %v and no rows", a.Route(), a.Focus(), len(a.Model.Peek().Outbox), want)
			}
			var drafts map[string]struct{ Text string }
			if raw, err := server.Read(local.ComposerDrafts); err != nil || json.Unmarshal(raw, &drafts) != nil || drafts[fmt.Sprintf("%s/%d", tc.project, tc.id)].Text != prompt {
				t.Fatalf("did not preserve the exact destination and text on disk: %s (%v)", raw, err)
			}
			requireIdentityDoc(t, server, local.Start, start)
			if tc.kind == RouteAssistant {
				workspaceClick(t, tt, "Back")
				if a.Route().Kind != RouteStart || a.Focus() != StageRegion {
					t.Fatalf("Back after opening from Outbox did not restore Start: %v, %v", a.Route(), a.Focus())
				}
			}
		})
	}
}
