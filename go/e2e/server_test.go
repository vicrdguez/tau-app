//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var (
	root, scratch string
	sharedServer  *server
)

func TestMain(m *testing.M) { os.Exit(runSuite(m)) }

func runSuite(m *testing.M) int {
	var err error
	root, err = filepath.Abs("../..")
	if err != nil {
		fmt.Fprintln(os.Stderr, "go/e2e: locate the checkout:", err)
		return 1
	}
	scratch, err = os.MkdirTemp("", "tge-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "go/e2e: create private scratch:", err)
		return 1
	}
	defer os.RemoveAll(scratch)
	sharedServer, err = makeServer()
	if err != nil {
		fmt.Fprintln(os.Stderr, "go/e2e:", err)
		return 1
	}
	result := m.Run()
	if err := sharedServer.stop(syscall.SIGTERM); err != nil {
		fmt.Fprintln(os.Stderr, "go/e2e:", err)
		return 1
	}
	return result
}

// A server has its own private home, loopback port, project state and faux
// script. run-server.sh's bootstrap credential is discarded, not logged or
// installed in any Go client. Each real client pairs with its own code.
type server struct {
	Home, URL        string
	bin, script      string
	port, pid, group int
	starts           int
}

// newServer gives independent journeys their own state and restart lifecycle.
func newServer(t *testing.T) *server {
	t.Helper()
	s, err := makeServer()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.stop(syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		if err := os.RemoveAll(s.Home); err != nil {
			t.Error(err)
		}
	})
	return s
}

func makeServer() (*server, error) {
	bin := os.Getenv("TAU_BIN")
	if !filepath.IsAbs(bin) {
		return nil, errors.New("set TAU_BIN to the absolute pinned tau executable (or run nix run .#go-e2e)")
	}
	if info, err := os.Stat(bin); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return nil, errors.New("TAU_BIN is not an executable file")
	}
	for _, ext := range strings.Fields(os.Getenv("TAU_EXTENSIONS")) {
		_, path, ok := strings.Cut(ext, "=")
		if !ok || !filepath.IsAbs(path) {
			return nil, errors.New("TAU_EXTENSIONS must supply already built name=/absolute/path entries")
		}
	}
	dir, err := os.MkdirTemp(scratch, "s-")
	if err != nil {
		return nil, err
	}
	s := &server{Home: dir, bin: bin, script: filepath.Join(dir, "faux.json")}
	if err := socketFits(filepath.Join(dir, ".tau", "admin.sock")); err != nil {
		return nil, err
	}
	if err := os.WriteFile(s.script, []byte("[]"), 0600); err != nil {
		return nil, err
	}
	if err := s.start(); err != nil {
		return nil, err
	}
	return s, nil
}

func socketFits(path string) error {
	// The server resolves symlinks before constructing its socket path.
	if dir, err := filepath.EvalSymlinks(scratch); err == nil {
		path = dir + strings.TrimPrefix(path, scratch)
	}
	if len(path) >= len(syscall.RawSockaddrUnix{}.Path) {
		return errors.New("private Unix socket path is too long; set TMPDIR to a short temporary directory")
	}
	return nil
}

func (s *server) start() (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	s.starts++
	cmd := exec.CommandContext(ctx, "bash", filepath.Join(root, "tools/e2e/run-server.sh"),
		strconv.Itoa(s.port), fmt.Sprintf("provisioner-%d", s.starts))
	cmd.Dir = s.Home
	cmd.Env = append(privateEnv(s.Home), "TAU_STATE="+s.Home, "TAU_BIN="+s.bin,
		"TAU_EXTENSIONS="+os.Getenv("TAU_EXTENSIONS"), "TAU_FAUX=1", "TAU_FAUX_SCRIPT="+s.script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The script forks the server before it prints the PID. Own the process
	// group from the start so failures and timeouts before then still clean up.
	defer func() {
		if err != nil && cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}()
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("isolated run-server.sh failed (%v; credential-bearing output withheld)", err)
	}
	var pid, port int
	for _, line := range strings.Split(string(out), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "TAU_PID":
			pid, _ = strconv.Atoi(value)
		case "TAU_PORT":
			port, _ = strconv.Atoi(value)
		}
	}
	if pid <= 0 || port <= 0 || port > 65535 || s.port != 0 && port != s.port {
		return errors.New("run-server.sh did not return a valid PID and requested port")
	}
	s.group, s.pid, s.port = cmd.Process.Pid, pid, port
	s.URL = fmt.Sprintf("http://127.0.0.1:%d", port)
	return nil
}

func (s *server) stop(signal syscall.Signal) error {
	if s.group == 0 {
		return nil
	}
	group := -s.group
	if err := syscall.Kill(group, signal); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("signal isolated server group: %w", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(s.pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	// Reap any descendants that outlived the server or script, too.
	_ = syscall.Kill(group, syscall.SIGKILL)
	s.group = 0
	if syscall.Kill(s.pid, 0) == nil {
		return errors.New("isolated server did not exit in five seconds")
	}
	return nil
}

func (s *server) Crash(t *testing.T) {
	t.Helper()
	if err := s.stop(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
}

func (s *server) Restart(t *testing.T) {
	t.Helper()
	if s.group != 0 {
		t.Fatal("stop the server before restarting it")
	}
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
}

func (s *server) PairingCode(t *testing.T, device string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.bin, "device", "pair", device)
	cmd.Dir, cmd.Env = s.Home, privateEnv(s.Home)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("create disposable pairing code: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if code, ok := strings.CutPrefix(line, "Pairing code: "); ok && strings.TrimSpace(code) != "" {
			return strings.TrimSpace(code)
		}
	}
	t.Fatal("tau did not issue a disposable pairing code")
	return ""
}

// Script replaces the provider's next steps. Install steps before issuing the
// write whose model run consumes them. An empty queue restores normal echo.
func (s *server) Script(t *testing.T, steps ...any) {
	t.Helper()
	if steps == nil {
		steps = []any{}
	}
	data, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	staged := s.script + ".next"
	if err := os.WriteFile(staged, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged, s.script); err != nil {
		t.Fatal(err)
	}
}

func privateEnv(home string) []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + home, "LANG=en_US.UTF-8"}
}
