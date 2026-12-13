package client

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// DemoScenario selects fixture data and transport behavior, not a view model.
type DemoScenario uint8

const (
	DemoNormal DemoScenario = iota
	// DemoStreaming starts render-core #7 with an open Mermaid fence and
	// closes it on that stream's first later frame.
	DemoStreaming
	// DemoOwnerEdges adds an unlisted owner of #2 and a #3/#4 cycle in render-core.
	DemoOwnerEdges
	// DemoGap uses the fixture's first-open and reopen examples for render-core
	// #3 and #7 respectively. Reconnect after receiving #7's initial frame.
	DemoGap
	// DemoStopping and DemoRevoked end active streams instead of replaying
	// their later updates. Each end arrives one second after its first frame.
	DemoStopping
	DemoRevoked
	// DemoOffline replays the initial snapshots, then cuts the transport one
	// second after session start and stays down. The normal retry and offline
	// timers run; no stream or poll is made fresh after the cut.
	//
	// For Offline Home, use DemoWithScenario with DemoProfile's paired server
	// and Env.Now advancing from its fixture epoch. After mounting Home, call
	// Tester.Advance(160*time.Millisecond) for the live snapshot, then
	// Tester.Advance(time.Second) for Retrying, then Tester.Advance(time.Minute)
	// for Offline. The last rows are retained, and Offline's timestamp is the
	// cut, not the last frame or the 60-second deadline. No route changes.
	DemoOffline
	// DemoOutboxReplay imports the fixture's conditional outbox examples.
	// The follow-up uses the recorded replay reply; no transport is cut.
	// This exercises first-connect and exact-body retry, not unknown-outcome.
	DemoOutboxReplay
	// DemoUnknownOutcome opens the streaming notes-cli #4 snapshot as of
	// later[1]. Send a follow-up and confirm a revise through normal armed
	// readback before +1s from session start. The cut loses both replies
	// and leaves the last good frames stale. At +4s (3s after the cut),
	// open Outbox on notes-cli #4 for the canonical unknown-outcome scene.
	// Use DemoProfile's paired server and advance Env.Now from its epoch.
	DemoUnknownOutcome
)

//go:embed demo_overlay.json
var demoOverlay []byte

// Pointers address the fixture before protocol decoding. The overlay only
// sets fields or appends text. Reuse the wire tree's edit rules
// rather than adding a second general-purpose JSON patch implementation.
func patchDemo(root object, overlay []byte) (object, error) {
	var patches []struct {
		Path, Op string
		Value    json.RawMessage
	}
	if err := json.Unmarshal(overlay, &patches); err != nil {
		return nil, err
	}
	unescape := strings.NewReplacer("~1", "/", "~0", "~")
	for _, p := range patches {
		pointer, ok := strings.CutPrefix(p.Path, "/")
		if !ok {
			return nil, fmt.Errorf("demo overlay: invalid pointer %q", p.Path)
		}
		path := wirePath{}
		var container any = map[string]any(root)
		for _, part := range strings.Split(pointer, "/") {
			var step any = unescape.Replace(part)
			if _, ok := container.([]any); ok {
				i, err := strconv.Atoi(part)
				if err != nil || i < 0 {
					return nil, fmt.Errorf("demo overlay: invalid array index in %q", p.Path)
				}
				step = i
			}
			path = append(path, step)
			container, _ = wireChild(container, step)
		}
		var value any
		d := json.NewDecoder(strings.NewReader(string(p.Value)))
		d.UseNumber()
		if err := d.Decode(&value); err != nil {
			return nil, fmt.Errorf("demo overlay %q: %w", p.Path, err)
		}
		verb := "s"
		switch p.Op {
		case "":
		case "append":
			verb = "a"
		default:
			return nil, fmt.Errorf("demo overlay: unknown operation %q", p.Op)
		}
		next, err := editWireAt(map[string]any(root), path, verb, []any{value})
		if err != nil {
			return nil, fmt.Errorf("demo overlay %q: %w", p.Path, err)
		}
		root = obj(next)
	}
	return root, nil
}

func (f demoFixture) script(label string, r request, record object) (first any, later []any) {
	if f.scenario == DemoGap {
		examples := obj(f.root["examples"])
		if label == "open render-core #3" && r.after == 0 {
			return obj(examples["gap rule, first open"])["first"], nil
		}
		gap := obj(examples["gap rule"])
		held := EntryID(unsigned(gap["held"]))
		if label == "open render-core #7" && held != 0 && r.after >= held {
			return gap["first"], nil
		}
	}
	return record["first"], array(record["later"])
}

func scenarioOverlay(s DemoScenario) []byte {
	switch s {
	case DemoStreaming:
		return []byte(`[
			{"path":"/streams/open render-core #7/first/ops/0/1/docs/pi.live/generation/message/content/0/text", "value":"The log flows through the export tool.\n\n` + "```" + `mermaid\nflowchart LR\n  A[Event log] --> B[NDJSON]\n"},
			{"path":"/streams/open render-core #7/later/0/ops/0/2", "value":"` + "```" + `\n"}
		]`)
	case DemoOwnerEdges:
		return []byte(`[
			{"path":"/calls/conversations render-core (two pages)/pages/0/result/items/0/owner", "value":{"conversationId":99,"taskId":17}},
			{"path":"/calls/conversations render-core (two pages)/pages/0/result/items/1/owner", "value":{"conversationId":4,"taskId":18}},
			{"path":"/calls/conversations render-core (two pages)/pages/0/result/items/2/owner", "value":{"conversationId":3,"taskId":19}}
		]`)
	}
	return nil
}
