package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"tau/internal/local"
)

func TestPhonePairAndResume(t *testing.T) {
	for _, size := range []struct{ w, h float32 }{{320, 640}, {390, 780}} {
		t.Run(fmt.Sprint(size.w), func(t *testing.T) {
			server := newPairServer(t, "alpha")
			open, tokens, root := privatePhone(t)
			activity := newPhoneActivity()
			p := mountLivePhone(t, open, activity, size.w, size.h)
			defer func() { p.Close() }()
			awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
			insidePhone(t, target(t, p, "Server URL"), size.w, size.h, 24)
			snapshot(t, p, fmt.Sprintf("%g-pair", size.w))
			// An IPv4-mapped loopback address reaches the same local listener,
			// but Pair requires consent because it isn't a literal loopback exception.
			address := strings.Replace(server.URL, "127.0.0.1", "[::ffff:127.0.0.1]", 1)
			typePair(t, p, address, "TEST-CODE")
			if p.HasText("TEST-CODE") {
				t.Fatal("pairing code is visible")
			}
			p.SetInsets(26, 8, 260, 10)
			insidePhone(t, target(t, p, "Pair phone"), size.w, size.h, 260)
			snapshot(t, p, fmt.Sprintf("%g-pair-ime", size.w))
			tap(t, p, "Pair phone")
			awaitPhone(t, p, func() bool { return p.HasText("Plain HTTP") })
			snapshot(t, p, fmt.Sprintf("%g-pair-http", size.w))
			p.Key(0, ui.KeyBack)
			visible(t, p, "Pair this phone")
			if server.pairs.Load() != 0 {
				t.Fatal("HTTP consent was bypassed")
			}
			tap(t, p, "Pair phone")
			awaitPhone(t, p, func() bool { return p.HasText("Plain HTTP") })
			insidePhone(t, target(t, p, "Pair over HTTP"), size.w, size.h, 260)
			tap(t, p, "Pair over HTTP")
			p.SetInsets(26, 8, 24, 10)
			awaitPhone(t, p, func() bool { return p.HasExactText("Connected") && p.HasExactText("alpha") })
			if server.pairs.Load() != 1 || server.handshakes.Load() != 2 {
				t.Fatal("expected one code exchange, its handshake and one live Dial")
			}
			info, err := os.Stat(filepath.Join(root, "phone-profile"))
			if err != nil || info.Mode().Perm() != 0700 {
				t.Fatalf("no private profile: %v %v", info, err)
			}
			b, err := os.ReadFile(filepath.Join(root, "phone-profile", "client.toml"))
			if err != nil || strings.Contains(string(b), server.token) || !strings.Contains(string(b), "phone-alpha") || tokens.count() != 1 {
				t.Fatal("expected selected server on disk and token only in the adapter")
			}
			snapshot(t, p, fmt.Sprintf("%g-home-paired", size.w))
			server.ready.Store(false)
			activity.setFocused(false)
			p.Frame()
			tap(t, p, "New conversation")
			visible(t, p, "Needs you", "Paused")
			activity.setForeground(false)
			activity.setFocused(true)
			p.Frame()
			if server.handshakes.Load() != 2 {
				t.Fatal("window focus alone resumed a backgrounded app")
			}
			activity.setForeground(true)
			awaitPhone(t, p, func() bool { return server.inboxes.Load() == 2 })
			tap(t, p, "New conversation")
			visible(t, p, "Needs you")
			snapshot(t, p, fmt.Sprintf("%g-home-resuming", size.w))
			server.ready.Store(true)
			awaitPhone(t, p, func() bool { return p.HasExactText("Connected") })
			tap(t, p, "New conversation")
			visible(t, p, "Project: alpha")
			p.Key(0, ui.KeyEscape)
			visible(t, p, "Needs you")

			p.Close()
			p = mountLivePhone(t, open, newPhoneActivity(), size.w, size.h)
			awaitPhone(t, p, func() bool { return p.HasExactText("Connected") && p.HasExactText("alpha") })
			if server.pairs.Load() != 1 || server.handshakes.Load() != 4 {
				t.Fatal("reopening should Dial with the saved token, not pair again")
			}
		})
	}
}

func TestPhonePairRecovery(t *testing.T) {
	server := newPairServer(t, "old")
	open, tokens, _ := privatePhone(t)
	p := mountLivePhone(t, open, newPhoneActivity(), 390, 780)
	defer p.Close()
	awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	typePair(t, p, "http://"+l.Addr().String(), "TEST-CODE")
	tap(t, p, "Pair phone")
	awaitPhone(t, p, func() bool { return p.HasText("No tau server answered") })
	replaceField(t, p, "Server URL", server.URL)
	replaceField(t, p, "Device code", "REFUSED")
	tap(t, p, "Pair phone")
	awaitPhone(t, p, func() bool { return p.HasText("That code does not work") })
	if p.HasText("reflected-credential") {
		t.Fatal("reflected secret shown")
	}
	replaceField(t, p, "Device code", "NO-REPLY")
	tap(t, p, "Pair phone")
	awaitPhone(t, p, func() bool { return p.HasText("No reply from the server") })
	visible(t, p, "new name", "revoke")
	if server.pairs.Load() != 2 || tokens.count() != 0 {
		t.Fatal("failed pairing stored credentials or repeated the request")
	}
	snapshot(t, p, "390-pair-no-reply")
	replaceField(t, p, "Device code", "TEST-CODE")
	tap(t, p, "Pair phone")
	awaitPhone(t, p, func() bool { return p.HasExactText("Connected") && p.HasExactText("old") })
	server.revoked.Store(true)
	awaitPhone(t, p, func() bool { return p.HasText("Access revoked") })
	tap(t, p, "New conversation")
	visible(t, p, "Needs you", "new name")
	tap(t, p, "Re-pair")
	visible(t, p, "Forget this connection?")
	p.Key(0, ui.KeyBack)
	visible(t, p, "Access revoked")
	tap(t, p, "Re-pair")
	tap(t, p, "Forget and re-pair")
	awaitPhone(t, p, func() bool { return p.HasText("Pair this phone") })
	if tokens.count() != 0 {
		t.Fatal("old token survived forgetting")
	}
	if profile, err := open(); err != nil {
		t.Fatal(err)
	} else if _, ok, err := profile.Current(); ok || err != nil {
		t.Fatal("old server still selected after forgetting")
	}
	next := newPairServer(t, "new")
	next.ready.Store(false)
	replaceField(t, p, "Server URL", next.URL)
	replaceField(t, p, "Device code", "TEST-CODE")
	tap(t, p, "Pair phone")
	awaitPhone(t, p, func() bool { return p.HasText("Needs you") && next.inboxes.Load() == 1 })
	if p.HasExactText("old") || p.HasText("Access revoked") || p.HasExactText("Connected") {
		t.Fatal("previous session leaked into the new Home")
	}
	next.ready.Store(true)
	awaitPhone(t, p, func() bool { return p.HasExactText("Connected") && p.HasExactText("new") })
}

func TestPhoneProfileRejectsTokenFileOverride(t *testing.T) {
	t.Setenv("TAU_TOKEN_DIR", filepath.Join(t.TempDir(), "desktop-tokens"))
	if _, err := openPhoneProfile(t.TempDir(), &phoneTokens{}); err == nil {
		t.Fatal("would let local.Open replace the phone's secret store")
	}
	if _, err := openPhoneProfile("", &phoneTokens{}); err == nil {
		t.Fatal("would use a profile outside Android user data")
	}
}

func mountLivePhone(t *testing.T, open func() (local.Profile, error), activity *phoneActivity, w, h float32) *ui.Tester {
	t.Helper()
	p := ui.NewTester(func() { mountPhoneSession(open, activity) }, w, h)
	p.SetInsets(26, 8, 24, 10)
	t.Cleanup(func() {
		if got := p.Untracked(); len(got) != 0 {
			t.Errorf("untracked reactive reads: %v", got)
		}
		if got := p.StoreWrites(); len(got) != 0 {
			t.Errorf("store writes during render: %v", got)
		}
	})
	return p
}

func awaitPhone(t *testing.T, p *ui.Tester, done func() bool) {
	t.Helper()
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		p.Frame()
		if done() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("phone did not reach expected state; text: %v", p.Texts())
}

func insidePhone(t *testing.T, r ui.Rect, w, h, bottom float32) {
	t.Helper()
	if r.X < 10 || r.Y < 26 || r.X+r.W > w-8 || r.Y+r.H > h-bottom {
		t.Fatalf("target %v outside safe area at %gx%g, bottom %g", r, w, h, bottom)
	}
}

func typePair(t *testing.T, p *ui.Tester, address, code string) {
	t.Helper()
	replaceField(t, p, "Server URL", address)
	replaceField(t, p, "Device code", code)
}

func replaceField(t *testing.T, p *ui.Tester, label, value string) {
	t.Helper()
	tap(t, p, label)
	p.Key(ui.Cmd, ui.KeyA)
	p.Type(value)
	p.Frame()
}

func privatePhone(t *testing.T) (func() (local.Profile, error), *phoneTokens, string) {
	t.Helper()
	root, tokens := t.TempDir(), &phoneTokens{}
	t.Setenv("TAU_TOKEN_DIR", "")
	t.Setenv("TAU_CLIENT_DIR", filepath.Join(root, "not-the-phone"))
	return func() (local.Profile, error) { return openPhoneProfile(root, tokens) }, tokens, root
}

type phoneTokens struct {
	mu     sync.Mutex
	values map[[2]string]string
}

func (s *phoneTokens) Load(service, account string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.values[[2]string{service, account}]
	if !ok {
		return "", fs.ErrNotExist
	}
	return v, nil
}

func (s *phoneTokens) Save(service, account, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = make(map[[2]string]string)
	}
	s.values[[2]string{service, account}] = token
	return nil
}

func (s *phoneTokens) Delete(service, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, [2]string{service, account})
	return nil
}

func (s *phoneTokens) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.values)
}

type pairServer struct {
	*httptest.Server
	token                      string
	pairs, handshakes, inboxes atomic.Int32
	ready, revoked             atomic.Bool
}

func newPairServer(t *testing.T, project string) *pairServer {
	t.Helper()
	s := &pairServer{token: "private-token-" + project}
	s.ready.Store(true)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Tau-Protocol", "1")
		if r.URL.Path == "/v1/pair" {
			s.pairs.Add(1)
			var in struct{ Code string }
			if json.NewDecoder(r.Body).Decode(&in) != nil || r.Header.Get("Authorization") != "" {
				t.Error("pair must send a code without a bearer token")
			}
			switch in.Code {
			case "TEST-CODE":
				fmt.Fprintf(w, `{"result":{"device":"phone-%s","token":%q}}`, project, s.token)
			case "REFUSED":
				fmt.Fprint(w, `{"refused":{"code":"unauthorized","message":"reflected-credential"}}`)
			case "NO-REPLY":
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error("could not cut pairing reply")
					return
				}
				_ = conn.Close()
			default:
				t.Error("unexpected pairing code")
			}
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+s.token {
			t.Error("live client did not send the selected device's token")
		}
		switch r.URL.Path {
		case "/v1/":
			s.handshakes.Add(1)
			fmt.Fprint(w, `{"refused":{"code":"unknown_call","message":"","calls":["inbox","projects"]}}`)
		case "/v1/inbox":
			s.inboxes.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if !waitForStream(r, s.ready.Load) {
				return
			}
			fmt.Fprint(w, "data: {\"ops\":[[\"r\",{}]]}\n\n")
			w.(http.Flusher).Flush()
			if waitForStream(r, s.revoked.Load) {
				fmt.Fprint(w, "data: {\"end\":{\"reason\":\"revoked\"}}\n\n")
			}
		case "/v1/projects":
			fmt.Fprintf(w, `{"result":{"items":[{"project":%q}]}}`, project)
		default:
			fmt.Fprint(w, `{"result":{"items":[]}}`)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func waitForStream(r *http.Request, ready func() bool) bool {
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !ready() {
		select {
		case <-r.Context().Done():
			return false
		case <-tick.C:
		}
	}
	return true
}
