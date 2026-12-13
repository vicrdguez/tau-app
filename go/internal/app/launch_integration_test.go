package app

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

func TestWorkspaceConnectIgnoresSavedSubmitBinding(t *testing.T) {
	profile := local.Memory()
	const legacyCommand = "invalid-override-sentinel"
	if err := profile.EditSettings([]local.SettingEdit{
		{Path: []string{"keys", "connect.submit", "<CR>"}, Value: "<C-g>"},
		{Path: []string{"keys", legacyCommand, "g"}, Value: "<C-x>"},
	}, nil); err != nil {
		t.Fatal(err)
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
	for _, key := range []ui.Key{ui.KeyG, ui.KeyX} {
		tt.Key(ui.Ctrl, key)
		if len(attempts) != 0 || tt.HasExactText("pairing…") || tt.HasText(refusal) || !tt.Focused("Pairing code") {
			t.Fatal("legacy key submitted Connect or moved focus")
		}
	}
	if tt.HasText(legacyCommand) {
		t.Fatal("Connect exposed a legacy settings entry")
	}
	// Enter must use the field as drawn after the inactive keys.
	tt.Type("7")
	assertConnectNoSecrets(t, tt)
	tt.Key(0, ui.KeyEnter)
	assertConnectProblem(t, tt, refusal, "code")
	assertConnectNoSecrets(t, tt)
	if len(attempts) != 1 || !<-attempts {
		t.Fatal("Enter must submit the drawn loopback address and code exactly once, with the remote HTTP consent flag unset")
	}
}
