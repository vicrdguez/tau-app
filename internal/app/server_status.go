package app

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
)

type serverStatus struct {
	link     client.Link
	inboxAt  client.Stamp
	inboxUp  bool
	refused  bool
	protocol string
}

func readServerStatus(m *client.Model) serverStatus {
	s := serverStatus{link: m.Link, inboxAt: m.InboxAt, inboxUp: m.InboxLive(), refused: m.Authorization.Code != ""}
	for _, n := range m.Notices {
		if n.Code == "handshake" {
			if version, ok := strings.CutPrefix(n.Message, "server speaks protocol "); ok {
				s.protocol, _, _ = strings.Cut(version, ";")
			}
			break
		}
	}
	return s
}

func (s serverStatus) text(now time.Time) string {
	switch {
	case s.link.State == client.Revoked:
		return "× revoked"
	case s.refused:
		return "× refused by the server"
	case s.protocol != "":
		return "× server speaks protocol " + s.protocol
	case s.link.State == client.Offline:
		if !s.link.At.Present {
			return "○ offline"
		}
		return "○ offline " + workspaceElapsed(now.Sub(time.UnixMilli(s.link.At.Millis)))
	case s.link.EndReason == "stopping":
		return "◷ server stopped · retrying"
	case s.link.State == client.Retrying:
		if secs := workspaceRetry(s.link.At, now); secs > 0 {
			return fmt.Sprintf("○ reconnecting in %d s", secs)
		}
		return "○ reconnecting"
	case !s.inboxAt.Present:
		return "○ connecting"
	case s.link.State != client.LiveLink || !s.inboxUp:
		return "○ reconnecting"
	default:
		return ""
	}
}

func workspaceElapsed(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%d d", d/(24*time.Hour))
	case d >= time.Hour:
		return fmt.Sprintf("%d h", d/time.Hour)
	case d >= time.Minute:
		return fmt.Sprintf("%d m", d/time.Minute)
	default:
		return fmt.Sprintf("%d s", max(0, d/time.Second))
	}
}

func workspaceRetry(at client.Stamp, now time.Time) int64 {
	if !at.Present {
		return 0
	}
	wait := time.UnixMilli(at.Millis).Sub(now)
	if wait <= 0 {
		return 0
	}
	return 1 + int64((wait-1)/time.Second)
}

func workspaceTime(s client.Stamp) string {
	if s.Present {
		return time.UnixMilli(s.Millis).In(time.Local).Format("15:04")
	}
	return "—"
}

// Only clock-based copy needs a timer. Nothing here changes the client or
// infers freshness from an elapsed interval.
func (w *WorkspaceState) clock(a *App, ticking func() bool) func() time.Time {
	now := w.opts.Now
	if now == nil {
		now = a.ctx.Now
	}
	pulse := ui.NewSignal(uint64(0))
	ui.Watch(ticking, func(on, _ bool) {
		if !on {
			return
		}
		var cancel func()
		var tick func()
		tick = func() {
			pulse.Set(pulse.Peek() + 1)
			cancel = a.ctx.After(time.Second, tick)
		}
		cancel = a.ctx.After(time.Second, tick)
		ui.OnCleanup(func() { cancel() })
	})
	return func() time.Time {
		pulse.Get()
		return now() // a link/stream update reads now, not the previous tick
	}
}

func (w *WorkspaceState) serverLineButton(a *App, sidebar bool) {
	s := a.Model.Select(readServerStatus)
	now := w.clock(a, func() bool {
		v := s.Get()
		return (v.link.State == client.Offline || v.link.State == client.Retrying) && v.link.At.Present
	})
	abnormal := ui.NewMemo(func() string { return s.Get().text(now()) })
	address, _ := url.Parse(w.opts.ServerURL)
	calm := "not connected"
	if address != nil && address.Host != "" {
		calm = content.Plain(w.opts.Device) + " → " + content.Plain(address.Host) + " ⌄"
	}
	line := func() {
		text := func() string {
			if t := abnormal.Get(); t != "" {
				return t
			}
			return calm
		}
		ui.Text(text).Role(ui.RoleButton).Label(text).Description("Open server and stream status").Focusable().
			Disabled(func() bool { return !a.workspaceCommand("open.server", false) }).DimDisabled(false).OnClick(func() { a.workspaceCommand("open.server", true) }).
			Style(Type("sidebar.server").Style(), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(func() style.Color {
				if abnormal.Get() == "" {
					return a.Color("fg.muted")
				}
				return a.Color("fg.default")
			}))
	}
	if sidebar {
		line()
	} else {
		ui.Show(func() bool { return abnormal.Get() != "" }, line)
	}
}

func (w *WorkspaceState) hiddenStatus(a *App) {
	w.countTags(a)
	w.serverLineButton(a, false)
}

func (w *WorkspaceState) openServer(a *App, _ Run) {
	// Use the stage stop to reserve space even when opened from the sidebar.
	var streamRows []ui.Element
	var at int
	streams := a.Model.SelectFunc((*client.Model).StreamStatuses, slices.Equal)
	info := a.Model.Select(func(m *client.Model) client.Link { return m.Link })
	a.Float(Float{Ctx: keys.Server, Title: "Server", Keep: a.Target(StageRegion),
		Head: func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
				a.text("Server", "float.title", "fg.default")
				a.text(content.Plain(w.opts.ServerURL), "ui.small", "fg.muted").Style(style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			})
		},
		Body: func() {
			// floatStage owns the actual scrolling viewport. Keyboard scrolling
			// uses its nearest scroll ancestor, not a second nested viewport.
			ui.Column().Style(style.PaddingX(24), style.PaddingY(8), style.Gap(4)).Children(func() {
				workspaceServerRow(a, "Device", func() string { return content.Plain(w.opts.Device) })
				workspaceServerRow(a, "Protocol", func() string { return "protocol " + client.ProtocolVersion() })
				workspaceServerRow(a, "Connected at", func() string {
					if l := info.Get(); l.State == client.LiveLink {
						return workspaceTime(l.At)
					}
					return "—"
				})
				now := w.clock(a, func() bool {
					return slices.ContainsFunc(streams.Get(), func(s client.StreamStatus) bool { return s.Phase == client.StreamRetrying })
				})
				ui.Dynamic(func() {
					rows := streams.Get()
					streamRows = nil
					if len(rows) == 0 {
						workspaceServerRow(a, "Streams", func() string { return "no active streams" })
					}
					for _, s := range rows {
						name, id := workspaceStreamName(s)
						streamRows = append(streamRows, workspaceServerRow(a, name, func() string { return id + workspaceStreamText(s, now()) }))
					}
				})
				a.text("Devices are listed and revoked on the server: tau device list, tau device revoke <name>.", "ui.small", "fg.alt").Style(style.MarginTop(8))
				a.text("Type :forget-server after closing this float.", "ui.small", "fg.muted")
			})
		},
		Foot: func() {
			a.Chip("server.keys", ChipOptions{Region: FloatRegion, Design: "<Esc>", Label: "closes"}).Style(style.AlignSelf(style.End))
		},
		Run: map[keys.CommandID]Handler{"server.keys": func(a *App, r Run) {
			if cancelBinding(r) {
				a.CloseFloat()
				return
			}
			if len(r.Keys) == 1 && len(streamRows) > 0 {
				switch r.Keys[0] {
				case "j":
					at++
				case "k":
					at--
				}
				at = min(len(streamRows)-1, max(0, at))
				streamRows[at].ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		}},
	})
}

func workspaceServerRow(a *App, label string, value func() string) ui.Element {
	return ui.Row().Style(style.Align(style.Start), style.Gap(8)).Children(func() {
		a.text(label, "ui.small", "state.stale").Style(style.Width(96), style.Shrink(0))
		ui.Text(value).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.default")), style.MinWidth(0))
	})
}

func workspaceStreamName(s client.StreamStatus) (name, identity string) {
	switch s.Kind {
	case client.StreamInbox:
		return "Inbox", ""
	case client.StreamActivity:
		return "Project activity", ""
	case client.StreamTimeline:
		return "Timeline", content.Plain(string(s.Project)) + " · "
	default:
		slot := "Stage"
		if s.Slot == client.Peek {
			slot = "Peek"
		}
		return slot, fmt.Sprintf("%s #%d · ", content.Plain(string(s.Project)), s.Conversation)
	}
}

func workspaceStreamText(s client.StreamStatus, now time.Time) string {
	switch s.Phase {
	case client.StreamLive:
		return "live"
	case client.StreamOpening:
		return "connecting · no frame yet"
	case client.StreamRetrying:
		if wait := workspaceRetry(s.RetryAt, now); wait > 0 {
			return fmt.Sprintf("reconnecting in %d s", wait)
		}
		return "reconnecting"
	default:
		return "waiting for connection"
	}
}
