package main

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
)

// Only the return path from a request carries reader state. Leaving for Home
// drops it; the shared client still keeps the received transcript in its cache.
type conversationReader struct {
	ref              client.ConvRef
	input            client.WriteID
	scroll           *ui.ScrollState
	expanded         *ui.Set[client.CallID]
	historyRequested *ui.Signal[bool]
}

func (r conversationReader) view(a *app) { a.conversation(r.ref, r) }

func (a *app) conversation(ref client.ConvRef, saved conversationReader) {
	ctx := ui.Current()
	var held *client.Client
	// Show publishes immediately. Neither acquisition nor release should
	// publish while the reactive page is being mounted or removed.
	cancel := ctx.After(0, func() {
		held = a.client
		if held != nil {
			held.Show(client.Stage, ref)
		}
	})
	ui.OnCleanup(func() {
		cancel()
		if held != nil {
			ctx.After(0, func() { held.Show(client.Stage, client.ConvRef{}) })
		}
	})

	conv := func(m *client.Model) client.Conv {
		for _, c := range m.Open {
			if c.Ref == ref {
				return c
			}
		}
		return client.Conv{}
	}
	header := a.model.Select(func(m *client.Model) conversationHeading { return conversationTitle(m, ref, conv(m)) })
	transcript := a.model.SelectFunc(func(m *client.Model) transcriptSnapshot {
		c := conv(m)
		return transcriptSnapshot{
			entries: c.Entries, blocks: c.Blocks, tail: c.Tail, tools: c.Tools, gap: c.Gap, streamLive: c.StreamLive,
			run: c.Live.State, runDetail: cmp.Or(c.Live.Detail, c.Live.Reason),
			empty: c.ReceivedAt.Present && c.OlderDone && len(c.Entries) == 0,
		}
	}, transcriptSnapshot.equal)
	messages := ui.NewMemoFunc(func() []transcriptRow { return transcript.Get().rows() }, slices.Equal)
	canLoad := a.model.Select(func(m *client.Model) bool {
		return m.Link.State != client.Revoked && m.Link.State != client.Offline && m.Authorization.Code == ""
	})
	loadEntry := func(id client.EntryID) {
		if a.client != nil {
			// The slot may have been inherited, but history is read through
			// the conversation the user is currently viewing.
			a.client.LoadEntry(ref, id)
		}
	}
	requests := a.model.SelectFunc(func(m *client.Model) []transcriptRow { return conversationRequests(m.Inbox, ref) }, slices.Equal)
	rows := ui.NewMemoFunc(func() []transcriptRow { return slices.Concat(messages.Get(), requests.Get()) }, slices.Equal)

	scroll := saved.scroll
	if scroll == nil {
		scroll = ui.NewScrollState()
	}
	expanded := saved.expanded
	if expanded == nil {
		expanded = ui.NewSet[client.CallID]()
	}
	requested := saved.historyRequested
	if requested == nil {
		requested = ui.NewSignal(false)
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		phoneBar(func() {
			phoneButton("Back", a.back).Children(func() { ui.Text("‹").Style(style.FontSize(24)) })
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(func() string { return header.Get().title }).Role(ui.RoleHeading).
					Style(style.FontSize(18), style.FontWeight(style.Semibold), style.SingleLine(true))
				ui.Text(conversationRef(ref)).Style(metaText, style.SingleLine(true))
			})
			ui.Text(func() string { return header.Get().status }).Style(metaText, style.NoShrink(true),
				style.TextColor(func() style.Color { return header.Get().color() }))
		})
		ui.Box().Style(line)
		ui.DynamicOn(func() string { return header.Get().notice }, func(s string) {
			if s != "" {
				ui.Text(s).Style(metaText, style.Width(style.Fill), style.NoShrink(true), style.Padding(6, gutter))
			}
		})

		var list *ui.ListElement[transcriptRow, transcriptKey]
		openRequest := func(refOfRequest client.DecisionRef) {
			reader := conversationReader{ref: ref, input: saved.input, expanded: expanded, historyRequested: requested}
			if !ui.Untrack(list.AtEnd) {
				reader.scroll = scroll
			}
			// Use a return route rather than keeping a reader (and Stage) mounted
			// behind the request. Home and the request still use the normal stack.
			a.page.Set(&page{target: decisionRoute{ref: refOfRequest}, previous: &page{
				target: reader, previous: a.page.Peek().previous,
			}})
		}
		list = ui.List(rows, func(row transcriptRow) transcriptKey { return row.key }, func(row transcriptRow, item ui.ListRow) {
			if row.key.kind == transcriptRequest {
				summaryRow(row.title, row.title, "Needs you", "◇", "", func() { openRequest(row.key.request) })
				return
			}
			if row.body.size != 0 {
				row.body.view(row.key.entry, canLoad.Get, loadEntry)
				return
			}
			var liveText func() string
			if row.key.kind == transcriptLiveText {
				liveText = a.model.Select(func(m *client.Model) string {
					for _, b := range conv(m).Tail {
						if b.Index == row.key.block {
							return transcriptBlockText(b)
						}
					}
					return ""
				}).Get
			}
			row.view(expanded, liveText, func(opening bool) {
				list.HoldPlace()
				if opening {
					// Reveal the start of the activity, not the end of a
					// possibly much longer tool result.
					list.ScrollTo(ui.Untrack(item.Index), style.Start)
				}
			})
		}).Label("Conversation transcript").Role(ui.RoleList).
			Style(style.Width(style.Fill), style.Grow(1), style.Basis(0), style.MinHeight(0)).
			RowStyle(style.Of(style.Padding(6, gutter))).EstimatedRowHeight(70).FollowEnd()
		if saved.scroll != nil {
			list.HoldPlace()
		}
		list.TrackScroll(scroll)

		older := a.model.Select(func(m *client.Model) historyControl {
			if m.Link.State == client.Revoked || m.Authorization.Code != "" {
				return historyHidden
			}
			c := conv(m)
			switch {
			case c.OlderPending:
				return historyLoading
			case c.OlderDone:
				return historyLoaded
			case c.OlderError != "":
				return historyFailed
			case len(c.Entries) != 0:
				return historyAvailable
			default:
				return historyHidden
			}
		})
		conversationHistory(older.Get, requested, func() {
			if a.client != nil {
				a.client.Older(ref)
			}
		}, list.AtEnd, list.ScrollToEnd)
		a.composer(ref, saved.input)
	})
}

type conversationHeading struct {
	title, status, notice string
	run                   client.RunState
}

func conversationTitle(m *client.Model, ref client.ConvRef, c client.Conv) conversationHeading {
	h := conversationHeading{title: c.Name}
	if h.title == "" {
		for _, row := range m.Conversations {
			if row.Ref == ref {
				h.title = row.Name
				break
			}
		}
	}
	first, _ := m.FirstInput(ref)
	h.title = content.Plain(cmp.Or(h.title, first, "Conversation"))
	switch {
	case m.Link.State == client.Revoked || m.Authorization.Code != "":
		h.status = "Unavailable"
		if c.ReceivedAt.Present {
			h.notice = "Showing last received output. The server refused access."
		} else {
			h.notice = "The server refused access to this conversation."
		}
	case c.StreamRefusal.Code != "":
		h.status = "Unavailable"
		if c.ReceivedAt.Present {
			h.notice = "Showing last received output. The server refused the conversation stream."
		} else {
			h.notice = "The server refused the conversation stream."
		}
	case !c.StreamLive && c.ReceivedAt.Present:
		h.status, h.notice = "Not live", "Showing last received output."
	case !c.StreamLive && (m.Link.State == client.Offline || m.Link.State == client.Retrying):
		h.status, h.notice = "Not live", "Waiting for a connection to Tau…"
	case !c.StreamLive:
		h.status = "Opening…"
	default:
		h.run = c.Live.State
		switch c.Live.State {
		case client.Running:
			h.status = "Running"
		case client.Failed:
			h.status = "Failed"
		case client.Stopped:
			h.status = "Stopped"
		case client.Idle:
			h.status = "Idle"
		default:
			h.status = "Live"
		}
	}
	return h
}

func (h conversationHeading) color() style.Color {
	switch h.run {
	case client.Running:
		return style.Palette.Success
	case client.Failed:
		return style.Palette.Danger
	default:
		return style.Palette.TextMuted
	}
}

func conversationRequests(inbox []client.Decision, ref client.ConvRef) []transcriptRow {
	var requests []transcriptRow
	for _, d := range inbox {
		if d.Conv != ref {
			continue
		}
		title := cmp.Or(d.Title, "Open request")
		label := title
		if slices.ContainsFunc(inbox, func(other client.Decision) bool {
			return other.Conv == ref && other.Ref != d.Ref && cmp.Or(other.Title, "Open request") == title
		}) {
			label += " · " + string(d.Ref.ID)
		}
		requests = append(requests, transcriptRow{key: transcriptKey{kind: transcriptRequest, request: d.Ref}, title: content.Plain(label)})
	}
	return requests
}
