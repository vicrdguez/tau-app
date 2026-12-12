package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
)

type faultRestart struct {
	ref      client.DecisionRef
	previous client.TaskID
}

func (h *authorityHarness) assertFaultRestarts(want ...faultRestart) {
	h.Helper()
	if !slices.Equal(h.restarted, want) {
		h.Fatalf("fault hide callbacks = %v, want %v", h.restarted, want)
	}
}

func (h *authorityHarness) confirmAgain() authorityCall {
	h.Helper()
	h.tt.Advance(400 * time.Millisecond)
	h.press(ui.KeyY)
	return h.take("answer")
}

// Build decision detail or a repeated answer receipt from the fault fixture,
// retaining the recorded answer's body. Missing annotations make the
// detail inconclusive without invalidating the basis for an exact retry.
func (h *authorityHarness) faultWire(receipt bool, task client.TaskID, by string, notes bool) string {
	h.Helper()
	wire := h.wire("calls", "decision", "render-core/"+string(authorityFault.ID))
	if receipt {
		wire = h.wire("calls", "answer render-core/w1:6:design#1 (send the same answer again after the fault)")
	}
	var reply map[string]any
	if err := json.Unmarshal([]byte(wire), &reply); err != nil {
		h.Fatal(err)
	}
	d := reply["result"].(map[string]any)["decision"].(map[string]any)
	d["continuation"], d["by"] = task, by
	if notes {
		d["annotations"] = []any{map[string]any{
			"text": "Original faulted note", "attachments": []any{map[string]any{"id": h.pngRef.ID, "name": h.pngRef.Name}},
		}}
	} else {
		delete(d, "annotations")
	}
	b, err := json.Marshal(reply)
	if err != nil {
		h.Fatal(err)
	}
	return string(b)
}

func (h *authorityHarness) faultRequest() string {
	return fmt.Sprintf(`{"project":"render-core","decision":"w1:6:design#1","basis":17,"choice":"approve","annotations":[{"text":"Original faulted note","attachments":[{"id":%q,"name":"capture.png"}]}]}`, h.pngRef.ID)
}

func TestFA6FaultRestartRequiresMatchingLocalReceipt(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		hideOld     bool
	}{
		{"unchanged task", client.WriteDone, false},
		{"refused", client.WriteRefused, false},
		{"still open", client.WriteNotRecorded, false},
		{"other device", client.WriteRefused, false},
		{"lost but proved recorded", client.WriteDone, true},
		{"exact retry in same shell", client.WriteDone, true},
		{"exact retry in fresh shell", client.WriteDone, false},
		{"recovered in fresh shell", client.WriteDone, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := Route{Kind: RouteDecision, Decision: authorityFault}
			h := newAuthorityHarness(t, route, 999, nil)
			origin := h // a fresh shell dials the same fixture server
			h.readPNG()
			h.openAgain()
			h.echo("◆ SEND AGAIN")
			x := h.confirmAgain()
			assertAuthorityBody(t, x, h.faultRequest())
			h.assertFaultRestarts()
			wantFocus := StageRegion
			switch tc.name {
			case "unchanged task":
				x.reply <- h.faultWire(true, 19, "laptop", true)
			case "refused":
				x.reply <- `{"refused":{"code":"extension_not_loaded","message":"The extension is not loaded"}}`
				wantFocus = FloatRegion // the existing sending float becomes the refusal
			default:
				h.detail.Store(h.faultWire(false, 19, "laptop", false))
				h.loseAnswer(x)
				h.assertFaultRestarts()
				h.noWrite()
				if tc.name == "exact retry in fresh shell" || tc.name == "recovered in fresh shell" {
					h.c.Close()
					h = newAuthorityHarness(t, Route{Kind: RouteHome}, 999, h)
					h.wait(func() bool { return hasRecoveryState(h, "answer", client.WriteUnknown) })
					if h.a.Route().Kind != RouteHome || h.a.Focus() != StageRegion {
						t.Fatal("restoring the outbox moved the stage")
					}
					h.noWrite()
					h.outbox()
					h.press(ui.KeyEnter) // only the user can return to the basis
					h.wait(func() bool {
						m := h.model.Peek()
						d := recoveryDecision(&m, authorityFault)
						return d.HasText && d.Basis == 17 && d.Continuation == 19
					})
					h.echo("# Protocol version in `tau --version`")
					h.noWrite()
				}
				if tc.name == "exact retry in same shell" || tc.name == "exact retry in fresh shell" {
					if h != origin {
						h.readPNG()
					}
					h.openAgain()
					h.echo("may have been recorded")
					h.echo("Original faulted note")
					h.echo("capture.png")
					h.press(ui.KeyY) // a stored body still requires a fresh armed readback
					h.noWrite()
					y := h.confirmAgain()
					assertAuthorityBody(t, y, x.body)
					h.assertFaultRestarts()
					y.reply <- h.faultWire(true, 33, "laptop", true)
				} else {
					// The next fresh inbox and decision read settle the lost reply.
					switch tc.name {
					case "still open":
						origin.first.Store(`{"ops":[["r",{"render-core":{"w1:6:design":{"id":"w1:6:design#1","title":"Review the design","requestedAt":1794655500000,"conversation":6}}}]]}`)
					case "other device":
						origin.detail.Store(h.faultWire(false, 33, "phone", true))
					default:
						origin.detail.Store(h.faultWire(false, 33, "laptop", true))
					}
					if tc.name == "recovered in fresh shell" {
						h.a.FocusSidebar()
						wantFocus = SidebarRegion
					}
					h.c.Reconnect()
				}
			}
			h.wait(func() bool { return hasRecoveryState(h, "answer", tc.state) })
			m := h.model.Peek()
			p := answerPending(&m, authorityFault)
			if tc.state == client.WriteDone {
				continuation := client.TaskID(33)
				if tc.name == "unchanged task" {
					continuation = 19
				}
				recovered := tc.name == "lost but proved recorded" || tc.name == "recovered in fresh shell"
				if !p.AnswerCleared || p.AnswerPick != "approve" || p.Continuation != continuation ||
					p.AnswerRecovered != recovered || p.Repeated != !recovered {
					t.Fatalf("expected matching answer evidence for task %d (recovered=%t), got %+v", continuation, recovered, p)
				}
			}
			if tc.name == "other device" && (p.Refusal.Code != "conflict" || recoveryDecision(&m, authorityFault).By != "phone") {
				t.Fatal("prior device's answer did not settle as a conflict")
			}
			if tc.hideOld {
				h.assertFaultRestarts(faultRestart{authorityFault, 19})
				h.echo("Sent again · w1.design_answer runs again in #6")
				t.Logf("matched %s with continuation %d; hid only pinned task 19", h.pngRef.ID, p.Continuation)
			} else {
				h.assertFaultRestarts()
			}
			if h.a.Route() != route || h.a.Focus() != wantFocus || len(h.drafts) != 2 {
				t.Fatal("server evidence changed route/focus or cleared unrelated drafts")
			}
			h.noWrite()
		})
	}
}
