//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"tau/internal/client"
)

func TestLiveClientSummaries(t *testing.T) {
	s := newServer(t)
	peer := dial(t, s, s.URL, "summary-writer")
	peer.until("summary writer has write authority", func(m *client.Model) bool { return m.InboxLive() && m.WriteReady() })
	const project = "summaries"
	peer.write(client.Bind{Project: project, Workdir: s.Home})
	startStreaming := func(text string) client.ConvRef {
		s.Script(t, strings.Repeat("A faux reply streams until stopped. ", 400))
		ref := peer.write(client.Start{Project: project, Model: fauxModel, Text: text}).Started
		peer.Show(client.Stage, ref)
		writing := streaming(ref)
		peer.until("the peer sees the assigned run streaming", func(m *client.Model) bool {
			c := conversation(m, ref)
			return c.StreamLive && c.Agent.Model == fauxModel && writing(m)
		})
		return ref
	}
	stopped := startStreaming("Stop this run.")
	peer.write(client.Stop{Conv: stopped, Task: conversation(&peer.model, stopped).Live.Task})
	peer.until("the host records the abort", func(m *client.Model) bool {
		c := conversation(m, stopped)
		return c.Live.State == client.Stopped && c.Live.Reason == "aborted"
	})
	running := startStreaming("Keep this run active for the first list poll.")

	wire := observe(t, s.URL)
	reader := dial(t, s, wire.URL, "summary-reader")
	reader.SetFocused(true)
	// Declare Home's demand before processing any callbacks. Never open Stage
	// or Peek on this device: the first complete list must supply both answers.
	reader.WatchHomeModels([]client.ConvRef{running})
	reader.until("the first complete conversation poll for the seeded project", func(m *client.Model) bool {
		for _, p := range m.Projects {
			if p.ID == project {
				return p.ConversationsAt.Present
			}
		}
		return false
	})
	var stoppedState, runningState client.RunState
	for _, row := range reader.model.Conversations {
		switch row.Ref {
		case stopped:
			stoppedState = row.State
		case running:
			runningState = row.State
		}
	}
	model := reader.model.HomeModel(running)
	if stoppedState != client.Stopped || runningState != client.Running || model != fauxModel {
		t.Errorf("first complete poll: aborted row=%q, active row=%q, Home model=%q; want stopped, running, %q", stoppedState, runningState, model, fauxModel)
	}
	t.Logf("first complete poll: aborted %v=%q, active %v=%q with Home model=%q", stopped, stoppedState, running, runningState, model)

	// Observe the wire after the peer stops the run, not in the same turn
	// that publishes the poll and could start asynchronous metadata opens.
	peer.write(client.Stop{Conv: running, Task: conversation(&peer.model, running).Live.Task})
	peer.until("the peer sees the running fixture stop", func(m *client.Model) bool {
		return conversation(m, running).Live.State == client.Stopped
	})
	wire.assertSummaryCalls(t, project)
}
