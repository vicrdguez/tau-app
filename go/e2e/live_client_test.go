//go:build e2e

package e2e

import (
	"context"
	"testing"
	"time"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

// The calling test goroutine stands in for the UI thread. It is the only
// writer/reader of Model and the only caller of Client methods. The pump runs
// real posted callbacks; it does not handle protocol data or inject facts.
type liveClient struct {
	*client.Client
	t      *testing.T
	model  client.Model
	posted chan func()
}

func pair(t *testing.T, s *server, p local.Profile, address, device string) local.Server {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	paired, err := client.Pair(ctx, p, address, s.PairingCode(t, device), false)
	if err != nil {
		t.Fatalf("pair disposable device %s: %v", device, err)
	}
	if paired.Device() != device || paired.URL() != address {
		t.Fatal("Pair saved a different device or address")
	}
	return paired
}

func dial(t *testing.T, s *server, address, device string) *liveClient {
	t.Helper()
	paired := pair(t, s, local.Memory(), address, device)
	a := &liveClient{t: t, posted: make(chan func(), 128)}
	done := make(chan struct{})
	post := func(f func()) {
		select {
		case a.posted <- f:
		case <-done:
		}
	}
	a.Client = client.Dial(client.Env{
		Local: paired, Post: post,
		After: func(d time.Duration, f func()) func() {
			timer := time.AfterFunc(d, func() { post(f) })
			return func() { timer.Stop() }
		},
		Commit: func(f func(*client.Model)) { f(&a.model) },
	})
	t.Cleanup(func() { close(done); a.Close() })
	return a
}

func (a *liveClient) until(why string, ok func(*client.Model) bool) {
	a.t.Helper()
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	for !ok(&a.model) {
		select {
		case fn := <-a.posted:
			fn()
		case <-deadline.C:
			a.t.Fatalf("timed out waiting for %s (link=%+v, inbox live=%t, notices=%+v)",
				why, a.model.Link, a.model.InboxLive(), a.model.Notices)
		}
	}
}

func (a *liveClient) waitPosted(why string) {
	a.t.Helper()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(5 * time.Second)
	for len(a.posted) == 0 {
		select {
		case <-tick.C:
		case <-deadline:
			a.t.Fatalf("timed out waiting for %s", why)
		}
	}
}

func (a *liveClient) write(w client.Write) client.Pending {
	a.t.Helper()
	id, err := a.Send(w)
	if err != nil || id == "" {
		a.t.Fatalf("Send %T: %v", w, err)
	}
	var receipt client.Pending
	a.until("write receipt for "+string(id), func(m *client.Model) bool {
		for _, p := range m.Outbox {
			if p.ID == id && p.State != client.WriteSending {
				receipt = p
				return true
			}
		}
		return false
	})
	if receipt.State != client.WriteDone {
		a.t.Fatalf("Send %T ended %s (refusal %s: %s)", w, receipt.State, receipt.Refusal.Code, receipt.Refusal.Message)
	}
	return receipt
}
