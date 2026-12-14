package main

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
	"tau/internal/content"
	"tau/internal/local"
)

type startChoice struct {
	Workflow client.ExtensionID `json:"workflow,omitempty"`
	Model    client.ModelID     `json:"model,omitempty"`
}

func (c startChoice) label() string {
	switch {
	case c.Workflow != "":
		return "Workflow: " + string(c.Workflow)
	case c.Model != "":
		return "Model: " + string(c.Model)
	default:
		return "Choose workflow or model"
	}
}

func startProject(m *client.Model, id client.ProjectID) client.Project {
	for _, p := range m.Projects {
		if p.ID == id {
			return p
		}
	}
	return client.Project{}
}

func startChoices(m *client.Model, p client.Project) []startChoice {
	if p.ID == "" {
		return nil
	}
	var choices []startChoice
	for _, e := range p.Extensions {
		if !e.Missing && slices.Contains(m.Extensions, client.Extension{ID: e.ID, Workflow: true}) {
			choices = append(choices, startChoice{Workflow: e.ID})
		}
	}
	for _, model := range m.Models {
		choices = append(choices, startChoice{Model: model.ID})
	}
	return choices
}

func startProblem(m *client.Model, p client.Project, c startChoice) string {
	switch {
	case p.ID == "":
		return "Select an available project."
	case c == (startChoice{}):
		return "Choose one of this project's workflows or an available model."
	case !slices.Contains(startChoices(m, p), c):
		return "This choice is no longer available. Choose a workflow or model."
	case c.Workflow == "":
		return ""
	case p.OptionsRefusal.Code != "":
		return "Couldn't check this workflow's options."
	case !p.OptionsAt.Present:
		return "Checking workflow options…"
	}
	for _, e := range p.OptionErrors {
		if e.Extension == c.Workflow {
			return workflowProblem(e)
		}
	}
	return ""
}

func workflowProblem(e client.OptionError) string {
	if e.Path != "" {
		return "Workflow options need attention: " + content.Plain(e.Path) + "."
	}
	return "Workflow options need attention before this conversation can start."
}

func startRow(m *client.Model, project client.ProjectID, attempt client.WriteID) client.Pending {
	var last client.Pending
	for _, p := range m.Outbox {
		if p.Kind != "create" || p.Conv.Project != project || p.State == client.WriteDone {
			continue
		}
		if blocksStart(p) {
			return p // an unresolved creation blocks another in this project
		}
		if p.ID == attempt {
			last = p
		}
	}
	return last
}

func blocksStart(p client.Pending) bool {
	return p.State == client.WriteSending || p.State == client.WriteWaiting || p.State == client.WriteUnknown
}

func (a *app) start(initial client.ProjectID) {
	project := ui.NewSignal(initial)
	ui.DynamicOn(project.Get, func(id client.ProjectID) { a.startProjectForm(id, project) })
}

func (a *app) startProjectForm(project client.ProjectID, selection *ui.Signal[client.ProjectID]) {
	ctx := ui.Current()
	owner := a.page.Peek()
	drafts, err := loadDrafts[startDrafts](a.server, local.Start)
	draft := drafts.get(project)
	if p := writeByID(a.model.Peek(), draft.Create); p.State == client.WriteDone {
		draft.Text, draft.Create = "", ""
	}
	choice, text := ui.NewSignal(draft.Choice), ui.NewSignal(draft.Text)
	failure := ui.NewSignal("")
	if err != nil {
		failure = ui.NewSignal("Couldn't read your start draft on this phone.")
	}
	attempt := ui.NewSignal(client.WriteID(""))
	stillHere := func() bool { return a.page.Peek() == owner && selection.Peek() == project }
	row := ui.NewMemo(func() client.Pending {
		m := a.model.Get()
		return startRow(&m, project, cmp.Or(attempt.Get(), draft.Create))
	})
	problem := ui.NewMemo(func() string { m := a.model.Get(); return startProblem(&m, startProject(&m, project), choice.Get()) })
	ready := a.model.Select((*client.Model).WriteReady)
	picker := ui.NewSignal(startPickNone)

	cancel := ctx.After(0, func() {
		if stillHere() && a.client != nil {
			a.client.ReadOptions(project)
		}
	})
	ui.OnCleanup(cancel)

	keep := func(d startDraft) bool {
		if err := a.keepStart(project, d); err != nil {
			failure.Set("Couldn't save your start draft on this phone.")
			return false
		}
		return true
	}
	ui.Watch(text.Get, func(next, _ string) {
		if next != draft.Text {
			draft.Text, draft.Choice, draft.Create = next, choice.Peek(), ""
			attempt.Set("")
			if keep(draft) {
				failure.Set("")
			}
		}
	})
	// The durable ID may belong to an earlier mount. Consume its success, but
	// only the ID returned to this form by its own Send can navigate.
	ui.Watch(func() client.Pending {
		return writeByID(a.model.Get(), cmp.Or(attempt.Get(), draft.Create))
	}, func(p, _ client.Pending) {
		if p.ID == "" || p.State != client.WriteDone {
			return
		}
		if p.ID == attempt.Peek() && p.Started.ID != 0 && stillHere() {
			a.page.Set(&page{target: conversationRoute{ref: p.Started}, previous: owner.previous})
		} else if p.ID == draft.Create {
			draft.Text, draft.Create = "", ""
			text.Set("")
		}
	})

	var field *ui.TextAreaElement
	phoneScreen(func() {
		workBar(a, "New conversation")
	}, func() {
		workChoiceRow("Select start project", func() string { return "Project: " + string(project) }, func() {
			picker.Set(startPickProject)
		})
		workChoiceRow("Start with", func() string { return choice.Get().label() }, func() {
			picker.Set(startPickChoice)
		})
		ui.Text("First message").Style(metaText, style.Padding(12, 0, 0)).AccessHidden(true)
		field = ui.TextArea(text).Placeholder("What would you like Tau to do?").ReadOnly(func() bool { return blocksStart(row.Get()) })
		field.Label("First message editor").Style(style.Width(style.Fill), style.MinWidth(0), style.Height(150), style.FontSize(16))
		ui.Dynamic(func() {
			p, msg := row.Get(), problem.Get()
			switch p.State {
			case client.WriteSending, client.WriteWaiting:
				noticeText("Creating conversation…")
			case client.WriteUnknown:
				errorLine("No reply to start. Tau may have created an empty conversation. Check before starting again.")
				workLink("Check project", func() {
					if stillHere() && writeByID(a.model.Peek(), p.ID).State == client.WriteUnknown {
						a.open(startCheckRoute{project, p.ID})
					}
				})
			case client.WriteRefused:
				errorLine(startRefusal(p))
			}
			if msg != "" && p.State != client.WriteSending && p.State != client.WriteUnknown {
				noticeText(msg)
			}
			if !ready.Get() && !blocksStart(p) {
				noticeText("Connect to Tau before starting.")
			}
			if f := failure.Get(); f != "" {
				errorLine(f)
			}
		})
		ui.Show(func() bool { return len(workRows(a.model.Get().Outbox, client.ConvRef{})) != 0 }, func() {
			workLink("Recent writes", func() { a.open(writeActivityRoute{}) })
		})
	}, func() {
		// A newer catalogue may veto the identities captured by this button;
		// it must never substitute a different choice at the tap.
		ui.DynamicOn(choice.Get, func(drawn startChoice) {
			workAccent("Start conversation", func() {
				m := a.model.Peek()
				s := text.Peek()
				if !stillHere() || !a.active.Peek() || a.client == nil || !m.WriteReady() || field.Composing() ||
					choice.Peek() != drawn || startProblem(&m, startProject(&m, project), drawn) != "" ||
					blocksStart(startRow(&m, project, "")) || strings.TrimSpace(s) == "" {
					return
				}
				draft = startDraft{Choice: drawn, Text: s}
				if !keep(draft) {
					return
				}
				id, err := a.client.Send(client.Start{Project: project, Model: drawn.Model, Workflow: drawn.Workflow, Text: s})
				if err != nil {
					f := a.model.Peek().WriteFailure
					if f.Project == project && f.Option.Extension == drawn.Workflow && drawn.Workflow != "" {
						failure.Set(workflowProblem(f.Option))
					} else {
						failure.Set(err.Error())
					}
					return
				}
				failure.Set("")
				draft.Create = id
				attempt.Set(id)
				keep(draft)
			}).Disabled(func() bool {
				return !a.active.Get() || !ready.Get() || problem.Get() != "" || blocksStart(row.Get()) || strings.TrimSpace(text.Get()) == ""
			}).Style(style.Width(style.Fill), style.MinHeight(52)).Children(func() { ui.Text("Start conversation") })
		})
	})
	a.startPicker(picker, project, choice.Get, selection.Set, func(c startChoice) {
		draft.Choice = c
		failure.Set("")
		keep(draft)
		choice.Set(c)
	})
}
