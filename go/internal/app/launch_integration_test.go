package app

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

func TestWorkspaceConnectUsesSavedSubmitBinding(t *testing.T) {
	for _, tc := range []struct {
		name          string
		move, refused bool
	}{
		{name: "default Enter"},
		{name: "saved Ctrl-G", move: true},
		{name: "saved Ctrl-G beside refused entry", move: true, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := local.Memory()
			if tc.move {
				if err := profile.EditSetting([]string{"keys", "connect.submit", "<CR>"}, "<C-g>"); err != nil {
					t.Fatal(err)
				}
			}
			const refusedCommand = "invalid-override-sentinel"
			if tc.refused {
				if err := profile.EditSetting([]string{"keys", refusedCommand, "g"}, "<C-x>"); err != nil {
					t.Fatal(err)
				}
			}
			const address = "http://127.0.0.1:6283"
			const refusal = "That code does not work"
			attempts := make(chan bool, 4)
			tt := ui.NewTester(func() {
				MountRoot(RootOptions{Profile: profile, Paired: workspaceMount,
					Pair: func(_ context.Context, _ local.Profile, url, code string, allowHTTP bool) (local.Server, error) {
						attempts <- url == address && code == testPairCode+"7" && !allowHTTP
						return local.Server{}, client.PairCodeRefused
					},
				})
			}, 1000, 700)
			t.Cleanup(tt.Close)
			enterPairFields(t, tt, address, testPairCode)
			assertConnectNoSecrets(t, tt)
			assertInactive := func(mods ui.Modifiers, key ui.Key, name string) {
				t.Helper()
				tt.Key(mods, key)
				if len(attempts) != 0 || tt.HasExactText("pairing…") || tt.HasText(refusal) {
					t.Fatalf("inactive %s binding submitted Connect", name)
				}
				if !tt.Focused("Pairing code") {
					t.Fatalf("inactive %s binding moved focus off the pairing code", name)
				}
			}
			if tc.refused {
				assertInactive(ui.Ctrl, ui.KeyX, "refused Ctrl-X")
				if tt.HasText(refusedCommand) {
					t.Fatal("Connect exposed a refused settings entry")
				}
			}
			if tc.move {
				assertInactive(0, ui.KeyEnter, "Enter")
			} else {
				assertInactive(ui.Ctrl, ui.KeyG, "Ctrl-G")
			}
			// The request must use the field as drawn after the inactive key.
			tt.Type("7")
			assertConnectNoSecrets(t, tt)
			if tc.move {
				tt.Key(ui.Ctrl, ui.KeyG)
			} else {
				tt.Key(0, ui.KeyEnter)
			}
			assertConnectProblem(t, tt, refusal, "code")
			assertConnectNoSecrets(t, tt)
			if len(attempts) != 1 || !<-attempts {
				t.Fatal("the active key must submit the drawn loopback address and code exactly once, with the remote HTTP consent flag unset")
			}
		})
	}
}
