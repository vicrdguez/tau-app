//go:build e2e

package e2e

import (
	"os"
	"strings"
	"testing"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

func TestNativeConversationFollowStopAndOutbox(t *testing.T) {
	s := newServer(t)
	wire := observe(t, s.URL)
	peer := dial(t, s, s.URL, "conversation-peer")
	peer.until("live conversation setup device", func(m *client.Model) bool { return m.InboxLive() && m.WriteReady() })
	const project = "reader-journey"
	peer.write(client.Bind{Project: project, Workdir: s.Home})
	w := launchPairedWindow(t, s, wire.URL, "conversation-window", local.SettingEdit{Path: []string{"motion"}, Value: false})
	w.Visible(`[button] "bare agent, echo"`)
	const seed = "Read this conversation in the real window."
	w.Run("type", seed, "--settle")
	w.Key("CmdOrCtrl+Enter")
	w.Visible(`[textField] "Composer"`)
	w.Visible("echo: " + seed)
	peer.Reconnect() // fetch the native-created ref without a ten-second poll wait
	var ref client.ConvRef
	peer.until("the server lists the native-created conversation", func(m *client.Model) bool {
		for _, c := range m.Conversations {
			if c.Ref.Project == project {
				ref = c.Ref
				return true
			}
		}
		return false
	})
	peer.Show(client.Stage, ref)
	peer.until("the peer can read the native-created turn", replied(ref, "echo: "+seed))
	w.Key("Shift+g", "Space", "t", "f")
	w.Visible(`[button] "Follow latest"`)
	w.Visible("echo: " + seed)
	capture := os.Getenv("TAU_E2E_CAPTURES") != ""
	if capture {
		w.screenshot("follow-paused-before-peer")
	}

	const newest = "The bottom of the uninterrupted reply."
	reply := strings.Repeat("Above.\n\n", 28) + newest
	seen := wire.watchFrame(newest)
	s.Script(t, reply)
	peer.write(client.InputWrite{Conv: ref, Text: "A new turn while follow is paused."})
	peer.until("a new committed reply while the window is paused", replied(ref, reply))
	waitFrame(t, seen)
	w.Visible(`[button] "Follow latest"`)
	// Keep this failure red without preventing the later G, stop and Outbox
	// actions on the same real conversation from being exercised.
	t.Run("retains paused viewport", func(t *testing.T) {
		paused := *w
		paused.t = t
		paused.Visible("echo: " + seed)
	})
	if capture {
		w.screenshot("follow-paused-after-peer")
	}
	w.Run("key", "Shift+g") // wait for observable landing, not global animation idle
	w.Visible(newest)
	w.Run("wait", "--text", "Follow latest", "--gone", "--timeout", "6s")

	s.Script(t, strings.Repeat("A real native stop interrupts this output. ", 400))
	peer.write(client.InputWrite{Conv: ref, Text: "Stop this native turn."})
	w.Visible("A real native stop interrupts this output.")
	w.Key("Space", "c", "x")
	peer.until("the window's stop aborts the real running task", func(m *client.Model) bool {
		c := conversation(m, ref)
		return c.Live.State == client.Stopped && c.Live.Reason == "aborted"
	})
	w.Visible("stopped · echo")
	wire.requireCalls(t, "stop")

	// Losing the real connection preserves the transcript. A native send
	// now produces an unsent row, not a committed prompt or a success.
	inputCalls := func() int {
		wire.mu.Lock()
		defer wire.mu.Unlock()
		n := 0
		for _, call := range wire.calls {
			if call.name == "input" {
				n++
			}
		}
		return n
	}
	before := inputCalls() // bare-agent Start can send its initial input after create
	s.Crash(t)
	w.Visible("reconnecting")
	w.Visible("stopped · echo · as of")
	w.Key("i")
	const unsent = "Keep this draft in the offline outbox."
	w.Run("type", unsent, "--settle")
	assertField(t, w, `[textField] "Composer"`, unsent, true)
	w.Key("CmdOrCtrl+Enter")
	w.Visible("send · unsent")
	w.Key("Space", "r", "u")
	w.Visible(`[text] "Outbox"`)
	w.Visible(unsent)
	w.Visible("unsent")
	if after := inputCalls(); after != before {
		t.Fatalf("the offline native outbox issued %d input calls; want none", after-before)
	}
	t.Log("G resumed follow; the host observed a native stop as aborted; the offline draft stayed unsent in Outbox")
}

func TestNativeConversationFillsResumeGap(t *testing.T) {
	s := newServer(t)
	wire := observe(t, s.URL)
	peer := dial(t, s, s.URL, "native-gap-peer")
	peer.until("paired gap setup", func(m *client.Model) bool { return m.WriteReady() })
	const project = "native-gap"
	peer.write(client.Bind{Project: project, Workdir: s.Home})
	w := launchPairedWindow(t, s, wire.URL, "native-gap-window", local.SettingEdit{Path: []string{"motion"}, Value: false})
	w.Visible(`[button] "bare agent, echo"`)
	const seed = "Hold this reply across the server restart."
	w.Run("type", seed, "--settle")
	w.Key("CmdOrCtrl+Enter")
	w.Visible(`[text] "echo: ` + seed)
	peer.RefreshCatalogue()
	var ref client.ConvRef
	peer.until("host lists the window's new conversation", func(m *client.Model) bool {
		for _, row := range m.Conversations {
			if row.Ref.Project == project {
				ref = row.Ref
				return true
			}
		}
		return false
	})
	peer.Show(client.Stage, ref)
	peer.until("independent reader sees the same initial reply", replied(ref, "echo: "+seed))
	last := agentTextID(conversation(&peer.model, ref), "echo: "+seed)
	w.Key("Shift+g")
	wire.cut.Store(true)
	s.Crash(t)
	w.Visible("reconnecting")
	w.Visible(`[text] "echo: ` + seed)
	s.Restart(t)
	peer.Reconnect()
	peer.until("other device reopens the authentic stream", replied(ref, "echo: "+seed))
	const middle = "A middle reply which requires backfill."
	const newest = "The newest reply stays after backfill."
	peer.write(client.InputWrite{Conv: ref, Text: middle})
	peer.until("peer sees middle turn", replied(ref, "echo: "+middle))
	after := agentTextID(conversation(&peer.model, ref), "echo: "+middle)
	// Pass the pinned server's 100-entry resume limit through real turns.
	for range 51 {
		peer.write(client.InputWrite{Conv: ref, Text: "x"})
		peer.until("peer advances past the bounded resume window", func(m *client.Model) bool {
			c := conversation(m, ref)
			return c.Live.State == client.Idle && len(c.Entries) > 0 &&
				c.Entries[len(c.Entries)-1].Finished && c.Entries[len(c.Entries)-1].ID > after
		})
		entries := conversation(&peer.model, ref).Entries
		after = entries[len(entries)-1].ID
	}
	peer.write(client.InputWrite{Conv: ref, Text: newest})
	peer.until("peer sees newest turn", replied(ref, "echo: "+newest))

	wire.cut.Store(false)
	w.Key("Space", "r", "c")
	w.Visible(`[text] "echo: ` + newest)
	w.Key("g", "g")
	const gap = "fetching entries missed while away…"
	w.Visible(gap)
	w.noVisible(`[text] "echo: ` + middle)
	wire.allowHistory()
	w.Run("wait", "--text", gap, "--gone", "--timeout", "6s")
	// Look for the exact missed reply on the native reader, not for the
	// disappearance of a spinner or a history call alone.
	w.Key("/")
	w.Run("type", "echo: "+middle, "--settle")
	w.Key("Enter")
	w.Visible(`[text] "echo: ` + middle)
	w.Key("Shift+g")
	w.Visible(`[text] "echo: ` + newest)
	wire.assertReconnect(t, ref, last)
}
