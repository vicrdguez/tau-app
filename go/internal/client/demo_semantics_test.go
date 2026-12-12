package client

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"tau/design"
)

const steerRecording = "input steer notes-cli #4"

var streamingNotes = ConvRef{"notes-cli", 4}

func TestDemoStockQueueUsesExactRecordedAck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		edit   func(object, object, object)
		want   SubmissionID
		queued bool
	}{
		{name: "stock", want: 31, queued: true},
		{name: "named and grouped", want: 31, queued: true, edit: func(root, _, _ object) {
			window := fixtureWindow(obj(root["streams"])["open notes-cli #4"])
			window["name"] = "TOML config"
			row := obj(array(obj(obj(obj(root["calls"])["conversations notes-cli"])["result"])["items"])[0])
			row["name"], row["owner"] = "TOML config", object{"conversationId": 2, "taskId": 8}
		}},
		{name: "same text different request", edit: func(_, row, _ object) {
			obj(row["body"])["requestId"] = "r-another-request"
		}},
		{name: "same request ID different body", edit: func(_, row, _ object) {
			obj(row["body"])["text"] = "Another steer"
		}},
		{name: "ACK echoed another request", edit: func(_, _, ack object) {
			ack["requestId"] = "client:laptop:r-another-request"
		}},
		{name: "ACK not in this queue", want: 99, edit: func(_, _, ack object) {
			ack["id"] = json.Number("99")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := design.Fixture
			if tc.edit != nil {
				root, err := decodeObject(raw)
				if err != nil {
					t.Fatal(err)
				}
				row := obj(array(obj(root["local"])["outbox"])[0])
				ack := obj(obj(obj(obj(root["calls"])[steerRecording])["result"])["submission"])
				tc.edit(root, row, ack)
				raw, _ = json.Marshal(root)
			}
			clock, c, m := recordedDemo(t, raw)
			c.Show(Stage, streamingNotes)
			advanceDemo(clock, 2200*time.Millisecond)
			conv, _ := m.conv(streamingNotes)
			if len(conv.Queue) != 1 || conv.Queue[0].ID != 31 || len(conv.Tools) != 1 || !strings.Contains(conv.Tools[0].Output, "tests 4") {
				t.Fatalf("not the real later[1] frame: queue=%+v tools=%+v", conv.Queue, conv.Tools)
			}
			if len(m.Outbox) != 1 || m.Outbox[0].Kind != "input" || m.Outbox[0].State != WriteDone || m.Outbox[0].Submission != tc.want || m.Outbox[0].Queued != tc.queued {
				t.Fatalf("ordinary streaming must retain the exact steer receipt only (submission %d, queued %t): %+v", tc.want, tc.queued, m.Outbox)
			}
			c.Reconnect()
			advanceDemo(clock, 100*time.Millisecond)
			if p := m.Outbox[0]; p.Submission != tc.want || p.Queued != tc.queued {
				t.Fatalf("fresh queue lost the receipt correlation: %+v", p)
			}
			advanceDemo(clock, 4200*time.Millisecond)
			conv, _ = m.conv(streamingNotes)
			if len(conv.Queue) != 0 || m.Outbox[0].Queued {
				t.Fatal("the recorded placement did not remove queue membership")
			}
		})
	}
}

func TestDemoReplayManualRetryKeepsExactRecordedRequest(t *testing.T) {
	const replay WriteID = "w-01JCVB0P4Q8Z"
	_, server, epoch, err := DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{now: epoch}
	m := new(Model)
	env := Env{Now: func() time.Time { return clock.now }, After: clock.after, Local: server, Commit: func(f func(*Model)) { f(m) }}
	// Close before first frames, then restore the same memory profile. The
	// restored example is eligible for an explicit retry, not an auto-send.
	DemoWithScenario(design.Fixture, env, DemoOutboxReplay).Close()
	m = new(Model)
	c := DemoWithScenario(design.Fixture, env, DemoOutboxReplay)
	t.Cleanup(c.Close)
	transport := c.transport
	var bodies []string
	c.transport = func(r request, emit func(event)) func() {
		if r.op == writeOp && r.write.Kind == "input" {
			bodies = append(bodies, r.write.body)
		}
		return transport(r, emit)
	}
	c.Show(Stage, streamingNotes)
	advanceDemo(clock, 160*time.Millisecond)
	p, _ := pendingByID(m, replay)
	if len(bodies) != 0 || p.State != WriteUnknown || !p.CanRetry || p.RetryMode != RetryManual {
		t.Fatalf("restored example should require a manual retry: sends=%d receipt=%+v", len(bodies), p)
	}
	if err := c.Retry(replay); err != nil {
		t.Fatal(err)
	}
	advanceDemo(clock, 10*time.Millisecond)
	p, _ = pendingByID(m, replay)
	var exact struct {
		Local struct {
			Outbox []struct{ Body json.RawMessage }
		}
	}
	unmarshalDemo(t, design.Fixture, &exact)
	if !slices.Equal(bodies, []string{string(exact.Local.Outbox[1].Body)}) || p.State != WriteDone || p.Submission != 19 {
		t.Fatalf("manual retry must send the exact original request and recover submission 19: bodies=%q receipt=%+v", bodies, p)
	}
}

func TestDemoUnknownOutcomeLosesRepliesAndCutsWithHeldStreamingFrame(t *testing.T) {
	_, server, epoch, err := DemoProfile(design.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	clock, m := &fakeClock{now: epoch}, new(Model)
	c := DemoWithScenario(design.Fixture, Env{Now: func() time.Time { return clock.now }, After: clock.after, Local: server,
		Commit: func(f func(*Model)) { f(m) }}, DemoUnknownOutcome)
	t.Cleanup(c.Close)
	c.Show(Stage, streamingNotes)
	advanceDemo(clock, 160*time.Millisecond)
	before, _ := m.conv(streamingNotes)
	if !before.StreamLive || len(before.Queue) != 1 || len(before.Tools) != 1 || !strings.Contains(before.Tools[0].Output, "tests 4") || len(m.Outbox) != 1 || !m.Outbox[0].Queued {
		t.Errorf("expected live canonical streaming frame, with no seeded unknown: live=%t queue=%+v tools=%+v outbox=%+v", before.StreamLive, before.Queue, before.Tools, m.Outbox)
	}
	var fixture struct {
		Calls map[string]struct{ Request json.RawMessage }
	}
	unmarshalDemo(t, design.Fixture, &fixture)
	// Pin the wire boundary for answers: the exact normally successful
	// recording must lose its reply too. The native armed readback is driven
	// separately through the app, not by calling Answer from a scene helper.
	answer := fixture.Calls["answer render-core/w1:3:design#2"].Request
	var completions []writeReply
	cancel := c.transport(request{op: writeOp, write: writeCall{Kind: "answer", body: string(answer)}}, func(e event) {
		completions = append(completions, e.(writeCompleted).reply)
	})
	t.Cleanup(cancel)
	var seed struct {
		Local struct{ Outbox []struct{ Body inputBody } }
	}
	unmarshalDemo(t, design.Fixture, &seed)
	in := seed.Local.Outbox[1].Body
	id, err := c.Send(InputWrite{Conv: streamingNotes, Text: in.Text, Mode: in.Mode})
	if err != nil {
		t.Fatal(err)
	}
	advanceDemo(clock, 830*time.Millisecond)
	if p, _ := pendingByID(m, id); m.Link.State != LiveLink || p.State != WriteSending || len(completions) != 0 {
		t.Errorf("writes settled or streams cut prematurely: %+v, %+v, answer replies=%d", m.Link, p, len(completions))
	}
	advanceDemo(clock, 3010*time.Millisecond)
	assertStale := func() {
		t.Helper()
		p, _ := pendingByID(m, id)
		after, _ := m.conv(streamingNotes)
		if m.Link.State != Retrying || m.Link.EndReason != "" || m.WriteReady() || after.StreamLive || before.ReceivedAt != after.ReceivedAt || !slices.Equal(before.Entries, after.Entries) || !slices.Equal(before.Tools, after.Tools) || !slices.Equal(before.Queue, after.Queue) {
			t.Errorf("cut did not hold the last good conversation: link=%+v live=%t received=%+v", m.Link, after.StreamLive, after.ReceivedAt)
		}
		if p.State != WriteUnknown || p.CanRetry || p.Submission != 0 || c.Retry(id) == nil {
			t.Errorf("disconnected follow-up should be uncertain and not retryable yet: %+v", p)
		}
	}
	assertStale()
	if len(completions) != 1 || completions[0].outcome != callUnknown {
		t.Errorf("recorded answer should have one lost reply, not a server answer: %+v", completions)
	}
	c.Reconnect()
	advanceDemo(clock, 3*time.Second)
	assertStale()
	other, _, live := recordedDemo(t, design.Fixture)
	advanceDemo(other, 4*time.Second)
	if live.Link.State != LiveLink || !live.InboxLive() {
		t.Fatal("the unknown scenario cut another session")
	}
}

func advanceDemo(clock *fakeClock, d time.Duration) {
	for ; d > 0; d -= 10 * time.Millisecond {
		clock.advance(min(d, 10*time.Millisecond))
	}
}
