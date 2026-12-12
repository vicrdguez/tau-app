//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"tau/go/internal/client"
	"tau/go/internal/local"
)

func TestNativeHomeGroups(t *testing.T) {
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	w.Run("press", w.Element(`[button] "Home"`), "--settle")
	w.visibleWithin(`"Failed 4"`, "6s")
	w.Visible(`"Running 2 · in 2 changes"`)
}

func TestNativeGroupedConversations(t *testing.T) {
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	w.Run("press", w.Element(`[button] "Home"`), "--settle")
	w.Key("Ctrl+h")
	if focus := w.Focused(); focus != w.Element(`[group] "Sidebar"`) {
		t.Fatal("Ctrl+h did not return the native keys to the sidebar")
	}
	w.Key("j", "Enter")
	w.Visible("Conversations list")
	w.visibleWithin("changes in flight", "6s")
	w.Visible("· whole change")
	w.Visible(`[listItem] "Event log retention · render-core · #7"`)
}

func TestNativeTimelineAndFaultPeek(t *testing.T) {
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	w.Run("press", w.Element(`[button] "Timeline"`), "--settle")
	w.Visible("Timeline list")
	w.Visible("The design is ready for review.")
	w.Key("Space", "o", "f")
	w.Visible("Faults list")
	w.visibleWithin("git rev-parse main failed", "6s")
	w.Key("g", "g")
	w.Visible(`[group] "Peek"`)
	w.Visible(`[text] "git rev-parse main failed`)
	w.Key("Shift+k") // on a wide stage K must not duplicate the docked preview
	w.noVisible(`[text] "PEEK"`)
	w.Visible("Faults list")
	w.Visible(`[group] "Peek"`)
}

func TestNativePairedConversationsPoll(t *testing.T) {
	s := newServer(t)
	wire := observe(t, s.URL)
	peer := dial(t, s, s.URL, "places-peer")
	peer.until("paired Places setup", func(m *client.Model) bool { return m.WriteReady() })
	const project = "live-places"
	peer.write(client.Bind{Project: project, Workdir: s.Home})
	const first = "First project conversation from the peer."
	const second = "Another conversation after the first list paint."
	started := peer.write(client.Start{Project: project, Model: fauxModel, Text: first}).Started
	peer.Show(client.Stage, started)
	peer.until("first completed live turn", replied(started, "echo: "+first))
	w := launchPairedWindow(t, s, wire.URL, "places-window", local.SettingEdit{Path: []string{"motion"}, Value: false})
	w.Run("press", w.Element(`[button] "Conversations"`), "--settle")
	w.Visible("Conversations list")
	w.visibleWithin(`[listItem] "`+first, "12s") // the real poll's cadence is ten seconds
	wire.requireCalls(t, "conversations")
	focus := w.Focused()
	mark := wire.callMark()
	started = peer.write(client.Start{Project: project, Model: fauxModel, Text: second}).Started
	peer.Show(client.Stage, started)
	peer.until("second completed live turn", replied(started, "echo: "+second))
	w.visibleWithin(`[listItem] "`+second, "12s")
	w.Visible(`[listItem] "` + first)
	if focus == "" || w.Focused() != focus {
		t.Fatal("the conversation poll stole the list's native focus")
	}
	wire.assertNoActionAfter(t, mark, "open") // the wide Peek may read; it must not write
}

func TestNativePairedChartPoll(t *testing.T) {
	s := newServer(t)
	wire := observe(t, s.URL)
	peer := dial(t, s, s.URL, "chart-peer")
	peer.until("paired Chart setup", func(m *client.Model) bool { return m.WriteReady() })
	const project = "live-chart"
	const metric = "pi.ai.request.duration"
	peer.write(client.Bind{Project: project, Workdir: s.Home})
	ref := peer.write(client.Start{Project: project, Model: fauxModel, Text: "Record a real phase duration."}).Started
	peer.Show(client.Stage, ref)
	peer.until("the server executes and completes a real task", replied(ref, "echo: Record a real phase duration."))
	q := client.Query{Project: project, Metric: metric, Range: client.Hour1}
	peer.WatchMetrics([]client.Query{q})
	peer.until("server returns at least one real model request duration", func(m *client.Model) bool {
		for _, series := range m.Metrics {
			if series.Query == q && len(series.Samples) != 0 {
				return true
			}
		}
		return false
	})
	w := launchPairedWindow(t, s, wire.URL, "chart-window", local.SettingEdit{Path: []string{"motion"}, Value: false})
	w.Run("press", w.Element(`[button] "Projects"`), "--settle")
	w.Visible(`[listItem] "live-chart ·`)
	w.Run("click", w.Element(`[listItem] "live-chart ·`), "--settle")
	w.Visible("· a path on the server")
	w.Key("j", "j", "j", "Enter") // this project's Metrics board
	w.Visible("No pinned charts yet")
	w.Visible(`[button] "show all"`) // filter retained from the Project's Work row
	w.Key("Space", "m", "n")
	w.Visible(`[text] "Metric"`)
	w.Run("type", metric, "--settle")
	w.Key("Enter")
	w.Visible(`[text] "` + metric + `"`)
	w.visibleWithin("Metric plot", "6s")
	wire.requireCalls(t, "metrics")
	w.noVisible("No measurements of " + metric)
}

func openStockChart(t *testing.T) *window {
	t.Helper()
	w := launchWindow(t, "--demo")
	w.Visible(`[button] "w1 workflow"`)
	w.Run("press", w.Element(`[button] "Projects"`), "--settle")
	w.Visible("Projects list")
	w.Run("click", w.Element(`[listItem] "render-core ·`), "--settle")
	w.Visible(`/home/vrod/src/render`)
	// Work's fourth row, not the unfiltered sidebar Metrics button.
	w.Key("j", "j", "j", "Enter")
	w.Visible(`[text] "render-core 3 charts"`)
	w.Visible(`[button] "show all"`)
	w.Key("j", "j", "Enter")
	w.Visible(`[text] "pi.durable.phase.duration"`)
	return w
}

func TestNativeChartFactHints(t *testing.T) {
	w := openStockChart(t)
	const label = "split "
	w.Visible(`[button] "` + label)
	focus := w.Focused()
	from := w.paintRow("button", label, "chart-before")
	w.Key("g", "s")
	w.Visible(`[text] "HINT"`)
	from.mustChange(t, w.paintRow("button", label, "chart-labels"), "Chart fact label did not paint")
	typeKeySequence(t, w, "s") // second fact: split
	w.noVisible(`[text] "HINT"`)
	w.noVisible(`[text] "Split"`)
	w.Visible(`[text] "pi.durable.phase.duration"`)
	land := w.paintRow("button", label, "chart-landed")
	from.mustChange(t, land, "hint did not move the Chart fact cursor")
	if focus == "" || w.Focused() != focus {
		t.Fatal("hint selection moved native focus away from Chart")
	}
	w.Key("Enter")
	w.Visible(`[text] "Split"`)
	w.Visible("no split")
	w.Key("Escape")
	w.noVisible(`[text] "Split"`)
	w.Key("Ctrl+o") // Chart's specified back command returns to its board
	w.Visible(`[text] "render-core 3 charts"`)
}

func TestNativeProjectMetricsChartGap(t *testing.T) {
	w := openStockChart(t)
	w.visibleWithin("Metric plot", "6s")
	w.Visible("unknown: a measurement")
	w.Key("2", "9", "h")
	w.Visible("5 measurements · mean unknown · max unknown")
	for i := 0; i < 96; i++ {
		for _, line := range strings.Split(w.Run("snapshot", "--full"), "\n") {
			if strings.Contains(line, " · no measurements") && !strings.Contains(line, " offscreen") {
				w.Key("Ctrl+o")
				w.Visible(`[text] "render-core 3 charts"`)
				w.Visible(`[button] "show all"`)
				return
			}
		}
		w.Key("h")
	}
	t.Fatal("the native chart time cursor never painted a missing bucket")
}
