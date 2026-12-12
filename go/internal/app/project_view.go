package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/keys"
)

const projectNotReceived = "not received"

func (p *ProjectDetail) view(a *App, route Route) {
	id := route.Project
	reader := newProjectReader(a, p, id)
	p.reader = reader
	ui.OnCleanup(func() {
		if p.reader == reader {
			p.reader = nil
		}
		if p.first.project == id {
			p.first = projectLanding{}
		}
		if e := p.editing.Peek(); e != nil && e.target.Project == id {
			p.editing.Set(nil)
		}
	})
	if a.Target(StageRegion) == route.target() {
		a.SetTarget(StageRegion, Target{Project: id, Place: RouteConversations})
	}
	type presence struct{ exists, received bool }
	projectPresent := a.Model.Select(func(m *client.Model) presence {
		_, ok := projectByID(*m, id)
		return presence{ok, m.ProjectsAt.Present}
	})
	if c := p.opts.Session.Client; c != nil {
		ui.Watch(func() bool { return projectPresent.Get().exists }, func(exists, _ bool) {
			if exists {
				a.ctx.Post(func() {
					if a.Route() == route {
						c.ReadOptions(id)
					}
				})
			}
		})
	}
	optionsAt := a.Model.Select(func(m *client.Model) client.Stamp { pr, _ := projectByID(*m, id); return pr.OptionsAt })
	ui.Watch(optionsAt.Get, func(_, _ client.Stamp) { p.landOnError(a, id) })
	reader.viewport = ui.ScrollView().TrackScroll(reader.scroll).Style(style.Grow(1), style.MinHeight(0))
	reader.viewport.Children(func() {
		ui.Column().Style(style.Align(style.Center), style.PaddingX(20)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.MaxWidth(600), style.Shrink(0),
				style.PaddingTop(28), style.PaddingBottom(32)).Children(func() {
				a.text(content.Plain(string(id)), "title.page", "state.attn")
				if p.draftErr != "" {
					a.text(p.draftErr, "ui.small", "text.failed")
				}
				ui.DynamicOn(projectPresent.Get, func(found presence) {
					if !found.exists {
						message := projectNotReceived
						if found.received {
							message = "gone from the server"
						}
						a.text(message, "ui", "fg.muted")
						if n := p.count(id, ""); n != 0 {
							a.text(projectCountText(n), "ui.small", "state.local")
						}
						return
					}
					p.projectBody(a, id, reader)
				})
			})
		})
	})
}

func (p *ProjectDetail) projectBody(a *App, id client.ProjectID, reader *projectReader) {
	dir := a.Model.Select(func(m *client.Model) string { pr, _ := projectByID(*m, id); return pr.Workdir })
	t := Target{Project: id}
	path := func() []string {
		return []string{"working directory", content.Plain(dir.Get()), "· a path on the server"}
	}
	row := reader.row(t, path).Style(style.Gap(6), style.MarginTop(4), style.MarginBottom(18))
	row.Children(func() {
		reader.text(t, path, 0).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")))
		reader.text(t, path, 1).Style(Type("mono.small").Style(), style.TextColor(a.paint("fg.default")), style.MinWidth(0))
		reader.text(t, path, 2).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")), style.Shrink(0))
	})
	p.groupHead(a, "Work", id, "")
	counts := a.Model.Select(func(m *client.Model) projectCounts { return countProjectWork(*m, id) })
	for i, work := range projectWork {
		target := Target{Project: id, Place: work.kind}
		parts := func() []string { return []string{work.label, counts.Get()[i]} }
		reader.row(target, parts).Children(func() {
			reader.text(target, parts, 0).Style(Type("ui").Style(), style.TextColor(a.paint("fg.default")))
			ui.Box().Style(style.Grow(1))
			reader.text(target, parts, 1).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")))
		})
	}
	p.groupHead(a, "Extensions", id, "")
	extensions := a.Model.SelectFunc(func(m *client.Model) []client.ProjectExtension {
		pr, _ := projectByID(*m, id)
		return pr.Extensions
	}, slices.Equal)
	ui.Show(func() bool { return len(extensions.Get()) == 0 }, func() {
		a.text("No extensions.", "ui", "fg.alt")
	})
	ui.For(extensions, func(e client.ProjectExtension) client.ExtensionID { return e.ID }, func(e client.ProjectExtension) {
		kind := a.Model.Select(func(m *client.Model) string { return extensionKind(m.Extensions, e.ID) })
		status := a.Model.Select(func(m *client.Model) extensionStatus {
			pr, _ := projectByID(*m, id)
			return projectExtensionStatus(pr, e)
		})
		t := projectExtensionTarget(id, e.ID)
		parts := func() []string { return []string{content.Plain(string(e.ID)), kind.Get(), status.Get().message} }
		reader.row(t, parts).Children(func() {
			reader.text(t, parts, 0).Style(Type("mono").Style(), style.TextColor(a.paint("fg.default")))
			reader.text(t, parts, 1).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")))
			ui.Box().Style(style.Grow(1))
			reader.text(t, parts, 2).Style(Type("ui.small").Style(), style.TextColor(func() style.Color {
				if status.Get().error {
					return a.Color("text.failed")
				}
				return a.Color("fg.alt")
			}))
		})
	})
	refusal := a.Model.Select(func(m *client.Model) client.Refusal { pr, _ := projectByID(*m, id); return pr.OptionsRefusal })
	ui.DynamicOn(refusal.Get, func(r client.Refusal) {
		if r.Code != "" {
			a.text(projectFailure("options", id, "", r), "ui.small", "text.failed")
		}
	})
	optionKeys := a.Model.SelectFunc(func(m *client.Model) []client.OptionKey {
		pr, _ := projectByID(*m, id)
		return orderedProjectOptions(pr, m.Extensions)
	}, slices.Equal)
	ui.For(func() []client.ExtensionID {
		var groups []client.ExtensionID
		for _, key := range optionKeys.Get() {
			if !slices.Contains(groups, key.Extension) {
				groups = append(groups, key.Extension)
			}
		}
		return groups
	}, func(ext client.ExtensionID) client.ExtensionID { return ext }, func(ext client.ExtensionID) {
		p.groupHead(a, "Options · "+content.Plain(string(ext)), id, ext)
		ui.For(func() []client.OptionKey {
			var fields []client.OptionKey
			for _, key := range optionKeys.Get() {
				if key.Extension == ext {
					fields = append(fields, key)
				}
			}
			return fields
		}, func(key client.OptionKey) client.OptionKey { return key }, func(key client.OptionKey) {
			p.optionRow(a, Target{Project: id, Option: key}, reader)
		})
	})
}

func (p *ProjectDetail) groupHead(a *App, label string, id client.ProjectID, ext client.ExtensionID) {
	ui.Row().Style(style.Align(style.Center), style.Gap(8), style.MarginTop(18), style.MarginBottom(4)).Children(func() {
		a.text(label, "group", "state.stale")
		if ext == "" {
			return
		}
		ui.Box().Style(style.Grow(1))
		ui.Text(func() string { return p.extensionWriteState(id, ext) }).Style(Type("ui.small").Style(), style.TextColor(a.paint("state.stale")))
		p.draftIndicator(a, func() int { return p.count(id, ext) })
	})
}

func (p *ProjectDetail) draftIndicator(a *App, count func() int) {
	ui.Show(func() bool { return count() > 0 }, func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			a.text("✎", "ui.small", "state.local")
			ui.Text(func() string { return projectCountText(count()) }).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")))
			ex := ui.Untrack(func() string { return a.catalog.Get().entries["options.save"].Ex })
			a.Chip("options.save", ChipOptions{Label: ":" + ex + " save"})
		})
	})
}

func (p *ProjectDetail) optionRow(a *App, t Target, reader *projectReader) {
	field := a.Model.Select(func(m *client.Model) client.Option {
		pr, _ := projectByID(*m, t.Project)
		op, _ := projectOption(pr, t.Option)
		return op
	})
	errors := a.Model.SelectFunc(func(m *client.Model) []client.OptionError {
		pr, _ := projectByID(*m, t.Project)
		return pr.OptionErrors
	}, slices.Equal)
	models := a.Model.SelectFunc(func(m *client.Model) []client.ModelInfo { return m.Models }, slices.Equal)
	enum := a.Model.Select(func(m *client.Model) bool {
		pr, _ := projectByID(*m, t.Project)
		return slices.ContainsFunc(pr.OptionChoices, func(c client.OptionChoice) bool { return c.Key == t.Option })
	})
	pr := func() client.Project { return client.Project{ID: t.Project, OptionErrors: errors.Get()} }
	draft := func() optionDraft { return p.drafts.Get()[projectField{t.Project, t.Option}] }
	draw := ui.NewMemo(func() displayedOption {
		op, d := field.Get(), draft()
		if d.secret && op.Format != "secret" {
			return displayedOption{value: "hidden", muted: true}
		}
		return optionDisplay(op, d, models.Get(), enum.Get())
	})
	parts := func() []string {
		name := content.Plain(t.Option.Name)
		op, d := field.Get(), draft()
		// Unsupported and opaque values may be drawn as inert JSON, but are
		// never part of the searchable/selectable text or an operator range.
		if op.Format != "secret" && (d.secret || !enum.Get() && !editAllowed(op, nil) || op.ValueJSON != "" || op.DefaultJSON != "") {
			return []string{name, "", ""}
		}
		shown := draw.Get()
		return []string{name, shown.value, shown.detail}
	}
	ui.Column().Style(style.Shrink(0)).Children(func() {
		reader.row(t, parts).Children(func() {
			reader.text(t, parts, 0).Style(Type("mono").Style(), style.TextColor(a.paint("fg.default")), style.MinWidth(120))
			ui.DynamicOn(func() *projectOptionEditor {
				if e := p.editing.Get(); e != nil && e.target == t {
					return e
				}
				return nil
			}, func(e *projectOptionEditor) {
				if e != nil {
					owner := ui.Untrack(func() *regionState { return a.region(StageRegion) })
					ui.OnCleanup(func() {
						if e == p.editing.Peek() && owner == a.page.Peek() {
							p.editing.Set(nil)
							a.SetScope(StageRegion, keys.Project, keys.Normal)
						}
					})
					e.view(a)
					return
				}
				ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.DynamicOn(func() bool { return parts()[1] != "" || draw.Get().value == "" }, func(readable bool) {
						var value ui.Element
						if readable {
							value = reader.text(t, parts, 1)
						} else {
							value = ui.Text(func() string { return draw.Get().value })
						}
						value.Style(Type("mono").Style(), style.TextColor(func() style.Color {
							if draw.Get().muted {
								return a.Color("fg.muted")
							}
							return a.Color("fg.default")
						}))
					})
					reader.text(t, parts, 2).Style(Type("ui.small").Style(), style.TextColor(a.paint("fg.alt")))
				})
			})
			ui.Show(func() bool { return draft().rev != 0 }, func() {
				a.text("✎", "ui.small", "state.local").Label("edited")
			})
		})
		ui.For(func() []string { return p.optionErrors(pr(), field.Get()) }, func(s string) string { return s }, func(message string) {
			a.text(content.Plain(message), "ui.small", "text.failed").Style(style.MarginLeft(132))
		})
	})
}

type projectCounts [len(projectWork)]string

func countProjectWork(m client.Model, id client.ProjectID) projectCounts {
	pr, _ := projectByID(m, id)
	c := projectCounts{projectNotReceived, projectNotReceived, projectNotReceived, ""}
	if pr.ConversationsAt.Present {
		n, running, failed := 0, 0, 0
		for _, row := range m.Conversations {
			if row.Ref.Project != id {
				continue
			}
			n++
			switch row.State {
			case client.Running:
				running++
			case client.Failed:
				failed++
			}
		}
		c[0] = fmt.Sprint(n)
		if running != 0 {
			c[0] += fmt.Sprintf(" · %d running", running)
		}
		if failed != 0 {
			c[0] += fmt.Sprintf(" · %d failed", failed)
		}
	}
	if m.InboxAt.Present {
		n := 0
		for _, d := range m.Inbox {
			if d.Ref.Project == id && d.Status == "open" {
				n++
			}
		}
		c[1] = fmt.Sprint(n)
	}
	if pr.FaultsAt.Present {
		c[2] = fmt.Sprint(len(pr.Faults))
	}
	return c
}

type extensionStatus struct {
	message string
	error   bool
}

func projectExtensionStatus(pr client.Project, ext client.ProjectExtension) extensionStatus {
	if ext.Missing {
		return extensionStatus{"missing on the server · its tasks wait and its tools are not offered", true}
	}
	if !pr.OptionsAt.Present {
		return extensionStatus{projectNotReceived, false}
	}
	missing := map[string]bool{}
	invalid := 0
	for _, f := range pr.Options {
		if f.Key.Extension == ext.ID && optionRequired(f) {
			missing[f.Key.Name] = true
		}
	}
	for _, e := range pr.OptionErrors {
		if e.Extension == ext.ID && (e.Keyword != "required" || !missing[optionPath(e.Path)]) {
			invalid++
		}
	}
	var parts []string
	if len(missing) != 0 {
		parts = append(parts, fmt.Sprintf("%d to set", len(missing)))
	}
	if invalid != 0 {
		parts = append(parts, fmt.Sprintf("%d doesn't fit", invalid))
	}
	if len(parts) == 0 {
		return extensionStatus{"all set", false}
	}
	return extensionStatus{strings.Join(parts, " · "), true}
}
