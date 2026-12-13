package client

import (
	"encoding/json"
	"testing"

	"tau/design"
)

func TestFC2DemoStockOutboxReplay(t *testing.T) {
	_, server, clock, err := DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	var stock struct {
		Local struct {
			Outbox []struct {
				Call, State string
				Body        json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(design.Fixture, &stock); err != nil {
		t.Fatal(err)
	}
	var body json.RawMessage
	for _, row := range stock.Local.Outbox {
		if row.Call == "input" && row.State == "unknown" {
			if body != nil {
				t.Fatal("more than one recorded unknown input")
			}
			body = row.Body
		}
	}
	request, err := decodeObject(body)
	if err != nil {
		t.Fatal(err)
	}
	f, err := loadDemoFixture(design.Fixture, DemoNormal, clock)
	if err != nil {
		t.Fatal(err)
	}
	type submission struct {
		ID             SubmissionID
		ConversationID ConversationID
		RequestID      string
		Type, Status   string
		Entry          EntryID
	}
	want := submission{ID: 19, ConversationID: 4, RequestID: "client:laptop:r-01JCVB0P4Q8Z", Type: "input", Status: "placed", Entry: 24}
	if server.Device() != "laptop" {
		t.Fatalf("stock replay is for laptop, got %q", server.Device())
	}
	for attempt := 1; attempt <= 2; attempt++ {
		var got struct{ Submission submission }
		reply := fixtureWriteReply(f.root, "input", body)
		if err := reply.decodeResult(&got); reply.kind != wireDone || err != nil || got.Submission != want {
			t.Errorf("attempt %d: got %s (%v), want one recorded submission %+v", attempt, reply.result, reply.err, want)
		}
	}
	for field, value := range map[string]any{
		"project": "render-core", "conversation": 5,
		"text": "A different input with the same request ID.", "whenBusy": "steer",
	} {
		original := request[field]
		request[field] = value
		other, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		if reply := fixtureWriteReply(f.root, "input", other); reply.kind != wireUnknown || reply.err != errFixtureMissing {
			t.Errorf("changed %s matched a recording: %+v", field, reply)
		}
		request[field] = original
	}
}

func TestDemoWriteResponderUsesOnlyRecordedOperations(t *testing.T) {
	f, err := decodeObject(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	const create = `{"workflow":"w1","project":"render-core"}`
	var created struct{ Conversation uint64 }
	reply := fixtureWriteReply(f, "create", []byte(create))
	if reply.kind != wireDone || reply.decodeResult(&created) != nil || created.Conversation != 9 {
		t.Fatalf("recorded create: %+v", reply)
	}
	const input = `{"project":"notes-cli","conversation":4,"text":"Also keep the ` + "`NOTES_CONFIG`" + ` environment variable working; it should win over both files.","requestId":"new-demo-id","whenBusy":"steer"}`
	var queued struct {
		Submission struct {
			ID        uint64
			RequestID string
		}
	}
	reply = fixtureWriteReply(f, "input", []byte(input))
	if reply.kind != wireDone || json.Unmarshal(reply.result, &queued) != nil || queued.Submission.ID != 31 || queued.Submission.RequestID != "client:laptop:new-demo-id" {
		t.Fatalf("recorded steer with its correlated request ID: %+v", reply)
	}
	for _, body := range []string{`{"workflow":"other","project":"render-core"}`, `{"workflow":"w1","project":"missing"}`} {
		if reply := fixtureWriteReply(f, "create", []byte(body)); reply.kind != wireUnknown {
			t.Fatalf("unsupported create got an invented result: %+v", reply)
		}
	}
}
