package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/go/internal/client"
	"tau/go/internal/content"
	"tau/go/internal/keys"
)

// ProjectDetailOptions wires the Project page to a single paired session.
// FilterPlace sets the filter on Conversations, Faults or Metrics before Show;
// it is never called for Home. LastProject is the start page's remembered ID.
type ProjectDetailOptions struct {
	Session     PairedSession
	LastProject func() client.ProjectID
	FilterPlace func(*App, RouteKind, client.ProjectID)
}

// ProjectDetail owns local drafts and actions, not the projects list, server
// state or global routing. Mount BottomDrafts once with the paired shell so
// write outcomes are also observed while another page has the stage.
type ProjectDetail struct {
	opts     ProjectDetailOptions
	drafts   *ui.Signal[map[projectField]optionDraft]
	attempts *ui.Signal[map[client.WriteID]projectAttempt]
	problems *ui.Signal[map[projectExtension][]client.Problem]
	editing  *ui.Signal[*projectOptionEditor]
	ready    *ui.Memo[bool]
	draftErr string
	serial   uint64
	first    projectLanding
	reader   *projectReader // mounted Project page only
	register string         // Project's unnamed register; not a system clipboard write
}

func NewProjectDetail(opts ProjectDetailOptions) *ProjectDetail {
	p := &ProjectDetail{
		opts:     opts,
		drafts:   ui.NewSignalFunc(map[projectField]optionDraft{}, nil).OwnedWrite(),
		attempts: ui.NewSignalFunc(map[client.WriteID]projectAttempt{}, nil).OwnedWrite(),
		problems: ui.NewSignalFunc(map[projectExtension][]client.Problem{}, nil).OwnedWrite(),
		editing:  ui.NewSignal[*projectOptionEditor](nil).OwnedWrite(),
	}
	p.ready = opts.Session.Model.Select(func(m *client.Model) bool { return m.WriteReady() })
	p.restoreDrafts()
	return p
}

func (p *ProjectDetail) ProjectScreen() Screen {
	handlers := map[keys.CommandID]Handler{
		"list.open":     p.openRow,
		"goto.linked":   p.openWork,
		"field.edit":    p.editOption,
		"field.reset":   p.resetOption,
		"field.commit":  p.commitOption,
		"options.save":  p.saveOptions,
		"recover.retry": p.retryProject,
		"peek":          p.inspectOption,
		"float.close":   p.closeEditor,
	}
	for id, handler := range handlers {
		handlers[id] = func(a *App, r Run) {
			if read := p.reader; read != nil {
				if read.yank.count != 0 && !r.Click {
					if id == "field.edit" && projectKeys(r) == "i" {
						read.object = 'i'
					} else {
						read.clearVisual()
						if id != "float.close" {
							a.Say("not a Project text motion")
						}
					}
					return
				}
				read.clearVisual()
			}
			handler(a, r)
		}
	}
	handlers["yank"] = p.yankText
	handlers["yank.clipboard"] = p.yankText
	return Screen{Ctx: keys.Project, View: p.view, Builtin: p.move, Why: p.readerWhy,
		Reveal: func(_ *App, t Target, _ float32) {
			if p.reader != nil {
				p.reader.reveal(t)
			}
		}, Run: handlers,
	}
}

func (p *ProjectDetail) ProjectHandlers() map[keys.CommandID]Handler {
	return map[keys.CommandID]Handler{
		"project.bind": func(a *App, _ Run) { p.OpenBind(a) },
		"project.add": func(a *App, r Run) {
			p.chooseProject(a, r, "to add extensions", func(id client.ProjectID) { p.openChecklist(a, projectAdd, id) })
		},
		"project.remove": func(a *App, r Run) {
			p.chooseProject(a, r, "to remove extensions", func(id client.ProjectID) { p.openChecklist(a, projectRemove, id) })
		},
		"project.options": func(a *App, r Run) {
			p.chooseProject(a, r, "to set options", func(id client.ProjectID) { p.OpenOptions(a, id, false) })
		},
	}
}

// OpenOptions is an explicit user navigation. firstError may wait for the
// first options reply, but won't subsequently move a cursor the user moved.
func (p *ProjectDetail) OpenOptions(a *App, id client.ProjectID, firstError bool) {
	if firstError {
		p.OpenOptionsAt(a, id, client.OptionKey{})
	} else if id != "" {
		p.first = projectLanding{}
		p.openOptionsPage(a, id)
	}
}

type projectLanding struct {
	project client.ProjectID
	option  client.OptionKey
}

// OpenOptionsAt opens on the workflow's exact field. An extension with no
// field name limits the first-error fallback to that workflow.
func (p *ProjectDetail) OpenOptionsAt(a *App, id client.ProjectID, field client.OptionKey) {
	if id == "" {
		return
	}
	p.first = projectLanding{id, field}
	p.openOptionsPage(a, id)
	p.landOnError(a, id)
}

func (p *ProjectDetail) openOptionsPage(a *App, id client.ProjectID) {
	route := Route{Kind: RouteProject, Project: id}
	wasOpen := a.Route() == route
	a.Show(route)
	if c := p.opts.Session.Client; wasOpen && c != nil {
		c.ReadOptions(id)
	}
}

func (p *ProjectDetail) chooseProject(a *App, r Run, purpose string, choose func(client.ProjectID)) {
	var id client.ProjectID
	if a.Focus() == SidebarRegion || r.Route.Kind == RouteProject {
		id = r.Target.Project // the object named when the leader was pressed
		if id == "" {
			id = r.Target.Conv.Project
		}
		if id == "" {
			id = r.Target.Decision.Project
		}
	}
	if id == "" {
		switch r.Route.Kind {
		case RouteProject, RouteChart:
			id = r.Route.Project
		case RouteConversation:
			id = r.Route.Conversation.Project
		case RouteDecision:
			id = r.Route.Decision.Project
		}
	}
	if id == "" && p.opts.LastProject != nil {
		last := p.opts.LastProject()
		if _, ok := projectByID(a.Model.Peek(), last); ok {
			id = last
		}
	}
	if id != "" {
		choose(id)
		return
	}
	projects := a.Model.SelectFunc(func(m *client.Model) []projectChoice {
		rows := make([]projectChoice, 0, len(m.Projects))
		for _, pr := range m.Projects {
			names := projectExtensionNames(pr.Extensions)
			if names == "" {
				names = "bare agent only"
			}
			rows = append(rows, projectChoice{pr.ID, pr.Workdir, names})
		}
		return rows
	}, slices.Equal)
	if p.opts.Session.Client != nil {
		p.opts.Session.Client.RefreshCatalogue()
	}
	a.Pick(PickerOptions{Title: "Project", Subtitle: purpose, Label: "Filter projects", Noun: "project",
		Keep: a.Target(StageRegion), Rows: func(query string) []PickerRow {
			var rows []PickerRow
			for _, pr := range projects.Get() {
				row := PickerRow{ID: string(pr.id), Label: content.Plain(string(pr.id)), Detail: content.Plain(pr.extensions), Meta: content.Plain(pr.dir)}
				if row.Matches(query) {
					rows = append(rows, row)
				}
			}
			return rows
		}, Choose: func(row PickerRow) { choose(client.ProjectID(row.ID)) },
	})
}

type projectChoice struct {
	id              client.ProjectID
	dir, extensions string
}

func projectByID(m client.Model, id client.ProjectID) (client.Project, bool) {
	for _, p := range m.Projects {
		if p.ID == id {
			return p, true
		}
	}
	return client.Project{}, false
}

func projectOption(pr client.Project, key client.OptionKey) (client.Option, bool) {
	for _, op := range pr.Options {
		if op.Key == key {
			return op, true
		}
	}
	return client.Option{}, false
}

type projectWorkLink struct {
	kind  RouteKind
	label string
}

var projectWork = [...]projectWorkLink{
	{RouteConversations, "Conversations"}, {RouteHome, "Open decisions"}, {RouteFaults, "Faults"}, {RouteMetrics, "Metrics"},
}

func (p *ProjectDetail) openRow(a *App, r Run) {
	if r.Target.Place == 0 && r.Target.Option != (client.OptionKey{}) {
		p.editOption(a, r)
		return
	}
	p.openWork(a, r)
}

func (p *ProjectDetail) openWork(a *App, r Run) {
	kind := r.Target.Place
	if kind != RouteHome && p.opts.FilterPlace != nil {
		p.opts.FilterPlace(a, kind, r.Target.Project)
	}
	a.Show(Route{Kind: kind})
}

func (p *ProjectDetail) move(a *App, r Run) bool {
	if e := p.editing.Peek(); e != nil {
		if e.secret != nil && projectKeys(r) == "<Esc>" {
			p.closeEditor(a, r)
			return true
		}
		return false
	}
	return p.reader != nil && p.reader.builtin(r)
}

func (p *ProjectDetail) landOnError(a *App, id client.ProjectID) {
	if p.first.project != id || a.Route() != (Route{Kind: RouteProject, Project: id}) {
		return
	}
	m := a.Model.Peek()
	pr, ok := projectByID(m, id)
	if !ok || !pr.OptionsAt.Present {
		return
	}
	field := p.first.option
	p.first = projectLanding{}
	for _, key := range orderedProjectOptions(pr, m.Extensions) {
		if field.Name != "" {
			if key != field {
				continue
			}
		} else {
			if field.Extension != "" && key.Extension != field.Extension {
				continue
			}
			op, _ := projectOption(pr, key)
			if len(p.optionErrors(pr, op)) == 0 {
				continue
			}
		}
		a.SetTarget(StageRegion, Target{Project: id, Option: key})
		return
	}
}

func orderedProjectOptions(pr client.Project, catalogue []client.Extension) []client.OptionKey {
	var rows []client.OptionKey
	for _, field := range pr.Options {
		if slices.ContainsFunc(pr.Extensions, func(x client.ProjectExtension) bool { return x.ID == field.Key.Extension && x.Missing }) {
			continue
		}
		rows = append(rows, field.Key)
	}
	// Keep the server's property order and the order of equal kinds.
	slices.SortStableFunc(rows, func(x, y client.OptionKey) int {
		wx := extensionKind(catalogue, x.Extension) == "workflow"
		wy := extensionKind(catalogue, y.Extension) == "workflow"
		if wx == wy {
			return 0
		}
		if wx {
			return -1
		}
		return 1
	})
	return rows
}

func extensionKind(catalogue []client.Extension, id client.ExtensionID) string {
	for _, x := range catalogue {
		if x.ID == id {
			if x.Workflow {
				return "workflow"
			}
			return "tool"
		}
	}
	return ""
}

func projectRow(a *App, target Target) ui.Element {
	return ui.Row().Style(style.Align(style.Center), style.MinHeight(30), style.PaddingX(10), style.Gap(12),
		style.BorderWidth(0, 0, 0, 2), style.BorderColor(func() style.Color {
			if a.Target(StageRegion) == target && a.CursorActive(StageRegion) {
				return a.Color("state.attn")
			}
			return style.Color{}
		}), style.Background(func() style.Color {
			if a.Target(StageRegion) == target {
				return a.Color("surface.cursor.read")
			}
			return style.Color{}
		}))
}

func projectCountText(n int) string { return fmt.Sprintf("%d not saved", n) }
