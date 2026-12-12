//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tau/go/internal/local"
)

func TestNativeConnectPairsWithoutExposingCode(t *testing.T) {
	s := newServer(t)
	wire := observe(t, s.URL)
	w := launchWindow(t)
	w.Visible(`[text] "Connect to a tau server"`)
	server := w.Element(`[textField] "Server address"`)
	if w.Focused() != server {
		t.Fatal("Connect did not focus the address")
	}
	w.Run("type", "file:///not-a-server", "--settle")
	w.Key("Enter")
	w.Visible("Enter an HTTP(S) server address")
	w.Key("CmdOrCtrl+a")
	w.Run("type", wire.URL, "--settle")
	w.Key("Tab")
	if focus := w.Focused(); focus == "" || focus == server {
		t.Fatal("Tab did not focus the masked pairing field")
	}
	code := s.PairingCode(t, "from-connect")
	w.Run("type", code, "--settle")
	if strings.Contains(w.Run("snapshot", "--full"), code) {
		t.Fatal("raw pairing code was exposed in native accessibility")
	}
	w.Key("Enter")
	w.Visible(`[textField] "What do you want to work on?"`)
	w.Run("press", w.Element(`[button] "Home"`), "--settle")
	w.Visible(`[heading] "Nothing needs you"`)
	w.Visible("No projects yet")
	// Home content above requires the authenticated inbox and projects calls,
	// not just exiting Connect because the app received a pairing reply.
	wire.requireCalls(t, "pair", "inbox", "projects")
	// Read only: the native app remains the sole writer on this profile.
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(w.home, "tokens"))
	path := filepath.Join(w.home, "profile")
	profile, err := local.Open(path, nil)
	if err != nil {
		t.Fatal("cannot read the paired profile")
	}
	serverProfile, paired, err := profile.Current()
	if err != nil || !paired || serverProfile.Device() != "from-connect" {
		t.Fatal("native Connect did not persist the paired device")
	}
	token, err := serverProfile.Token()
	if err != nil || token == "" {
		t.Fatal("the private token adapter did not save a credential")
	}
	config, err := os.ReadFile(filepath.Join(path, "client.toml"))
	if err != nil || strings.Contains(string(config), token) || strings.Contains(string(config), code) {
		t.Fatal("client.toml was not readable or contained pairing credentials")
	}
	snapshot := w.Run("snapshot", "--full")
	if strings.Contains(snapshot, code) || strings.Contains(snapshot, token) {
		t.Fatal("the paired workspace exposed pairing credentials")
	}
}
