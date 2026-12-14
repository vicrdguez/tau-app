package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/keys"
)

type workspaceNotice struct {
	text   string
	action keys.CommandID
	label  string
}

func (w *WorkspaceState) noticeBand(a *App) {
	band := ui.NewMemo(func() workspaceNotice {
		r := a.Route()
		n := a.Model.Select(func(m *client.Model) workspaceNotice { return workspaceNoticeOf(m, r) }).Get()
		if n.text == "" {
			n.text = w.problem.Get()
		}
		return n
	})
	ui.Show(func() bool { return band.Get().text != "" }, func() {
		ui.Row().Role(ui.RoleAlert).Style(style.MinHeight(38), style.PaddingY(10), style.PaddingX(16), style.Shrink(0),
			style.Background(a.paint("surface.side")), style.Align(style.Center), style.Gap(12)).Children(func() {
			ui.Text(func() string { return band.Get().text }).Style(Type("ui").Style(), style.TextColor(a.paint("state.blocked")), style.Grow(1), style.MinWidth(0))
			ui.DynamicOn(func() keys.CommandID { return band.Get().action }, func(id keys.CommandID) {
				if id != "" && a.global[id] != nil {
					a.Chip(id, ChipOptions{Label: band.Get().label})
				}
			})
		})
	})
}

func workspaceNoticeOf(m *client.Model, r Route) workspaceNotice {
	if m.Link.State == client.Revoked {
		return workspaceNotice{
			"This device was revoked on the server. Nothing more is sent. To use it again, run tau device pair <new name> on the server (a revoked name can't be reused).",
			"recover.pair", "pair again",
		}
	}
	if m.Authorization.Code != "" {
		message := "The server refused this device: " + m.Authorization.Message
		for _, n := range m.Notices {
			if n.Code == "unauthorized" {
				message = n.Message
				break
			}
		}
		return workspaceNotice{text: content.Escape(message)}
	}
	for _, n := range m.Notices {
		if n.Code == "handshake" && (strings.HasPrefix(n.Message, "server speaks protocol ") || n.Message == "missing Tau-Protocol header") {
			return workspaceNotice{text: content.Escape(n.Message)}
		}
	}
	if m.Link.State == client.Offline {
		parts := []string{"Offline since " + workspaceTime(m.Link.At)}
		if m.Link.LastReceived.Present {
			parts = append(parts, "showing the state as of then")
		}
		parts = append(parts, "drafts are safe on this device", "writes resume when connected")
		return workspaceNotice{strings.Join(parts, " · "), "recover.reconnect", "reconnect"}
	}
	for _, s := range m.StreamStatuses() {
		if !s.RepeatedFailure {
			continue
		}
		if s.Kind == client.StreamInbox {
			text := "Open decisions may be out of date for every project: the server keeps failing to send them."
			if m.InboxAt.Present {
				text += " As of " + workspaceTime(m.InboxAt) + "."
			}
			return workspaceNotice{text: text}
		}
		if s.Kind == client.StreamActivity {
			return workspaceNotice{text: "Project activity may be out of date: the server keeps failing to send updates."}
		}
		return workspaceNotice{text: fmt.Sprintf("The server keeps failing to stream %s.", content.Plain(string(s.Project)))}
	}
	if stored, ok := r.Item(); ok && workspaceFace(m, stored).gone {
		return workspaceNotice{text: "Gone from the server. Drafts stay on this device."}
	}
	switch r.Kind {
	case RouteConversation:
		if i := slices.IndexFunc(m.Open, func(c client.Conv) bool { return c.Ref == r.Conversation }); i >= 0 {
			if f := m.Open[i].StreamRefusal; f.Code != "" && !m.Open[i].StreamLive {
				return workspaceNotice{text: "The server refused this stream: " + content.Escape(f.Message)}
			}
		}
	case RouteDecision:
		if i := slices.IndexFunc(m.Decisions, func(d client.Decision) bool { return d.Ref == r.Decision }); i >= 0 {
			d := m.Decisions[i]
			if d.Status == "superseded" {
				text := "Superseded"
				if d.ReplacedBy.ID != "" {
					text += " by " + content.Plain(string(d.ReplacedBy.ID))
				}
				return workspaceNotice{text: text + ". Draft notes are kept."}
			}
			if d.Refusal.Code != "" {
				return workspaceNotice{text: "The server refused this decision: " + content.Escape(d.Refusal.Message)}
			}
		}
	}
	return workspaceNotice{}
}
