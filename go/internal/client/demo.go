package client

import (
	"encoding/json"
	"time"
)

const (
	demoLatency   = 10 * time.Millisecond
	demoStep      = time.Second
	demoHeartbeat = 15 * time.Second
)

// Demo plays design.Fixture through the normal session in place of HTTP.
// Pass the memory server from DemoProfile in env.Local and use the returned
// epoch as the event loop's starting time when reproducing a scene. With a
// real clock, only metric intervals shift, once, onto its ten-second grid.
// Handshake, calls and first frames take 10 ms each. Per stream attempt,
// later frames are one second apart, then heartbeats arrive every 15 s of
// silence. Matching recorded answers also advance the decision and inbox
// readbacks for this session; unrecorded writes do not change the replay.
func Demo(fixture []byte, env Env) *Client {
	return DemoWithScenario(fixture, env, DemoNormal)
}

// DemoWithScenario selects alternate replay behavior for tests and renders.
// Routes, focus and all presentation still belong to the caller.
func DemoWithScenario(fixture []byte, env Env, scenario DemoScenario) *Client {
	if env.Now == nil {
		env.Now = time.Now
	}
	now := env.Now()
	var cutAt time.Time
	if scenario == DemoOffline || scenario == DemoUnknownOutcome {
		cutAt = now.Add(time.Second)
	}
	severed := func() bool { return !cutAt.IsZero() && !env.Now().Before(cutAt) }
	f, err := loadDemoFixture(fixture, scenario, now)
	labels := demoLabels(obj(obj(f.root["local"])["firstInput"]))
	var boot struct{ Local map[string]json.RawMessage }
	_ = json.Unmarshal(fixture, &boot)
	return openSession(env, func(r request, emit func(event)) func() {
		if scenario == DemoUnknownOutcome && r.op == writeOp && !severed() && lostDemoWrite(r.write) {
			// The cut closes this HTTP attempt without a wire reply. Do
			// not apply any recorded success to the server replay.
			return env.After(cutAt.Sub(env.Now()), func() { emit(writeCompleted{}) })
		}
		switch r.op {
		case handshakeOp:
			// The recorded server speaks protocol 1; don't construct a wire
			// client or load a token just to establish that.
			return env.After(demoLatency, func() {
				if err != nil {
					emit(handshakeResult{incompatible: true, message: err.Error()})
					return
				}
				if severed() {
					emit(handshakeResult{})
					return
				}
				var caps Capabilities
				discovery := obj(obj(obj(f.root["server"])["discovery"])["reply"])
				for _, name := range array(obj(discovery["refused"])["calls"]) {
					switch name {
					case "putAttachment":
						caps.PutAttachment = true
					case "getAttachment":
						caps.GetAttachment = true
					}
				}
				emit(handshakeResult{ready: true, labels: labels, capabilities: caps})
				labels = nil
			})
		case streamOp:
			return replayFixtureStream(env, r, f, cutAt, emit)
		case readOp:
			return env.After(demoLatency, func() {
				if severed() {
					emit(readResult{}) // no reply; keep the last successful poll
					return
				}
				emit(fetchRead(r, f.read))
			})
		case writeOp, getAttachmentOp:
			return env.After(demoLatency, func() {
				// With no reply, the real write deadline owns the outcome.
				if !severed() {
					emit(writeRequest(r, f.write))
				}
			})
		case answerCheckOp:
			return env.After(demoLatency, func() {
				if severed() {
					return
				}
				emit(writeRequest(r, func(string, []byte) wireReply {
					return f.read(request{op: readOp, key: readKey{kind: decisionCall, decision: r.check.Decision}})
				}))
			})
		}
		return func() {}
	}, f.outboxSeed(boot.Local["outbox"]))
}

func lostDemoWrite(w writeCall) bool {
	if w.Kind == "answer" {
		return true
	}
	var in inputBody
	return w.Kind == "input" && json.Unmarshal([]byte(w.body), &in) == nil && in.Mode == FollowUp
}

func replayFixtureStream(env Env, r request, f demoFixture, cutAt time.Time, emit func(event)) func() {
	if !cutAt.IsZero() && !env.Now().Before(cutAt) {
		// The session still opens attempts, but the connection never yields a frame.
		return env.After(demoLatency, func() { emit(streamEnd{}) })
	}
	frames := f.stream(r)
	fastUpdates := 0
	if f.scenario == DemoUnknownOutcome && r.stream.kind == openStream && r.stream.project == "notes-cli" && r.stream.conv == 4 {
		// Deliver the same two tool-output ops Rust takes for this scene,
		// as separate frames after the protocol's single first replacement.
		fastUpdates = 2
	}
	var doc wireDocument
	var cancel func()
	closed, first := false, true
	seenAnswers := 0
	var next func()
	schedule := func(delay time.Duration) func() {
		if !cutAt.IsZero() {
			delay = min(delay, max(0, cutAt.Sub(env.Now())))
		}
		return env.After(delay, next)
	}
	next = func() {
		var e event
		switch {
		case !cutAt.IsZero() && !env.Now().Before(cutAt):
			e = streamEnd{} // transport cut, not an SSE end reason
		case len(frames) != 0:
			e = f.demoFrame(r, &doc, frames[0], first)
			frames, first = frames[1:], false
		case r.stream.kind == inboxStream && seenAnswers != len(f.answers):
			// A quiet inbox still sees recorded writes on its next tick.
			e = f.projectFrame(r, wireUpdate{root: doc.root})
		default:
			e = streamHeartbeat{}
		}
		seenAnswers = len(f.answers)
		emit(e)
		if _, ended := e.(streamEnd); ended {
			return
		}
		if !closed {
			delay := demoStep
			switch {
			case len(frames) == 0:
				delay = demoHeartbeat
			case fastUpdates > 0:
				delay = demoLatency
				fastUpdates--
			}
			cancel = schedule(delay)
		}
	}
	// An unsupported stream has no first frame, not a fabricated empty one.
	if len(frames) == 0 {
		return env.After(demoLatency, func() { emit(streamEnd{message: errFixtureMissing.Error()}) })
	}
	cancel = schedule(demoLatency)
	return func() {
		closed = true
		cancel()
	}
}

func (fixture demoFixture) demoFrame(r request, doc *wireDocument, value any, first bool) event {
	raw, _ := json.Marshal(value)
	f, err := parseWireFrame(raw)
	if err != nil {
		return streamEnd{message: err.Error()}
	}
	if f.end != "" {
		return streamEnd{reason: f.end}
	}
	if first && !isWireSnapshot(f.ops) {
		return streamEnd{message: "demo stream did not begin with a replacement"}
	}
	u, err := doc.apply(f.ops)
	if err != nil {
		return streamEnd{message: err.Error()}
	}
	u.first = first
	return fixture.projectFrame(r, u)
}

func (f demoFixture) projectFrame(r request, u wireUpdate) event {
	if r.stream.kind == inboxStream {
		u.root = f.inboxView(u.root)
	}
	frame, err := projectFrame(r, u)
	if err != nil {
		return streamEnd{message: err.Error()}
	}
	return frame
}
