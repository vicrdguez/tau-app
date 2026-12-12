package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/keys"
)

// NewPeek supplies the same read-only body to PlaceOptions.Peek and
// WorkspaceOptions.Peek. Create it once per paired shell. The caller owns
// placement, settling, and navigation; a zero target has no preview.
func NewPeek(s PairedSession) func(*App, func() PlacePeek) {
	// The rail and float can exchange mounts in one UI update. Only the
	// current mount may replace or release the session's Peek subscription.
	var owner *ui.Memo[peekSubject]
	var open client.ConvRef
	show := func(ref client.ConvRef) {
		if ref != open {
			open = ref
			s.Client.Show(client.Peek, ref)
		}
	}
	return func(a *App, read func() PlacePeek) {
		subject := ui.NewMemo(func() peekSubject { return peekSubjectOf(read()) })
		if s.Client != nil {
			owner = subject
			ui.Watch(subject.Get, func(next, _ peekSubject) {
				// Store readers and the UI tree have finished settling by then.
				a.ctx.Post(func() {
					if owner != subject || subject.Peek() != next {
						return
					}
					show(next.conv)
					m := a.Model.Peek()
					if next.conv.ID != 0 && workspaceConvFace(&m, next.conv).lookup {
						s.Client.WantLabel(next.conv)
					}
					if next.decision.ID != "" {
						s.Client.ReadDecision(next.decision)
					}
					if next.project != "" {
						s.Client.ReadOptions(next.project)
					}
				})
			})
			ui.OnCleanup(func() {
				if owner == subject {
					owner = nil
					a.ctx.Post(func() {
						if owner == nil {
							show(client.ConvRef{})
						}
					})
				}
			})
		}
		body := ui.Column().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Overflow(style.Clip))
		if ui.Untrack(func() bool { m := a.top.Get(); return m != nil && m.view.Ctx == keys.Peek }) {
			body.Style(style.MarginTop(8), style.Dynamic(func() style.Attr {
				p := subject.Get()
				if p.decision.ID != "" && p.target.Task == 0 {
					// Leave room for the existing float's title and key hints.
					// The outer scroller still works in very short windows.
					return style.MaxHeight(min(280, max(0, a.width.Get().Height*floatWindowFraction-88)))
				}
				return style.Attr{}
			}))
		}
		body.Children(func() {
			ui.DynamicOn(subject.Get, func(p peekSubject) {
				switch {
				case p.target.Task != 0:
					peekFault(a, p, read)
				case p.target.Entry != 0:
					peekEvent(a, p, read)
				case p.decision.ID != "":
					peekDecision(a, p.decision, read)
				case p.conv.ID != 0:
					peekConversation(a, p.conv, read)
				case p.project != "":
					peekProject(a, p.project)
				}
			})
		})
	}
}

// One row can mention both a conversation and a decision, but the typed
// stop determines which one to read. A fault doesn't open its conversation.
type peekSubject struct {
	target   Target
	conv     client.ConvRef
	decision client.DecisionRef
	project  client.ProjectID
}

func peekSubjectOf(row PlacePeek) peekSubject {
	t := row.Target
	p := peekSubject{target: t}
	switch {
	case t.Task != 0:
		p.decision = row.Decision
	case t.Entry != 0:
		p.conv = row.Conversation
	case t.Decision.ID != "":
		p.decision = t.Decision
	case t.Conv.ID != 0:
		p.conv = t.Conv
	case t == (Target{Project: t.Project}):
		p.project = t.Project
	}
	return p
}

// Start's editor enters Insert on focus. If the shared command actually
// opens a float, reuse Start's existing picker return path for its caret/mode.
func (s *startPage) peek(a *App, r Run) {
	h := a.global["peek"]
	if h == nil {
		a.Say("No item to peek")
		return
	}
	if s.field == nil {
		h(a, r)
		return
	}
	before := s.field.Snapshot()
	h(a, r)
	if a.Focus() == FloatRegion {
		s.pickerCaret = &before
	}
}

func peekFloatFoot(a *App) {
	ui.Row().Style(style.Justify(style.End), style.Gap(12)).Children(func() {
		a.Chip("peek.keys", ChipOptions{Region: FloatRegion, Design: "<CR>", Label: "open"})
		a.Chip("peek.keys", ChipOptions{Region: FloatRegion, Design: "<Esc>", Label: "closes"})
	})
}

func peekHeading(a *App, text func() string) ui.Element {
	return ui.Text(text).Style(Type("float.title").Style(), style.TextColor(a.paint("fg.default")), style.SingleLine(true), style.MinWidth(0), style.Shrink(0))
}

func peekFacts(a *App, text func() string) ui.Element {
	return ui.Text(text).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")), style.MarginTop(4), style.Shrink(0))
}

func peekFreshness(live bool, at client.Stamp) string {
	if live || !at.Present {
		return ""
	}
	return "as of " + recoveryClock(at)
}

func peekProse(a *App, read func() string, done func() bool, clip bool) {
	box := ui.Column().Style(style.MarginTop(8), style.PaddingLeft(12), style.MinHeight(0), style.MinWidth(0),
		style.BorderWidth(0, 0, 0, 2), style.BorderColor(a.paint("border.strong")))
	if clip {
		box.Style(style.Grow(1), style.Overflow(style.Clip))
	}
	box.Children(func() {
		MountMarkdown(read, MarkdownOptions{Kind: MarkdownPeek, Variant: a.theme.Get, Done: done}).Element.Style(style.Shrink(0))
	})
}

func peekEvent(a *App, p peekSubject, read func() PlacePeek) {
	peekHeading(a, func() string { return read().Title })
	peekFacts(a, func() string {
		r := read()
		by := ""
		if r.ByTask != 0 {
			by = fmt.Sprintf("by task %d", r.ByTask)
		}
		return strings.Join(nonempty(r.Kind, recoveryClock(r.At), content.Plain(string(p.target.Project)), by), " · ")
	})
	if p.conv.ID != 0 {
		ui.Column().Style(style.MarginTop(22)).Children(func() { peekConversation(a, p.conv, nil) })
	}
}

func peekProject(a *App, id client.ProjectID) {
	peekHeading(a, func() string { return content.Plain(string(id)) })
	dir := a.Model.Select(func(m *client.Model) string { p, _ := projectByID(*m, id); return p.Workdir })
	peekFacts(a, func() string { return content.Plain(dir.Get()) })
	rows := a.Model.SelectFunc(func(m *client.Model) []client.ProjectExtension {
		p, _ := projectByID(*m, id)
		return p.Extensions
	}, slices.Equal)
	ui.For(rows, func(e client.ProjectExtension) client.ExtensionID { return e.ID }, func(e client.ProjectExtension) {
		status := a.Model.Select(func(m *client.Model) string {
			p, _ := projectByID(*m, id)
			return strings.Join(nonempty(content.Plain(string(e.ID)), extensionKind(m.Extensions, e.ID), projectExtensionStatus(p, e).message), " · ")
		})
		peekFacts(a, status.Get).Style(style.MarginTop(12))
	})
	refusal := a.Model.Select(func(m *client.Model) client.Refusal { p, _ := projectByID(*m, id); return p.OptionsRefusal })
	ui.Show(func() bool { return refusal.Get().Code != "" }, func() {
		peekFacts(a, func() string { return projectFailure("options", id, "", refusal.Get()) })
	})
}

func peekFault(a *App, p peekSubject, read func() PlacePeek) {
	fresh := peekLinkFreshness(a)
	peekHeading(a, func() string { return read().Title })
	peekFacts(a, func() string {
		r := read()
		return strings.Join(nonempty(content.Plain(string(p.target.Project)), fmt.Sprintf("task %d", p.target.Task),
			peekConvNumber(r.Conversation), recoveryClock(r.At), fresh()), " · ")
	})
	ui.Text(func() string { return peekLiteral(read().Text) }).Style(Type("mono").Style(), style.TextColor(a.paint("fg.default")), style.MarginTop(12))
	if p.decision.ID == "" {
		return
	}
	detail := peekDetail(a, p.decision)
	ui.Show(func() bool { return detail.Get().Title != "" }, func() {
		peekHeading(a, func() string { return recoveryTitle(detail.Get()) }).Style(style.MarginTop(22))
		peekFacts(a, func() string { return peekReceipt(detail.Get()) })
	})
	peekFacts(a, func() string {
		return "Open the decision to send the same answer again. It starts the work after it again."
	}).Style(style.MarginTop(12))
}

func peekConvNumber(ref client.ConvRef) string {
	if ref.ID == 0 {
		return ""
	}
	return fmt.Sprintf("#%d", ref.ID)
}

func peekLiteral(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = content.Escape(line)
	}
	return strings.Join(lines, "\n")
}

func peekLinkFreshness(a *App) func() string {
	link := a.Model.Select(func(m *client.Model) string {
		return peekFreshness(m.Link.State == client.LiveLink, m.Link.LastReceived)
	})
	return link.Get
}

func peekReceipt(d client.Decision) string {
	if d.Choice == "" {
		return content.Plain(d.Status)
	}
	by := ""
	if d.By != "" {
		by = "by " + content.Plain(string(d.By))
	}
	return strings.Join(nonempty(content.Plain(string(d.Choice)), by, recoveryClock(d.AnsweredAt)), " · ")
}

func peekDetail(a *App, ref client.DecisionRef) *ui.Memo[client.Decision] {
	return a.Model.Select(func(m *client.Model) client.Decision {
		for _, d := range m.Decisions {
			if d.Ref == ref {
				return d
			}
		}
		return client.Decision{}
	})
}

func peekDecision(a *App, ref client.DecisionRef, read func() PlacePeek) {
	detail := peekDetail(a, ref)
	fresh := peekLinkFreshness(a)
	ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Shrink(0)).Children(func() {
		peekHeading(a, func() string { return cmp.Or(content.Plain(detail.Get().Title), read().Title) }).Style(style.Shrink(1))
		a.text(decisionNumber(ref.ID), "mono.small", "kind.literal").Style(style.Shrink(0))
	})
	peekFacts(a, func() string {
		d, r := detail.Get(), read()
		subject := cmp.Or(content.Plain(string(d.Subject)), r.Text)
		requested, basis := "", ""
		if at := recoveryClock(cmp.Or(d.RequestedAt, r.At)); at != "" {
			requested = "requested " + at
		}
		if d.Basis != 0 {
			basis = fmt.Sprintf("basis entry %d", d.Basis)
		}
		in := ""
		if n := peekConvNumber(cmp.Or(d.Conv, r.Conversation)); n != "" {
			in = "in " + n
		}
		return strings.Join(nonempty(content.Plain(string(ref.Project)), subject, requested, in, basis, fresh()), " · ")
	})
	choices := a.Model.Select(func(m *client.Model) string {
		var labels []string
		for _, c := range m.Choices {
			if c.Decision == ref {
				labels = append(labels, content.Plain(string(c.ID)))
			}
		}
		return strings.Join(labels, " · ")
	})
	ui.Show(func() bool { return choices.Get() != "" }, func() { peekFacts(a, choices.Get).Style(style.MarginTop(10)) })
	ui.Show(func() bool { d := detail.Get(); return d.Status != "" && d.Status != "open" }, func() {
		peekFacts(a, func() string { return peekReceipt(detail.Get()) })
	})
	ui.Show(func() bool { return !detail.Get().HasText }, func() {
		peekFacts(a, func() string { return cmp.Or(content.Plain(detail.Get().Refusal.Message), nothingReceived) })
	})
	ui.Show(func() bool { return detail.Get().HasText }, func() {
		ui.Row().Style(style.Align(style.Center), style.Justify(style.SpaceBetween), style.MarginTop(20), style.Shrink(0)).Children(func() {
			a.text("basis", "ui.small", "kind.you")
			ui.Text(func() string { return peekCharacterCount(detail.Get().Text) + " characters" }).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.muted")))
		})
		peekProse(a, func() string { return detail.Get().Text }, nil, true)
		peekFacts(a, func() string { return "the rest is in the decision" }).Style(style.MarginY(10))
	})
}

func peekCharacterCount(s string) string {
	n := strconv.Itoa(utf8.RuneCountInString(s))
	for i := len(n) - 3; i > 0; i -= 3 {
		n = n[:i] + "," + n[i:]
	}
	return n
}
