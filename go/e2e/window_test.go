//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"tau/go/internal/local"
)

var buildWindow = sync.OnceValue(func() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	for _, target := range []struct{ binary, pkg string }{
		{"tau-go", "./go/cmd/tau-go"},
		{"mygo-automation", "github.com/egoist/mygo/plugins/automation/cmd/mygo-automation"},
	} {
		cmd := exec.CommandContext(ctx, "go", "build", "-tags", "e2e", "-o", filepath.Join(scratch, target.binary), target.pkg)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("build %s: %w\n%s", target.pkg, err, out)
		}
	}
	return nil
})

type window struct {
	t            *testing.T
	home, socket string
}

// launchWindow opens the actual tagged application with a fresh profile (use
// --demo for fixture-only native journeys). launchPairedWindow pre-pairs a
// real isolated profile, leaving no need to type a credential via automation.
func launchWindow(t *testing.T, args ...string) *window {
	t.Helper()
	w := newWindow(t)
	w.start(args...)
	return w
}

func launchPairedWindow(t *testing.T, s *server, address, device string, edits ...local.SettingEdit) *window {
	t.Helper()
	w := newWindow(t)
	// local.Open selects its real private-file token adapter via this env.
	// Like t.Setenv, native journeys that seed a profile must run serially.
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(w.home, "tokens"))
	p, err := local.Open(filepath.Join(w.home, "profile"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(edits) != 0 {
		if err := p.EditSettings(edits, nil); err != nil {
			t.Fatal(err)
		}
	}
	pair(t, s, p, address, device)
	w.start()
	return w
}

func newWindow(t *testing.T) *window {
	t.Helper()
	if !filepath.IsAbs(os.Getenv("TAU_ASSETS")) {
		t.Fatal("set TAU_ASSETS to the absolute assets directory (or run nix run .#go-e2e)")
	}
	if err := buildWindow(); err != nil {
		t.Fatal(err)
	}
	home, err := os.MkdirTemp(scratch, "w-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	socket := filepath.Join(home, "app.sock")
	if err := socketFits(socket); err != nil {
		t.Fatal(err)
	}
	return &window{t: t, home: home, socket: socket}
}

func (w *window) start(args ...string) {
	w.t.Helper()
	cmd := exec.Command(filepath.Join(scratch, "tau-go"), args...)
	cmd.Dir = w.home
	cmd.Env = append(privateEnv(w.home), "MYGO_AUTOMATION="+w.socket,
		"TAU_CLIENT_DIR="+filepath.Join(w.home, "profile"), "TAU_TOKEN_DIR="+filepath.Join(w.home, "tokens"))
	for _, key := range []string{"TAU_ASSETS", "DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "LD_LIBRARY_PATH"} {
		if val, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+val)
		}
	}
	if err := cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	w.t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case err := <-done:
			if err != nil {
				w.t.Errorf("native tau-go exited: %v (output withheld)", err)
			}
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			w.t.Error("native tau-go did not close on SIGTERM")
		}
	})
	deadline := time.After(10 * time.Second)
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if info, err := os.Stat(w.socket); err == nil && info.Mode()&os.ModeSocket != 0 {
			break
		}
		select {
		case err := <-done:
			done <- err
			w.t.Fatalf("native tau-go exited before automation attached: %v (output withheld)", err)
		case <-deadline:
			w.t.Fatal("native tau-go did not open its automation socket; need an interactive desktop")
		case <-tick.C:
		}
	}
	if out := w.Run("open", "--socket", w.socket); !strings.Contains(out, `[content] "tau Go"`) {
		w.t.Fatal("automation did not find a real tau Go window")
	}
	w.t.Cleanup(func() { _, _ = w.call("close") })
}

func (w *window) call(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(scratch, "mygo-automation"), append(args, "--session", filepath.Base(w.home))...)
	cmd.Env = privateEnv(w.home)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (w *window) Run(args ...string) string {
	w.t.Helper()
	out, err := w.call(args...)
	if err != nil {
		// Arguments and snapshots can contain field values; leave them out.
		w.t.Fatalf("native automation %s: %v (output withheld)", args[0], err)
	}
	return out
}

func (w *window) Key(keys ...string) {
	w.t.Helper()
	for _, key := range keys {
		w.Run("key", key, "--settle")
	}
}

func (w *window) Wait(text string) {
	w.t.Helper()
	if _, err := w.call("wait", "--text", text, "--timeout", "6s"); err != nil {
		w.t.Fatalf("native window did not show %q: %v", text, err)
	}
}

// Element returns a native automation ref from a labeled snapshot row.
func (w *window) Element(fragment string) string {
	w.t.Helper()
	for _, line := range strings.Split(w.Run("snapshot", "--full"), "\n") {
		if strings.Contains(line, fragment) {
			return strings.Fields(line)[0]
		}
	}
	w.t.Fatalf("native window has no element matching %q", fragment)
	return ""
}

func (w *window) Visible(fragment string) {
	w.t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range strings.Split(w.Run("snapshot", "--full"), "\n") {
			if strings.Contains(line, fragment) && !strings.Contains(line, " offscreen") {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("native window did not paint %q", fragment)
}

func (w *window) Focused() string {
	w.t.Helper()
	for _, line := range strings.Split(w.Run("snapshot", "--full"), "\n") {
		if strings.Contains(line, " focused") {
			return strings.Fields(line)[0]
		}
	}
	return ""
}
