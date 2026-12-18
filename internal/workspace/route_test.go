package workspace

import (
	"encoding/json"
	"testing"

	"tau/internal/client"
)

func TestAssistantJumpKeepsExistingRouteCodes(t *testing.T) {
	const saved = `{"entries":[{"route":{"Kind":2},"target":0},{"route":{"Kind":11},"target":0},{"route":{"Kind":12},"target":0}],"next":2}`
	j, ok := DecodeHistory[int]([]byte(saved))
	if !ok {
		t.Fatal("could not reopen a jumplist containing Assistant beside existing route codes")
	}
	list := j.List()
	if list.Next != 2 || len(list.Entries) != 3 || list.Entries[0].Route.Kind != RouteHome || list.Entries[1].Route.Kind != RouteChart || list.Entries[2].Route.Kind != RouteAssistant {
		t.Fatalf("reopened different routes: %+v", list)
	}
	encoded, err := j.Encode()
	var savedCodes struct {
		Entries []struct{ Route struct{ Kind int } }
	}
	if err != nil || json.Unmarshal(encoded, &savedCodes) != nil || len(savedCodes.Entries) != 3 || savedCodes.Entries[0].Route.Kind != 2 || savedCodes.Entries[1].Route.Kind != 11 || savedCodes.Entries[2].Route.Kind != 12 {
		t.Fatalf("changed the saved numeric route codes: %s (%v)", encoded, err)
	}
}

func TestAssistantIsNotAnOpenItem(t *testing.T) {
	var w State[int]
	projectChat := Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "alpha", ID: 7}}
	if !w.Show(projectChat) {
		t.Fatal("project conversation did not open")
	}
	w.Show(Route{Kind: RouteAssistant})
	w.Show(Route{Kind: RouteConversation, Conversation: client.ConvRef{Project: "@tau", ID: 7}})
	if routes := w.Routes(); len(routes) != 1 || routes[0] != projectChat {
		t.Fatalf("Assistant became an open item: %v", routes)
	}
}
