package client_test

import (
	"strings"
	"testing"

	"tau/go/internal/client"
)

func TestFM3CreateReceiptRefreshesConversationsBeforeNextPoll(t *testing.T) {
	l := liveWrites(t, false, "create", "input", "conversations", "options")
	// The transport opens the inbox and reads the two project lists
	// concurrently. The order of requests at the server is immaterial.
	for range 3 {
		x := l.take("inbox", "conversations")
		if x.name == "inbox" {
			x.reply <- emptyInbox
		} else {
			x.reply <- `{"result":{"items":[]}}`
		}
	}
	for !l.m.InboxLive() || len(l.m.Projects) != 2 || !l.m.Projects[0].ConversationsAt.Present || !l.m.Projects[1].ConversationsAt.Present {
		l.posted()()
	}
	id := sendWrite(t, l.c, client.Start{Project: "p", Model: "model", Text: "refresh when the create lands"})
	l.take("create").reply <- `{"result":{"conversation":77}}`
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone)
	polled := false
	for range 2 {
		x := l.take("conversations", "input")
		if x.name == "conversations" {
			if !strings.Contains(x.body, `"project":"p"`) {
				t.Fatalf("own create refreshed the wrong project: %s", x.body)
			}
			polled = true
			x.reply <- `{"result":{"items":[{"conversation":77,"state":"idle","name":"new receipt"}]}}`
		} else {
			x.reply <- inputDone
		}
		l.posted()()
	}
	if !polled || len(l.m.Conversations) != 1 || l.m.Conversations[0].Ref != (client.ConvRef{Project: "p", ID: 77}) {
		t.Fatalf("receipt did not refresh the conversations list immediately: %+v", l.m.Conversations)
	}
}
