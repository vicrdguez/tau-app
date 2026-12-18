package client_test

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"tau/design"
	"tau/internal/client"
	"tau/internal/local"
)

func TestDemoDocumentBytes(t *testing.T) {
	_, server, _, err := client.DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}

	// Captured from d4463ae. Compare the bytes as read from the server's
	// local profile, not normalized JSON or a re-encoding of the fixture.
	for _, tc := range []struct {
		doc  local.Document
		want string
	}{
		{local.ComposerDrafts, "{\n   \"notes-cli/4\": \"\"\n  }"},
		{local.Start, `{"lastProject":"render-core","lastWorkflow":{"forecasts":{"workflow":"w2"},"notes-cli":{"model":"anthropic/claude-sonnet-4-5"},"render-core":{"workflow":"w1"}},"startDraft":null}`},
		{local.Workspace, `{"detailsVisible":false,"groups":[{"project":"notes-cli","items":[{"kind":"conversation","id":4}]},{"project":"render-core","items":[{"kind":"decision","id":"w1:3:design#2"},{"kind":"conversation","id":5},{"kind":"project"}]},{"project":"forecasts","items":[{"kind":"decision","id":"w2:2:pi-durable-2#1"}]}],"sidebarVisible":true}`},
		{local.Places, `{"conversations":{"filter":{"project":null,"state":null},"cursor":"conversation render-core/7"},"faults":{"filter":{"project":null},"cursor":null},"home":{"cursor":"decision render-core/w1:3:design#2"},"projects":{"cursor":"project render-core"},"timeline":{"filter":{"project":null},"cursor":null}}`},
		{local.Home, `{"hiddenFailedRuns":[],"hiddenFaults":[],"sinceBase":{"at":1794659400000,"newestEvent":{"render-core":21,"forecasts":25,"notes-cli":null}}}`},
	} {
		t.Run(string(tc.doc), func(t *testing.T) {
			got, err := server.Read(tc.doc)
			if err != nil || string(got) != tc.want {
				t.Fatalf("read %q (%v), want %q", got, err, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		doc  local.Document
		want string // SHA-256, including the fixture's original whitespace
	}{
		{local.Notes, "8f168d9d5bf69a6b2a3c56a211a3795fe05f7c567b2cd8a3eb3a43a25c6c7c2e"},
		{local.Metrics, "38dccb4e6ec2a7c564f6f720ce929e9ae1388a0cf94e23e237807ef49ce4000a"},
	} {
		t.Run(string(tc.doc), func(t *testing.T) {
			got, err := server.Read(tc.doc)
			if err != nil {
				t.Fatal(err)
			}
			if sum := fmt.Sprintf("%x", sha256.Sum256(got)); sum != tc.want {
				t.Fatalf("SHA-256 = %s, want %s; stored bytes: %q", sum, tc.want, got)
			}
		})
	}
}
