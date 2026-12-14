package client_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"tau/internal/client"
)

// Failure cases: lookup without demand/authentication, guessed address, synthetic
// project work, full initial window or bogus history for a known-empty chat,
// new input before a ready assignment and live open, unsupported calls or uploads,
// optimistic model/receipt readback, stale stop, lost durable request identity,
// and failure to recover read-only status after an admission refusal.
func TestServerChatZeroProjectsHTTP(t *testing.T) {
	l := liveWrites(t, true, "serverChat", "history", "projects", "models", "putAttachment", "getAttachment", "options", "conversations", "decision", "metrics", "timeline")
	var inbox, projects, models writeHTTP
	for inbox.name == "" || projects.name == "" || models.name == "" {
		x := l.take("inbox", "projects", "models")
		switch x.name {
		case "inbox":
			inbox = x
			x.reply <- emptyInbox
		case "projects":
			projects = x
			x.reply <- `{"result":{"items":[]}}`
		case "models":
			models = x
			x.reply <- `{"result":{"items":[{"model":"faux/a","name":"A","imageInput":true}]}}`
		}
	}
	until := func(ok func() bool) {
		t.Helper()
		for !ok() {
			l.posted()()
		}
	}
	until(func() bool { return l.m.ProjectsAt.Present && l.m.ModelsAt.Present && l.m.WriteReady() })
	ref := client.ConvRef{Project: "@tau", ID: 812}
	lookup := func(fields string) {
		t.Helper()
		x := l.take("serverChat")
		if x.body != `{}` {
			t.Fatalf("lookup was not an unscoped call: %s", x.body)
		}
		x.reply <- `{"result":{"project":"@tau","conversation":812,"state":"idle",` + fields + `}}`
	}
	conv := func() client.Conv {
		for _, c := range l.m.Open {
			if c.Ref == ref {
				return c
			}
		}
		return client.Conv{}
	}
	reject := func(w client.Write) {
		t.Helper()
		n := len(l.m.Outbox)
		if id, err := l.c.Send(w); id != "" || err == nil || len(l.m.Outbox) != n {
			t.Fatalf("admitted or queued unsupported/unready %T: %q %v, %+v", w, id, err, l.m.Outbox)
		}
	}
	in := client.InputWrite{Conv: ref, Text: "What should I do next?"}
	l.c.ShowServerChat()
	if l.m.ServerChat.Phase != client.ServerChatLoading || !l.m.Capabilities.ServerChat {
		t.Fatalf("not loading on demand: %+v", l.m.ServerChat)
	}
	reject(in)
	lookup(`"modelStatus":"unset"`)
	x := l.take("open")
	if x.body != `{"project":"@tau","conversation":812,"initialEntryLimit":6,"entryView":"compact"}` {
		t.Fatalf("open did not use the resolved compact address: %s", x.body)
	}
	x.reply <- `{"ops":[["r",{"conversation":{"id":812},"entries":[],"docs":{"pi.agent":{"cwd":"/server-home"}}}]]}`
	until(func() bool { return conv().StreamLive })
	if !conv().OlderDone || l.m.ServerChat.ModelStatus != client.ServerChatModelUnset || l.m.ServerChat.Ref != ref || l.m.ServerChat.State != client.Idle || l.m.ServerChatInputReady() {
		t.Fatalf("empty chat or model state not known: %+v, %+v", conv(), l.m.ServerChat)
	}
	l.c.Older(ref)
	l.c.WantLabel(ref)
	l.c.WatchHomeModels([]client.ConvRef{ref})
	l.c.ReadOptions(ref.Project)
	l.c.Watch(client.DecisionRef{Project: ref.Project, ID: "no"})
	l.c.WatchMetrics([]client.Query{{Project: ref.Project, Metric: "no", Range: client.Hour1}})
	reject(in)
	reject(client.Continue{Conv: ref})
	reject(client.Start{Project: ref.Project, Model: "faux/a", Text: "no"})
	reject(client.Bind{Project: ref.Project, Workdir: "/server-home"})
	reject(client.AddExtensions{Project: ref.Project, Extensions: []client.ExtensionID{"ext"}})
	reject(client.RemoveExtensions{Project: ref.Project, Extensions: []client.ExtensionID{"ext"}})
	reject(client.SetOptions{Project: ref.Project, Extension: "ext", Patch: map[string]client.Scalar{"test": {Kind: client.NullScalar}}})

	set := sendWrite(t, l.c, client.SetModel{Conv: ref, Model: "faux/a", Thinking: "low"})
	s := l.take("setModel")
	if s.body != `{"project":"@tau","conversation":812,"model":"faux/a","thinkingLevel":"low"}` {
		t.Fatalf("wrong shared model write: %s", s.body)
	}
	s.reply <- `{"result":{}}`
	lookup(`"modelStatus":"ready","model":"faux/a","thinkingLevel":"low"`)
	until(func() bool { return l.m.ServerChat.Phase == client.ServerChatAvailable })
	writeRow(t, &l.m, set, client.WriteDone)
	if l.m.ServerChatInputReady() || conv().Agent.Model != "" {
		t.Fatal("the receipt/summary supplied an optimistic stream model")
	}
	x.reply <- `{"ops":[["s",["docs","pi.agent","model"],{"provider":"faux","modelId":"a"}],["s",["docs","pi.agent","thinkingLevel"],"low"]]}`
	until(func() bool { return l.m.ServerChatInputReady() })

	// A second device switches the shared model. A stream change invalidates
	// the held readiness until a new summary agrees with the watched model.
	x.reply <- `{"ops":[["s",["docs","pi.agent","model","modelId"],"b"]]}`
	y := l.take("serverChat")
	reject(in)
	y.reply <- `{"result":{"project":"@tau","conversation":812,"state":"idle","modelStatus":"ready","model":"faux/b","thinkingLevel":"low"}}`
	until(func() bool { return l.m.ServerChatInputReady() })
	if l.m.ServerChat.Model != "faux/b" || conv().Agent.Model != "faux/b" {
		t.Fatal("shared model change lost")
	}
	withRef := in
	withRef.Attachments = []client.SnapshotRef{{ID: client.SnapshotID(strings.Repeat("a", 64) + ".txt"), Name: "note"}}
	reject(withRef)
	withCapture := in
	withCapture.Snapshots = []client.AttachmentSnapshot{{}}
	reject(withCapture)
	if _, err := l.c.GetAttachment(ref.Project, withRef.Attachments[0].ID, func(client.AttachmentData, error) {}); err == nil {
		t.Fatal("assistant attachment read allowed")
	}

	id := sendWrite(t, l.c, in)
	sent := l.take("input")
	var payload map[string]any
	if json.Unmarshal([]byte(sent.body), &payload) != nil || len(payload) != 4 || payload["project"] != "@tau" || payload["conversation"] != float64(812) || payload["text"] != in.Text || payload["requestId"] == nil || payload["requestId"] == "" {
		t.Fatalf("wrong text-only body: %s", sent.body)
	}
	var disk struct {
		Rows []struct{ Body, State string }
	}
	if json.Unmarshal(sent.before, &disk) != nil || !slices.ContainsFunc(disk.Rows, func(row struct{ Body, State string }) bool { return row.Body == sent.body && row.State == "sending" }) {
		t.Fatalf("input was not durably saved before dispatch: %s", sent.before)
	}
	x.reply <- `{"ops":[["s",["docs","pi.inbox"],{"items":[{"id":43,"content":"What should I do next?"}]}]]}`
	sent.reply <- inputDone
	until(func() bool {
		return slices.ContainsFunc(l.m.Outbox, func(p client.Pending) bool {
			return p.ID == id && p.Submission == 43 && p.State == client.WriteDone && p.Queued
		})
	})
	x.reply <- `{"ops":[["d",["docs","pi.inbox"]],["s",["entries"],[{"type":"full","entry":{"id":10,"conversationId":812,"kind":"pi.user","model":[{"content":"What should I do next?"}]}},{"type":"full","entry":{"id":11,"conversationId":812,"kind":"pi.assistant","model":[{"content":[{"type":"text","text":"Check the note first."}]}]}}]]]}`
	until(func() bool { return len(conv().Blocks) == 2 })
	if conv().Blocks[0].Text != in.Text || conv().Blocks[1].Text != "Check the note first." || writeRow(t, &l.m, id, client.WriteDone).Queued {
		t.Fatalf("readback did not follow the stream: %+v", conv())
	}
	x.reply <- `{"ops":[["s",["docs","pi.live"],{"run":{"taskId":22}}]]}`
	until(func() bool { return conv().Live.Task == 22 })
	reject(client.Stop{Conv: ref, Task: 21})
	stop := sendWrite(t, l.c, client.Stop{Conv: ref, Task: 22})
	l.take("stop").reply <- `{"result":{}}`
	until(func() bool {
		return slices.ContainsFunc(l.m.Outbox, func(p client.Pending) bool { return p.ID == stop && p.State == client.WriteDone })
	})
	if len(l.m.Projects) != 0 || len(l.m.Conversations) != 0 || len(l.m.Labels) != 0 {
		t.Fatalf("assistant became a synthetic workspace: %+v", l.m)
	}
	l.c.Show(client.Stage, client.ConvRef{})
	l.cancelled(x)
	if l.m.ServerChatInputReady() || !l.m.InboxLive() || len(conv().Blocks) != 2 {
		t.Fatal("leaving did not release only the Stage watch")
	}
	l.noWire()
}

func TestServerChatHTTPReconnectWaitingAndRestore(t *testing.T) {
	l := liveWrites(t, false, "serverChat", "history")
	inbox := l.inbox(emptyInbox)
	ref := client.ConvRef{Project: "@tau", ID: 74}
	if !ref.IsServerChat() || writeConv.IsServerChat() || (client.ConvRef{}).IsServerChat() {
		t.Fatal("outbox targets must be recognizable before lookup")
	}
	l.c.ShowServerChat()
	l.take("serverChat").reply <- `{"result":{"project":"@tau","conversation":74,"state":"idle","modelStatus":"ready","model":"faux/a"}}`
	frame := `{"ops":[["r",{"conversation":{"id":74},"entries":[],"docs":{"pi.agent":{"model":{"provider":"faux","modelId":"a"}}}}]]}`
	open := l.take("open")
	open.reply <- frame
	for !l.m.ServerChatInputReady() {
		l.posted()()
	}
	id := sendWrite(t, l.c, client.InputWrite{Conv: ref, Text: "Text in flight", Mode: client.Steer})
	interrupted := l.take("input")
	l.c.Reconnect()
	l.cancelled(interrupted)
	l.cancelled(open)
	l.cancelled(inbox)
	writeRow(t, &l.m, id, client.WriteUnknown)
	if l.m.ServerChatInputReady() || !l.m.CanSendServerChatInput() {
		t.Fatal("known-ready text cannot wait during reconnect, or new commands look live")
	}
	waiting := sendWrite(t, l.c, client.InputWrite{Conv: ref, Text: "Text entered offline"})
	writeRow(t, &l.m, waiting, client.WriteWaiting)
	for _, w := range []client.Write{client.Continue{Conv: ref}, client.SetModel{Conv: ref, Model: "faux/b"}, client.Stop{Conv: ref, Task: 22}} {
		if sent, err := l.c.Send(w); sent != "" || err == nil {
			t.Fatalf("an offline %T did not stay local", w)
		}
	}

	var reconnectInbox, lookup writeHTTP
	for reconnectInbox.name == "" || lookup.name == "" {
		x := l.take("inbox", "serverChat")
		if x.name == "inbox" {
			reconnectInbox = x
		} else {
			lookup = x
		}
	}
	lookup.reply <- `{"result":{"project":"@tau","conversation":74,"state":"idle","modelStatus":"unavailable","model":"faux/a"}}`
	l.take("open").reply <- frame
	reconnectInbox.reply <- emptyInbox
	const refused = `{"refused":{"code":"unknown_model","message":"Restore or select a model."}}`
	var replayed bool
	for range 2 {
		x := l.take("input")
		if x.body == interrupted.body {
			replayed = true
		} else if !strings.Contains(x.body, `"text":"Text entered offline"`) {
			t.Fatalf("retry changed its body: %s", x.body)
		}
		x.reply <- refused
	}
	if !replayed {
		t.Fatal("the interrupted row was not retried with its exact body")
	}
	for !slices.ContainsFunc(l.m.Outbox, func(p client.Pending) bool { return p.ID == id && p.State == client.WriteRefused }) {
		l.posted()()
	}
	p := writeRow(t, &l.m, id, client.WriteRefused)
	var savedDraft client.InputWrite
	saved, err := l.c.Restore(client.RefusedOnly(p), func(draft client.InputWrite) error {
		savedDraft = draft
		return nil
	})
	if err != nil || !saved || savedDraft.Conv != ref || !savedDraft.Conv.IsServerChat() || savedDraft.Text != "Text in flight" || savedDraft.Mode != client.Steer || slices.ContainsFunc(l.m.Outbox, func(p client.Pending) bool { return p.ID == id }) {
		t.Fatalf("restore did not preserve the refused draft: %+v, %v, %v", savedDraft, saved, err)
	}
	if l.m.CanSendServerChatInput() {
		t.Fatal("reconnect without a model enabled new input")
	}
}

func TestServerChatHTTPRefusalAndAdmittedRetry(t *testing.T) {
	l := liveWrites(t, false, "serverChat", "history", "continue")
	l.inbox(emptyInbox)
	l.c.ShowServerChat()
	ready := `{"result":{"project":"@tau","conversation":18,"modelStatus":"ready","model":"faux/a","state":"idle"}}`
	unavailable := `{"result":{"project":"@tau","conversation":18,"modelStatus":"unavailable","model":"faux/a","state":"failed","runFailureReason":"aborted"}}`
	l.take("serverChat").reply <- ready
	x := l.take("open")
	if x.body != `{"project":"@tau","conversation":18,"initialEntryLimit":6,"entryView":"compact"}` {
		t.Fatalf("wrong compact Assistant open: %s", x.body)
	}
	x.reply <- `{"ops":[["r",{"conversation":{"id":18},"entries":[],"docs":{"pi.agent":{"model":{"provider":"faux","modelId":"a"}}}}]]}`
	for !l.m.ServerChatInputReady() {
		l.posted()()
	}
	ref := client.ConvRef{Project: "@tau", ID: 18}
	id := sendWrite(t, l.c, client.InputWrite{Conv: ref, Text: "Accepted but no reply"})
	first := l.take("input")
	other := sendWrite(t, l.c, client.InputWrite{Conv: ref, Text: "Not admitted"})
	l.take("input").reply <- `{"refused":{"code":"unknown_model","message":"The model for @tau is unavailable."}}`
	status := l.take("serverChat")
	if l.m.ServerChatInputReady() || writeRow(t, &l.m, other, client.WriteRefused).Refusal.Code != "unknown_model" {
		t.Fatal("refusal did not fence new work and preserve its outbox row")
	}
	status.reply <- unavailable
	for l.m.ServerChat.Phase == client.ServerChatLoading {
		l.posted()()
	}
	if l.m.ServerChat.ModelStatus != client.ServerChatModelUnavailable || l.m.ServerChat.Model != "faux/a" || l.m.ServerChat.State != client.Failed || l.m.ServerChat.RunFailureReason != "aborted" || l.m.ServerChatInputReady() {
		t.Fatalf("lost unavailable model or read-only state: %+v", l.m.ServerChat)
	}
	if fresh, err := l.c.Send(client.Continue{Conv: ref}); fresh != "" || err == nil {
		t.Fatal("new continuation admitted without a ready model")
	}
	l.advance(20 * time.Second)
	l.cancelled(first)
	if !writeRow(t, &l.m, id, client.WriteUnknown).CanRetry {
		t.Fatal("unavailable model fenced an admitted request's retry")
	}
	if err := l.c.Retry(id); err != nil {
		t.Fatal(err)
	}
	retry := l.take("input")
	if retry.body != first.body {
		t.Fatalf("retry changed the admitted body: %s != %s", retry.body, first.body)
	}
	retry.reply <- inputDone
	l.posted()()
	writeRow(t, &l.m, id, client.WriteDone)
	if l.m.ServerChatInputReady() {
		t.Fatal("retry receipt enabled new input")
	}
}
