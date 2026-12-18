package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/conversations"
)

func peekConversation(a *App, ref client.ConvRef, read func() PlacePeek) {
	face := a.Model.Select(func(m *client.Model) itemFace { return workspaceConvFace(m, ref) })
	peekHeading(a, func() string {
		if read != nil {
			if title := read().Title; title != "" && title != conversations.EmptyLabel {
				return title
			}
		}
		f := face.Get()
		return readerConversationTitle(f.text, f.muted)
	}).Style(style.TextColor(func() style.Color {
		if face.Get().muted {
			return a.Color("fg.muted")
		}
		return a.Color("fg.default")
	}))
	// Each reader compares only the held fields it paints, not the Conv
	// container. Tool output must not remount or reparse the Markdown tail.
	facts := a.Model.Select(func(m *client.Model) string {
		c := heldPeekConv(m, ref)
		base := content.Plain(string(ref.Project)) + " · " + peekConvNumber(ref)
		if !c.ReceivedAt.Present {
			return base
		}
		_, model, _ := strings.Cut(string(c.Agent.Model), "/")
		return strings.Join([]string{base, cmp.Or(content.Plain(model), content.Plain(string(c.Agent.Model)), "model default"),
			cmp.Or(content.Plain(c.Agent.Thinking), "model default"), peekTools(c)}, " · ")
	})
	peekFacts(a, facts.Get)
	state := a.Model.Select(func(m *client.Model) string {
		c := heldPeekConv(m, ref)
		if c.StreamRefusal.Code != "" {
			return cmp.Or(content.Plain(c.StreamRefusal.Message), "conversation unavailable · "+content.Plain(c.StreamRefusal.Code))
		}
		var text string
		switch c.Live.State {
		case client.Running:
			text = fmt.Sprintf("running · turn %d", c.Live.Turns)
		case client.Failed:
			text = strings.Join(nonempty("run failed", content.Plain(c.Live.Reason)), " · ")
		case client.Idle, client.Stopped:
			text = string(c.Live.State)
		default:
			text = nothingReceived
			if c.ReceivedAt.Present {
				text = "Run state unknown"
			}
		}
		return strings.Join(nonempty(text, peekFreshness(c.StreamLive, c.ReceivedAt)), " · ")
	})
	peekFacts(a, state.Get).Style(style.MarginTop(10))
	history := a.Model.Select(func(m *client.Model) string { return conversationHistory(heldPeekConv(m, ref)) })
	ui.Show(func() bool { return history.Get() != "" }, func() { peekFacts(a, history.Get).Role(ui.RoleStatus) })
	failure := a.Model.Select(func(m *client.Model) string { return heldPeekConv(m, ref).Live.Detail })
	ui.Show(func() bool { return failure.Get() != "" }, func() {
		ui.Text(func() string { return peekLiteral(failure.Get()) }).Style(Type("mono.small").Style(), style.TextColor(a.paint("fg.alt")), style.MarginTop(12))
	})
	withheld := a.Model.Select(func(m *client.Model) int {
		n := 0
		for _, e := range heldPeekConv(m, ref).Entries {
			if e.Kind == client.Deferred {
				n++
			}
		}
		return n
	})
	ui.Show(func() bool { return withheld.Get() != 0 }, func() {
		peekFacts(a, func() string {
			if n := withheld.Get(); n != 1 {
				return fmt.Sprintf("%d entries not loaded · open conversation to load", n)
			}
			return "1 entry not loaded · open conversation to load"
		}).Role(ui.RoleStatus)
	})
	tail := a.Model.Select(func(m *client.Model) peekTail { return lastPeekText(heldPeekConv(m, ref)) })
	ui.Show(func() bool { return tail.Get().text != "" }, func() {
		ui.Text(func() string {
			if withheld.Get() != 0 && !tail.Get().streaming {
				return "last loaded agent text"
			}
			return "last agent text"
		}).Style(Type("ui.small").Style(), style.TextColor(a.paint("kind.you")), style.MarginTop(22))
		peekProse(a, func() string { return tail.Get().text }, func() bool { return !tail.Get().streaming }, false)
	})
	tools := a.Model.SelectFunc(func(m *client.Model) []client.Tool { return heldPeekConv(m, ref).Tools }, slices.Equal)
	ui.For(tools, func(t client.Tool) client.CallID { return t.Call }, func(tool client.Tool) {
		command := a.Model.Select(func(m *client.Model) string {
			c := heldPeekConv(m, ref)
			for _, bs := range [][]client.Block{c.Tail, c.Blocks} {
				for _, b := range slices.Backward(bs) {
					if b.Kind == client.ToolCallBlock && b.Call == tool.Call && b.Argument == "command" {
						return b.ArgumentText
					}
				}
			}
			return ""
		})
		ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween), style.MarginTop(22), style.Gap(8)).Children(func() {
			a.text("▸", "mono.small", "state.stale").Style(style.Shrink(0))
			ui.Text(func() string { return strings.TrimSpace(content.Plain(tool.Name) + " " + content.Plain(command.Get())) }).
				Style(Type("mono.small").Style(), style.TextColor(a.paint("fg.alt")), style.SingleLine(true), style.MinWidth(0), style.Grow(1))
			a.text("running", "ui.small", "fg.alt").Style(style.Shrink(0))
		})
		if tool.Output != "" {
			a.text(peekLiteral(lastPeekLines(tool.Output)), "mono.output", "fg.alt").Style(
				style.Background(a.paint("surface.sunken")), style.Radius(4), style.Padding(10),
				style.MarginTop(8), style.BorderWidth(1), style.BorderColor(a.paint("border.hairline")))
		}
	})
	queue := a.Model.Select(func(m *client.Model) string {
		q := heldPeekConv(m, ref).Queue
		if len(q) == 0 {
			return ""
		}
		text := fmt.Sprintf("%d queued", len(q))
		if mode := q[0].Mode; mode != "" && !slices.ContainsFunc(q, func(v client.QueueItem) bool { return v.Mode != mode }) {
			text += " · " + content.Plain(mode)
		}
		return text
	})
	ui.Show(func() bool { return queue.Get() != "" }, func() { peekFacts(a, queue.Get).Style(style.MarginTop(12)) })
}

func heldPeekConv(m *client.Model, ref client.ConvRef) client.Conv {
	for _, c := range m.Open {
		if c.Ref == ref {
			return c
		}
	}
	return client.Conv{}
}

func peekTools(c client.Conv) string {
	if c.Agent.Extensions == client.ProjectDefault {
		return "project default"
	}
	var only, added, removed []string
	for _, s := range c.Settings {
		if s.IsTool {
			continue
		}
		name := content.Plain(s.Name)
		switch s.Kind {
		case client.Selected:
			only = append(only, name)
		case client.Added:
			added = append(added, name)
		case client.Removed:
			removed = append(removed, name)
		}
	}
	if c.Agent.Extensions == client.SelectionOnly {
		return "only " + cmp.Or(strings.Join(only, ", "), "none")
	}
	text := "project default"
	if len(added) != 0 {
		text += " + " + strings.Join(added, ", ")
	}
	if len(removed) != 0 {
		text += " − " + strings.Join(removed, ", ")
	}
	return text
}

type peekTail struct {
	text      string
	streaming bool
}

func lastPeekText(c client.Conv) peekTail {
	for _, b := range slices.Backward(c.Tail) {
		if b.Kind == client.TextBlock && b.Text != "" {
			return peekTail{b.Text, true}
		}
	}
	// Both slices are in entry order. Walk backwards through held agent
	// entries, ignoring inputs, results, thinking blocks and tools.
	j := len(c.Blocks) - 1
	for _, e := range slices.Backward(c.Entries) {
		if e.Kind != client.Agent {
			continue
		}
		for ; j >= 0 && c.Blocks[j].Entry >= e.ID; j-- {
			b := c.Blocks[j]
			if b.Entry == e.ID && b.Kind == client.TextBlock && b.Text != "" {
				return peekTail{text: b.Text}
			}
		}
	}
	return peekTail{}
}

func lastPeekLines(text string) string {
	text = strings.TrimSuffix(text, "\n")
	start := len(text)
	for range 4 {
		start = strings.LastIndexByte(text[:start], '\n')
		if start < 0 {
			return text
		}
	}
	return text[start+1:]
}
