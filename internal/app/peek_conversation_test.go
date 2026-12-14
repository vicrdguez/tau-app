package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/keys"
)

func TestPeekConversationHistoryPresentation(t *testing.T) {
	// The list may still supply a placeholder title while its own label lookup
	// is unresolved. Peek must not mistake that title for a transcript fact.
	ref := historyReaderRef
	store := ui.NewStore(client.Model{Open: []client.Conv{{Ref: ref}}})
	tt := ui.NewTester(func() {
		Mount(ShellOptions{Model: store, Keys: defaultEditorKeys(), Initial: Route{Kind: RouteHome},
			Pages: Pages{Home: Screen{Ctx: keys.List, View: func(a *App, _ Route) {
				peekConversation(a, ref, func() PlacePeek { return PlacePeek{Title: "empty conversation"} })
			}}},
		})
	}, 800, 720)
	t.Cleanup(tt.Close)
	update := func(change func(*client.Conv)) {
		updateReaderConv(store, 0, change)
		tt.Frame()
	}
	update(func(c *client.Conv) {
		c.ReceivedAt, c.StreamLive, c.OlderPending = stamp(10), true, true
		c.Live = client.Live{State: client.Running, Task: 1, Writing: true}
		c.Tail = []client.Block{textBlock(0, 0, "Live Peek text")}
	})
	conversationTexts(t, tt, "Loading conversation history", "Live Peek text")
	if tt.HasText("empty conversation") || tt.HasText("No messages") {
		t.Fatal("Peek labeled a pending conversation as empty", tt.Texts())
	}
	update(func(c *client.Conv) {
		c.OlderPending, c.OlderError = false, "Page refused"
	})
	conversationTexts(t, tt, "Page refused", "Live Peek text")
	if tt.HasText("Loading conversation history") || tt.HasText("No messages") {
		t.Fatal("Peek showed a failed page as loading or empty", tt.Texts())
	}
	update(func(c *client.Conv) {
		c.OlderError = ""
		c.Live, c.Tail = client.Live{}, nil
		c.Entries = []client.Entry{entry(6, client.Agent)}
		c.Blocks = []client.Block{textBlock(6, 0, "Latest acquired reply")}
	})
	conversationTexts(t, tt, "Latest acquired reply", "Run state unknown")
	if tt.HasExactText("idle") {
		t.Fatal("Peek guessed idle without run facts", tt.Texts())
	}
	if tt.HasText("Page refused") || tt.HasText("Loading conversation history") {
		t.Fatal("Peek retained a stale history status", tt.Texts())
	}
	update(func(c *client.Conv) {
		c.Entries, c.Blocks, c.OlderDone = nil, nil, true
	})
	conversationTexts(t, tt, "No messages yet")
	update(func(c *client.Conv) {
		c.StreamLive = false
		c.StreamRefusal = client.Refusal{Code: "not_found", Message: "Conversation not found"}
	})
	conversationTexts(t, tt, "Conversation not found")
	if tt.HasText("No messages yet") {
		t.Fatal("Peek masked a stream refusal with a stale empty state", tt.Texts())
	}
}
